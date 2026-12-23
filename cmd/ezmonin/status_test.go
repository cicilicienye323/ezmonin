package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// paidTransfer sends RM amount to a recipient and lets the payout succeed.
func (e sendEnv) paidTransfer(t *testing.T, recipient float64, sen int, key string) int64 {
	t.Helper()
	q := e.quote(t, e.siti, sen)
	r := e.siti.do("POST", "/api/transfers", sendBody(q, recipient, "482915", key))
	if r.status != http.StatusCreated {
		t.Fatalf("send: %d %v", r.status, r.body)
	}
	id := int64(r.body["id"].(float64))
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "SUCCEEDED", "")
	e.round(t)
	return id
}

func (e sendEnv) view(t *testing.T, id int64) map[string]any {
	t.Helper()
	r := e.siti.do("GET", fmt.Sprintf("/api/transfers/%d", id), nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET transfer %d: %d %v", id, r.status, r.body)
	}
	return r.body
}

func stamp(t *testing.T, v map[string]any, field string) time.Time {
	t.Helper()
	s, ok := v[field].(string)
	if !ok {
		t.Fatalf("%s missing: %v", field, v)
	}
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("%s: %v", field, err)
	}
	return at
}

// AC-1
func TestTransferStepsHaveTimes(t *testing.T) {
	e := startSendAPI(t)
	e.stock(t, "fx-buy-1", 100000, 3540000)
	held := e.transfer(t, e.recipient, "k-00000009")
	v := e.view(t, held)
	stamp(t, v, "created_at")
	stamp(t, v, "rate_at")
	if _, ok := v["sent_at"]; ok {
		t.Errorf("held transfer has sent_at: %v", v)
	}
	if _, ok := v["settled_at"]; ok {
		t.Errorf("held transfer has settled_at: %v", v)
	}

	e.round(t)
	e.xendit.Complete(e.payoutID(t, held), "SUCCEEDED", "")
	e.round(t)
	v = e.view(t, held)
	created, sent, settled := stamp(t, v, "created_at"), stamp(t, v, "sent_at"), stamp(t, v, "settled_at")
	if sent.Before(created) || settled.Before(sent) {
		t.Fatalf("created %v, sent %v, settled %v", created, sent, settled)
	}
}

// AC-2
func TestBankNoticeIsWrittenOnce(t *testing.T) {
	e := startSendAPI(t)
	e.stock(t, "fx-buy-1", 50000, 1770000)
	id := e.transfer(t, e.recipient, "k-00000001")
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "SUCCEEDED", "")
	for range 3 {
		if c, _ := e.xendit.Webhook(e.payoutID(t, id), testCallbackToken); c != http.StatusOK {
			t.Fatalf("webhook: %d", c)
		}
	}
	e.round(t)

	if n := e.count(t, "SELECT count(*) FROM recipient_notices"); n != 1 {
		t.Fatalf("%d notices, want 1", n)
	}
	want := "Dana masuk Rp1.750.000 ke rek ****3308 dari EZMONIN / SITI RAHAYU."
	if got := e.view(t, id)["notice"]; got != want {
		t.Fatalf("notice %q, want %q", got, want)
	}
}

// AC-3
func TestWalletNotices(t *testing.T) {
	e := startSendAPI(t)
	e.stock(t, "fx-buy-1", 10000, 100000)
	dana := e.siti.do("POST", "/api/recipients", recipientBody("Ibu DANA", "ID_DANA", "081234567890", "Aminah"))
	gopay := e.siti.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Budi Santoso"))
	for _, c := range []struct {
		recipient apiReply
		key, want string
	}{
		{dana, "k-dana-001", "DANA: Saldo masuk Rp35.000 dari EZMONIN / SITI RAHAYU."},
		{gopay, "k-gopay-01", "GoPay: Saldo masuk Rp35.000 dari EZMONIN / SITI RAHAYU."},
	} {
		if c.recipient.status != http.StatusCreated {
			t.Fatalf("recipient: %d %v", c.recipient.status, c.recipient.body)
		}
		id := e.paidTransfer(t, c.recipient.body["id"].(float64), 1000, c.key)
		if got := e.view(t, id)["notice"]; got != c.want {
			t.Errorf("notice %q, want %q", got, c.want)
		}
	}
}

// AC-4
func TestFailedTransferHasNoNotice(t *testing.T) {
	e := startSendAPI(t)
	e.stock(t, "fx-buy-1", 50000, 1770000)
	dewi := e.siti.do("POST", "/api/recipients", recipientBody("Dewi", "ID_BRI", "002301000777777", "Dewi Lestari"))
	id := e.transfer(t, dewi.body["id"].(float64), "k-00000001")
	e.round(t)
	e.xendit.Complete(e.payoutID(t, id), "FAILED", "INVALID_DESTINATION")
	e.round(t)

	if n := e.count(t, "SELECT count(*) FROM recipient_notices"); n != 0 {
		t.Fatalf("%d notices, want 0", n)
	}
	v := e.view(t, id)
	if _, ok := v["notice"]; ok {
		t.Errorf("failed transfer has a notice: %v", v)
	}
	stamp(t, v, "settled_at")
}

// AC-5
func TestTransferListIsOwnNewestFirst(t *testing.T) {
	e := startSendAPI(t)
	ahmad := newClient(t, e.base)
	ahmad.do("POST", "/api/signup", signup("Ahmad Faiz", "12-987 6543", "771204"))
	fund(t, e.db, "+60129876543", 100000)
	ar := ahmad.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Budi Santoso"))
	aq := e.quote(t, ahmad, 5000)
	if r := ahmad.do("POST", "/api/transfers", sendBody(aq, ar.body["id"].(float64), "771204", "k-ahmad-01")); r.status != http.StatusCreated {
		t.Fatalf("ahmad send: %d %v", r.status, r.body)
	}
	var ids []float64
	for i := range 3 {
		q := e.quote(t, e.siti, 1000+i*1000)
		r := e.siti.do("POST", "/api/transfers", sendBody(q, e.recipient, "482915", fmt.Sprintf("k-siti-%04d", i)))
		ids = append(ids, r.body["id"].(float64))
	}

	r := e.siti.do("GET", "/api/transfers", nil)
	list, _ := r.body["transfers"].([]any)
	if r.status != http.StatusOK || len(list) != 3 {
		t.Fatalf("siti list: %d %v", r.status, r.body)
	}
	for i, item := range list {
		v := item.(map[string]any)
		recipient, _ := v["recipient"].(map[string]any)
		if v["id"] != ids[2-i] || v["status"] != "held" || recipient["holder_name"] != "AMINAH" {
			t.Errorf("item %d: %v", i, v)
		}
	}
	if r := ahmad.do("GET", "/api/transfers", nil); len(r.body["transfers"].([]any)) != 1 {
		t.Errorf("ahmad list: %v", r.body)
	}
	if r := newClient(t, e.base).do("GET", "/api/transfers", nil); r.status != http.StatusUnauthorized {
		t.Errorf("no session: %d %v", r.status, r.body)
	}
}
