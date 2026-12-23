package main

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func (e sendEnv) buyRound(t *testing.T) {
	t.Helper()
	if err := e.stocks.buyOnce(context.Background()); err != nil {
		t.Fatalf("stock round: %v", err)
	}
}

func (e sendEnv) buys(t *testing.T) int {
	t.Helper()
	return e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'fx_buy'")
}

// AC-1, money rules 1 and 2
func TestStockIsBoughtWhenEmpty(t *testing.T) {
	e := startSendAPI(t) // partner rate 35400000
	e.buyRound(t)
	if n := e.buys(t); n != 1 {
		t.Fatalf("%d purchases, want 1", n)
	}
	var rate, idr, sen int64
	if err := e.db.QueryRow(context.Background(), "SELECT partner_rate, idr, sen FROM stock_buys").Scan(&rate, &idr, &sen); err != nil {
		t.Fatal(err)
	}
	if rate != 35400000 || idr != 50000022 || sen != 1412430 {
		t.Fatalf("buy rate %d idr %d sen %d", rate, idr, sen)
	}
	e.wantBalances(t, map[string]int64{"fx_position_idr": 50000022, "partner_idr": -50000022, "fx_position_myr": -1412430, "partner_myr": 1412430})
	e.entriesBalance(t)
}

// AC-2
func TestStockCoversWaitingTransfers(t *testing.T) {
	e := startSendAPI(t)
	fund(t, e.db, "+60123456789", 100001) // RM2,000.01 in all, enough for three RM505.00
	var ids []int64
	for i := range 3 {
		ids = append(ids, e.transfer(t, e.recipient, fmt.Sprintf("k-0000000%d", i)))
	}
	e.buyRound(t)
	var idr, sen int64
	if err := e.db.QueryRow(context.Background(), "SELECT idr, sen FROM stock_buys").Scan(&idr, &sen); err != nil {
		t.Fatal(err)
	}
	if idr != 56000003 || sen != 1581921 {
		t.Fatalf("buy idr %d sen %d", idr, sen)
	}
	e.round(t)
	for _, id := range ids {
		if s, _ := e.status(t, id); s != "sent" {
			t.Errorf("transfer %d is %s, want sent", id, s)
		}
	}
}

// AC-3
func TestStockIsNotBoughtWhileEnough(t *testing.T) {
	e := startSendAPI(t)
	e.stock(t, "fx-buy-seed", 1412430, 50000022)
	e.transfer(t, e.recipient, "k-00000001") // Rp1.750.000 waiting
	e.buyRound(t)
	if n := e.buys(t); n != 1 {
		t.Fatalf("%d purchases, want only the seed", n)
	}

	low := startSendAPI(t)
	low.stock(t, "fx-buy-seed", 282486, 9999999)
	low.buyRound(t)
	var idr int64
	if err := low.db.QueryRow(context.Background(), "SELECT idr FROM stock_buys").Scan(&idr); err != nil {
		t.Fatal(err)
	}
	if idr != 41000032 {
		t.Fatalf("buy idr %d, want 41000032", idr)
	}
}

// AC-4
func TestStockIsNotBoughtWithoutFreshRate(t *testing.T) {
	e := startSendAPI(t)
	e.clk.Set(sendStart.Add(11 * time.Second))
	e.buyRound(t)
	if n := e.buys(t); n != 0 {
		t.Fatalf("%d purchases at a stale rate", n)
	}
}

// AC-5, money rule 3
func TestTwoStockRoundsInOneMinuteBuyOnce(t *testing.T) {
	e := startSendAPI(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := e.stocks.buyOnce(context.Background()); err != nil {
				t.Errorf("stock round: %v", err)
			}
		})
	}
	wg.Wait()
	e.buyRound(t)
	if n, rows := e.buys(t), e.count(t, "SELECT count(*) FROM stock_buys"); n != 1 || rows != 1 {
		t.Fatalf("%d purchases and %d buy rows, want 1 and 1", n, rows)
	}
}

// AC-9, audit finding: a broken feed must not spend any amount of Ringgit.
func TestStockIsNotBoughtAtAnOddRate(t *testing.T) {
	e := startSendAPI(t) // 2027-01-04 10:00 UTC
	ctx := context.Background()
	for _, h := range []string{"2027-01-04T07:00:00Z", "2027-01-04T08:00:00Z", "2027-01-04T09:00:00Z"} {
		at, _ := time.Parse(time.RFC3339, h)
		if err := recordRate(ctx, e.db, at, 35400000); err != nil {
			t.Fatal(err)
		}
	}
	// The current hour already holds the odd rate; it must not count as history.
	if err := recordRate(ctx, e.db, sendStart, 3540000); err != nil {
		t.Fatal(err)
	}
	setRate(e.rates, 3540000) // ten times too low: RM141,242.94 for Rp50 juta
	e.buyRound(t)
	setRate(e.rates, 33500000) // 5.4% below the average
	e.buyRound(t)
	if n := e.buys(t); n != 0 {
		t.Fatalf("%d purchases at an odd rate", n)
	}
	setRate(e.rates, 36816000) // 4% above: still bought
	e.buyRound(t)
	if n := e.buys(t); n != 1 {
		t.Fatalf("%d purchases within 5%%, want 1", n)
	}

	fresh := startSendAPI(t)      // no history: only the cap guards
	setRate(fresh.rates, 1000000) // Rp100 per RM: RM500,000.00 for Rp50 juta
	fresh.buyRound(t)
	if n := fresh.buys(t); n != 0 {
		t.Fatalf("%d purchases above the cap", n)
	}
}

// AC-6
func TestStockInBackOffice(t *testing.T) {
	e := startSendAPI(t)
	e.buyRound(t)
	e.transfer(t, e.recipient, "k-00000001")
	r := e.operator(t).do("GET", "/api/operator/stock", nil)
	want := map[string]any{"stock": 50000022.0, "waiting": 1750000.0, "available": 48250022.0, "low": 10000000.0, "target": 50000000.0, "rate_fresh": true}
	for k, v := range want {
		if r.body[k] != v {
			t.Errorf("%s = %v, want %v", k, r.body[k], v)
		}
	}
	buys, _ := r.body["buys"].([]any)
	if len(buys) != 1 {
		t.Fatalf("buys %v", r.body["buys"])
	}
	if b := buys[0].(map[string]any); b["partner_rate"] != 35400000.0 || b["idr"] != 50000022.0 || b["sen"] != 1412430.0 || b["created_at"] == nil {
		t.Errorf("buy %v", b)
	}
	for name, c := range map[string]*apiClient{"sender": e.siti, "nobody": newClient(t, e.base)} {
		if r := c.do("GET", "/api/operator/stock", nil); r.status != http.StatusUnauthorized {
			t.Errorf("%s: %d %v", name, r.status, r.body)
		}
	}
}
