// Command ezmonin serves the EZMonin remittance API. "ezmonin create-operator -email <email> -name <name>"
// creates an Operator account instead and prints its password once.
package main

import (
	"context"
	"encoding/json"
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

func newMux(db pinger, rates *rateStore, auth *authServer) *http.ServeMux {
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

	db, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := migrations.Migrate(context.Background(), db); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	if len(os.Args) > 1 && os.Args[1] == "create-operator" {
		if err := createOperator(context.Background(), db, account.DefaultIterations, os.Args[2:], os.Stdout); err != nil {
			db.Close()
			log.Fatalf("create-operator: %v", err)
		}
		return
	}
	auth := &authServer{db: db, now: time.Now, iterations: account.DefaultIterations}

	rates := newRateStore(time.Now)
	go runFeed(context.Background(), feedConfig{
		URL:          mitraURL,
		BackoffBase:  time.Second,
		BackoffMax:   30 * time.Second,
		PingInterval: 5 * time.Second,
		PongTimeout:  5 * time.Second,
		Log:          log.Default(),
	}, rates)

	log.Printf("ezmonin api listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, newMux(db, rates, auth)))
}
