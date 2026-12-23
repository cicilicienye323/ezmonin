package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"ezmonin/internal/feed"
	"ezmonin/internal/mitra"
)

var myt = time.FixedZone("MYT", 8*3600)

// frankfurterReply is one answer of the fake Frankfurter.
type frankfurterReply struct {
	status int
	body   string
}

// okReply has the shape of a real reply from
// https://api.frankfurter.dev/v1/latest?base=MYR&symbols=IDR (recorded 2026-12-23).
func okReply(date, idr string) frankfurterReply {
	return frankfurterReply{http.StatusOK, `{"amount":1.0,"base":"MYR","date":"` + date + `","rates":{"IDR":` + idr + `}}`}
}

// fakeFrankfurter answers with its replies in order; the last one repeats.
type fakeFrankfurter struct {
	URL     string
	mu      sync.Mutex
	replies []frankfurterReply
	calls   []time.Time
}

func startFrankfurter(t *testing.T, replies ...frankfurterReply) *fakeFrankfurter {
	t.Helper()
	f := &fakeFrankfurter{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/latest" || q.Get("base") != "MYR" || q.Get("symbols") != "IDR" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, time.Now())
		reply := f.replies[min(len(f.calls), len(f.replies))-1]
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		w.Write([]byte(reply.body))
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *fakeFrankfurter) callTimes() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.calls...)
}

// clock is a settable clock. A running clock moves with real time from the last Set.
type clock struct {
	mu      sync.Mutex
	at      time.Time
	since   time.Time
	running bool
}

func runningClock(at time.Time) *clock { return &clock{at: at, since: time.Now(), running: true} }
func frozenClock(at time.Time) *clock  { return &clock{at: at} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return c.at.Add(time.Since(c.since))
	}
	return c.at
}

func (c *clock) Set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at, c.since = at, time.Now()
}

// logBuffer collects log lines from several goroutines.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func testMitraConfig(frankfurterURL string, now func() time.Time) mitra.Config {
	return mitra.Config{
		FrankfurterURL:  frankfurterURL,
		Now:             now,
		Rand:            rand.New(rand.NewPCG(1, 2)),
		TickInterval:    time.Second,
		RefreshInterval: 24 * time.Hour,
		RetryBase:       time.Minute,
		RetryMax:        30 * time.Minute,
		MaxBaseAgeDays:  5,
		Log:             log.New(&logBuffer{}, "mitra ", log.LstdFlags),
	}
}

// startMitra serves the partner feed on addr ("127.0.0.1:0" for any port).
// stop ends it, closing every open subscriber connection.
func startMitra(t *testing.T, cfg mitra.Config, addr string) (url string, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := mitra.NewServer(cfg)
	mux := http.NewServeMux()
	mux.Handle("/feed", srv)
	hs := &http.Server{Handler: mux}
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Run(ctx)
	go hs.Serve(ln)
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			hs.Close()
		})
	}
	t.Cleanup(stop)
	return "ws://" + ln.Addr().String() + "/feed", stop
}

func testFeedConfig(url string, logs *logBuffer) feedConfig {
	return feedConfig{
		URL:          url,
		BackoffBase:  time.Second,
		BackoffMax:   30 * time.Second,
		PingInterval: 5 * time.Second,
		PongTimeout:  5 * time.Second,
		Log:          log.New(logs, "", log.LstdFlags),
	}
}

// startAPI runs the API side of the feed and returns its HTTP handler.
func startAPI(t *testing.T, cfg feedConfig, now func() time.Time) http.Handler {
	t.Helper()
	store := newRateStore(now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runFeed(ctx, cfg, store)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return newMux(fakeDB{}, store, nil, nil, nil)
}

type rateBody struct {
	Pair        string    `json:"pair"`
	Scale       int       `json:"scale"`
	MarketRate  int64     `json:"market_rate"`
	PartnerRate int64     `json:"partner_rate"`
	BaseDate    string    `json:"base_date"`
	At          time.Time `json:"at"`
	AgeSeconds  int       `json:"age_seconds"`
	Stale       bool      `json:"stale"`
	Feed        string    `json:"feed"`
	Error       string    `json:"error"`
}

func getRate(t *testing.T, h http.Handler) (int, rateBody) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/rate", nil))
	var b rateBody
	if rec.Code == http.StatusOK || rec.Code == http.StatusServiceUnavailable {
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatalf("status %d, body %q: %v", rec.Code, rec.Body.String(), err)
		}
	}
	return rec.Code, b
}

