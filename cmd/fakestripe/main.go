// Command fakestripe runs the fake Stripe from internal/fakestripe on 127.0.0.1:8092, so top-ups can be
// tried locally before real sandbox keys exist. Start the API with
// STRIPE_SECRET_KEY=sk_test_fake STRIPE_WEBHOOK_SECRET=whsec_fake_local STRIPE_API_BASE=http://127.0.0.1:8092
package main

import (
	"log"
	"net/http"
	"os"

	"ezmonin/internal/fakestripe"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	addr := env("FAKE_STRIPE_ADDR", "127.0.0.1:8092")
	hook := env("FAKE_STRIPE_WEBHOOK_URL", "http://127.0.0.1:8091/api/stripe/webhook")
	srv := fakestripe.New(hook, env("FAKE_STRIPE_WEBHOOK_SECRET", "whsec_fake_local"))
	log.Printf("fake stripe on http://%s, webhooks to %s", addr, hook)
	log.Fatal(http.ListenAndServe(addr, srv))
}
