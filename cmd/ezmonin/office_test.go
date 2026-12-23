package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"ezmonin/internal/feed"
)

// operator signs Nurul in on the send API and returns her client.
func (e sendEnv) operator(t *testing.T) *apiClient {
	t.Helper()
	password := createNurul(t, e.db)
	c := newClient(t, e.base)
	if r := c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password)); r.status != http.StatusOK {
		t.Fatalf("operator login: %d %v", r.status, r.body)
	}
	return c
}

// paid500 is line 1 to 5 of the money model: stock bought, RM500.00 sent and paid out.
func (e sendEnv) paid500(t *testing.T) int64 {
	t.Helper()
	e.stock(t, "fx-buy-1", 50000, 1770000)
	return e.paidTransfer(t, e.recipient, 50000, "k-00000001")
}

// AC-1
func TestPositionsPerAccount(t *testing.T) {
	e := startSendAPI(t)
	e.paid500(t)
	r := e.operator(t).do("GET", "/api/operator/positions", nil)
	if r.status != http.StatusOK {
		t.Fatalf("positions: %d %v", r.status, r.body)
	}
	want := map[string]float64{"cash_stripe_myr": -100000, "send_hold_myr": 0, "fx_position_myr": 0, "fee_income_myr": 500,
		"partner_myr": 50000, "fx_position_idr": 20000, "partner_idr": -1770000, "cash_xendit_idr": 1750000}
	sums := map[string]float64{}
	accounts := r.body["accounts"].([]any)
	if len(accounts) != len(want) {
		t.Fatalf("%d accounts, want %d: %v", len(accounts), len(want), accounts)
	}
	for _, a := range accounts {
		a := a.(map[string]any)
		code, balance := a["code"].(string), a["balance"].(float64)
		if balance != want[code] {
			t.Errorf("%s = %v, want %v", code, balance, want[code])
		}
		sums[a["currency"].(string)] += balance
	}
	wallets := r.body["wallets"].(map[string]any)
	if wallets["count"] != 1.0 || wallets["balance"] != 49500.0 {
		t.Errorf("wallets %v", wallets)
	}
	sums["MYR"] += wallets["balance"].(float64)
	if sums["MYR"] != 0 || sums["IDR"] != 0 {
		t.Errorf("sums %v, want zero per currency", sums)
	}
}

// AC-2
func TestProfitPerSource(t *testing.T) {
	e := startSendAPI(t)
	fund(t, e.db, "+60123456789", 200000) // RM3,000.00 in all
	e.stock(t, "fx-buy-1", 200000, 7080000)
	e.paidTransfer(t, e.recipient, 50000, "k-00000001")
	setRate(e.rates, 44028950)
	e.paidTransfer(t, e.recipient, 1234, "k-00000002")
	dewi := e.siti.do("POST", "/api/recipients", recipientBody("Dewi", "ID_BRI", "002301000777777", "Dewi Lestari"))
	failed := e.transfer(t, dewi.body["id"].(float64), "k-00000003")
	e.round(t)
	e.xendit.Complete(e.payoutID(t, failed), "FAILED", "INVALID_DESTINATION")
	e.round(t)
	q := e.quote(t, e.siti, 5000)
	if r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", "k-00000004")); r.status != http.StatusCreated {
		t.Fatalf("held send: %d %v", r.status, r.body)
	}

	r := e.operator(t).do("GET", "/api/operator/profit", nil)
	if r.status != http.StatusOK || r.body["fee_income"] != 1000.0 || r.body["fx_spread"] != 20504.0 || r.body["paid_count"] != 2.0 {
		t.Fatalf("profit: %d %v", r.status, r.body)
	}
}