// waitFor checks cond every 20 ms until it holds or timeout passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("after %v: %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRateReachesAPI(t *testing.T) {
	fr := startFrankfurter(t, okReply("2026-12-22", "4413.93"))
	start := time.Date(2026, 12, 23, 10, 0, 0, 0, myt)
	url, _ := startMitra(t, testMitraConfig(fr.URL, runningClock(start).Now), "127.0.0.1:0")
	h := startAPI(t, testFeedConfig(url, &logBuffer{}), runningClock(start).Now)

	var code int
	var b rateBody
	waitFor(t, 2*time.Second, "GET /api/rate never answered 200", func() bool {
		code, b = getRate(t, h)
		return code == http.StatusOK
	})
	if b.Pair != "MYR/IDR" || b.Scale != 4 || b.BaseDate != "2026-12-22" {
		t.Errorf("got pair %q, scale %d, base date %q", b.Pair, b.Scale, b.BaseDate)
	}
	if b.MarketRate < 43918604 || b.MarketRate > 44359996 {
		t.Errorf("market rate %d outside 43918604..44359996", b.MarketRate)
	}
	// Partner rate is 0.25% below market: between 0.9974 and 0.9976 of it.
	if b.PartnerRate*10_000 < b.MarketRate*9_974 || b.PartnerRate*10_000 > b.MarketRate*9_976 {
		t.Errorf("partner rate %d is not 0.25%% below market %d", b.PartnerRate, b.MarketRate)
	}
	if b.Stale || b.Feed != "connected" {
		t.Errorf("got stale %v, feed %q; want false, connected", b.Stale, b.Feed)
	}
}

func TestNoRateSinceStart(t *testing.T) {
	// A port that was just freed: nothing listens there.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws://" + ln.Addr().String() + "/feed"
	ln.Close()
	h := startAPI(t, testFeedConfig(url, &logBuffer{}), time.Now)

	code, b := getRate(t, h)
	if code != http.StatusServiceUnavailable || b.Error != "no_rate" || b.Feed != "reconnecting" {
		t.Errorf("got %d, error %q, feed %q; want 503, no_rate, reconnecting", code, b.Error, b.Feed)
	}
}

// startRatePair starts a fake Frankfurter, the partner feed, and the API.
// The partner clock runs from 10:00:00 on 2026-12-23.
func startRatePair(t *testing.T, apiNow func() time.Time) (h http.Handler, stopMitra func()) {
	t.Helper()
	fr := startFrankfurter(t, okReply("2026-12-22", "4413.93"))
	start := time.Date(2026, 12, 23, 10, 0, 0, 0, myt)
	url, stopMitra := startMitra(t, testMitraConfig(fr.URL, runningClock(start).Now), "127.0.0.1:0")
	h = startAPI(t, testFeedConfig(url, &logBuffer{}), apiNow)
	waitFor(t, 2*time.Second, "GET /api/rate never answered 200", func() bool {
		code, _ := getRate(t, h)
		return code == http.StatusOK
	})
	return h, stopMitra
}

func TestRateUpdatesEverySecond(t *testing.T) {
	h, _ := startRatePair(t, time.Now)
	_, first := getRate(t, h)
	time.Sleep(3 * time.Second)
	_, second := getRate(t, h)
	if d := second.At.Sub(first.At); d < 2*time.Second || d > 4*time.Second {
		t.Errorf("at moved %v in 3 s, want 2 s to 4 s", d)
	}
}

