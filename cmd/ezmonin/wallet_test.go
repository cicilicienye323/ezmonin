package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// AC-1: signing up opens an MYR wallet with balance 0.
func TestSignupOpensEmptyWallet(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))

	r := c.do("GET", "/api/wallet", nil)
	if r.status != http.StatusOK || r.body["currency"] != "MYR" || r.body["scale"] != float64(2) || r.body["balance"] != float64(0) {
		t.Fatalf("wallet: %d %v", r.status, r.body)
	}
	var wallets int
	db.QueryRow(context.Background(), `SELECT count(*) FROM ledger_accounts a JOIN senders s ON s.id = a.sender_id
		WHERE s.phone = '+60123456789' AND a.currency = 'MYR' AND a.balance = 0`).Scan(&wallets)
	if wallets != 1 {
		t.Fatalf("%d wallets for Siti, want 1", wallets)
	}
}

// A refused sign-up opens no wallet either.
func TestTakenPhoneOpensNoWallet(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	newClient(t, c.base).do("POST", "/api/signup", signup("Siti Lain", "012-345 6789", "482915"))
	var n int
	db.QueryRow(context.Background(), "SELECT count(*) FROM ledger_accounts WHERE sender_id IS NOT NULL").Scan(&n)
	if n != 1 {
		t.Fatalf("%d wallets, want 1", n)
	}
}

// AC-9: only the signed-in Pengirim sees a balance, and only her own.
func TestWalletOnlyForItsOwner(t *testing.T) {
	siti, db := startAuthAPI(t, time.Now)
	password := createNurul(t, db)
	siti.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	other := newClient(t, siti.base)
	other.do("POST", "/api/signup", signup("Ahmad Fauzi", "11-1234 5678", "482915"))
	// Ahmad's wallet gets money; Siti's must stay 0.
	if _, err := db.Exec(context.Background(), `WITH t AS (
			INSERT INTO ledger_transactions (idempotency_key, kind, request_hash) VALUES ('topup-ahmad', 'topup', sha256('x')) RETURNING id)
		INSERT INTO ledger_entries (transaction_id, account_id, currency, amount)
		SELECT t.id, a.id, 'MYR', v.amount FROM t, (VALUES ('cash_stripe_myr', -2500), ('ahmad', 2500)) AS v(who, amount)
		JOIN ledger_accounts a ON a.code = v.who OR (v.who = 'ahmad' AND a.sender_id = (SELECT id FROM senders WHERE phone = '+601112345678'))`); err != nil {
		t.Fatal(err)
	}

	if r := newClient(t, siti.base).do("GET", "/api/wallet", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d", r.status)
	}
	nurul := newClient(t, siti.base)
	nurul.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password))
	if r := nurul.do("GET", "/api/wallet", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("operator cookie: %d", r.status)
	}
	if r := siti.do("GET", "/api/wallet", nil); r.status != http.StatusOK || r.body["balance"] != float64(0) {
		t.Fatalf("siti: %d %v", r.status, r.body)
	}
	if r := other.do("GET", "/api/wallet", nil); r.status != http.StatusOK || r.body["balance"] != float64(2500) {
		t.Fatalf("ahmad: %d %v", r.status, r.body)
	}
}
