package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"

	"ezmonin/internal/ledger"
)

const (
	minTopup        = 1000   // sen, RM10.00
	maxTopup        = 500000 // sen, RM5,000.00
	maxWebhookBytes = 64 << 10
)

var topupKey = regexp.MustCompile(`^[A-Za-z0-9-]{8,100}$`)

// topupServer starts Stripe Checkout payments and credits wallets from Stripe's signed webhooks.
type topupServer struct {
	db            *pgxpool.Pool
	auth          *authServer
	now           func() time.Time
	stripe        *stripe.Client // nil when STRIPE_SECRET_KEY is not set
	webhookSecret string
	publicURL     string // where Stripe sends the browser back, without a trailing slash
}

// newStripeClient talks to base, or to the real Stripe when base is empty. Without a key it is nil.
func newStripeClient(key, base string, retries int64) *stripe.Client {
	if key == "" {
		return nil
	}
	cfg := &stripe.BackendConfig{
		HTTPClient:        &http.Client{Timeout: 20 * time.Second},
		MaxNetworkRetries: stripe.Int64(retries),
	}
	if base != "" {
		cfg.URL = stripe.String(base)
	}
	return stripe.NewClient(key, stripe.WithBackends(stripe.NewBackendsWithConfig(cfg)))
}

// stripeSettingsError refuses settings that could move real money, or that trust the fake
// webhook secret anyone can read in this repo outside a local run against cmd/fakestripe.
func stripeSettingsError(key, webhookSecret, apiBase string) error {
	if key != "" && !strings.HasPrefix(key, "sk_test_") && !strings.HasPrefix(key, "rk_test_") {
		return errors.New("STRIPE_SECRET_KEY must be a test-mode key (sk_test_ or rk_test_)")
	}
	if strings.HasPrefix(webhookSecret, "whsec_fake") {
		u, err := url.Parse(apiBase)
		if err != nil || apiBase == "" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
			return errors.New("the fake STRIPE_WEBHOOK_SECRET is only allowed with STRIPE_API_BASE on 127.0.0.1 (cmd/fakestripe)")
		}
	}
	return nil
}

func (s *topupServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/topups", jsonOnly(s.create))
	mux.HandleFunc("GET /api/topups/{id}", s.get)
	mux.HandleFunc("POST /api/stripe/webhook", s.webhook)
}

type topupView struct {
	ID          int64  `json:"id"`
	Amount      int64  `json:"amount"`
	Status      string `json:"status"`
	CheckoutURL string `json:"checkout_url,omitempty"`
}

// create makes one top-up per browser key. A retry with the same key, also after Stripe failed,
// returns the same top-up and asks Stripe with the same Idempotency-Key, so one session exists.
func (s *topupServer) create(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct {
		Amount json.RawMessage `json:"amount"`
		Key    string          `json:"key"`
	}
	if !decode(w, r, &in) {
		return
	}
	// Only a plain JSON integer: "5000", 50.5 and 5e3 are refused.
	amount, err := strconv.ParseInt(string(in.Amount), 10, 64)
	if err != nil || amount < minTopup || amount > maxTopup {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_amount"})
		return
	}
	if !topupKey.MatchString(in.Key) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_key"})
		return
	}
	if s.stripe == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "topup_unavailable"})
		return
	}

	t := topupView{Amount: amount, Status: "pending"}
	code := http.StatusCreated
	err = s.db.QueryRow(r.Context(), `INSERT INTO topups (sender_id, amount, request_key) VALUES ($1, $2, $3)
		ON CONFLICT (sender_id, request_key) DO NOTHING RETURNING id`, who.id, amount, in.Key).Scan(&t.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		code = http.StatusOK
		var url *string
		err = s.db.QueryRow(r.Context(), `SELECT id, amount, status, checkout_url FROM topups
			WHERE sender_id = $1 AND request_key = $2`, who.id, in.Key).Scan(&t.ID, &t.Amount, &t.Status, &url)
		if err == nil && t.Amount != amount {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "key_reused"})
			return
		}
		if url != nil {
			t.CheckoutURL = *url
		}
	}
	if err != nil {
		serverError(w, "create topup", err)
		return
	}
	if t.CheckoutURL == "" {
		cs, err := s.checkout(r.Context(), t, in.Key)
		if err != nil {
			log.Printf("stripe checkout for topup %d: %v", t.ID, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gateway_unavailable"})
			return
		}
		if _, err := s.db.Exec(r.Context(), `UPDATE topups SET stripe_session_id = $2, checkout_url = $3, updated_at = now()
			WHERE id = $1 AND stripe_session_id IS NULL`, t.ID, cs.ID, cs.URL); err != nil {
			serverError(w, "save checkout session", err)
			return
		}
		t.CheckoutURL = cs.URL
	}
	writeJSON(w, code, t)
}

// checkout asks Stripe for the session of top-up t. Every retry must send exactly the same
// parameters, because Stripe refuses an Idempotency-Key reused with other ones; so nothing here
// depends on the time, and the session keeps Stripe's default life of 24 hours.
// ref adds the browser key to the id, so an id used again after a local database reset never
// matches a session or event from before it.
func (s *topupServer) checkout(ctx context.Context, t topupView, key string) (*stripe.CheckoutSession, error) {
	id := strconv.FormatInt(t.ID, 10)
	ref := topupRef(t.ID, key)
	params := &stripe.CheckoutSessionCreateParams{
		Mode: stripe.String(string(stripe.CheckoutSessionModePayment)),
		LineItems: []*stripe.CheckoutSessionCreateLineItemParams{{
			PriceData: &stripe.CheckoutSessionCreateLineItemPriceDataParams{
				Currency:    stripe.String("myr"),
				UnitAmount:  stripe.Int64(t.Amount),
				ProductData: &stripe.CheckoutSessionCreateLineItemPriceDataProductDataParams{Name: stripe.String("EZMonin wallet top-up")},
			},
			Quantity: stripe.Int64(1),
		}},
		ClientReferenceID: stripe.String(ref),
		SuccessURL:        stripe.String(s.publicURL + "/topup/" + id),
		CancelURL:         stripe.String(s.publicURL + "/topup?batal=1"),
		// The wallet is in Ringgit. Adaptive Pricing showed Rupiah to a browser in Indonesia and hid FPX.
		AdaptivePricing: &stripe.CheckoutSessionCreateAdaptivePricingParams{Enabled: stripe.Bool(false)},
	}
	params.SetIdempotencyKey("topup-" + ref)
	return s.stripe.V1CheckoutSessions.Create(ctx, params)
}