func TestRateTurnsStaleAfterTenSeconds(t *testing.T) {
	apiClock := frozenClock(time.Date(2026, 12, 23, 10, 0, 0, 0, myt))
	h, stopMitra := startRatePair(t, apiClock.Now)
	stopMitra()
	waitFor(t, 2*time.Second, "feed never left connected", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "reconnecting"
	})

	cases := []struct {
		at        time.Time
		wantAge   int
		wantStale bool
	}{
		{time.Date(2026, 12, 23, 10, 0, 5, 0, myt), 5, false},
		{time.Date(2026, 12, 23, 10, 0, 11, 0, myt), 11, true},
	}
	var last rateBody
	for i, c := range cases {
		apiClock.Set(c.at)
		code, b := getRate(t, h)
		if code != http.StatusOK || b.AgeSeconds != c.wantAge || b.Stale != c.wantStale || b.Feed != "reconnecting" {
			t.Errorf("at %s: got %d, age %d, stale %v, feed %q; want 200, age %d, stale %v, reconnecting",
				c.at.Format("15:04:05"), code, b.AgeSeconds, b.Stale, b.Feed, c.wantAge, c.wantStale)
		}
		if i > 0 && (!b.At.Equal(last.At) || b.MarketRate != last.MarketRate) {
			t.Errorf("rate changed while the partner was down: %+v then %+v", last, b)
		}
		last = b
	}
}

func TestReconnectsAfterPartnerComesBack(t *testing.T) {
	fr := startFrankfurter(t, okReply("2026-12-22", "4413.93"))
	// The partner clock runs with the API clock: a tick older than 10 s is stale (EZM-21).
	partnerClock := runningClock(time.Now().In(myt))
	url, stopMitra := startMitra(t, testMitraConfig(fr.URL, partnerClock.Now), "127.0.0.1:0")
	logs := &logBuffer{}
	cfg := testFeedConfig(url, logs)
	cfg.BackoffBase, cfg.BackoffMax = 50*time.Millisecond, 400*time.Millisecond
	h := startAPI(t, cfg, time.Now)
	waitFor(t, 2*time.Second, "never connected", func() bool {
		code, b := getRate(t, h)
		return code == http.StatusOK && b.Feed == "connected"
	})

	stopMitra()
	waitFor(t, 2*time.Second, "feed never left connected", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "reconnecting"
	})
	time.Sleep(1500 * time.Millisecond) // long enough for the wait to reach its maximum
	addr := strings.TrimSuffix(strings.TrimPrefix(url, "ws://"), "/feed")
	startMitra(t, testMitraConfig(fr.URL, partnerClock.Now), addr)

	waitFor(t, 2*time.Second, "never reconnected", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "connected" && !b.Stale && b.AgeSeconds <= 1
	})
	out := logs.String()
	stamp := `\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} `
	for _, want := range []string{stamp + "mitra disconnected", stamp + "mitra connected(.|\n)*" + stamp + "mitra connected"} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("log has no line matching %q:\n%s", want, out)
		}
	}
	for _, wait := range []string{"50ms", "100ms", "200ms", "400ms"} {
		if !strings.Contains(out, "mitra dial in "+wait) {
			t.Errorf("log has no dial wait of %s:\n%s", wait, out)
		}
	}
	if strings.Contains(out, "mitra dial in 800ms") {
		t.Errorf("dial wait went past the 400ms maximum:\n%s", out)
	}
}

