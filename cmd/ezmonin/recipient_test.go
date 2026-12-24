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

func numberBody(channel, account string) map[string]string {
	return map[string]string{"channel": channel, "account": account}
}

func saveBody(label, channel, account string) map[string]string {
	return map[string]string{"label": label, "channel": channel, "account": account}
}

// addRecipient checks the number, then saves it, as the web does.
func addRecipient(c *apiClient, label, channel, account string) apiReply {
	if r := c.do("POST", "/api/recipients/check", numberBody(channel, account)); r.status != http.StatusOK {
		return r
	}
	return c.do("POST", "/api/recipients", saveBody(label, channel, account))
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

// AC-1: the check shows the bank's name for a number; saving stores that name.
func TestCheckShowsNameThenSaveStoresIt(t *testing.T) {
	c, db := startRecipientAPI(t)
	r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "0023 0100 0123 308"))
	if r.status != http.StatusOK || r.body["holder_name"] != "AMINAH" || r.body["account"] != "002301000123308" ||
		r.body["channel"] != "ID_BRI" || r.body["id"] != nil {
		t.Fatalf("check: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("check saved %d recipients, want 0", n)
	}
	r = c.do("POST", "/api/recipients", saveBody("Ibu", "ID_BRI", "002301000123308"))
	if r.status != http.StatusCreated || r.body["label"] != "Ibu" || r.body["holder_name"] != "AMINAH" || r.body["id"] == nil {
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
	cases := []struct{ channel, account, wantAccount, wantHolder string }{
		{"ID_DANA", "+62 812-3456-7890", "081234567890", "AMINAH"},
		{"ID_GOPAY", "085711223344", "085711223344", "BUDI SANTOSO"},
	}
	for _, k := range cases {
		r := addRecipient(c, "Adik", k.channel, k.account)
		if r.status != http.StatusCreated || r.body["account"] != k.wantAccount || r.body["holder_name"] != k.wantHolder {
			t.Errorf("%s: %d %v", k.channel, r.status, r.body)
		}
	}
}

// AC-3: saving needs a check of that same number, and a name from the browser is ignored.
func TestSaveNeedsACheckOfThatNumber(t *testing.T) {
	c, db := startRecipientAPI(t)
	if r := c.do("POST", "/api/recipients", saveBody("Ibu", "ID_BRI", "002301000123308")); r.status != http.StatusConflict || r.body["error"] != "check_first" {
		t.Fatalf("save without a check: %d %v", r.status, r.body)
	}
	c.do("POST", "/api/recipients/check", numberBody("ID_GOPAY", "085711223344"))
	if r := c.do("POST", "/api/recipients", saveBody("Ibu", "ID_BRI", "002301000123308")); r.status != http.StatusConflict || r.body["error"] != "check_first" {
		t.Fatalf("save after checking another number: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
	c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000123308"))
	body := saveBody("Ibu", "ID_BRI", "002301000123308")
	body["holder_name"] = "SITI PALSU"
	if r := c.do("POST", "/api/recipients", body); r.status != http.StatusCreated || r.body["holder_name"] != "AMINAH" {
		t.Fatalf("save with a name from the browser: %d %v", r.status, r.body)
	}
}

// AC-4
func TestUnknownOrUncheckableAccount(t *testing.T) {
	c, db := startRecipientAPI(t)
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000000001")); r.status != http.StatusNotFound || r.body["error"] != "account_not_found" {
		t.Errorf("unknown: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000999999")); r.status != http.StatusServiceUnavailable || r.body["error"] != "check_unavailable" {
		t.Errorf("bank down: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_DANA", "002301000123308")); r.status != http.StatusBadRequest {
		t.Errorf("BRI number as DANA: %d %v", r.status, r.body)
	}
	// A checked number that is not found still cannot be saved.
	if r := c.do("POST", "/api/recipients", saveBody("Ibu", "ID_BRI", "002301000000001")); r.status != http.StatusNotFound {
		t.Errorf("save unknown after its check: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
}

// AC-5
func TestRecipientInputIsChecked(t *testing.T) {
	c, db := startRecipientAPI(t)
	cases := []struct {
		path        string
		body        map[string]string
		field, code string
	}{
		{"/api/recipients", saveBody("", "ID_BRI", "002301000123308"), "label", "invalid_label"},
		{"/api/recipients", saveBody("   ", "ID_BRI", "002301000123308"), "label", "invalid_label"},
		{"/api/recipients", saveBody(strings.Repeat("a", 31), "ID_BRI", "002301000123308"), "label", "invalid_label"},
		{"/api/recipients", saveBody("Ibu\u0007", "ID_BRI", "002301000123308"), "label", "invalid_label"},
		{"/api/recipients", saveBody("Ibu", "ID_BRI", "12345"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_BCA", "002301000123308"), "channel", "invalid_channel"},
		{"/api/recipients/check", numberBody("ID_BRI", "12345"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_BRI", "123456789012"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_BRI", "123456789012345678"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_BRI", "00230100012330a"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_DANA", "0712345678"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_GOPAY", "08123"), "account", "invalid_account"},
		{"/api/recipients/check", numberBody("ID_GOPAY", "08123456789012"), "account", "invalid_account"},
	}
	for _, k := range cases {
		r := c.do("POST", k.path, k.body)
		fields, _ := r.body["fields"].(map[string]any)
		if r.status != http.StatusBadRequest || r.body["error"] != "invalid_input" || fields[k.field] != k.code {
			t.Errorf("%s %v: %d %v, want %s=%s", k.path, k.body, r.status, r.body, k.field, k.code)
		}
	}
	if n := countRecipients(t, db); n != 0 {
		t.Fatalf("%d recipients, want 0", n)
	}
}

// AC-6
func TestSameRecipientTwiceStaysOneAndAtMostTwenty(t *testing.T) {
	c, db := startRecipientAPI(t)
	first := addRecipient(c, "Ibu", "ID_BRI", "002301000123308")
	check := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "0023-0100-0123-308"))
	if check.status != http.StatusOK || check.body["id"] != first.body["id"] || check.body["label"] != "Ibu" {
		t.Fatalf("check a saved number: %d %v, first %v", check.status, check.body, first.body)
	}
	again := c.do("POST", "/api/recipients", saveBody("Mak", "ID_BRI", "002301000123308"))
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
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_GOPAY", "085711223344")); r.status != http.StatusConflict || r.body["error"] != "too_many_recipients" {
		t.Fatalf("check at 20: %d %v", r.status, r.body)
	}
	// At the limit an unknown number gets the same answer, so the limit tells nothing about the number.
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_GOPAY", "085700000000")); r.status != http.StatusConflict {
		t.Fatalf("unknown number at 20: %d %v", r.status, r.body)
	}
	// A saved one is still fine at the limit.
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000123308")); r.status != http.StatusOK {
		t.Fatalf("existing at the limit: %d %v", r.status, r.body)
	}
}

// AC-10: at most 10 number checks per Pengirim per hour, so names cannot be fished from random numbers.
// Checks of saved numbers and saves do not count.
func TestNumberChecksAreLimitedPerHour(t *testing.T) {
	clk := frozenClock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	c, db := startAuthAPI(t, clk.Now)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	if r := addRecipient(c, "Ibu", "ID_BRI", "002301000123308"); r.status != http.StatusCreated {
		t.Fatalf("first recipient: %d %v", r.status, r.body)
	}
	for i := range 9 {
		clk.Set(clk.Now().Add(time.Minute))
		if r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", fmt.Sprintf("00230100000000%d", i))); r.status != http.StatusNotFound {
			t.Fatalf("check %d: %d %v", i+2, r.status, r.body)
		}
	}
	if r := c.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000123308")); r.status != http.StatusOK {
		t.Fatalf("check of a saved number after 10: %d %v", r.status, r.body)
	}
	r := c.do("POST", "/api/recipients/check", numberBody("ID_GOPAY", "085711223344"))
	if r.status != http.StatusTooManyRequests || r.body["error"] != "too_many_checks" {
		t.Fatalf("11th check: %d %v", r.status, r.body)
	}
	if n := countRecipients(t, db); n != 1 {
		t.Fatalf("%d recipients after the limit, want 1", n)
	}
	clk.Set(clk.Now().Add(52 * time.Minute)) // the first check is now more than an hour old
	if r := addRecipient(c, "Adik", "ID_GOPAY", "085711223344"); r.status != http.StatusCreated {
		t.Fatalf("after an hour: %d %v", r.status, r.body)
	}
	// A check older than an hour no longer lets the number be saved.
	c.do("POST", "/api/recipients/check", numberBody("ID_DANA", "081234567890"))
	clk.Set(clk.Now().Add(61 * time.Minute))
	if r := c.do("POST", "/api/recipients", saveBody("Ibu DANA", "ID_DANA", "081234567890")); r.status != http.StatusConflict || r.body["error"] != "check_first" {
		t.Fatalf("save after an old check: %d %v", r.status, r.body)
	}
}

// AC-7
func TestRecipientsOnlyForTheirOwner(t *testing.T) {
	siti, _ := startRecipientAPI(t)
	addRecipient(siti, "Ibu", "ID_BRI", "002301000123308")
	addRecipient(siti, "Adik", "ID_GOPAY", "085711223344")
	ahmad := newClient(t, siti.base)
	ahmad.do("POST", "/api/signup", signup("Ahmad Fauzi", "11-1234 5678", "482915"))
	addRecipient(ahmad, "Ibu", "ID_DANA", "081234567890")
	// Siti's check does not let Ahmad save the number.
	siti.do("POST", "/api/recipients/check", numberBody("ID_BRI", "034101000743303"))
	if r := ahmad.do("POST", "/api/recipients", saveBody("Kakak", "ID_BRI", "034101000743303")); r.status != http.StatusConflict {
		t.Fatalf("ahmad saves siti's check: %d %v", r.status, r.body)
	}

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
	if r := anon.do("POST", "/api/recipients/check", numberBody("ID_BRI", "002301000123308")); r.status != http.StatusUnauthorized {
		t.Fatalf("no session check: %d", r.status)
	}
	if r := anon.do("POST", "/api/recipients", saveBody("Ibu", "ID_BRI", "002301000123308")); r.status != http.StatusUnauthorized {
		t.Fatalf("no session save: %d", r.status)
	}
	// A new Pengirim has an empty list, not null.
	fresh := newClient(t, siti.base)
	fresh.do("POST", "/api/signup", signup("Dewi Lestari", "13-111 2222", "482915"))
	if r := fresh.do("GET", "/api/recipients", nil); r.status != http.StatusOK || fmt.Sprint(r.body["recipients"]) != "[]" {
		t.Fatalf("empty list: %d %v", r.status, r.body)
	}
}
