package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	migrations "ezmonin/internal/db"
)

// Local Docker database from docker-compose.yml. Each test gets its own schema, dropped afterwards.
const defaultTestDSN = "postgres://ezmonin:ezmonin@127.0.0.1:5441/ezmonin?sslmode=disable"

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("EZMONIN_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = defaultTestDSN
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(admin.Close)
	suffix := make([]byte, 6)
	rand.Read(suffix)
	schema := "test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema (is Docker Postgres running?): %v", err)
	}
	t.Cleanup(func() { admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// apiClient talks to a test API with its own cookie jar, like one browser.
type apiClient struct {
	t    *testing.T
	base string
	http *http.Client
}

type apiReply struct {
	status int
	body   map[string]any
	header http.Header
}

func startAuthAPI(t *testing.T, now func() time.Time) (*apiClient, *pgxpool.Pool) {
	t.Helper()
	db := testDB(t)
	auth := &authServer{db: db, now: now, iterations: 1000}
	srv := httptest.NewServer(newMux(fakeDB{}, nil, auth))
	t.Cleanup(srv.Close)
	return newClient(t, srv.URL), db
}

func newClient(t *testing.T, base string) *apiClient {
	jar, _ := cookiejar.New(nil)
	return &apiClient{t: t, base: base, http: &http.Client{Jar: jar}}
}

func (c *apiClient) do(method, path string, body any) apiReply {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, c.base+path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	reply := apiReply{status: res.StatusCode, header: res.Header}
	json.NewDecoder(res.Body).Decode(&reply.body)
	return reply
}

func signup(name, phone, pin string) map[string]string {
	return map[string]string{"name": name, "phone": phone, "pin": pin}
}

func TestSignupSignsInRightAway(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)

	r := c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	if r.status != http.StatusCreated {
		t.Fatalf("signup status %d, body %v", r.status, r.body)
	}
	cookie := r.header.Get("Set-Cookie")
	if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
		t.Fatalf("session cookie %q must be HttpOnly and SameSite=Lax", cookie)
	}

	me := c.do("GET", "/api/me", nil)
	if me.status != http.StatusOK || me.body["name"] != "Siti Rahayu" || me.body["phone"] != "+60123456789" || me.body["role"] != "sender" {
		t.Fatalf("me: %d %v", me.status, me.body)
	}

	// Security: the PIN is never stored as typed.
	var stored string
	db.QueryRow(context.Background(), "SELECT pin_hash FROM senders WHERE phone = '+60123456789'").Scan(&stored)
	if stored == "" || strings.Contains(stored, "482915") || !strings.HasPrefix(stored, "pbkdf2-sha256$") {
		t.Fatalf("stored pin %q is not a pbkdf2 hash", stored)
	}
}

func countSenders(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM senders").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSignupRefusesBadInput(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)
	cases := []struct {
		name, phone, pin string
		field, code      string
	}{
		{"S", "12-345 6789", "482915", "name", "invalid_name"},
		{"Siti 2", "12-345 6789", "482915", "name", "invalid_name"},
		{"Siti Rahayu", "2-345 678", "482915", "phone", "invalid_phone"},
		{"Siti Rahayu", "12-345 678a", "482915", "phone", "invalid_phone"},
		{"Siti Rahayu", "12-345 6789", "111111", "pin", "weak_pin"},
		{"Siti Rahayu", "12-345 6789", "123456", "pin", "weak_pin"},
		{"Siti Rahayu", "12-345 6789", "654321", "pin", "weak_pin"},
		{"Siti Rahayu", "12-345 6789", "48291", "pin", "invalid_pin"},
		{"Siti Rahayu", "12-345 6789", "48291a", "pin", "invalid_pin"},
	}
	for _, tc := range cases {
		r := c.do("POST", "/api/signup", signup(tc.name, tc.phone, tc.pin))
		fields, _ := r.body["fields"].(map[string]any)
		if r.status != http.StatusBadRequest || r.body["error"] != "invalid_input" || fields[tc.field] != tc.code {
			t.Errorf("%q %q %q: got %d %v, want 400 %s=%s", tc.name, tc.phone, tc.pin, r.status, r.body, tc.field, tc.code)
		}
	}
	if n := countSenders(t, db); n != 0 {
		t.Fatalf("%d accounts created, want 0", n)
	}
}

