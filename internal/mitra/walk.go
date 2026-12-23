// Package mitra is the fake FX partner: it takes the daily MYR to IDR rate
// from Frankfurter and streams a moving rate over WebSocket.
package mitra

import "math/rand/v2"

// Walk moves a rate a little on every step while keeping it near the daily base.
type Walk struct {
	base, current int64
	rnd           *rand.Rand
}

// NewWalk starts a walk at base, a rate with scale 4.
func NewWalk(base int64, rnd *rand.Rand) *Walk {
	return &Walk{base: base, current: base, rnd: rnd}
}

// Next returns the rate after one more step: at most 0.01% of the previous
// rate, and never more than 0.5% away from the base.
func (w *Walk) Next() int64 {
	maxStep := w.current / 10_000
	next := w.current + w.rnd.Int64N(2*maxStep+1) - maxStep
	low := (w.base*995 + 999) / 1000 // round up, so low is never below -0.5%
	high := w.base * 1005 / 1000
	w.current = min(max(next, low), high)
	return w.current
}

// PartnerRate is the rate the partner pays: the market rate less 0.25%, rounded down.
func PartnerRate(market int64) int64 {
	return market * 9975 / 10_000
}
