package main

import (
	"net/http"
	"testing"
	"time"
)

// EZM-21 AC-1 and AC-2
func TestRateAgeCountsTheTickTime(t *testing.T) {
	e := startSendAPI(t)
	now := e.clk.Now()
	cases := []struct {
		at        time.Time
		age       int
		stale     bool
		quoteCode int
	}{
		{now.Add(-30 * time.Second), 30, true, http.StatusServiceUnavailable},
		{now.Add(-time.Second), 1, false, http.StatusCreated},
	}
	for _, c := range cases {
		e.rates.set(tickAt(c.at.Format(time.RFC3339), 35400000))
		_, b := getRate(t, e.rates)
		if b.AgeSeconds != c.age || b.Stale != c.stale {
			t.Errorf("tick at -%v: age %d stale %v, want %d %v", now.Sub(c.at), b.AgeSeconds, b.Stale, c.age, c.stale)
		}
		r := e.siti.do("POST", "/api/quotes", map[string]any{"amount": 1000})
		if r.status != c.quoteCode {
			t.Errorf("tick at -%v: quote %d %v, want %d", now.Sub(c.at), r.status, r.body, c.quoteCode)
		}
	}
}