// AC-3
func TestLedgerExplorer(t *testing.T) {
	e := startSendAPI(t) // fund is the topup
	dewi := e.siti.do("POST", "/api/recipients", recipientBody("Dewi", "ID_BRI", "002301000777777", "Dewi Lestari"))
	// A refused payout is the quickest way to reversals: the hold and the reserve are both undone.
	e.xendit.RefuseNext("API_VALIDATION_ERROR")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.transfer(t, dewi.body["id"].(float64), "k-00000001")
	e.round(t)
	op := e.operator(t)

	all := op.do("GET", "/api/operator/ledger", nil)
	txs := all.body["transactions"].([]any)
	var kinds []string
	for _, x := range txs {
		kinds = append(kinds, x.(map[string]any)["kind"].(string))
	}
	if got := strings.Join(kinds, ","); got != "reversal,reversal,payout_reserve,send_hold,fx_buy,topup" {
		t.Fatalf("kinds %s", got)
	}
	if _, ok := all.body["next_before"]; ok {
		t.Errorf("next_before on the last page: %v", all.body)
	}
	hold := txs[3].(map[string]any)
	if hold["key"] == "" || hold["created_at"] == nil || hold["reverses_id"] != nil {
		t.Errorf("hold: %v", hold)
	}
	entries := hold["entries"].([]any)
	wallet, held := entries[0].(map[string]any), entries[1].(map[string]any)
	if wallet["sender_name"] == nil {
		wallet, held = held, wallet
	}
	if wallet["sender_name"] != "Siti Rahayu" || wallet["account"] != nil || wallet["currency"] != "MYR" || wallet["amount"] != -50500.0 ||
		held["account"] != "send_hold_myr" || held["amount"] != 50500.0 {
		t.Errorf("hold entries: %v", entries)
	}
	if rev := txs[0].(map[string]any); rev["reverses_id"] == nil {
		t.Errorf("reversal without reverses_id: %v", rev)
	}

	if r := op.do("GET", "/api/operator/ledger?kind=send_hold", nil); len(r.body["transactions"].([]any)) != 1 {
		t.Errorf("kind=send_hold: %v", r.body)
	}
	if r := op.do("GET", "/api/operator/ledger?kind=reversal", nil); len(r.body["transactions"].([]any)) != 2 {
		t.Errorf("kind=reversal: %v", r.body)
	}
	second := txs[1].(map[string]any)["id"].(float64)
	if r := op.do("GET", fmt.Sprintf("/api/operator/ledger?before=%v", second), nil); len(r.body["transactions"].([]any)) != 4 {
		t.Errorf("before: %v", r.body)
	}
	page := op.do("GET", "/api/operator/ledger?limit=2", nil)
	if len(page.body["transactions"].([]any)) != 2 || page.body["next_before"] != second {
		t.Errorf("limit=2: %v", page.body)
	}
}

// AC-4
func TestLedgerExplorerRefusesBadFilters(t *testing.T) {
	e := startSendAPI(t)
	op := e.operator(t)
	for _, q := range []string{"kind=hapus", "kind=" + strings.Repeat("a", 41), "kind=topup%27", "before=abc", "before=-1", "before=0",
		"limit=0", "limit=201", "limit=x"} {
		if r := op.do("GET", "/api/operator/ledger?"+q, nil); r.status != http.StatusBadRequest || r.body["error"] != "invalid_filter" {
			t.Errorf("%s: %d %v", q, r.status, r.body)
		}
	}
	if r := op.do("GET", "/api/operator/ledger?kind=fx_buy&limit=200&before=99", nil); r.status != http.StatusOK {
		t.Errorf("valid filter: %d %v", r.status, r.body)
	}
}

func tickAt(at string, partner int64) feed.Tick {
	when, _ := time.Parse(time.RFC3339, at)
	return feed.Tick{Pair: feed.Pair, Scale: feed.Scale, MarketRate: partner + 100000, PartnerRate: partner, BaseDate: "2027-01-03", At: when}
}