func TestSignupAcceptsPhoneWritings(t *testing.T) {
	cases := map[string]string{
		"012-345 6789":    "+60123456789",
		"+60 12 345 6789": "+60123456789",
		"60123456789":     "+60123456789",
		"11-1234 5678":    "+601112345678",
	}
	for typed, want := range cases {
		c, _ := startAuthAPI(t, time.Now)
		r := c.do("POST", "/api/signup", signup("Siti Rahayu", typed, "482915"))
		if r.status != http.StatusCreated || r.body["phone"] != want {
			t.Errorf("%q: got %d %v, want %s", typed, r.status, r.body, want)
		}
	}
}

func TestSignupRefusesTakenPhone(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)
	if r := c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915")); r.status != http.StatusCreated {
		t.Fatalf("first signup: %d %v", r.status, r.body)
	}
	r := c.do("POST", "/api/signup", signup("Siti Lain", "012-345 6789", "593026"))
	if r.status != http.StatusConflict || r.body["error"] != "phone_taken" {
		t.Fatalf("second signup: %d %v, want 409 phone_taken", r.status, r.body)
	}
	if n := countSenders(t, db); n != 1 {
		t.Fatalf("%d accounts, want 1", n)
	}

	// Double submit: two requests at once for a new number make one account.
	results := make(chan int, 2)
	for range 2 {
		go func() {
			results <- newClient(t, c.base).do("POST", "/api/signup", signup("Aminah", "11-1234 5678", "593026")).status
		}()
	}
	got := []int{<-results, <-results}
	created := 0
	for _, s := range got {
		if s == http.StatusCreated {
			created++
		} else if s != http.StatusConflict {
			t.Fatalf("double submit statuses %v", got)
		}
	}
	if created != 1 {
		t.Fatalf("double submit statuses %v, want one 201 and one 409", got)
	}
	if n := countSenders(t, db); n != 2 {
		t.Fatalf("%d accounts, want 2", n)
	}
}

func login(phone, pin string) map[string]string {
	return map[string]string{"phone": phone, "pin": pin}
}

// signedUpSiti creates +60123456789 with PIN 482915 and returns a fresh client without its session.
func signedUpSiti(t *testing.T, now func() time.Time) (*apiClient, *pgxpool.Pool) {
	t.Helper()
	c, db := startAuthAPI(t, now)
	if r := c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915")); r.status != http.StatusCreated {
		t.Fatalf("signup: %d %v", r.status, r.body)
	}
	return newClient(t, c.base), db
}

func TestLoginOpensSession(t *testing.T) {
	c, _ := signedUpSiti(t, time.Now)
	if me := c.do("GET", "/api/me", nil); me.status != http.StatusUnauthorized {
		t.Fatalf("me before login: %d", me.status)
	}
	r := c.do("POST", "/api/login", login("12-345 6789", "482915"))
	if r.status != http.StatusOK || !strings.Contains(r.header.Get("Set-Cookie"), "HttpOnly") {
		t.Fatalf("login: %d %v %q", r.status, r.body, r.header.Get("Set-Cookie"))
	}
	if me := c.do("GET", "/api/me", nil); me.status != http.StatusOK || me.body["name"] != "Siti Rahayu" {
		t.Fatalf("me after login: %d %v", me.status, me.body)
	}
}

func TestLoginFailureLooksTheSame(t *testing.T) {
	c, _ := signedUpSiti(t, time.Now)
	for _, in := range []map[string]string{
		login("12-345 6789", "482916"), // wrong PIN
		login("19-999 9999", "482915"), // not registered
		login("abc", "482915"),         // not a phone number
	} {
		r := c.do("POST", "/api/login", in)
		if r.status != http.StatusUnauthorized || r.body["error"] != "wrong_credentials" || r.header.Get("Set-Cookie") != "" {
			t.Errorf("%v: got %d %v cookie %q, want 401 wrong_credentials without cookie", in, r.status, r.body, r.header.Get("Set-Cookie"))
		}
	}
}