// topupRef is "<id>-<browser key>", sent to Stripe as client_reference_id.
func topupRef(id int64, key string) string {
	return strconv.FormatInt(id, 10) + "-" + key
}

// get shows one of the signed-in Pengirim's own top-ups. Another person's id is 404, like a missing one.
func (s *topupServer) get(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	t := topupView{ID: id}
	err = s.db.QueryRow(r.Context(), "SELECT amount, status FROM topups WHERE id = $1 AND sender_id = $2", id, who.id).
		Scan(&t.Amount, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if err != nil {
		serverError(w, "get topup", err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// webhook trusts only events signed with STRIPE_WEBHOOK_SECRET in the last 5 minutes. It answers
// 500 when it could not finish, so Stripe sends the event again; everything else is 200.
func (s *topupServer) webhook(w http.ResponseWriter, r *http.Request) {
	if s.webhookSecret == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "topup_unavailable"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	// The events read here keep the same fields in every API version, so a newer `stripe listen` is fine.
	event, err := webhook.ConstructEventWithOptions(body, r.Header.Get("Stripe-Signature"), s.webhookSecret,
		webhook.ConstructEventOptions{IgnoreAPIVersionMismatch: true})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_signature"})
		return
	}
	var cs stripe.CheckoutSession
	switch event.Type {
	case stripe.EventTypeCheckoutSessionCompleted, stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded,
		stripe.EventTypeCheckoutSessionAsyncPaymentFailed, stripe.EventTypeCheckoutSessionExpired:
		if err := json.Unmarshal(event.Data.Raw, &cs); err != nil {
			log.Printf("stripe event %s: %v", event.ID, err)
			w.WriteHeader(http.StatusOK)
			return
		}
	default:
		w.WriteHeader(http.StatusOK)
		return
	}
	switch event.Type {
	case stripe.EventTypeCheckoutSessionAsyncPaymentFailed:
		err = s.close(r.Context(), cs.ID, "failed")
	case stripe.EventTypeCheckoutSessionExpired:
		err = s.close(r.Context(), cs.ID, "expired")
	default:
		if cs.PaymentStatus == stripe.CheckoutSessionPaymentStatusPaid {
			err = s.credit(r.Context(), event.ID, &cs)
		}
	}
	if err != nil {
		log.Printf("stripe event %s for %s: %v", event.ID, cs.ID, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// close ends a pending top-up without money. A top-up that is no longer pending stays as it is.
func (s *topupServer) close(ctx context.Context, sessionID, status string) error {
	_, err := s.db.Exec(ctx, `UPDATE topups SET status = $2, updated_at = now()
		WHERE stripe_session_id = $1 AND status = 'pending'`, sessionID, status)
	return err
}

// credit moves the paid amount into the wallet once. The row lock makes events that arrive
// together wait, and the ledger key topup-<id> refuses a second posting even without it.
func (s *topupServer) credit(ctx context.Context, eventID string, cs *stripe.CheckoutSession) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, senderID, amount int64
	var status string
	// The session id is saved after Stripe answers. If that save failed, client_reference_id
	// ("<id>-<browser key>") still names the top-up, and only a top-up without a session matches it.
	refID, refKey, _ := strings.Cut(cs.ClientReferenceID, "-")
	refN, _ := strconv.ParseInt(refID, 10, 64)
	err = tx.QueryRow(ctx, `SELECT id, sender_id, amount, status FROM topups
		WHERE stripe_session_id = $1 OR (stripe_session_id IS NULL AND id = $2 AND request_key = $3) FOR UPDATE`,
		cs.ID, refN, refKey).
		Scan(&id, &senderID, &amount, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		log.Printf("stripe event %s: no top-up for session %s, ignored", eventID, cs.ID)
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case status == "paid":
		return nil
	case status != "pending":
		log.Printf("stripe event %s: top-up %d is %s, paid event not credited", eventID, id, status)
		return nil
	case cs.AmountTotal != amount || cs.Currency != "myr":
		log.Printf("stripe event %s: top-up %d is %d myr but Stripe says %d %s, not credited", eventID, id, amount, cs.AmountTotal, cs.Currency)
		return nil
	}
	wallet, _, err := ledger.Wallet(ctx, tx, senderID)
	if err != nil {
		return err
	}
	cash, err := ledger.SystemAccount(ctx, tx, "cash_stripe_myr")
	if err != nil {
		return err
	}
	res, err := ledger.Post(ctx, tx, ledger.Posting{
		Key:  fmt.Sprintf("topup-%d", id),
		Kind: "topup",
		Lines: []ledger.Line{
			{AccountID: cash, Amount: -amount},
			{AccountID: wallet, Amount: amount},
		},
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE topups SET status = 'paid', ledger_transaction_id = $2, stripe_session_id = $3,
		updated_at = now() WHERE id = $1`, id, res.TxID, cs.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
