package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// from returns a copy of c whose requests come through our proxy from ip.
func (c *apiClient) from(ip string) *apiClient {
	cp := *c
	cp.ip = ip
	return &cp
}

func wantTooMany(t *testing.T, r apiReply, seconds float64) {
	t.Helper()
	if r.status != http.StatusTooManyRequests || r.body["error"] != "too_many_attempts" || r.body["retry_after"] != seconds ||
		r.header.Get("Retry-After") != fmt.Sprint(seconds) {
		t.Fatalf("got %d %v Retry-After %q, want 429 too_many_attempts retry_after %v", r.status, r.body, r.header.Get("Retry-After"), seconds)
	}
}

// AC-1 and AC-2
func TestLoginIsLimitedPerIP(t *testing.T) {
	start := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	clk := frozenClock(start)
	c, db := signedUpSiti(t, clk.Now)
	attacker := c.from("203.0.113.7")
	for i := range 20 {
		if r := attacker.do("POST", "/api/login", login(fmt.Sprintf("12-000 %04d", i), "482915")); r.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d %v", i+1, r.status, r.body)
		}
	}
	wantTooMany(t, attacker.do("POST", "/api/login", login("12-345 6789", "482915")), 900)
	var sessions int
	db.QueryRow(t.Context(), "SELECT count(*) FROM sessions").Scan(&sessions)
	if sessions != 1 { // the one from signing up
		t.Fatalf("%d sessions, want 1", sessions)
	}

	// AC-2: another address, and the next window.
	if r := c.from("198.51.100.4").do("POST", "/api/login", login("12-345 6789", "482915")); r.status != http.StatusOK {
		t.Fatalf("other address: %d %v", r.status, r.body)
	}
	clk.Set(start.Add(14*time.Minute + 59*time.Second))
	wantTooMany(t, attacker.do("POST", "/api/login", login("12-345 6789", "482915")), 1)
	clk.Set(start.Add(15 * time.Minute))
	if r := attacker.do("POST", "/api/login", login("12-345 6789", "482915")); r.status != http.StatusOK {
		t.Fatalf("next window: %d %v", r.status, r.body)
	}
}

// AC-3
func TestOperatorLoginHasItsOwnLimit(t *testing.T) {
	c, _, password := startOperatorAPI(t, time.Now)
	attacker := c.from("203.0.113.7")
	for i := range 20 {
		attacker.do("POST", "/api/login", login(fmt.Sprintf("12-000 %04d", i), "482915"))
	}
	if r := attacker.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password)); r.status != http.StatusOK {
		t.Fatalf("operator after 20 sender attempts: %d %v", r.status, r.body)
	}
	for i := range 19 {
		if r := attacker.do("POST", "/api/operator/login", operatorLogin(fmt.Sprintf("x%d@ezmonin.test", i), "wrong-password-1")); r.status != http.StatusUnauthorized {
			t.Fatalf("operator attempt %d: %d %v", i+2, r.status, r.body)
		}
	}
	wantTooMany(t, attacker.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password)), 900)
}

// AC-4
func TestSignupIsLimitedPerIP(t *testing.T) {
	c, db := startAuthAPI(t, time.Now)
	c = c.from("203.0.113.7")
	for range 3 {
		if r := c.do("POST", "/api/signup", signup("S", "12-345 6789", "482915")); r.status != http.StatusBadRequest {
			t.Fatalf("bad input: %d", r.status)
		}
	}
	for i := range 10 {
		if r := c.do("POST", "/api/signup", signup("Siti Rahayu", fmt.Sprintf("12-100 %04d", i), "482915")); r.status != http.StatusCreated {
			t.Fatalf("signup %d: %d %v", i+1, r.status, r.body)
		}
	}
	wantTooMany(t, c.do("POST", "/api/signup", signup("Siti Rahayu", "12-100 0010", "482915")), 3600)
	if n := countSenders(t, db); n != 10 {
		t.Fatalf("%d accounts, want 10", n)
	}
}

// AC-5
func TestClientIPCannotBeForged(t *testing.T) {
	proxies, err := parseProxies("172.18.0.0/16, 10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		remote, xff, want string
		trusted          []netip.Prefix
	}{
		{"203.0.113.7:5000", "1.2.3.4", "203.0.113.7", nil},
		{"127.0.0.1:5000", "1.2.3.4, 203.0.113.7", "203.0.113.7", nil},
		{"192.168.1.20:5000", "203.0.113.7", "192.168.1.20", nil}, // another device on the same network
		{"172.18.0.5:5000", "203.0.113.7", "203.0.113.7", proxies},
		{"10.0.0.3:5000", "203.0.113.7", "10.0.0.3", proxies},
		{"127.0.0.1:5000", "", "127.0.0.1", nil},
		{"127.0.0.1:5000", "bukan-ip", "127.0.0.1", nil},
		{"[2001:db8:1:2:3:4:5:6]:5000", "", "2001:db8:1:2::/64", nil},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("POST", "/api/login", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := clientIP(r, tc.trusted); got != tc.want {
			t.Errorf("%s with %q: got %q, want %q", tc.remote, tc.xff, got, tc.want)
		}
	}
	for _, bad := range []string{"proxy.local", "10.0.0.0/33"} {
		if _, err := parseProxies(bad); err == nil {
			t.Errorf("parseProxies(%q) accepted", bad)
		}
	}
	if p, err := parseProxies(""); err != nil || p != nil {
		t.Errorf("empty: %v %v", p, err)
	}
}
