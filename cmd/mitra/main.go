// Command mitra is the fake FX partner. It streams the MYR to IDR rate
// over WebSocket at ws://127.0.0.1:8090/feed.
package main

import (
	"context"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"time"

	"ezmonin/internal/mitra"
)

func main() {
	// Local only by default: the API on the same machine is the only client. On the server,
	// MITRA_ADDR opens it on the private Docker network, which publishes no port for it.
	addr := os.Getenv("MITRA_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8090"
	}
	srv := mitra.NewServer(mitra.Config{
		FrankfurterURL:  "https://api.frankfurter.dev",
		Now:             time.Now,
		Rand:            rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		TickInterval:    time.Second,
		RefreshInterval: 24 * time.Hour,
		RetryBase:       time.Minute,
		RetryMax:        30 * time.Minute,
		MaxBaseAgeDays:  5,
		Log:             log.Default(),
	})
	go srv.Run(context.Background())

	mux := http.NewServeMux()
	mux.Handle("GET /feed", srv)
	log.Printf("mitra feed listening on ws://%s/feed", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
