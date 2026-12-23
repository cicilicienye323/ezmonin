package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/fakexendit"
	"ezmonin/internal/feed"
	"ezmonin/internal/ledger"
)

type sendEnv struct {
	siti      *apiClient
	db        *pgxpool.Pool
	rates     *rateStore
	clk       *clock
	base      string
	recipient float64 // Siti's recipient Ibu, AMINAH at BRI
	xendit    *fakexendit.Server
	payouts   *payoutServer
	stocks    *stockServer
}

var sendStart = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)

// startSendAPI runs the API at 10:00:00 with partner rate Rp3.540, Siti signed up with
// RM1,000.00 in her wallet and one recipient.
func startSendAPI(t *testing.T) sendEnv {
	t.Helper()
	db := testDB(t)
	clk := frozenClock(sendStart)
	auth := &authServer{db: db, now: clk.Now, iterations: 1000}
	rates := newRateStore(clk.Now)
	setRate(rates, 35400000)
	fake := fakexendit.New("xnd_development_test", "", testCallbackToken)
	xenditSrv := httptest.NewServer(fake)
	t.Cleanup(xenditSrv.Close)
	payouts := &payoutServer{db: db, xendit: newXenditClient("xnd_development_test", xenditSrv.URL), token: testCallbackToken}
	mux := newMux(fakeDB{}, rates, auth, nil, &transferServer{db: db, auth: auth, rates: rates, now: clk.Now})
	payouts.routes(mux)
	(&officeServer{db: db, auth: auth, now: clk.Now}).routes(mux)
	stocks := &stockServer{db: db, auth: auth, rates: rates, now: clk.Now}
	stocks.routes(mux)
	api := httptest.NewServer(mux)
	fake.WebhookURL = api.URL + "/api/xendit/webhook"
	t.Cleanup(api.Close)

	siti := newClient(t, api.URL)
	siti.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	fund(t, db, "+60123456789", 100000)
	r := siti.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah"))
	if r.status != http.StatusCreated {
		t.Fatalf("recipient: %d %v", r.status, r.body)
	}
	return sendEnv{siti: siti, db: db, rates: rates, clk: clk, base: api.URL, recipient: r.body["id"].(float64), xendit: fake, payouts: payouts, stocks: stocks}
}

func setRate(s *rateStore, partner int64) {
	s.set(feed.Tick{Pair: feed.Pair, Scale: feed.Scale, MarketRate: partner + 100000, PartnerRate: partner,
		BaseDate: "2027-01-03", At: s.now()})
}