func TestSilentPartnerIsDropped(t *testing.T) {
	// A partner that takes the subscription, then neither sends nor reads,
	// so it never answers a ping.
	var mu sync.Mutex
	accepted := 0
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		var sub feed.Subscribe
		if wsjson.Read(r.Context(), c, &sub) != nil {
			return
		}
		mu.Lock()
		accepted++
		mu.Unlock()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })

	logs := &logBuffer{}
	cfg := testFeedConfig("ws"+strings.TrimPrefix(srv.URL, "http")+"/feed", logs)
	cfg.PingInterval, cfg.PongTimeout, cfg.BackoffBase = 100*time.Millisecond, 200*time.Millisecond, 500*time.Millisecond
	h := startAPI(t, cfg, time.Now)

	waitFor(t, 2*time.Second, "never connected", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "connected"
	})
	waitFor(t, 2*time.Second, "silent partner was never dropped", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "reconnecting"
	})
	waitFor(t, 2*time.Second, "never dialed again", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return accepted >= 2
	})
	if !strings.Contains(logs.String(), "mitra did not answer ping within 200ms") {
		t.Errorf("log does not name the missing pong:\n%s", logs.String())
	}
}

// startWithPartnerConfig starts the partner feed with cfg and the API in front of it.
func startWithPartnerConfig(t *testing.T, cfg mitra.Config) http.Handler {
	t.Helper()
	url, _ := startMitra(t, cfg, "127.0.0.1:0")
	h := startAPI(t, testFeedConfig(url, &logBuffer{}), time.Now)
	waitFor(t, 2*time.Second, "never connected", func() bool {
		_, b := getRate(t, h)
		return b.Feed == "connected"
	})
	return h
}

func TestFrankfurterFailureIsRetried(t *testing.T) {
	fail := frankfurterReply{http.StatusInternalServerError, `{"message":"internal error"}`}
	fr := startFrankfurter(t, fail, fail, okReply("2026-12-22", "4413.93"))
	cfg := testMitraConfig(fr.URL, runningClock(time.Date(2026, 12, 23, 10, 0, 0, 0, myt)).Now)
	cfg.TickInterval, cfg.RetryBase, cfg.RetryMax = 50*time.Millisecond, 300*time.Millisecond, time.Second
	h := startWithPartnerConfig(t, cfg)

	if code, b := getRate(t, h); code != http.StatusServiceUnavailable {
		t.Errorf("before the daily rate arrived: got %d %+v, want 503", code, b)
	}
	var b rateBody
	waitFor(t, 3*time.Second, "rate never arrived after the retries", func() bool {
		var code int
		code, b = getRate(t, h)
		return code == http.StatusOK
	})
	if b.MarketRate < 43918604 || b.MarketRate > 44359996 {
		t.Errorf("market rate %d outside 43918604..44359996", b.MarketRate)
	}
	calls := fr.callTimes()
	if len(calls) != 3 {
		t.Fatalf("Frankfurter called %d times, want 3", len(calls))
	}
	if gap := calls[1].Sub(calls[0]); gap < 300*time.Millisecond {
		t.Errorf("first retry after %v, want at least 300ms", gap)
	}
	if gap := calls[2].Sub(calls[1]); gap < 600*time.Millisecond {
		t.Errorf("second retry after %v, want at least 600ms (doubled)", gap)
	}
}

func TestBadFrankfurterDataIsRefused(t *testing.T) {
	cases := []struct {
		name  string
		reply frankfurterReply
		want  int
	}{
		{"five days old is accepted", okReply("2026-12-24", "4413.93"), http.StatusOK},
		{"six days old", okReply("2026-12-23", "4413.93"), http.StatusServiceUnavailable},
		{"no IDR rate", frankfurterReply{http.StatusOK, `{"amount":1.0,"base":"MYR","date":"2026-12-29","rates":{}}`}, http.StatusServiceUnavailable},
		{"zero rate", okReply("2026-12-29", "0"), http.StatusServiceUnavailable},
		{"negative rate", okReply("2026-12-29", "-4413.93"), http.StatusServiceUnavailable},
		{"date in the future", okReply("2026-12-30", "4413.93"), http.StatusServiceUnavailable},
		{"absurdly large rate", okReply("2026-12-29", "99999999999"), http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fr := startFrankfurter(t, c.reply)
			partnerLogs := &logBuffer{}
			cfg := testMitraConfig(fr.URL, runningClock(time.Date(2026, 12, 29, 10, 0, 0, 0, myt)).Now)
			cfg.TickInterval, cfg.Log = 50*time.Millisecond, log.New(partnerLogs, "", log.LstdFlags)
			h := startWithPartnerConfig(t, cfg)

			time.Sleep(500 * time.Millisecond) // ten ticks
			code, b := getRate(t, h)
			if code != c.want {
				t.Fatalf("got %d %+v, want %d", code, b, c.want)
			}
			if c.want == http.StatusServiceUnavailable {
				if b.Error != "no_rate" {
					t.Errorf("got error %q, want no_rate", b.Error)
				}
				if !strings.Contains(partnerLogs.String(), "daily rate refused") {
					t.Errorf("partner log does not record the refusal:\n%s", partnerLogs.String())
				}
			}
		})
	}
}

