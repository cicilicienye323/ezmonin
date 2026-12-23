package main

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// paidRM500 makes a paid RM500.00 transfer (fee RM5.00, Rp1.750.000) and returns its id and payout.
func (e sendEnv) paidRM500(t *testing.T) (int64, string) {
	t.Helper()
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	payout := e.payoutID(t, id)
	e.xendit.Complete(payout, "SUCCEEDED", "")
	e.round(t)
	if s, _ := e.status(t, id); s != "paid" {
		t.Fatalf("status %s, want paid", s)
	}
	return id, payout
}

func (e sendEnv) xenditEvent(t *testing.T, payout string) {
	t.Helper()
	if code, err := e.xendit.Webhook(payout, testCallbackToken); err != nil || code != http.StatusOK {
		t.Fatalf("webhook: %d %v", code, err)
	}
}

// AC-1
func TestReversedAfterPaidGivesTheMoneyBack(t *testing.T) {
	e := startSendAPI(t)
	id, payout := e.paidRM500(t)
	e.wantBalances(t, map[string]int64{"fx_position_myr": 0, "fee_income_myr": 500, "fx_position_idr": 20000, "cash_xendit_idr": 1750000})

	e.xendit.Complete(payout, "REVERSED", "")
	e.xenditEvent(t, payout)

	if s, code := e.status(t, id); s != "reversed" || code != "REVERSED" {
		t.Fatalf("status %s %s, want reversed REVERSED", s, code)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
	e.wantBalances(t, map[string]int64{"send_hold_myr": 0, "fx_position_myr": -50000, "fee_income_myr": 0,
		"fx_position_idr": 1770000, "cash_xendit_idr": 0})
	e.entriesBalance(t)
	v := e.view(t, id)
	stamp(t, v, "reversed_at")
	stamp(t, v, "settled_at")
	if v["notice"] == "" {
		t.Fatal("the recipient notice from when it was paid is gone")
	}
}

// AC-2
func TestReversedWebhookTwiceRecordsOnce(t *testing.T) {
	e := startSendAPI(t)
	_, payout := e.paidRM500(t)
	e.xendit.Complete(payout, "REVERSED", "")
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); e.xendit.Webhook(payout, testCallbackToken) }()
	}
	wg.Wait()
	e.xenditEvent(t, payout)
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'reversal'"); n != 3 {
		t.Fatalf("%d reversals, want 3", n)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
	e.wantBalances(t, map[string]int64{"fx_position_idr": 1770000, "cash_xendit_idr": 0})
}

// AC-3
func TestWebhookForAStillPaidPayoutChangesNothing(t *testing.T) {
	e := startSendAPI(t)
	id, payout := e.paidRM500(t)
	e.xenditEvent(t, payout)
	if s, _ := e.status(t, id); s != "paid" {
		t.Fatalf("status %s, want paid", s)
	}
	if w := e.wallet(t, e.siti); w != 49500 {
		t.Fatalf("wallet %v, want 49500", w)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'reversal'"); n != 0 {
		t.Fatalf("%d reversals, want 0", n)
	}
}

// A reversed transfer counts as failed in the back office volume, and leaves the profit.
func TestReversedCountsAsFailedInTheBackOffice(t *testing.T) {
	e := startSendAPI(t)
	_, payout := e.paidRM500(t)
	e.xendit.Complete(payout, "REVERSED", "")
	e.xenditEvent(t, payout)
	// Volume groups by created_at from the database clock; put it on the test's day.
	if _, err := e.db.Exec(context.Background(), "UPDATE transfers SET created_at = $1", sendStart); err != nil {
		t.Fatal(err)
	}
	op := e.operator(t)
	r := op.do("GET", "/api/operator/volume", nil)
	days, _ := r.body["days"].([]any)
	if len(days) != 14 {
		t.Fatalf("volume: %d %v", r.status, r.body)
	}
	today := days[13].(map[string]any)
	if today["failed_count"] != 1.0 || today["paid_count"] != 0.0 {
		t.Fatalf("today %v, want 1 failed and 0 paid", today)
	}
	p := op.do("GET", "/api/operator/profit", nil)
	if p.body["fee_income"] != 0.0 || p.body["paid_count"] != 0.0 {
		t.Fatalf("profit %v, want no fee income", p.body)
	}
}

// Audit EZM-20: one call reads "sent" and SUCCEEDED, another reads "sent" and REVERSED; the first
// pays before the second settles. The reversal must not be lost, since paid transfers are not polled.
func TestReversedRacingPaidIsNotLost(t *testing.T) {
	e := startSendAPI(t)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.stock(t, "fx-buy-1", 50000, 1770000)
	e.round(t)
	ctx := context.Background()
	if err := e.payouts.pay(ctx, id); err != nil { // the first call commits paid
		t.Fatal(err)
	}
	if err := e.payouts.settle(ctx, id, xenditPayout{Status: "REVERSED"}); err != nil { // the second, read before
		t.Fatal(err)
	}
	if s, code := e.status(t, id); s != "reversed" || code != "REVERSED" {
		t.Fatalf("status %s %s, want reversed REVERSED", s, code)
	}
	if w := e.wallet(t, e.siti); w != 100000 {
		t.Fatalf("wallet %v, want 100000", w)
	}
	e.entriesBalance(t)
}