// fund credits a wallet the way a paid top-up does.
func fund(t *testing.T, db *pgxpool.Pool, phone string, sen int64) {
	t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var sender int64
		if err := tx.QueryRow(ctx, "SELECT id FROM senders WHERE phone = $1", phone).Scan(&sender); err != nil {
			return err
		}
		wallet, _, err := ledger.Wallet(ctx, tx, sender)
		if err != nil {
			return err
		}
		cash, err := ledger.SystemAccount(ctx, tx, "cash_stripe_myr")
		if err != nil {
			return err
		}
		_, err = ledger.Post(ctx, tx, ledger.Posting{Key: fmt.Sprintf("fund-%s-%d", phone, sen), Kind: "topup",
			Lines: []ledger.Line{{AccountID: cash, Amount: -sen}, {AccountID: wallet, Amount: sen}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e sendEnv) quote(t *testing.T, c *apiClient, amount int) float64 {
	t.Helper()
	r := c.do("POST", "/api/quotes", map[string]any{"amount": amount})
	if r.status != http.StatusCreated {
		t.Fatalf("quote %d: %d %v", amount, r.status, r.body)
	}
	return r.body["id"].(float64)
}

func sendBody(quote, recipient float64, pin, key string) map[string]any {
	return map[string]any{"quote_id": quote, "recipient_id": recipient, "pin": pin, "key": key}
}

func (e sendEnv) balance(t *testing.T, code string) int64 {
	t.Helper()
	var b int64
	if err := e.db.QueryRow(context.Background(), "SELECT balance FROM ledger_accounts WHERE code = $1", code).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (e sendEnv) wallet(t *testing.T, c *apiClient) float64 {
	t.Helper()
	r := c.do("GET", "/api/wallet", nil)
	return r.body["balance"].(float64)
}

func (e sendEnv) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Money rule 1: every currency of every transaction sums to zero.
func (e sendEnv) entriesBalance(t *testing.T) {
	t.Helper()
	if n := e.count(t, `SELECT count(*) FROM (SELECT transaction_id, currency FROM ledger_entries
		GROUP BY transaction_id, currency HAVING sum(amount) <> 0) x`); n != 0 {
		t.Fatalf("%d transaction currencies do not sum to zero", n)
	}
}

// AC-1
func TestQuoteFromPartnerRate(t *testing.T) {
	e := startSendAPI(t)
	r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": 50000})
	want := map[string]float64{"amount": 50000, "fee": 500, "total": 50500, "rate": 35000000, "scale": 4, "idr_amount": 1750000}
	for k, v := range want {
		if r.body[k] != v {
			t.Errorf("%s = %v, want %v", k, r.body[k], v)
		}
	}
	if r.status != http.StatusCreated || r.body["id"] == nil || r.body["expires_at"] != "2027-01-04T10:00:30Z" || r.body["rate_at"] != "2027-01-04T10:00:00Z" {
		t.Fatalf("quote: %d %v", r.status, r.body)
	}

	setRate(e.rates, 44028950)
	r = e.siti.do("POST", "/api/quotes", map[string]any{"amount": 1234})
	if r.body["rate"] != float64(43620000) || r.body["idr_amount"] != float64(53827) || r.body["total"] != float64(1734) {
		t.Fatalf("Rp4.402,8950 and RM12.34: %v", r.body)
	}
	r = e.siti.do("POST", "/api/quotes", map[string]any{"amount": 500000})
	if r.body["idr_amount"] != float64(21810000) || r.body["total"] != float64(500500) {
		t.Fatalf("RM5,000.00: %v", r.body)
	}
}

// AC-2
func TestQuoteRefusesAmountsOutsideLimits(t *testing.T) {
	e := startSendAPI(t)
	for _, amount := range []any{999, 500001, 0, -5000, 50.5, "5000", nil} {
		if r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": amount}); r.status != http.StatusBadRequest || r.body["error"] != "invalid_amount" {
			t.Errorf("%v: %d %v", amount, r.status, r.body)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM quotes"); n != 0 {
		t.Fatalf("%d quotes, want 0", n)
	}
	e.quote(t, e.siti, 1000)
	e.quote(t, e.siti, 500000)
}

// AC-3
func TestQuoteNeedsFreshRateAndIsLimited(t *testing.T) {
	e := startSendAPI(t)
	e.clk.Set(sendStart.Add(11 * time.Second))
	if r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": 5000}); r.status != http.StatusServiceUnavailable || r.body["error"] != "rate_unavailable" {
		t.Fatalf("stale rate: %d %v", r.status, r.body)
	}
	e.rates.mu.Lock()
	e.rates.hasRate = false
	e.rates.mu.Unlock()
	if r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": 5000}); r.status != http.StatusServiceUnavailable {
		t.Fatalf("no rate: %d %v", r.status, r.body)
	}
	if n := e.count(t, "SELECT count(*) FROM quotes"); n != 0 {
		t.Fatalf("%d quotes without a rate, want 0", n)
	}

	setRate(e.rates, 35400000)
	for range maxQuotes {
		e.quote(t, e.siti, 5000)
	}
	if r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": 5000}); r.status != http.StatusTooManyRequests || r.body["error"] != "too_many_quotes" {
		t.Fatalf("61st quote: %d %v", r.status, r.body)
	}
	e.clk.Set(e.clk.Now().Add(time.Hour + time.Second))
	setRate(e.rates, 35400000)
	e.quote(t, e.siti, 5000)
}

// AC-4, money rule 1
func TestSendHoldsTotalFromWallet(t *testing.T) {
	e := startSendAPI(t)
	q := e.quote(t, e.siti, 50000)
	r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000001"))
	if r.status != http.StatusCreated || r.body["status"] != "held" || r.body["total"] != float64(50500) ||
		r.body["idr_amount"] != float64(1750000) || r.body["rate"] != float64(35000000) {
		t.Fatalf("send: %d %v", r.status, r.body)
	}
	to := r.body["recipient"].(map[string]any)
	if to["label"] != "Ibu" || to["holder_name"] != "AMINAH" || to["channel"] != "ID_BRI" {
		t.Fatalf("recipient: %v", to)
	}
	if w := e.wallet(t, e.siti); w != 49500 {
		t.Fatalf("wallet %v, want 49500", w)
	}
	if h := e.balance(t, "send_hold_myr"); h != 50500 {
		t.Fatalf("send_hold_myr %d, want 50500", h)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'send_hold'"); n != 1 {
		t.Fatalf("%d send_hold transactions, want 1", n)
	}
	e.entriesBalance(t)

	got := e.siti.do("GET", fmt.Sprintf("/api/transfers/%v", r.body["id"]), nil)
	if got.status != http.StatusOK || got.body["id"] != r.body["id"] || got.body["total"] != float64(50500) {
		t.Fatalf("read: %d %v", got.status, got.body)
	}
}

// AC-5, money rule 3
func TestSameSendTwiceIsRecordedOnce(t *testing.T) {
	e := startSendAPI(t)
	q := e.quote(t, e.siti, 50000)
	first := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000001"))
	var wg sync.WaitGroup
	replies := make([]apiReply, 5)
	for i := range replies {
		wg.Go(func() { replies[i] = e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000001")) })
	}
	wg.Wait()
	for i, r := range replies {
		if r.status != http.StatusOK || r.body["id"] != first.body["id"] {
			t.Errorf("again %d: %d %v, first %v", i, r.status, r.body, first.body)
		}
	}

	// Five presses at once before any was recorded.
	q2 := e.quote(t, e.siti, 10000)
	for i := range replies {
		wg.Go(func() { replies[i] = e.siti.do("POST", "/api/transfers", sendBody(q2, e.recipient, "482915", "k-00000002")) })
	}
	wg.Wait()
	created := 0
	for _, r := range replies {
		switch r.status {
		case http.StatusCreated:
			created++
		case http.StatusOK:
		default:
			t.Errorf("at once: %d %v", r.status, r.body)
		}
	}
	if created != 1 {
		t.Fatalf("%d created at once, want 1", created)
	}
	if n := e.count(t, "SELECT count(*) FROM transfers"); n != 2 {
		t.Fatalf("%d transfers, want 2", n)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'send_hold'"); n != 2 {
		t.Fatalf("%d send_hold transactions, want 2", n)
	}
	if w := e.wallet(t, e.siti); w != 100000-50500-10500 {
		t.Fatalf("wallet %v, want 39000", w)
	}

	q3 := e.quote(t, e.siti, 5000)
	if r := e.siti.do("POST", "/api/transfers", sendBody(q3, e.recipient, "482915", "k-00000001")); r.status != http.StatusConflict || r.body["error"] != "key_reused" {
		t.Fatalf("same key, other quote: %d %v", r.status, r.body)
	}
	other := e.siti.do("POST", "/api/recipients", recipientBody("Ibu DANA", "ID_DANA", "081234567890", "Aminah"))
	if r := e.siti.do("POST", "/api/transfers", sendBody(q, other.body["id"].(float64), "482915", "k-00000001")); r.status != http.StatusConflict || r.body["error"] != "key_reused" {
		t.Fatalf("same key, other recipient: %d %v", r.status, r.body)
	}
	if r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000003")); r.status != http.StatusConflict || r.body["error"] != "quote_used" {
		t.Fatalf("other key, same quote: %d %v", r.status, r.body)
	}
	e.entriesBalance(t)
}

// AC-6
func TestExpiredQuoteIsRefused(t *testing.T) {
	e := startSendAPI(t)
	q1 := e.quote(t, e.siti, 5000)
	q2 := e.quote(t, e.siti, 5000)
	e.clk.Set(sendStart.Add(30 * time.Second))
	if r := e.siti.do("POST", "/api/transfers", sendBody(q1, e.recipient, "482915", "k-00000001")); r.status != http.StatusCreated {
		t.Fatalf("at 30 s: %d %v", r.status, r.body)
	}
	e.clk.Set(sendStart.Add(31 * time.Second))
	if r := e.siti.do("POST", "/api/transfers", sendBody(q2, e.recipient, "482915", "k-00000002")); r.status != http.StatusConflict || r.body["error"] != "quote_expired" {
		t.Fatalf("at 31 s: %d %v", r.status, r.body)
	}
	if w := e.wallet(t, e.siti); w != 100000-5500 {
		t.Fatalf("wallet %v, want 94500", w)
	}
}

// AC-7
func TestWrongPinDoesNotSend(t *testing.T) {
	e := startSendAPI(t)
	q := e.quote(t, e.siti, 5000)
	for i := 1; i <= 4; i++ {
		if r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "111111", fmt.Sprintf("k-0000000%d", i))); r.status != http.StatusUnauthorized || r.body["error"] != "wrong_pin" {
			t.Fatalf("wrong pin %d: %d %v", i, r.status, r.body)
		}
	}
	if r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "111111", "k-00000005")); r.status != http.StatusLocked || r.body["error"] != "locked" {
		t.Fatalf("5th wrong pin: %d %v", r.status, r.body)
	}
	if n := e.count(t, "SELECT count(*) FROM transfers"); n != 0 {
		t.Fatalf("%d transfers, want 0", n)
	}
	if r := newClient(t, e.base).do("POST", "/api/login", login("12-345 6789", "482915")); r.status != http.StatusLocked {
		t.Fatalf("login after 5 wrong pins: %d %v", r.status, r.body)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
}

