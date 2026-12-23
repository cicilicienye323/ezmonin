package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func recipientBody(label, channel, account, name string) map[string]string {
	return map[string]string{"label": label, "channel": channel, "account": account, "name": name}
}

func startRecipientAPI(t *testing.T) (*apiClient, *pgxpool.Pool) {
	t.Helper()
	c, db := startAuthAPI(t, time.Now)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	return c, db
}

func countRecipients(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM recipients").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// AC-1
func TestSaveMatchingBRIRecipient(t *testing.T) {
	c, db := startRecipientAPI(t)
	r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "0023 0100 0123 308", "Aminah"))
	if r.status != http.StatusCreated || r.body["label"] != "Ibu" || r.body["channel"] != "ID_BRI" ||
		r.body["account"] != "002301000123308" || r.body["holder_name"] != "AMINAH" || r.body["id"] == nil {
		t.Fatalf("save: %d %v", r.status, r.body)
	}
	var holder string
	db.QueryRow(context.Background(), `SELECT r.holder_name FROM recipients r JOIN senders s ON s.id = r.sender_id
		WHERE s.phone = '+60123456789' AND r.account_number = '002301000123308'`).Scan(&holder)
	if holder != "AMINAH" {
		t.Fatalf("stored holder %q, want AMINAH", holder)
	}
}

// AC-2
func TestSaveEwalletRecipients(t *testing.T) {
	c, _ := startRecipientAPI(t)
	cases := []struct{ channel, account, name, wantAccount, wantHolder string }{
		{"ID_DANA", "+62 812-3456-7890", "Aminah", "081234567890", "AMINAH"},
		{"ID_GOPAY", "085711223344", "budi santoso", "085711223344", "BUDI SANTOSO"},
	}
	for _, k := range cases {
		r := c.do("POST", "/api/recipients", recipientBody("Adik", k.channel, k.account, k.name))
		if r.status != http.StatusCreated || r.body["account"] != k.wantAccount || r.body["holder_name"] != k.wantHolder {
			t.Errorf("%s: %d %v", k.channel, r.status, r.body)
		}
	}
}

// AC-3: a wrong name saves nothing and never reveals the name the bank has.
func TestMismatchedNameIsNotSaved(t *testing.T) {
	c, db := startRecipientAPI(t)
	cases := []struct{ account, name, secret string }{
		{"002301000123308", "Siti", "AMINAH"},
		{"034101000743303", "Wahyuningsih", "SRI WAHYUNINGSIH"},
		{"002301000123308", "Amina", "AMINAH"},
	}
	for _, k := range cases {
		r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", k.account, k.name))
		if r.status != http.StatusUnprocessableEntity || r.body["error"] != "name_mismatch" {
			t.Errorf("%s %q: %d %v", k.account, k.name, r.status, r.body)
		}
		if strings.Contains(strings.ToUpper(fmt.Sprint(r.body)), k.secret) {
			t.Errorf("%s: reply reveals the bank's name: %v", k.account, r.body)
		}
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
	// One common first word is not enough when the bank has two or more.
	if r := c.do("POST", "/api/recipients", recipientBody("Kakak", "ID_BRI", "034101000743303", "Sri")); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("first word alone: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/recipients", recipientBody("Kakak", "ID_BRI", "034101000743303", "sri  wahyuningsih")); r.status != http.StatusCreated ||
		r.body["holder_name"] != "SRI WAHYUNINGSIH BINTI SLAMET RIYADI" {
		t.Fatalf("first words of the bank name: %d %v", r.status, r.body)
	}
}

// AC-4
func TestUnknownOrUncheckableAccountIsNotSaved(t *testing.T) {
	c, db := startRecipientAPI(t)
	if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000000001", "Aminah")); r.status != http.StatusNotFound || r.body["error"] != "account_not_found" {
		t.Errorf("unknown: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000999999", "Aminah")); r.status != http.StatusServiceUnavailable || r.body["error"] != "check_unavailable" {
		t.Errorf("bank down: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_DANA", "002301000123308", "Aminah")); r.status != http.StatusBadRequest {
		t.Errorf("BRI number as DANA: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
}

// AC-5
func TestRecipientInputIsChecked(t *testing.T) {
	c, db := startRecipientAPI(t)
	cases := []struct {
		body        map[string]string
		field, code string
	}{
		{recipientBody("", "ID_BRI", "002301000123308", "Aminah"), "label", "invalid_label"},
		{recipientBody("   ", "ID_BRI", "002301000123308", "Aminah"), "label", "invalid_label"},
		{recipientBody(strings.Repeat("a", 31), "ID_BRI", "002301000123308", "Aminah"), "label", "invalid_label"},
		{recipientBody("Ibu\u0007", "ID_BRI", "002301000123308", "Aminah"), "label", "invalid_label"},
		{recipientBody("Ibu", "ID_BCA", "002301000123308", "Aminah"), "channel", "invalid_channel"},
		{recipientBody("Ibu", "ID_BRI", "12345", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_BRI", "123456789012", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_BRI", "123456789012345678", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_BRI", "00230100012330a", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_DANA", "0712345678", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_GOPAY", "08123", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_GOPAY", "08123456789012", "Aminah"), "account", "invalid_account"},
		{recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah 2"), "name", "invalid_name"},
		{recipientBody("Ibu", "ID_BRI", "002301000123308", "A"), "name", "invalid_name"},
	}
	for _, k := range cases {
		r := c.do("POST", "/api/recipients", k.body)
		fields, _ := r.body["fields"].(map[string]any)
		if r.status != http.StatusBadRequest || r.body["error"] != "invalid_input" || fields[k.field] != k.code {
			t.Errorf("%v: %d %v, want %s=%s", k.body, r.status, r.body, k.field, k.code)
		}
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
}

// AC-6
func TestSameRecipientTwiceStaysOneAndAtMostTwenty(t *testing.T) {
	c, db := startRecipientAPI(t)
	first := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah"))
	again := c.do("POST", "/api/recipients", recipientBody("Mak", "ID_BRI", "0023-0100-0123-308", "aminah"))
	if again.status != http.StatusOK || again.body["id"] != first.body["id"] || again.body["label"] != "Ibu" {
		t.Fatalf("again: %d %v, first %v", again.status, again.body, first.body)
	}
	if n := countRecipients(t, db); n != 1 {
		t.Fatalf("%d recipients, want 1", n)
	}

	// Fill up to 20 straight in the table: the simulator has only a few accounts.
	if _, err := db.Exec(context.Background(), `INSERT INTO recipients (sender_id, label, channel, account_number, holder_name)
		SELECT sender_id, 'Isi', 'ID_BRI', '9' || lpad(g::text, 14, '0'), 'AMINAH' FROM recipients, generate_series(1, 19) g`); err != nil {
		t.Fatal(err)
	}
	if r := c.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Budi Santoso")); r.status != http.StatusConflict || r.body["error"] != "too_many_recipients" {
		t.Fatalf("21st: %d %v", r.status, r.body)
	}
	// At the limit a wrong name gets the same answer, so the limit tells nothing about the name.
	if r := c.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Joko")); r.status != http.StatusConflict {
		t.Fatalf("21st with a wrong name: %d %v", r.status, r.body)
	}
	// Saving one she already has is still fine at the limit.
	if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah")); r.status != http.StatusOK {
		t.Fatalf("existing at the limit: %d %v", r.status, r.body)
	}
}

// AC-10: at most 10 name checks per Pengirim per hour, so names cannot be guessed word by word.
func TestNameChecksAreLimitedPerHour(t *testing.T) {
	clk := frozenClock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	c, db := startAuthAPI(t, clk.Now)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	for i := range 10 {
		if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Siti")); r.status != http.StatusUnprocessableEntity {
			t.Fatalf("check %d: %d %v", i+1, r.status, r.body)
		}
		clk.Set(clk.Now().Add(time.Minute))
	}
	r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah"))
	if r.status != http.StatusTooManyRequests || r.body["error"] != "too_many_checks" {
		t.Fatalf("11th check: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients after the limit, want 0", n)
	}
	clk.Set(clk.Now().Add(51 * time.Minute)) // the first check is now more than an hour old
	if r := c.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah")); r.status != http.StatusCreated {
		t.Fatalf("after an hour: %d %v", r.status, r.body)
	}
}