func TestDailyRateIsRefreshed(t *testing.T) {
	fr := startFrankfurter(t, okReply("2026-12-22", "4413.93"), okReply("2026-12-23", "4420.00"))
	cfg := testMitraConfig(fr.URL, runningClock(time.Date(2026, 12, 23, 10, 0, 0, 0, myt)).Now)
	cfg.TickInterval, cfg.RefreshInterval = 50*time.Millisecond, 500*time.Millisecond // 500ms stands for 24 hours
	h := startWithPartnerConfig(t, cfg)

	waitFor(t, 2*time.Second, "first daily rate never arrived", func() bool {
		_, b := getRate(t, h)
		return b.BaseDate == "2026-12-22"
	})
	var b rateBody
	waitFor(t, 2*time.Second, "daily rate was never refreshed", func() bool {
		_, b = getRate(t, h)
		return b.BaseDate == "2026-12-23"
	})
	if b.MarketRate < 43979000 || b.MarketRate > 44421000 {
		t.Errorf("market rate %d outside 43979000..44421000 around 4420.00", b.MarketRate)
	}
}

func TestInvalidTickIsIgnored(t *testing.T) {
	good := feed.Tick{Pair: "MYR/IDR", Scale: 4, MarketRate: 44139300, PartnerRate: 44028951,
		BaseDate: "2026-12-22", At: time.Date(2026, 12, 23, 10, 0, 0, 0, myt)}
	bad := map[string]func(*feed.Tick){
		"wrong pair":           func(t *feed.Tick) { t.Pair = "MYR/USD" },
		"wrong scale":          func(t *feed.Tick) { t.Scale = 2 },
		"zero market rate":     func(t *feed.Tick) { t.MarketRate = 0 },
		"partner above market": func(t *feed.Tick) { t.PartnerRate = t.MarketRate + 1 },
		"rate above Rp100.000": func(t *feed.Tick) { t.MarketRate, t.PartnerRate = maxRate+2, maxRate+1 },
		"base date not a date": func(t *feed.Tick) { t.BaseDate = "not-a-date" },
		"missing tick time":    func(t *feed.Tick) { t.At = time.Time{} },
	}
	for name, spoil := range bad {
		t.Run(name, func(t *testing.T) {
			tick := good
			spoil(&tick)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				var sub feed.Subscribe
				if wsjson.Read(r.Context(), c, &sub) != nil {
					return
				}
				ctx := c.CloseRead(r.Context())
				wsjson.Write(ctx, c, tick)
				<-ctx.Done()
			}))
			t.Cleanup(srv.Close)
			logs := &logBuffer{}
			h := startAPI(t, testFeedConfig("ws"+strings.TrimPrefix(srv.URL, "http")+"/feed", logs), time.Now)

			waitFor(t, 2*time.Second, "tick was never refused", func() bool {
				return strings.Contains(logs.String(), "mitra tick ignored")
			})
			if code, b := getRate(t, h); code != http.StatusServiceUnavailable {
				t.Errorf("got %d %+v, want 503: the bad tick was stored", code, b)
			}
		})
	}
}