// AC-5
func TestRatesPerHour(t *testing.T) {
	e := startSendAPI(t) // clock at 2027-01-04 10:00:00 UTC
	ctx := context.Background()
	for _, tk := range []feed.Tick{
		tickAt("2027-01-03T09:30:00Z", 35000000), // older than 24 hours
		tickAt("2027-01-04T10:00:05Z", 35400000),
		tickAt("2027-01-04T10:00:40Z", 36000000), // same minute: not written
		tickAt("2027-01-04T10:30:00Z", 35500000),
		tickAt("2027-01-04T10:59:00Z", 35300000),
		tickAt("2027-01-04T11:10:00Z", 35450000),
	} {
		if err := recordRate(ctx, e.db, tk.At, tk.PartnerRate); err != nil {
			t.Fatal(err)
		}
	}
	r := e.operator(t).do("GET", "/api/operator/rates", nil)
	hours, _ := r.body["hours"].([]any)
	if r.status != http.StatusOK || len(hours) != 2 || r.body["scale"] != 4.0 {
		t.Fatalf("rates: %d %v", r.status, r.body)
	}
	want := []map[string]any{
		{"hour": "2027-01-04T10:00:00Z", "low": 35300000.0, "high": 35500000.0, "last": 35300000.0, "customer_last": 34900000.0},
		{"hour": "2027-01-04T11:00:00Z", "low": 35450000.0, "high": 35450000.0, "last": 35450000.0, "customer_last": 35050000.0},
	}
	for i, h := range hours {
		h := h.(map[string]any)
		at, _ := time.Parse(time.RFC3339, h["hour"].(string))
		h["hour"] = at.UTC().Format(time.RFC3339)
		for k, v := range want[i] {
			if h[k] != v {
				t.Errorf("hour %d %s = %v, want %v", i, k, h[k], v)
			}
		}
	}
}

// AC-6
func TestVolumePerDay(t *testing.T) {
	e := startSendAPI(t) // 2027-01-04 18:00 in Kuala Lumpur
	fund(t, e.db, "+60123456789", 200000) // RM3,000.00 in all
	e.stock(t, "fx-buy-1", 200000, 7080000)
	today := e.paidTransfer(t, e.recipient, 50000, "k-00000001")
	yesterday := e.paidTransfer(t, e.recipient, 2000, "k-00000002")
	dewi := e.siti.do("POST", "/api/recipients", recipientBody("Dewi", "ID_BRI", "002301000777777", "Dewi Lestari"))
	failed := e.transfer(t, dewi.body["id"].(float64), "k-00000003")
	e.round(t)
	e.xendit.Complete(e.payoutID(t, failed), "FAILED", "INVALID_DESTINATION")
	e.round(t)
	open := e.transfer(t, e.recipient, "k-00000004") // held: no payout round after it
	for id, at := range map[int64]string{
		today:     "2027-01-04T01:00:00Z", // 09:00 in Kuala Lumpur
		yesterday: "2027-01-03T15:59:00Z", // 23:59 on the 3rd in Kuala Lumpur
		failed:    "2027-01-03T16:00:00Z", // 00:00 on the 4th
		open:      "2027-01-04T09:00:00Z",
	} {
		if _, err := e.db.Exec(context.Background(), "UPDATE transfers SET created_at = $2 WHERE id = $1", id, at); err != nil {
			t.Fatal(err)
		}
	}

	r := e.operator(t).do("GET", "/api/operator/volume", nil)
	days, _ := r.body["days"].([]any)
	if r.status != http.StatusOK || len(days) != 14 {
		t.Fatalf("volume: %d %v", r.status, r.body)
	}
	first, last2, last := days[0].(map[string]any), days[12].(map[string]any), days[13].(map[string]any)
	if first["day"] != "2026-12-22" || first["paid_count"] != 0.0 || first["paid_amount"] != 0.0 {
		t.Errorf("first day %v", first)
	}
	if last2["day"] != "2027-01-03" || last2["paid_count"] != 1.0 || last2["paid_amount"] != 2000.0 || last2["failed_count"] != 0.0 {
		t.Errorf("3 January %v", last2)
	}
	if last["day"] != "2027-01-04" || last["paid_count"] != 1.0 || last["paid_amount"] != 50000.0 || last["failed_count"] != 1.0 || last["open_count"] != 1.0 {
		t.Errorf("4 January %v", last)
	}
}

// AC-7
func TestBackOfficeIsOnlyForOperators(t *testing.T) {
	e := startSendAPI(t)
	op := e.operator(t)
	nobody := newClient(t, e.base)
	for _, path := range []string{"/api/operator/positions", "/api/operator/profit", "/api/operator/ledger", "/api/operator/rates", "/api/operator/volume"} {
		for name, c := range map[string]*apiClient{"sender": e.siti, "nobody": nobody} {
			if r := c.do("GET", path, nil); r.status != http.StatusUnauthorized || len(r.body) != 1 {
				t.Errorf("%s %s: %d %v", name, path, r.status, r.body)
			}
		}
		if r := op.do("GET", path, nil); r.status != http.StatusOK {
			t.Errorf("operator %s: %d %v", path, r.status, r.body)
		}
	}
}