// AC-7
func TestRecipientsOnlyForTheirOwner(t *testing.T) {
	siti, _ := startRecipientAPI(t)
	siti.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah"))
	siti.do("POST", "/api/recipients", recipientBody("Adik", "ID_GOPAY", "085711223344", "Budi Santoso"))
	ahmad := newClient(t, siti.base)
	ahmad.do("POST", "/api/signup", signup("Ahmad Fauzi", "11-1234 5678", "482915"))
	ahmad.do("POST", "/api/recipients", recipientBody("Ibu", "ID_DANA", "081234567890", "Aminah"))

	list := func(c *apiClient) []any {
		r := c.do("GET", "/api/recipients", nil)
		if r.status != http.StatusOK {
			t.Fatalf("list: %d %v", r.status, r.body)
		}
		items, _ := r.body["recipients"].([]any)
		return items
	}
	mine := list(siti)
	if len(mine) != 2 || mine[0].(map[string]any)["label"] != "Adik" || mine[1].(map[string]any)["label"] != "Ibu" {
		t.Fatalf("siti sees %v", mine)
	}
	if theirs := list(ahmad); len(theirs) != 1 || theirs[0].(map[string]any)["channel"] != "ID_DANA" {
		t.Fatalf("ahmad sees %v", theirs)
	}
	anon := newClient(t, siti.base)
	if r := anon.do("GET", "/api/recipients", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("no session list: %d", r.status)
	}
	if r := anon.do("POST", "/api/recipients", recipientBody("Ibu", "ID_BRI", "002301000123308", "Aminah")); r.status != http.StatusUnauthorized {
		t.Fatalf("no session save: %d", r.status)
	}
	// A new Pengirim has an empty list, not null.
	fresh := newClient(t, siti.base)
	fresh.do("POST", "/api/signup", signup("Dewi Lestari", "13-111 2222", "482915"))
	if r := fresh.do("GET", "/api/recipients", nil); r.status != http.StatusOK || fmt.Sprint(r.body["recipients"]) != "[]" {
		t.Fatalf("empty list: %d %v", r.status, r.body)
	}
}
