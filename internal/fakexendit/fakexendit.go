// Package fakexendit imitates the small part of Xendit Payouts v2 that EZMonin uses:
// POST /v2/payouts with an Idempotency-key, GET /v2/payouts/{id}, and webhooks with the
// x-callback-token header. It is for local runs and tests only; it never moves real money.
//
// Payouts start ACCEPTED. Tests finish them with Complete. With AutoComplete set (cmd/fakexendit),
// a payout finishes by itself: FAILED for an account in FailAccounts, else SUCCEEDED; an account in
// ReverseAccounts is then REVERSED after the same wait again.
package fakexendit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"
)

// ChannelProperties is where the money goes.
type ChannelProperties struct {
	AccountNumber     string `json:"account_number"`
	AccountHolderName string `json:"account_holder_name"`
}

// Payout is the part of a Xendit payout the fake keeps.
type Payout struct {
	ID                string            `json:"id"`
	ReferenceID       string            `json:"reference_id"`
	ChannelCode       string            `json:"channel_code"`
	ChannelProperties ChannelProperties `json:"channel_properties"`
	Amount            json.Number       `json:"amount"`
	Currency          string            `json:"currency"`
	Description       string            `json:"description,omitempty"`
	Status            string            `json:"status"`
	FailureCode       string            `json:"failure_code,omitempty"`
	Created           time.Time         `json:"created"`
	IdempotencyKey    string            `json:"-"`
}

// Server is the fake. Key is the secret key it accepts as the Basic auth user name.
type Server struct {
	Key             string
	WebhookURL      string
	Token           string // sent as x-callback-token
	AutoComplete    time.Duration
	FailAccounts    map[string]string // account number -> failure_code
	ReverseAccounts map[string]bool   // account numbers whose payout succeeds, then is reversed

	mu       sync.Mutex
	payouts  map[string]*Payout
	byKey    map[string]*Payout
	failNext int
	refuse   string // error_code for the next create
	refuseAs int    // HTTP status of that answer
	created  int
	run      string
	client   *http.Client
}

func New(key, webhookURL, token string) *Server {
	return &Server{
		Key: key, WebhookURL: webhookURL, Token: token,
		payouts: map[string]*Payout{}, byKey: map[string]*Payout{},
		run:    fmt.Sprintf("%x", time.Now().UnixNano()%0xffffff),
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// FailNext makes the next n creates answer 503 without making a payout.
func (s *Server) FailNext(n int) { s.mu.Lock(); s.failNext = n; s.mu.Unlock() }

// RefuseNext makes the next create answer 400 with this error_code.
func (s *Server) RefuseNext(code string) { s.RefuseNextWith(http.StatusBadRequest, code) }

// RefuseNextWith makes the next create answer this HTTP status with this error_code.
func (s *Server) RefuseNextWith(status int, code string) {
	s.mu.Lock()
	s.refuse, s.refuseAs = code, status
	s.mu.Unlock()
}

// Payouts returns a copy of every payout made, in no order.
func (s *Server) Payouts() []Payout {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Payout, 0, len(s.payouts))
	for _, p := range s.payouts {
		out = append(out, *p)
	}
	return out
}

// Complete sets the final status of a payout, as Xendit does when the bank answers.
func (s *Server) Complete(id, status, failureCode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.payouts[id]; p != nil {
		p.Status, p.FailureCode = status, failureCode
	}
}

// Webhook sends the payout event to WebhookURL with the token, as Xendit does after Complete.
func (s *Server) Webhook(id, token string) (int, error) {
	s.mu.Lock()
	p := s.payouts[id]
	var body []byte
	if p != nil {
		event := "payout." + strings.ToLower(p.Status)
		body, _ = json.Marshal(map[string]any{"event": event, "created": time.Now().UTC(), "data": p})
	}
	s.mu.Unlock()
	if p == nil {
		return 0, fmt.Errorf("no payout %s", id)
	}
	req, _ := http.NewRequest("POST", s.WebhookURL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("x-callback-token", token)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, _, ok := r.BasicAuth()
	if !ok || user != s.Key {
		reply(w, http.StatusUnauthorized, map[string]string{"error_code": "INVALID_API_KEY", "message": "API key is invalid"})
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/v2/payouts":
		s.create(w, r)
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v2/payouts/"):
		s.mu.Lock()
		p := s.payouts[strings.TrimPrefix(r.URL.Path, "/v2/payouts/")]
		var copy Payout
		if p != nil {
			copy = *p
		}
		s.mu.Unlock()
		if p == nil {
			reply(w, http.StatusNotFound, map[string]string{"error_code": "DATA_NOT_FOUND", "message": "Payout not found"})
			return
		}
		reply(w, http.StatusOK, copy)
	default:
		reply(w, http.StatusNotFound, map[string]string{"error_code": "DATA_NOT_FOUND", "message": "Not found"})
	}
}

var channels = map[string]bool{"ID_BRI": true, "ID_DANA": true, "ID_GOPAY": true}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-key")
	var in Payout
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil || key == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error_code": "API_VALIDATION_ERROR", "message": "invalid body or missing Idempotency-key"})
		return
	}
	if in.ReferenceID == "" || !channels[in.ChannelCode] || in.ChannelProperties.AccountNumber == "" ||
		in.ChannelProperties.AccountHolderName == "" || in.Currency != "IDR" || strings.ContainsAny(in.Amount.String(), ".eE-") {
		reply(w, http.StatusBadRequest, map[string]string{"error_code": "API_VALIDATION_ERROR", "message": "invalid payout fields"})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failNext > 0 {
		s.failNext--
		reply(w, http.StatusServiceUnavailable, map[string]string{"error_code": "SERVER_ERROR", "message": "try again"})
		return
	}
	if code := s.refuse; code != "" {
		s.refuse = ""
		reply(w, s.refuseAs, map[string]string{"error_code": code, "message": "refused by the fake"})
		return
	}
	if old := s.byKey[key]; old != nil {
		same := old.ReferenceID == in.ReferenceID && old.ChannelCode == in.ChannelCode &&
			reflect.DeepEqual(old.ChannelProperties, in.ChannelProperties) && old.Amount == in.Amount && old.Currency == in.Currency
		if !same {
			reply(w, http.StatusConflict, map[string]string{"error_code": "DUPLICATE_ERROR", "message": "Idempotency-key used with another payout"})
			return
		}
		reply(w, http.StatusOK, *old)
		return
	}
	s.created++
	p := in
	p.ID = fmt.Sprintf("disb-fake-%s-%d", s.run, s.created)
	p.Status, p.Created, p.IdempotencyKey = "ACCEPTED", time.Now().UTC(), key
	s.payouts[p.ID], s.byKey[key] = &p, &p
	if s.AutoComplete > 0 {
		id, code := p.ID, s.FailAccounts[p.ChannelProperties.AccountNumber]
		reverse := s.ReverseAccounts[p.ChannelProperties.AccountNumber]
		time.AfterFunc(s.AutoComplete, func() {
			if code != "" {
				s.Complete(id, "FAILED", code)
			} else {
				s.Complete(id, "SUCCEEDED", "")
			}
			s.Webhook(id, s.Token)
			if reverse {
				time.AfterFunc(s.AutoComplete, func() {
					s.Complete(id, "REVERSED", "")
					s.Webhook(id, s.Token)
				})
			}
		})
	}
	reply(w, http.StatusOK, p)
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
