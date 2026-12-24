// Package fakestripe imitates the small part of Stripe that EZMonin uses, from the official docs:
// POST /v1/checkout/sessions with Idempotency-Key, a hosted payment page with the test buttons
// Authorize, Fail and Cancel, and signed webhooks (Stripe-Signature, scheme v1).
// It is for local runs and tests only; it never moves real money.
package fakestripe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"
)

// Session is the part of a Checkout Session the fake keeps.
type Session struct {
	ID                string `json:"id"`
	Object            string `json:"object"`
	URL               string `json:"url"`
	Mode              string `json:"mode"`
	Status            string `json:"status"`
	PaymentStatus     string `json:"payment_status"`
	AmountTotal       int64  `json:"amount_total"`
	Currency          string `json:"currency"`
	ClientReferenceID string `json:"client_reference_id"`
	SuccessURL        string `json:"success_url"`
	CancelURL         string `json:"cancel_url"`
	ExpiresAt         int64  `json:"expires_at"`
	Livemode          bool   `json:"livemode"`
	IdempotencyKey    string `json:"-"` // the key it was created with, for tests
	AdaptivePricing   string `json:"-"` // adaptive_pricing[enabled] as sent, for tests
}

// Server is the fake. Set WebhookURL and Secret before payments are made.
type Server struct {
	WebhookURL string
	Secret     string

	mu       sync.Mutex
	sessions map[string]*Session
	byKey    map[string]keyUse // Idempotency-Key -> what it made
	dropNext int
	failNext int
	created  int
	run      string // differs per start, so ids never repeat after a restart
	events   int
	client   *http.Client
}

func New(webhookURL, secret string) *Server {
	return &Server{
		WebhookURL: webhookURL, Secret: secret,
		sessions: map[string]*Session{}, byKey: map[string]keyUse{},
		client: &http.Client{Timeout: 10 * time.Second},
		run:    strconv.FormatInt(time.Now().UnixNano(), 36),
	}
}

// FailNext makes the next n session requests answer 500, like an outage.
func (s *Server) FailNext(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failNext = n
}

// DropNext makes the next n session requests create the session but answer 500, like a reply
// lost on the way back. A retry with the same Idempotency-Key and parameters gets that session.
func (s *Server) DropNext(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropNext = n
}

// keyUse is what an Idempotency-Key was first used for. Stripe refuses the key with other parameters.
type keyUse struct {
	session string
	params  string
}

// Created is how many sessions were really made; replays with the same key do not count.
func (s *Server) Created() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.created
}