func TestLoginLocksInTiers(t *testing.T) {
	start := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	clk := frozenClock(start)
	c, _ := signedUpSiti(t, clk.Now)
	wrong := func(n int) apiReply {
		var r apiReply
		for range n {
			r = c.do("POST", "/api/login", login("12-345 6789", "000001"))
		}
		return r
	}
	right := func() apiReply { return c.do("POST", "/api/login", login("12-345 6789", "482915")) }
	lockedUntil := func(r apiReply, want time.Time) {
		t.Helper()
		if r.status != http.StatusLocked || r.body["error"] != "locked" {
			t.Fatalf("got %d %v, want 423 locked", r.status, r.body)
		}
		got, err := time.Parse(time.RFC3339, r.body["locked_until"].(string))
		if err != nil || !got.Equal(want) {
			t.Fatalf("locked_until %v, want %v", r.body["locked_until"], want)
		}
	}

	// 4 wrong, then right: signed in, count back to 0.
	if r := wrong(4); r.status != http.StatusUnauthorized {
		t.Fatalf("4th wrong: %d", r.status)
	}
	if r := right(); r.status != http.StatusOK {
		t.Fatalf("right after 4 wrong: %d %v", r.status, r.body)
	}

	// 5 wrong in a row: locked 15 minutes, the right PIN too.
	if r := wrong(4); r.status != http.StatusUnauthorized {
		t.Fatalf("count did not reset after success: %d", r.status)
	}
	lockedUntil(wrong(1), start.Add(15*time.Minute))
	lockedUntil(right(), start.Add(15*time.Minute))

	// After 15 minutes, 5 more wrong: locked 1 hour.
	clk.Set(start.Add(15 * time.Minute))
	at := clk.Now()
	if r := wrong(4); r.status != http.StatusUnauthorized {
		t.Fatalf("after first lock: %d", r.status)
	}
	lockedUntil(wrong(1), at.Add(time.Hour))

	// After the hour, 5 more wrong: locked 24 hours, and again for the next 5.
	clk.Set(at.Add(time.Hour))
	at = clk.Now()
	lockedUntil(wrong(5), at.Add(24*time.Hour))
	clk.Set(at.Add(24 * time.Hour))
	at = clk.Now()
	lockedUntil(wrong(5), at.Add(24*time.Hour))

	// After the lock ends, the right PIN signs in and the tier goes back to 15 minutes.
	clk.Set(at.Add(24 * time.Hour))
	if r := right(); r.status != http.StatusOK {
		t.Fatalf("right after lock ended: %d %v", r.status, r.body)
	}
	at = clk.Now()
	lockedUntil(wrong(5), at.Add(15*time.Minute))
}

func TestParallelWrongPINsCountOneByOne(t *testing.T) {
	c, _ := signedUpSiti(t, time.Now)
	statuses := make(chan int, 8)
	for range 8 {
		go func() {
			statuses <- newClient(t, c.base).do("POST", "/api/login", login("12-345 6789", "000001")).status
		}()
	}
	counts := map[int]int{}
	for range 8 {
		counts[<-statuses]++
	}
	if counts[http.StatusUnauthorized] != 4 || counts[http.StatusLocked] != 4 {
		t.Fatalf("statuses %v, want 4x401 then 4x423", counts)
	}
}

func TestLogoutEndsSession(t *testing.T) {
	c, db := signedUpSiti(t, time.Now)
	if r := c.do("POST", "/api/login", login("12-345 6789", "482915")); r.status != http.StatusOK {
		t.Fatalf("login: %d", r.status)
	}
	cookies := c.http.Jar.Cookies(mustURL(t, c.base))

	r := c.do("POST", "/api/logout", map[string]string{})
	if r.status != http.StatusNoContent {
		t.Fatalf("logout: %d %v", r.status, r.body)
	}
	var left int
	db.QueryRow(context.Background(), "SELECT count(*) FROM sessions").Scan(&left)
	if left != 1 { // the session from signup stays; only the logged-out one is gone
		t.Fatalf("%d sessions left, want 1", left)
	}

	// The old cookie, replayed by another browser, no longer works.
	other := newClient(t, c.base)
	other.http.Jar.SetCookies(mustURL(t, c.base), cookies)
	if me := other.do("GET", "/api/me", nil); me.status != http.StatusUnauthorized {
		t.Fatalf("old cookie after logout: %d", me.status)
	}
}

func TestSessionEndsAfterSevenIdleDays(t *testing.T) {
	start := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	clk := frozenClock(start)
	c, _ := signedUpSiti(t, clk.Now)
	if r := c.do("POST", "/api/login", login("12-345 6789", "482915")); r.status != http.StatusOK {
		t.Fatalf("login: %d", r.status)
	}
	clk.Set(start.Add(6 * 24 * time.Hour))
	if me := c.do("GET", "/api/me", nil); me.status != http.StatusOK {
		t.Fatalf("after 6 days: %d, want 200", me.status)
	}
	clk.Set(start.Add(6*24*time.Hour + 7*24*time.Hour + time.Minute))
	if me := c.do("GET", "/api/me", nil); me.status != http.StatusUnauthorized {
		t.Fatalf("7 days and 1 minute after the last request: %d, want 401", me.status)
	}
}

func TestPostNeedsJSON(t *testing.T) {
	c, _ := startAuthAPI(t, time.Now)
	res, err := c.http.Post(c.base+"/api/signup", "application/x-www-form-urlencoded", strings.NewReader("name=Siti"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %d, want 415", res.StatusCode)
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
