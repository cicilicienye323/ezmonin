package main

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ipLimit is how many attempts one client address may make in one window.
type ipLimit struct {
	name   string
	max    int
	window time.Duration
}

var (
	loginLimit         = ipLimit{name: "login", max: 20, window: 15 * time.Minute}
	operatorLoginLimit = ipLimit{name: "operator_login", max: 20, window: 15 * time.Minute}
	signupLimit        = ipLimit{name: "signup", max: 10, window: time.Hour}
)

// ipLimiter counts attempts per limit and client address in fixed windows that start at the first
// attempt. The zero value is ready to use.
// limit: counts live in this process, so they reset on restart and are not shared between API
// processes. One process runs per server; move them to the database if that changes.
// limit: about 100 bytes per address seen in the last hour; sweeping keeps only open windows.
type ipLimiter struct {
	mu    sync.Mutex
	open  map[string]ipWindow
	swept time.Time
}

type ipWindow struct {
	ends  time.Time
	count int
}

// take counts one attempt and returns how long to wait when the limit is already reached.
func (l *ipLimiter) take(now time.Time, lim ipLimit, ip string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[string]ipWindow{}
	}
	if now.Sub(l.swept) >= time.Minute {
		for k, w := range l.open {
			if !now.Before(w.ends) {
				delete(l.open, k)
			}
		}
		l.swept = now
	}
	key := lim.name + " " + ip
	w := l.open[key]
	if !now.Before(w.ends) {
		w = ipWindow{ends: now.Add(lim.window)}
	}
	if w.count >= lim.max {
		return w.ends.Sub(now), false
	}
	w.count++
	l.open[key] = w
	return 0, true
}

// allow counts this request against lim, and answers 429 itself when the limit is reached.
func (a *authServer) allow(w http.ResponseWriter, r *http.Request, lim ipLimit) bool {
	wait, ok := a.limits.take(a.now(), lim, clientIP(r, a.proxies))
	if ok {
		return true
	}
	seconds := int64((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts", "retry_after": seconds})
	return false
}

// clientIP is the address the limits count. When the TCP peer is our own proxy, on loopback or in
// trusted (TRUSTED_PROXIES), the last X-Forwarded-For entry is the one that proxy added, so a client
// cannot choose it. Any other peer, also one on the same private network, counts as itself.
// IPv6 counts per /64, the block one home connection gets.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap(); ip.IsLoopback() || trustedPeer(ip, trusted) {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			entries := strings.Split(values[len(values)-1], ",")
			if forwarded, err := netip.ParseAddr(strings.TrimSpace(entries[len(entries)-1])); err == nil {
				ip = forwarded
			}
		}
	}
	ip = ip.Unmap()
	if ip.Is6() {
		prefix, _ := ip.WithZone("").Prefix(64)
		return prefix.String()
	}
	return ip.String()
}

// parseProxies reads TRUSTED_PROXIES: comma-separated addresses or CIDR blocks of our own proxy.
func parseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			ip, err := netip.ParseAddr(item)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an address or CIDR block", item)
			}
			ip = ip.Unmap()
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an address or CIDR block", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func trustedPeer(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