// Session returns a copy of a session, or false.
func (s *Server) Session(id string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cs, ok := s.sessions[id]
	if !ok {
		return Session{}, false
	}
	return *cs, true
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch {
	case r.Method == http.MethodPost && path == "/v1/checkout/sessions":
		s.createSession(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/checkout/sessions/") && strings.HasSuffix(path, "/expire"):
		s.expireSession(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/v1/checkout/sessions/"), "/expire"))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/pay/"):
		s.page(w, strings.TrimPrefix(path, "/pay/"), "")
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/pay/"):
		id, action, _ := strings.Cut(strings.TrimPrefix(path, "/pay/"), "/")
		s.act(w, r, id, action)
	default:
		stripeError(w, http.StatusNotFound, "invalid_request_error", "Unrecognized request URL")
	}
}

func stripeError(w http.ResponseWriter, code int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": kind, "message": msg}})
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer sk_test_") {
		stripeError(w, http.StatusUnauthorized, "invalid_request_error", "Invalid API Key provided")
		return
	}
	if err := r.ParseForm(); err != nil {
		stripeError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failNext > 0 {
		s.failNext--
		stripeError(w, http.StatusInternalServerError, "api_error", "fake outage")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	params := r.PostForm.Encode() // sorted by name, so equal parameters give equal text
	if use, ok := s.byKey[key]; ok && key != "" {
		if use.params != params {
			stripeError(w, http.StatusBadRequest, "idempotency_error",
				"Keys for idempotent requests can only be used with the same parameters they were first used with.")
			return
		}
		writeJSON(w, s.sessions[use.session])
		return
	}
	f := r.PostForm
	amount, err := strconv.ParseInt(f.Get("line_items[0][price_data][unit_amount]"), 10, 64)
	qty, _ := strconv.ParseInt(f.Get("line_items[0][quantity]"), 10, 64)
	if err != nil || qty != 1 || f.Get("mode") != "payment" {
		stripeError(w, http.StatusBadRequest, "invalid_request_error", "the fake expects one line item, quantity 1, mode payment")
		return
	}
	expires, _ := strconv.ParseInt(f.Get("expires_at"), 10, 64)
	if expires != 0 && time.Until(time.Unix(expires, 0)) < 30*time.Minute {
		stripeError(w, http.StatusBadRequest, "invalid_request_error", "expires_at must be at least 30 minutes from now")
		return
	}
	s.created++
	id := fmt.Sprintf("cs_test_fake_%s_%d", s.run, s.created)
	cs := &Session{
		ID: id, Object: "checkout.session", URL: "http://" + r.Host + "/pay/" + id, Mode: "payment",
		Status: "open", PaymentStatus: "unpaid", AmountTotal: amount * qty,
		Currency: f.Get("line_items[0][price_data][currency]"), ClientReferenceID: f.Get("client_reference_id"),
		SuccessURL: f.Get("success_url"), CancelURL: f.Get("cancel_url"), ExpiresAt: expires, IdempotencyKey: key,
		AdaptivePricing: f.Get("adaptive_pricing[enabled]"),
	}
	s.sessions[id] = cs
	if key != "" {
		s.byKey[key] = keyUse{session: id, params: params}
	}
	if s.dropNext > 0 {
		s.dropNext--
		stripeError(w, http.StatusInternalServerError, "api_error", "fake lost reply")
		return
	}
	writeJSON(w, cs)
}

// expireSession is POST /v1/checkout/sessions/{id}/expire: only an open session can expire.
func (s *Server) expireSession(w http.ResponseWriter, r *http.Request, id string) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer sk_test_") {
		stripeError(w, http.StatusUnauthorized, "invalid_request_error", "Invalid API Key provided")
		return
	}
	if cs, ok := s.Session(id); !ok || cs.Status != "open" {
		stripeError(w, http.StatusBadRequest, "invalid_request_error", "Only Checkout Sessions with a status in [\"open\"] can be expired.")
		return
	}
	if err := s.Expire(id); err != nil {
		stripeError(w, http.StatusBadGateway, "api_error", err.Error())
		return
	}
	cs, _ := s.Session(id)
	writeJSON(w, cs)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

var pageTmpl = template.Must(template.New("pay").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>FPX test payment page (fake)</title>
<style>body{font-family:system-ui,sans-serif;max-width:420px;margin:40px auto;padding:0 16px;color:#1a1400}
button{display:block;width:100%;height:48px;margin:12px 0;border-radius:8px;border:1px solid #1a1400;font-size:16px;cursor:pointer}
.authorize{background:#1a1400;color:#fff}.note{color:#5c5a52;font-size:14px}.bad{color:#b91c1c}</style></head>
<body><h1>FPX test payment page</h1>
<p class="note">Fake Stripe for local EZMonin runs. No real money moves.</p>
<p>Pay <strong>{{.Amount}} {{.Currency}}</strong> to EZMonin</p>
{{if .Message}}<p class="bad" role="alert">{{.Message}}</p>{{end}}
{{if eq .Status "open"}}
<form method="post" action="/pay/{{.ID}}/authorize"><button class="authorize">Authorize Test Payment</button></form>
<form method="post" action="/pay/{{.ID}}/fail"><button>Fail Test Payment</button></form>
<form method="post" action="/pay/{{.ID}}/cancel"><button>Cancel and go back</button></form>
{{else}}<p>This session is {{.Status}}.</p>{{end}}
</body></html>`))

func (s *Server) page(w http.ResponseWriter, id, message string) {
	cs, ok := s.Session(id)
	if !ok {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pageTmpl.Execute(w, map[string]any{
		"ID": cs.ID, "Status": cs.Status, "Message": message, "Currency": strings.ToUpper(cs.Currency),
		"Amount": fmt.Sprintf("%d.%02d", cs.AmountTotal/100, cs.AmountTotal%100),
	})
}

func (s *Server) act(w http.ResponseWriter, r *http.Request, id, action string) {
	cs, ok := s.Session(id)
	if !ok || cs.Status != "open" {
		http.NotFound(w, r)
		return
	}
	switch action {
	case "authorize":
		if err := s.Complete(id); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		http.Redirect(w, r, strings.ReplaceAll(cs.SuccessURL, "{CHECKOUT_SESSION_ID}", id), http.StatusSeeOther)
	case "fail":
		// Like Stripe: the attempt fails, the session stays open, and the payer may try again.
		s.page(w, id, "Test payment failed. Choose a payment method again.")
	case "cancel":
		http.Redirect(w, r, cs.CancelURL, http.StatusSeeOther)
	default:
		http.NotFound(w, r)
	}
}

// Complete marks a session paid and sends checkout.session.completed.
func (s *Server) Complete(id string) error {
	return s.finish(id, "complete", "paid", stripe.EventTypeCheckoutSessionCompleted)
}

// Expire marks a session expired and sends checkout.session.expired.
func (s *Server) Expire(id string) error {
	return s.finish(id, "expired", "unpaid", stripe.EventTypeCheckoutSessionExpired)
}

func (s *Server) finish(id, status, payment string, event stripe.EventType) error {
	s.mu.Lock()
	cs, ok := s.sessions[id]
	if ok {
		cs.Status, cs.PaymentStatus = status, payment
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("no session %s", id)
	}
	_, err := s.Send(s.Event(event, id))
	return err
}

// Event builds the JSON of an event about the session as it is now.
func (s *Server) Event(t stripe.EventType, sessionID string) []byte {
	cs, _ := s.Session(sessionID)
	s.mu.Lock()
	s.events++
	n := s.events
	s.mu.Unlock()
	body, _ := json.Marshal(map[string]any{
		"id": fmt.Sprintf("evt_fake_%d", n), "object": "event", "api_version": stripe.APIVersion,
		"created": time.Now().Unix(), "type": t, "livemode": false, "pending_webhooks": 1,
		"data": map[string]any{"object": cs},
	})
	return body
}

// Sign returns a Stripe-Signature header for payload, made at the given time.
func (s *Server) Sign(payload []byte, at time.Time) string {
	return webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: s.Secret, Timestamp: at}).Header
}

// Send delivers a signed event to WebhookURL and returns the HTTP status.
func (s *Server) Send(payload []byte) (int, error) {
	return s.SendSigned(payload, s.Sign(payload, time.Now()))
}

// SendSigned delivers payload with any signature header, for tests of forged webhooks.
func (s *Server) SendSigned(payload []byte, signature string) (int, error) {
	req, err := http.NewRequest(http.MethodPost, s.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if signature != "" {
		req.Header.Set("Stripe-Signature", signature)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("webhook answered %d", res.StatusCode)
	}
	return res.StatusCode, nil
}
