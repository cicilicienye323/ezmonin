package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"ezmonin/internal/ledger"
)

const testCallbackToken = "xendit-test-token"

// stock buys Rupiah from the partner the way EZM-12 will: lines 6 and 7 of the money model.
func (e sendEnv) stock(t *testing.T, key string, myr, idr int64) {
	t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		a := map[string]int64{}
		for _, code := range []string{"fx_position_myr", "partner_myr", "partner_idr", "fx_position_idr"} {
			id, err := ledger.SystemAccount(ctx, tx, code)
			if err != nil {
				return err
			}
			a[code] = id
		}
		_, err := ledger.Post(ctx, tx, ledger.Posting{Key: key, Kind: "fx_buy", Lines: []ledger.Line{
			{AccountID: a["fx_position_myr"], Amount: -myr}, {AccountID: a["partner_myr"], Amount: myr},
			{AccountID: a["partner_idr"], Amount: -idr}, {AccountID: a["fx_position_idr"], Amount: idr},
		}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// transfer makes a held transfer of RM500.00 (Rp1.750.000) and returns its id.
func (e sendEnv) transfer(t *testing.T, recipient float64, key string) int64 {
	t.Helper()
	q := e.quote(t, e.siti, 50000)
	r := e.siti.do("POST", "/api/transfers", sendBody(q, recipient, "482915", key))
	if r.status != http.StatusCreated {
		t.Fatalf("send: %d %v", r.status, r.body)
	}
	return int64(r.body["id"].(float64))
}

func (e sendEnv) round(t *testing.T) {
	t.Helper()
	if err := e.payouts.runOnce(context.Background()); err != nil {
		t.Fatalf("payout round: %v", err)
	}
}

func (e sendEnv) status(t *testing.T, id int64) (string, string) {
	t.Helper()
	r := e.siti.do("GET", fmt.Sprintf("/api/transfers/%d", id), nil)
	code, _ := r.body["failure_code"].(string)
	return fmt.Sprint(r.body["status"]), code
}

func (e sendEnv) payoutID(t *testing.T, id int64) string {
	t.Helper()
	var p string
	if err := e.db.QueryRow(context.Background(), "SELECT xendit_payout_id FROM transfers WHERE id = $1", id).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e sendEnv) wantBalances(t *testing.T, want map[string]int64) {
	t.Helper()
	for code, v := range want {
		if got := e.balance(t, code); got != v {
			t.Errorf("%s = %d, want %d", code, got, v)
		}
	}
}

func (e sendEnv) webhook(t *testing.T, token string, body string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+"/api/xendit/webhook", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("x-callback-token", token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// AC-1
func TestHeldTransferWithStockIsPaidOut(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)

	payouts := e.xendit.Payouts()
	if len(payouts) != 1 {
		t.Fatalf("%d payouts, want 1", len(payouts))
	}
	p := payouts[0]
	if p.ChannelCode != "ID_BRI" || p.ChannelProperties.AccountNumber != "002301000123308" || p.ChannelProperties.AccountHolderName != "AMINAH" ||
		p.Amount.String() != "1750000" || p.Currency != "IDR" || p.IdempotencyKey != payoutKey(id, p.ReferenceID) || len(p.IdempotencyKey) > 100 ||
		p.ReferenceID != fmt.Sprintf("ezm-%d-k-00000001", id) {
		t.Fatalf("payout: %+v", p)
	}
	if s, _ := e.status(t, id); s != "sent" || e.payoutID(t, id) != p.ID {
		t.Fatalf("status %s, payout id %s", s, e.payoutID(t, id))
	}
	e.wantBalances(t, map[string]int64{"fx_position_idr": 20000, "cash_xendit_idr": 1750000, "send_hold_myr": 50500})
	e.entriesBalance(t)
}

// AC-2, money rule 6
func TestTransferWithoutStockWaits(t *testing.T) {
	e := startSendAPI(t)
	first := e.transfer(t, e.recipient, "k-00000001")
	fund(t, e.db, "+60123456789", 50000) // two sends of RM505.00 need more than RM1,000.00
	second := e.transfer(t, e.recipient, "k-00000002")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	if s, _ := e.status(t, first); s != "sent" {
		t.Fatalf("first: %s", s)
	}
	if s, _ := e.status(t, second); s != "held" {
		t.Fatalf("second: %s, want held", s)
	}
	if n := len(e.xendit.Payouts()); n != 1 {
		t.Fatalf("%d payouts, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'payout_reserve'"); n != 1 {
		t.Fatalf("%d reserves, want 1", n)
	}
	e.stock(t, "fx-buy-2", 50000, 1770000)
	e.round(t)
	if s, _ := e.status(t, second); s != "sent" {
		t.Fatalf("second after stock: %s", s)
	}
	e.wantBalances(t, map[string]int64{"fx_position_idr": 40000})
}

// AC-3
func TestUnansweredPayoutIsAskedAgainWithTheSameKey(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.xendit.FailNext(2)
	for i := 1; i <= 2; i++ {
		e.round(t)
		if s, _ := e.status(t, id); s != "sending" {
			t.Fatalf("round %d: %s, want sending", i, s)
		}
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { e.payouts.runOnce(context.Background()) })
	}
	wg.Wait()
	if s, _ := e.status(t, id); s != "sent" {
		t.Fatalf("round 3: %s, want sent", s)
	}
	if n := len(e.xendit.Payouts()); n != 1 {
		t.Fatalf("%d payouts, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'payout_reserve'"); n != 1 {
		t.Fatalf("%d reserves, want 1", n)
	}
}

// AC-4, money rules 1 and 3
func TestSucceededPayoutClosesTheHoldOnce(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "SUCCEEDED", "")

	var wg sync.WaitGroup
	codes := make([]int, 3)
	for i := range codes {
		wg.Go(func() { codes[i], _ = e.xendit.Webhook(e.payoutID(t, id), testCallbackToken) })
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("webhook %d: %d", i, c)
		}
	}
	e.round(t)
	if s, _ := e.status(t, id); s != "paid" {
		t.Fatalf("status %s, want paid", s)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'payout'"); n != 1 {
		t.Fatalf("%d payout transactions, want 1", n)
	}
	e.wantBalances(t, map[string]int64{"send_hold_myr": 0, "fx_position_myr": 0, "fee_income_myr": 500,
		"fx_position_idr": 20000, "cash_xendit_idr": 1750000})
	if w := e.wallet(t, e.siti); w != 49500 {
		t.Fatalf("wallet %v, want 49500", w)
	}
	e.entriesBalance(t)
}

// AC-5, money rules 1 and 4
func TestFailedPayoutRefundsTheWallet(t *testing.T) {
	e := startSendAPI(t)
	dewi := e.siti.do("POST", "/api/recipients", recipientBody("Dewi", "ID_BRI", "002301000777777", "Dewi Lestari"))
	id := e.transfer(t, dewi.body["id"].(float64), "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "FAILED", "INVALID_DESTINATION")
	e.round(t)

	if s, code := e.status(t, id); s != "failed" || code != "INVALID_DESTINATION" {
		t.Fatalf("status %s %s, want failed INVALID_DESTINATION", s, code)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
	e.wantBalances(t, map[string]int64{"send_hold_myr": 0, "fx_position_myr": -50000, "fee_income_myr": 0,
		"fx_position_idr": 1770000, "cash_xendit_idr": 0})
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE reverses_id IS NOT NULL"); n != 2 {
		t.Fatalf("%d reversals, want 2", n)
	}
	e.round(t) // a later round changes nothing
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE reverses_id IS NOT NULL"); n != 2 {
		t.Fatalf("%d reversals after another round, want 2", n)
	}
	e.entriesBalance(t)
}

// AC-6
func TestPayoutRefusedByXenditRefunds(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.xendit.RefuseNext("API_VALIDATION_ERROR")
	e.round(t)
	if s, code := e.status(t, id); s != "failed" || code != "API_VALIDATION_ERROR" {
		t.Fatalf("status %s %s", s, code)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
	e.wantBalances(t, map[string]int64{"fx_position_idr": 1770000, "cash_xendit_idr": 0, "send_hold_myr": 0})
	e.entriesBalance(t)
}

// AC-7
func TestWebhookNeedsTheToken(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	pid := e.payoutID(t, id)
	e.xendit.Complete(pid, "SUCCEEDED", "")
	body := fmt.Sprintf(`{"event":"payout.succeeded","data":{"id":%q,"status":"SUCCEEDED"}}`, pid)

	if c := e.webhook(t, "", body); c != http.StatusForbidden {
		t.Errorf("no token: %d", c)
	}
	if c := e.webhook(t, "another-token", body); c != http.StatusForbidden {
		t.Errorf("wrong token: %d", c)
	}
	if c := e.webhook(t, testCallbackToken, `{"data":{"id":"disb-unknown"}}`); c != http.StatusOK {
		t.Errorf("unknown payout: %d", c)
	}
	if s, _ := e.status(t, id); s != "sent" {
		t.Fatalf("after untrusted webhooks: %s, want sent", s)
	}
	if c := e.webhook(t, testCallbackToken, body); c != http.StatusOK {
		t.Fatalf("right token: %d", c)
	}
	if s, _ := e.status(t, id); s != "paid" {
		t.Fatalf("after the right webhook: %s, want paid", s)
	}
}

// AC-8
func TestXenditSettingsThatStopTheAPI(t *testing.T) {
	cases := []struct {
		key, token, base string
		ok               bool
	}{
		{"", "", "", true},
		{"xnd_development_abc", "real-token", "", true},
		{"xnd_development_fake", "fake_local_token", "http://127.0.0.1:8093", true},
		{"xnd_production_abc", "real-token", "", false},
		{"xnd_development_abc", "fake_local_token", "", false},
		{"xnd_development_abc", "fake_local_token", "https://api.xendit.co", false},
	}
	for _, c := range cases {
		if err := xenditSettingsError(c.key, c.token, c.base); (err == nil) != c.ok {
			t.Errorf("%q %q %q: %v", c.key, c.token, c.base, err)
		}
	}
	// Without a key, payouts are off and transfers stay held.
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	off := &payoutServer{db: e.db, xendit: newXenditClient("", ""), token: testCallbackToken}
	if err := off.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.status(t, id); s != "held" {
		t.Fatalf("without a key: %s, want held", s)
	}
}


// Audit EZM-9: only a 400 is a final refusal. A 409 may mean the same payout is still being
// made by another call, so refunding then could pay out and refund the same money.
func TestOnlyAValidationErrorRefunds(t *testing.T) {
	for _, c := range []struct {
		status int
		code   string
	}{{http.StatusConflict, "DUPLICATE_ERROR"}, {http.StatusForbidden, "REQUEST_FORBIDDEN_ERROR"}, {http.StatusNotFound, "DATA_NOT_FOUND"}} {
		t.Run(c.code, func(t *testing.T) {
			e := startSendAPI(t)
			id := e.transfer(t, e.recipient, "k-00000001")
			e.stock(t, "fx-buy-1", 50000, 1770000)
			e.xendit.RefuseNextWith(c.status, c.code)
			e.round(t)
			if s, _ := e.status(t, id); s != "sending" {
				t.Fatalf("after %d: %s, want sending", c.status, s)
			}
			if w := e.wallet(t, e.siti); w != 49500 {
				t.Fatalf("wallet %v, want 49500 (still held)", w)
			}
			e.round(t)
			if s, _ := e.status(t, id); s != "sent" {
				t.Fatalf("next round: %s, want sent", s)
			}
		})
	}
}

// Audit EZM-9: a payout reversed before EZMonin saw it succeed never reached the family.
func TestReversedPayoutRefunds(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "REVERSED", "")
	e.round(t)
	if s, code := e.status(t, id); s != "failed" || code != "REVERSED" {
		t.Fatalf("status %s %s, want failed REVERSED", s, code)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
}

// Audit EZM-9: the Xendit key differs per database, so transfer 1 after a local reset is not
// taken for the payout of the old transfer 1.
func TestPayoutKeyDiffersPerTransferKey(t *testing.T) {
	a, b := payoutKey(1, "ezm-1-k-00000001"), payoutKey(1, "ezm-1-k-00000002")
	if a == b || !strings.HasPrefix(a, "payout-1-") || len(a) > 100 {
		t.Fatalf("keys %q and %q", a, b)
	}
}
