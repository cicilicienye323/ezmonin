package main

import (
	"net/http"
	"time"
)

// Server limits. The slowest handler, starting a top-up, may try Stripe 3 times at 20 s each,
// so a response gets 90 s before the connection is cut.
const (
	serverReadHeader = 5 * time.Second
	serverRead       = 15 * time.Second
	serverWrite      = 90 * time.Second
	serverIdle       = 120 * time.Second
	serverMaxHeader  = 64 << 10
)

// newServer wraps h in an http.Server that cuts off slow or idle clients.
func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: serverReadHeader, ReadTimeout: serverRead, WriteTimeout: serverWrite,
		IdleTimeout: serverIdle, MaxHeaderBytes: serverMaxHeader,
	}
}
