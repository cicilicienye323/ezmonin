package mitra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// myt is Malaysia time, used to decide what "today" is.
var myt = time.FixedZone("MYT", 8*3600)

var httpClient = &http.Client{Timeout: 10 * time.Second}

// fetchBase gets the daily MYR to IDR rate from Frankfurter as a scale-4 integer.
// It refuses a reply that is broken or older than maxAgeDays.
func fetchBase(ctx context.Context, baseURL string, now time.Time, maxAgeDays int) (rate int64, date string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/v1/latest?base=MYR&symbols=IDR", nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("frankfurter answered %d", resp.StatusCode)
	}

	var body struct {
		Base  string                 `json:"base"`
		Date  string                 `json:"date"`
		Rates map[string]json.Number `json:"rates"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return 0, "", fmt.Errorf("frankfurter reply unreadable: %w", err)
	}
	if body.Base != "MYR" {
		return 0, "", fmt.Errorf("frankfurter base is %q, want MYR", body.Base)
	}
	idr, ok := body.Rates["IDR"]
	if !ok {
		return 0, "", errors.New("frankfurter reply has no IDR rate")
	}
	rate, err = parseScale4(idr.String())
	// limit: 1e10 is Rp1.000.000/RM, far above any real rate; it also keeps
	// the walk and partner rate math far from int64 overflow.
	if err != nil || rate <= 0 || rate > 1e10 {
		return 0, "", fmt.Errorf("frankfurter IDR rate %q refused", idr.String())
	}
	if !fresh(body.Date, now, maxAgeDays) {
		return 0, "", fmt.Errorf("frankfurter date %q is older than %d days", body.Date, maxAgeDays)
	}
	return rate, body.Date, nil
}

// fresh reports whether date (YYYY-MM-DD) is today in Malaysia or at most
// maxAgeDays before. A later date is refused: Frankfurter publishes in
// Central European time, which is behind Malaysia.
func fresh(date string, now time.Time, maxAgeDays int) bool {
	d, err := time.ParseInLocation("2006-01-02", date, myt)
	if err != nil {
		return false
	}
	n := now.In(myt)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, myt)
	return !d.After(today) && today.Sub(d) <= time.Duration(maxAgeDays)*24*time.Hour
}

// parseScale4 turns a plain decimal such as "4413.93" into 44139300.
// Digits after the fourth decimal are dropped.
func parseScale4(s string) (int64, error) {
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || strings.ContainsAny(s, "eE+-") {
		return 0, fmt.Errorf("not a plain decimal: %q", s)
	}
	frac = (frac + "0000")[:4]
	return strconv.ParseInt(whole+frac, 10, 64)
}
