package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stripe/stripe-go/v87"

	"ezmonin/internal/fakestripe"
)

const testWebhookSecret = "whsec_test_ezmonin"

type topupEnv struct {
	siti   *apiClient
	db     *pgxpool.Pool
	stripe *fakestripe.Server
	base   string
	topups *topupServer
}

// startTopupAPI runs the API against a fake Stripe, with Siti signed up and RM0.00 in her wallet.
func startTopupAPI(t *testing.T) topupEnv {
	t.Helper()
	db := testDB(t)
	fake := fakestripe.New("", testWebhookSecret)
	stripeSrv := httptest.NewServer(fake)
	t.Cleanup(stripeSrv.Close)

	auth := &authServer{db: db, now: time.Now, iterations: 1000}
	topups := &topupServer{
		db: db, auth: auth, now: time.Now,
		stripe:        newStripeClient("sk_test_fake", stripeSrv.URL, 0),
		webhookSecret: testWebhookSecret,
		publicURL:     "http://127.0.0.1:5181",
	}
	api := httptest.NewServer(newMux(fakeDB{}, nil, auth, topups, nil))
	t.Cleanup(api.Close)
	fake.WebhookURL = api.URL + "/api/stripe/webhook"

	siti := newClient(t, api.URL)
	siti.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	return topupEnv{siti: siti, db: db, stripe: fake, base: api.URL, topups: topups}
}

func topupBody(amount any, key string) map[string]any {
	return map[string]any{"amount": amount, "key": key}
}

func (e topupEnv) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e topupEnv) balance(t *testing.T, c *apiClient) float64 {
	t.Helper()
	r := c.do("GET", "/api/wallet", nil)
	if r.status != http.StatusOK {
		t.Fatalf("wallet: %d %v", r.status, r.body)
	}
	return r.body["balance"].(float64)
}