// AC-8, money rule 6
func TestConcurrentSendsDoNotOverdraw(t *testing.T) {
	e := startSendAPI(t)
	// Siti sends RM895.00 + RM5.00 first, so RM100.00 = 10000 sen is left.
	big := e.quote(t, e.siti, 89500)
	if r := e.siti.do("POST", "/api/transfers", sendBody(big, e.recipient, "482915", "k-big-0001")); r.status != http.StatusCreated {
		t.Fatalf("first send: %d %v", r.status, r.body)
	}
	if w := e.wallet(t, e.siti); w != 10000 {
		t.Fatalf("wallet %v, want 10000", w)
	}
	// Ten sends of RM25.00 + RM5.00 need RM300.00; 10000 sen pays for three.
	quotes := make([]float64, 10)
	for i := range quotes {
		quotes[i] = e.quote(t, e.siti, 2500)
	}
	replies := make([]apiReply, 10)
	var wg sync.WaitGroup
	for i := range replies {
		wg.Go(func() {
			replies[i] = e.siti.do("POST", "/api/transfers", sendBody(quotes[i], e.recipient, "482915", fmt.Sprintf("k-many-%04d", i)))
		})
	}
	wg.Wait()
	ok, refused := 0, 0
	for _, r := range replies {
		switch {
		case r.status == http.StatusCreated:
			ok++
		case r.status == http.StatusUnprocessableEntity && r.body["error"] == "insufficient_funds":
			refused++
		default:
			t.Errorf("unexpected: %d %v", r.status, r.body)
		}
	}
	if ok != 3 || refused != 7 {
		t.Fatalf("%d sent, %d refused; want 3 and 7", ok, refused)
	}
	if w := e.wallet(t, e.siti); w != 1000 {
		t.Fatalf("wallet %v, want 1000", w)
	}
	if n := e.count(t, "SELECT count(*) FROM transfers"); n != 4 {
		t.Fatalf("%d transfers, want 4", n)
	}
	e.entriesBalance(t)
}

