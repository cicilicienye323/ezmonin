package mitra

import (
	"context"
	"log"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"ezmonin/internal/feed"
)

// Config sets the sources, clock, and timings of a Server.
type Config struct {
	FrankfurterURL  string
	Now             func() time.Time
	Rand            *rand.Rand
	TickInterval    time.Duration // how often a rate is sent
	RefreshInterval time.Duration // how often the daily rate is fetched again
	RetryBase       time.Duration // first wait after a failed fetch, doubled each time
	RetryMax        time.Duration
	MaxBaseAgeDays  int // a daily rate older than this is refused
	Log             *log.Logger
}

// Server streams the partner rate to subscribers.
type Server struct {
	cfg Config

	mu       sync.Mutex
	walk     *Walk  // nil until the first daily rate arrives
	baseDate string // date of the daily rate in walk
	subs     map[chan feed.Tick]struct{}
	stopped  bool
}

// NewServer returns a Server; call Run to start fetching and ticking.
func NewServer(cfg Config) *Server {
	return &Server{cfg: cfg, subs: map[chan feed.Tick]struct{}{}}
}

// Run fetches the daily rate and sends ticks until ctx ends,
// then closes every subscriber connection.
func (s *Server) Run(ctx context.Context) {
	go s.refresh(ctx)
	ticker := time.NewTicker(s.cfg.TickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			s.stopped = true
			for ch := range s.subs {
				close(ch)
			}
			s.subs = nil
			s.mu.Unlock()
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

// refresh gets the daily rate now and every RefreshInterval, retrying failures.
func (s *Server) refresh(ctx context.Context) {
	wait := s.cfg.RetryBase
	for {
		rate, date, err := fetchBase(ctx, s.cfg.FrankfurterURL, s.cfg.Now(), s.cfg.MaxBaseAgeDays)
		next := s.cfg.RefreshInterval
		if err != nil {
			s.cfg.Log.Printf("daily rate refused, retry in %v: %v", wait, err)
			next, wait = wait, min(wait*2, s.cfg.RetryMax)
		} else {
			s.cfg.Log.Printf("daily rate %d for %s", rate, date)
			wait = s.cfg.RetryBase
			s.mu.Lock()
			s.walk, s.baseDate = NewWalk(rate, s.cfg.Rand), date
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

// tick sends the next rate to every subscriber, unless the daily rate is
// missing or too old.
func (s *Server) tick() {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.walk == nil || !fresh(s.baseDate, now, s.cfg.MaxBaseAgeDays) {
		return
	}
	market := s.walk.Next()
	t := feed.Tick{
		Pair:        feed.Pair,
		Scale:       feed.Scale,
		MarketRate:  market,
		PartnerRate: PartnerRate(market),
		BaseDate:    s.baseDate,
		At:          now.In(myt),
	}
	for ch := range s.subs {
		select {
		case ch <- t:
		default: // a slow subscriber skips this tick
		}
	}
}

// ServeHTTP accepts a WebSocket subscriber. The first message must
// subscribe to MYR/IDR; after that the server only sends ticks.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1024)

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	var sub feed.Subscribe
	err = wsjson.Read(ctx, c, &sub)
	cancel()
	if err != nil || sub.Type != "subscribe" || sub.Pair != feed.Pair {
		c.Close(websocket.StatusPolicyViolation, "subscribe to "+feed.Pair+" first")
		return
	}

	ch := make(chan feed.Tick, 1)
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, ch) // no-op after Run has stopped and cleared subs
		s.mu.Unlock()
	}()

	ctx = c.CloseRead(r.Context()) // keeps answering pings
	for {
		select {
		case <-ctx.Done():
			return
		case t, ok := <-ch:
			if !ok {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := wsjson.Write(wctx, c, t)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
