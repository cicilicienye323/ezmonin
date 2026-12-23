// Command fakexendit runs the fake Xendit Payouts from internal/fakexendit on 127.0.0.1:8093, so payouts
// can be tried locally before real sandbox keys exist. Payouts finish 3 seconds after they are made:
// BRI 002301000777777 fails with INVALID_DESTINATION, BRI 002301000888888 succeeds and is reversed 3 seconds
// later, every other account succeeds. Start the API with
// XENDIT_SECRET_KEY=xnd_development_fake XENDIT_CALLBACK_TOKEN=fake_local_token XENDIT_API_BASE=http://127.0.0.1:8093
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"ezmonin/internal/fakexendit"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	addr := env("FAKE_XENDIT_ADDR", "127.0.0.1:8093")
	hook := env("FAKE_XENDIT_WEBHOOK_URL", "http://127.0.0.1:8091/api/xendit/webhook")
	srv := fakexendit.New(env("FAKE_XENDIT_KEY", "xnd_development_fake"), hook, env("FAKE_XENDIT_CALLBACK_TOKEN", "fake_local_token"))
	srv.AutoComplete = 3 * time.Second
	srv.FailAccounts = map[string]string{"002301000777777": "INVALID_DESTINATION"}
	srv.ReverseAccounts = map[string]bool{"002301000888888": true}
	log.Printf("fake xendit on http://%s, webhooks to %s", addr, hook)
	log.Fatal(http.ListenAndServe(addr, srv))
}