// AC-9
func TestTransfersOnlyForTheirOwner(t *testing.T) {
	e := startSendAPI(t)
	ahmad := newClient(t, e.base)
	ahmad.do("POST", "/api/signup", signup("Ahmad Faiz", "12-987 6543", "771204"))
	fund(t, e.db, "+60129876543", 100000)
	ar := ahmad.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Budi Santoso"))
	aq := e.quote(t, ahmad, 5000)
	at := ahmad.do("POST", "/api/transfers", sendBody(aq, ar.body["id"].(float64), "771204", "k-ahmad-01"))
	if at.status != http.StatusCreated {
		t.Fatalf("ahmad send: %d %v", at.status, at.body)
	}

	q := e.quote(t, e.siti, 5000)
	if r := e.siti.do("POST", "/api/transfers", sendBody(aq, e.recipient, "482915", "k-00000001")); r.status != http.StatusNotFound || r.body["error"] != "quote_not_found" {
		t.Errorf("ahmad's quote: %d %v", r.status, r.body)
	}
	if r := e.siti.do("POST", "/api/transfers", sendBody(q, ar.body["id"].(float64), "482915", "k-00000002")); r.status != http.StatusNotFound || r.body["error"] != "recipient_not_found" {
		t.Errorf("ahmad's recipient: %d %v", r.status, r.body)
	}
	for _, path := range []string{fmt.Sprintf("/api/transfers/%v", at.body["id"]), "/api/transfers/abc"} {
		if r := e.siti.do("GET", path, nil); r.status != http.StatusNotFound {
			t.Errorf("GET %s: %d %v", path, r.status, r.body)
		}
	}
	nobody := newClient(t, e.base)
	for _, r := range []apiReply{
		nobody.do("POST", "/api/quotes", map[string]any{"amount": 5000}),
		nobody.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000003")),
		nobody.do("GET", fmt.Sprintf("/api/transfers/%v", at.body["id"]), nil),
	} {
		if r.status != http.StatusUnauthorized {
			t.Errorf("no session: %d %v", r.status, r.body)
		}
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("siti's wallet %v, want 100000", w)
	}
}