// sessionOf returns the Stripe session id stored for a top-up.
func (e topupEnv) sessionOf(t *testing.T, topupID float64) string {
	t.Helper()
	var id string
	if err := e.db.QueryRow(context.Background(), "SELECT stripe_session_id FROM topups WHERE id = $1", int64(topupID)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// AC-1
func TestTopupStartsCheckout(t *testing.T) {
	e := startTopupAPI(t)
	r := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	if r.status != http.StatusCreated || r.body["status"] != "pending" || r.body["amount"] != float64(5000) {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	url, _ := r.body["checkout_url"].(string)
	if !strings.Contains(url, "/pay/cs_test_fake_") {
		t.Fatalf("checkout_url %q", url)
	}
	cs, ok := e.stripe.Session(e.sessionOf(t, r.body["id"].(float64)))
	if !ok || cs.AmountTotal != 5000 || cs.Currency != "myr" || cs.ClientReferenceID != fmt.Sprintf("%v-k-00000001", r.body["id"]) ||
		cs.IdempotencyKey != fmt.Sprintf("topup-%v-k-00000001", r.body["id"]) {
		t.Fatalf("stripe session %+v", cs)
	}
	if cs.SuccessURL != fmt.Sprintf("http://127.0.0.1:5181/topup/%v", r.body["id"]) || !strings.HasPrefix(cs.CancelURL, "http://127.0.0.1:5181/topup") {
		t.Fatalf("return urls %q %q", cs.SuccessURL, cs.CancelURL)
	}
	if b := e.balance(t, e.siti); b != 0 {
		t.Fatalf("balance %v before any webhook", b)
	}
}

// The real sandbox showed the page in Rupiah to a browser in Indonesia, and then FPX was gone.
// The wallet is in Ringgit, so Checkout must not offer another currency.
func TestTopupCheckoutStaysInRinggit(t *testing.T) {
	e := startTopupAPI(t)
	r := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	cs, _ := e.stripe.Session(e.sessionOf(t, r.body["id"].(float64)))
	if cs.AdaptivePricing != "false" {
		t.Fatalf("adaptive_pricing[enabled] = %q, want false", cs.AdaptivePricing)
	}
}

// AC-2
func TestTopupRefusesAmountsOutsideLimits(t *testing.T) {
	e := startTopupAPI(t)
	for i, amount := range []any{999, 500001, 0, -5000, 50.5, 5000.5, "5000", "5e3"} {
		r := e.siti.do("POST", "/api/topups", topupBody(amount, fmt.Sprintf("k-bad-%05d", i)))
		if r.status != http.StatusBadRequest || r.body["error"] != "invalid_amount" {
			t.Errorf("amount %v: %d %v", amount, r.status, r.body)
		}
	}
	for _, amount := range []int{1000, 500000} {
		if r := e.siti.do("POST", "/api/topups", topupBody(amount, fmt.Sprintf("k-edge-%06d", amount))); r.status != http.StatusCreated {
			t.Errorf("amount %d at the limit: %d %v", amount, r.status, r.body)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM topups"); n != 2 {
		t.Fatalf("%d top-ups, want 2", n)
	}
	if n := e.stripe.Created(); n != 2 {
		t.Fatalf("%d stripe sessions, want 2", n)
	}
	if r := e.siti.do("POST", "/api/topups", topupBody(5000, "short")); r.status != http.StatusBadRequest || r.body["error"] != "invalid_key" {
		t.Fatalf("short key: %d %v", r.status, r.body)
	}
}

// AC-3
func TestSameTopupKeyMakesOneTopup(t *testing.T) {
	e := startTopupAPI(t)
	e.stripe.FailNext(100)
	r := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	if r.status != http.StatusBadGateway || r.body["error"] != "gateway_unavailable" {
		t.Fatalf("stripe down: %d %v", r.status, r.body)
	}
	e.stripe.FailNext(0)

	first := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	again := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	if first.status != http.StatusOK || again.status != http.StatusOK {
		t.Fatalf("retries after outage: %d %d, want 200 200", first.status, again.status)
	}
	if first.body["id"] != again.body["id"] || first.body["checkout_url"] != again.body["checkout_url"] {
		t.Fatalf("two answers differ: %v %v", first.body, again.body)
	}
	if n := e.count(t, "SELECT count(*) FROM topups"); n != 1 {
		t.Fatalf("%d top-ups, want 1", n)
	}
	if n := e.stripe.Created(); n != 1 {
		t.Fatalf("%d stripe sessions, want 1", n)
	}
	if r := e.siti.do("POST", "/api/topups", topupBody(7000, "k-00000001")); r.status != http.StatusConflict || r.body["error"] != "key_reused" {
		t.Fatalf("same key, other amount: %d %v", r.status, r.body)
	}
}

func (e topupEnv) start(t *testing.T, c *apiClient, amount int, key string) (float64, string) {
	t.Helper()
	r := c.do("POST", "/api/topups", topupBody(amount, key))
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	id := r.body["id"].(float64)
	return id, e.sessionOf(t, id)
}

// AC-4, money test: the same webhook many times, some at once, credits once.
func TestPaidWebhookCreditsOnce(t *testing.T) {
	e := startTopupAPI(t)
	id, session := e.start(t, e.siti, 5000, "k-00000001")
	if err := e.stripe.Complete(session); err != nil {
		t.Fatal(err)
	}
	payload := e.stripe.Event(stripe.EventTypeCheckoutSessionCompleted, session)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.stripe.Send(payload); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := e.stripe.Send(e.stripe.Event(stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded, session)); err != nil {
		t.Fatal(err)
	}

	if b := e.balance(t, e.siti); b != 5000 {
		t.Fatalf("wallet %v, want 5000", b)
	}
	if r := e.siti.do("GET", fmt.Sprintf("/api/topups/%v", id), nil); r.body["status"] != "paid" {
		t.Fatalf("status %v", r.body)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'topup'"); n != 1 {
		t.Fatalf("%d topup transactions, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM (SELECT currency FROM ledger_entries GROUP BY currency HAVING sum(amount) <> 0) x"); n != 0 {
		t.Fatalf("%d currencies whose entries do not sum to zero", n)
	}
}

// AC-5: coming back from Stripe proves nothing; only the webhook does.
func TestReturnFromStripeDoesNotCredit(t *testing.T) {
	e := startTopupAPI(t)
	id, session := e.start(t, e.siti, 5000, "k-00000001")
	path := fmt.Sprintf("/api/topups/%v", id)
	if r := e.siti.do("GET", path, nil); r.status != http.StatusOK || r.body["status"] != "pending" || r.body["amount"] != float64(5000) {
		t.Fatalf("before webhook: %d %v", r.status, r.body)
	}
	if b := e.balance(t, e.siti); b != 0 {
		t.Fatalf("wallet %v before webhook", b)
	}
	e.stripe.Complete(session)
	if r := e.siti.do("GET", path, nil); r.body["status"] != "paid" {
		t.Fatalf("after webhook: %v", r.body)
	}
}

// paidEvent is a checkout.session.completed event that says paid, with edits applied, for a session
// the fake has not completed. Tests use it to send what Stripe could say without moving the fake.
func (e topupEnv) paidEvent(session string, edits ...string) []byte {
	edits = append([]string{`"payment_status":"unpaid"`, `"payment_status":"paid"`}, edits...)
	return []byte(strings.NewReplacer(edits...).Replace(string(e.stripe.Event(stripe.EventTypeCheckoutSessionCompleted, session))))
}

func (e topupEnv) status(t *testing.T, id float64) any {
	t.Helper()
	return e.siti.do("GET", fmt.Sprintf("/api/topups/%v", id), nil).body["status"]
}

// AC-6
func TestForgedWebhooksAreRefused(t *testing.T) {
	e := startTopupAPI(t)
	id, session := e.start(t, e.siti, 5000, "k-00000001")
	payload := e.paidEvent(session)
	other := fakestripe.New(e.stripe.WebhookURL, "whsec_someone_else")
	tampered := []byte(strings.Replace(string(payload), `"amount_total":5000`, `"amount_total":500000`, 1))
	cases := []struct {
		name string
		body []byte
		sig  string
	}{
		{"no signature", payload, ""},
		{"other secret", payload, other.Sign(payload, time.Now())},
		{"timestamp 6 minutes old", payload, e.stripe.Sign(payload, time.Now().Add(-6*time.Minute))},
		{"body changed after signing", tampered, e.stripe.Sign(payload, time.Now())},
	}
	for _, c := range cases {
		code, _ := e.stripe.SendSigned(c.body, c.sig)
		if code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", c.name, code)
		}
	}
	if s := e.status(t, id); s != "pending" {
		t.Fatalf("status %v, want pending", s)
	}
	if b := e.balance(t, e.siti); b != 0 {
		t.Fatalf("wallet %v after forged events", b)
	}
}

// AC-7
func TestFailedExpiredAndMismatchedDoNotCredit(t *testing.T) {
	e := startTopupAPI(t)
	failedID, failed := e.start(t, e.siti, 5000, "k-00000001")
	expiredID, expired := e.start(t, e.siti, 2000, "k-00000002")
	oddID, odd := e.start(t, e.siti, 3000, "k-00000003")

	send := func(name string, payload []byte) {
		t.Helper()
		// 200 even when nothing is credited, so Stripe stops sending it.
		if code, err := e.stripe.Send(payload); code != http.StatusOK {
			t.Fatalf("%s: %d %v", name, code, err)
		}
	}
	send("failed", e.stripe.Event(stripe.EventTypeCheckoutSessionAsyncPaymentFailed, failed))
	if err := e.stripe.Expire(expired); err != nil {
		t.Fatal(err)
	}
	send("paid after expired", e.paidEvent(expired, `"status":"expired"`, `"status":"complete"`))
	send("paid after failed", e.paidEvent(failed))
	send("completed, payment still unpaid", e.stripe.Event(stripe.EventTypeCheckoutSessionCompleted, odd))
	send("other amount",e.paidEvent(odd, `"amount_total":3000`, `"amount_total":300000`))
	send("other currency", e.paidEvent(odd, `"currency":"myr"`, `"currency":"usd"`))

	for id, want := range map[float64]string{failedID: "failed", expiredID: "expired", oddID: "pending"} {
		if s := e.status(t, id); s != want {
			t.Errorf("top-up %v: %v, want %s", id, s, want)
		}
	}
	if b := e.balance(t, e.siti); b != 0 {
		t.Fatalf("wallet %v, want 0", b)
	}
	if n := e.count(t, "SELECT count(*) FROM ledger_transactions WHERE kind = 'topup'"); n != 0 {
		t.Fatalf("%d topup transactions, want 0", n)
	}
}

// AC-8
func TestTopupsOnlyForTheirOwner(t *testing.T) {
	e := startTopupAPI(t)
	ahmad := newClient(t, e.base)
	ahmad.do("POST", "/api/signup", signup("Ahmad Fauzi", "11-1234 5678", "482915"))
	ahmadID, _ := e.start(t, ahmad, 5000, "k-ahmad-001")
	if r := e.siti.do("GET", fmt.Sprintf("/api/topups/%v", ahmadID), nil); r.status != http.StatusNotFound {
		t.Fatalf("siti reads ahmad's top-up: %d %v", r.status, r.body)
	}
	if r := e.siti.do("GET", "/api/topups/abc", nil); r.status != http.StatusNotFound {
		t.Fatalf("bad id: %d", r.status)
	}
	anon := newClient(t, e.base)
	if r := anon.do("POST", "/api/topups", topupBody(5000, "k-anon-0001")); r.status != http.StatusUnauthorized {
		t.Fatalf("no session create: %d", r.status)
	}
	if r := anon.do("GET", fmt.Sprintf("/api/topups/%v", ahmadID), nil); r.status != http.StatusUnauthorized {
		t.Fatalf("no session read: %d", r.status)
	}
}

// Without Stripe keys the API still runs, and top-up says so.
func TestTopupWithoutStripeKeys(t *testing.T) {
	db := testDB(t)
	auth := &authServer{db: db, now: time.Now, iterations: 1000}
	api := httptest.NewServer(newMux(fakeDB{}, nil, auth, &topupServer{db: db, auth: auth, now: time.Now}, nil))
	t.Cleanup(api.Close)
	c := newClient(t, api.URL)
	c.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	if r := c.do("POST", "/api/topups", topupBody(5000, "k-00000001")); r.status != http.StatusServiceUnavailable || r.body["error"] != "topup_unavailable" {
		t.Fatalf("no keys: %d %v", r.status, r.body)
	}
}

// AC-3: Stripe made the session but its reply was lost. A retry seconds later must send the
// same parameters with the same Idempotency-Key, or Stripe refuses it for 24 hours.
func TestTopupRetryAfterLostReply(t *testing.T) {
	e := startTopupAPI(t)
	clk := frozenClock(time.Now())
	e.topups.now = clk.Now
	e.stripe.DropNext(1)
	if r := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001")); r.status != http.StatusBadGateway {
		t.Fatalf("lost reply: %d %v", r.status, r.body)
	}
	clk.Set(clk.Now().Add(5 * time.Second))
	r := e.siti.do("POST", "/api/topups", topupBody(5000, "k-00000001"))
	if r.status != http.StatusOK || !strings.Contains(fmt.Sprint(r.body["checkout_url"]), "/pay/cs_test_fake_") {
		t.Fatalf("retry: %d %v", r.status, r.body)
	}
	if n := e.stripe.Created(); n != 1 {
		t.Fatalf("%d stripe sessions, want 1", n)
	}
}

// If saving the session id failed, the paid event still finds its top-up through
// client_reference_id "<id>-<browser key>"; the id alone, as after a database reset, is not enough.
func TestPaidEventFindsTopupByReference(t *testing.T) {
	e := startTopupAPI(t)
	id, session := e.start(t, e.siti, 5000, "k-00000001")
	if _, err := e.db.Exec(context.Background(), "UPDATE topups SET stripe_session_id = NULL"); err != nil {
		t.Fatal(err)
	}
	ref := fmt.Sprintf(`"client_reference_id":"%v-k-00000001"`, id)
	other := e.paidEvent(session, ref, fmt.Sprintf(`"client_reference_id":"%v-k-otherkey1"`, id))
	if code, err := e.stripe.Send(other); code != http.StatusOK {
		t.Fatalf("other key: %d %v", code, err)
	}
	if b := e.balance(t, e.siti); b != 0 {
		t.Fatalf("wallet %v after an event with another browser key", b)
	}
	if code, err := e.stripe.Send(e.paidEvent(session)); code != http.StatusOK {
		t.Fatalf("own reference: %d %v", code, err)
	}
	if b := e.balance(t, e.siti); b != 5000 {
		t.Fatalf("wallet %v, want 5000", b)
	}
	if saved := e.sessionOf(t, id); saved != session {
		t.Fatalf("session id %q not saved on credit, want %q", saved, session)
	}
}

// Settings that could move real money, or trust the fake secret written in this repo, stop the API.
func TestStripeSettingsThatStopTheAPI(t *testing.T) {
	cases := []struct {
		key, secret, base string
		ok                bool
	}{
		{"", "", "", true},
		{"sk_test_abc", "whsec_real", "", true},
		{"rk_test_abc", "whsec_real", "", true},
		{"sk_test_fake", "whsec_fake_local", "http://127.0.0.1:8092", true},
		{"sk_test_fake", "whsec_fake_local", "http://localhost:8092", true},
		{"sk_live_abc", "whsec_real", "", false},
		{"rk_live_abc", "whsec_real", "", false},
		{"sk_test_abc", "whsec_fake_local", "", false},
		{"sk_test_abc", "whsec_fake_local", "https://api.stripe.com", false},
		{"sk_test_abc", "whsec_fake_local", "http://127.0.0.1.evil.example:8092", false},
	}
	for _, c := range cases {
		if err := stripeSettingsError(c.key, c.secret, c.base); (err == nil) != c.ok {
			t.Errorf("key %q secret %q base %q: error %v, want ok=%v", c.key, c.secret, c.base, err, c.ok)
		}
	}
}
