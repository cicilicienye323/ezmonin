package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"ezmonin/internal/feed"
)

// staleAfter is how old the last rate may be before it is marked stale.
const staleAfter = 10 * time.Second

// rateStore holds the last partner rate in memory and serves GET /api/rate.
type rateStore struct {
	now func() time.Time

	mu        sync.Mutex
	last      feed.Tick
	received  time.Time
	hasRate   bool
	connected bool
}

func newRateStore(now func() time.Time) *rateStore {
	return &rateStore{now: now}
}

func (s *rateStore) set(t feed.Tick) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last, s.received, s.hasRate = t, s.now(), true
}

func (s *rateStore) setConnected(connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected = connected
}

// age is how old the last tick is: since it arrived, or since the partner made it, whichever is
// longer. A partner that keeps resending an old tick does not make an old rate look new.
func (s *rateStore) age() time.Duration {
	now := s.now()
	return max(now.Sub(s.received), now.Sub(s.last.At))
}

// fresh returns the last tick when there is one that is not stale.
func (s *rateStore) fresh() (feed.Tick, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasRate || s.age() > staleAfter {
		return feed.Tick{}, false
	}
	return s.last, true
}

func (s *rateStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	t, age, hasRate := s.last, s.age(), s.hasRate
	state := "reconnecting"
	if s.connected {
		state = "connected"
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if !hasRate {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"error": "no_rate", "feed": state})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{
		"pair":         t.Pair,
		"scale":        t.Scale,
		"market_rate":  t.MarketRate,
		"partner_rate": t.PartnerRate,
		"base_date":    t.BaseDate,
		"at":           t.At,
		"age_seconds":  int(age / time.Second),
		"stale":        age > staleAfter,
		"feed":         state,
	})
}

// feedConfig sets where the partner feed is and how the connection is kept alive.
type feedConfig struct {
	URL          string
	BackoffBase  time.Duration // first wait after a failed dial, doubled each time
	BackoffMax   time.Duration
	PingInterval time.Duration
	PongTimeout  time.Duration
	Log          *log.Logger
}

// runFeed keeps a connection to the partner feed until ctx ends,
// dialing again with a growing wait whenever it fails or drops.
func runFeed(ctx context.Context, cfg feedConfig, store *rateStore) {
	wait := cfg.BackoffBase
	for {
		wasConnected, err := readFeed(ctx, cfg, store)
		store.setConnected(false)
		if ctx.Err() != nil {
			return
		}
		if wasConnected {
			cfg.Log.Printf("mitra disconnected: %v", err)
			wait = cfg.BackoffBase
		}
		cfg.Log.Printf("mitra dial in %v", wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, cfg.BackoffMax)
	}
}

// readFeed dials the partner once and stores every tick until the connection ends.
func readFeed(ctx context.Context, cfg feedConfig, store *rateStore) (wasConnected bool, err error) {
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dctx, cfg.URL, nil)
	if err != nil {
		return false, err
	}
	defer c.CloseNow()
	c.SetReadLimit(4096)
	if err := wsjson.Write(dctx, c, feed.Subscribe{Type: "subscribe", Pair: feed.Pair}); err != nil {
		return false, err
	}
	store.setConnected(true)
	cfg.Log.Printf("mitra connected: %s", cfg.URL)

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go keepAlive(ctx, c, cfg)
	for {
		var t feed.Tick
		if err := wsjson.Read(ctx, c, &t); err != nil {
			return true, err
		}
		if err := checkTick(t); err != nil {
			cfg.Log.Printf("mitra tick ignored: %v", err)
			continue
		}
		store.set(t)
	}
}

// keepAlive pings the partner and drops the connection when a pong is late.
func keepAlive(ctx context.Context, c *websocket.Conn, cfg feedConfig) {
	ticker := time.NewTicker(cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, cfg.PongTimeout)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					cfg.Log.Printf("mitra did not answer ping within %v", cfg.PongTimeout)
				}
				c.CloseNow()
				return
			}
		}
	}
}

// maxRate is Rp100.000 per RM at scale 4, more than 20 times the real rate. It keeps
// sen x rate in a quote far inside int64, even if the partner feed sends nonsense.
const maxRate = 1_000_000_000

// checkTick refuses a tick that is not a usable MYR/IDR rate.
func checkTick(t feed.Tick) error {
	switch {
	case t.Pair != feed.Pair || t.Scale != feed.Scale:
		return errors.New("wrong pair or scale")
	case t.MarketRate <= 0 || t.PartnerRate <= 0 || t.PartnerRate > t.MarketRate || t.MarketRate > maxRate:
		return errors.New("rate out of range")
	case t.At.IsZero():
		return errors.New("missing tick time")
	}
	if _, err := time.Parse("2006-01-02", t.BaseDate); err != nil {
		return errors.New("base date is not YYYY-MM-DD")
	}
	return nil
}
