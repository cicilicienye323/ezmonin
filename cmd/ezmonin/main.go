// Command ezmonin serves the EZMonin remittance API. "ezmonin create-operator -email <email> -name <name>"
// creates an Operator account instead and prints its password once.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/account"
	migrations "ezmonin/internal/db"
)

// pinger is the slice of *pgxpool.Pool the health check needs.
type pinger interface {
	Ping(ctx context.Context) error
}

func newMux(db pinger, rates *rateStore, auth *authServer, topups *topupServer, transfers *transferServer) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		status, code := "ok", http.StatusOK
		if err := db.Ping(ctx); err != nil {
			status, code = "database unreachable", http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"status": status})
	})
	mux.Handle("GET /api/rate", rates)
	if auth != nil {
		auth.routes(mux)
	}
	if transfers != nil {
		transfers.routes(mux)
	}
	if topups != nil {
		topups.routes(mux)
	}
	return mux
}

// loadDotEnv sets variables from ./.env that are not already in the environment.
func loadDotEnv() {
	data, err := os.ReadFile(".env")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		if _, set := os.LookupEnv(key); !set {
			os.Setenv(key, value)
		}
	}
}

// openDB migrates as the owner in dsn, then opens the pool that serves requests as the API role,
// which owns no table.
func openDB(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	ownerCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	owner, err := pgxpool.NewWithConfig(ctx, ownerCfg)
	if err != nil {
		return nil, err
	}
	defer owner.Close()
	if err := migrations.Migrate(ctx, owner); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	appCfg, err := migrations.AppConfig(ctx, owner, ownerCfg)
	if err != nil {
		return nil, fmt.Errorf("api role: %w", err)
	}
	return pgxpool.NewWithConfig(ctx, appCfg)
}

func main() {
	loadDotEnv()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is not set, copy .env.example to .env")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8091"
	}
	mitraURL := os.Getenv("MITRA_URL")
	if mitraURL == "" {
		mitraURL = "ws://127.0.0.1:8090/feed"
	}

	db, err := openDB(context.Background(), dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if len(os.Args) > 1 && os.Args[1] == "create-operator" {
		if err := createOperator(context.Background(), db, account.DefaultIterations, os.Args[2:], os.Stdout); err != nil {
			db.Close()
			log.Fatalf("create-operator: %v", err)
		}
		return
	}
	proxies, err := parseProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		db.Close()
		log.Fatal(err)
	}
	auth := &authServer{db: db, now: time.Now, iterations: account.DefaultIterations, proxies: proxies}
	// EZMonin only ever moves test money.
	if err := stripeSettingsError(os.Getenv("STRIPE_SECRET_KEY"), os.Getenv("STRIPE_WEBHOOK_SECRET"), os.Getenv("STRIPE_API_BASE")); err != nil {
		db.Close()
		log.Fatal(err)
	}
	publicURL := strings.TrimSuffix(os.Getenv("PUBLIC_URL"), "/")
	if publicURL == "" {
		publicURL = "http://127.0.0.1:5181"
	}
	topups := &topupServer{
		db: db, auth: auth, now: time.Now,
		stripe:        newStripeClient(os.Getenv("STRIPE_SECRET_KEY"), os.Getenv("STRIPE_API_BASE"), 2),
		webhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
		publicURL:     publicURL,
	}
	if topups.stripe == nil || topups.webhookSecret == "" {
		log.Print("STRIPE_SECRET_KEY or STRIPE_WEBHOOK_SECRET is not set, top-up is off")
	}

	if err := xenditSettingsError(os.Getenv("XENDIT_SECRET_KEY"), os.Getenv("XENDIT_CALLBACK_TOKEN"), os.Getenv("XENDIT_API_BASE")); err != nil {
		db.Close()
		log.Fatal(err)
	}
	payouts := &payoutServer{db: db, xendit: newXenditClient(os.Getenv("XENDIT_SECRET_KEY"), os.Getenv("XENDIT_API_BASE")),
		token: os.Getenv("XENDIT_CALLBACK_TOKEN")}
	if payouts.xendit == nil {
		log.Print("XENDIT_SECRET_KEY is not set, payouts are off: transfers stay held")
	}
	go payouts.run(context.Background())

	rates := newRateStore(time.Now)
	go runFeed(context.Background(), feedConfig{
		URL:          mitraURL,
		BackoffBase:  time.Second,
		BackoffMax:   30 * time.Second,
		PingInterval: 5 * time.Second,
		PongTimeout:  5 * time.Second,
		Log:          log.Default(),
	}, rates)

	go recordRates(context.Background(), db, rates)
	stocks := &stockServer{db: db, auth: auth, rates: rates, now: time.Now}
	go stocks.run(context.Background())

	log.Printf("ezmonin api listening on :%s", port)
	mux := newMux(db, rates, auth, topups, &transferServer{db: db, auth: auth, rates: rates, now: time.Now})
	payouts.routes(mux)
	(&officeServer{db: db, auth: auth, now: time.Now}).routes(mux)
	stocks.routes(mux)
	log.Fatal(newServer(":"+port, mux).ListenAndServe())
}
