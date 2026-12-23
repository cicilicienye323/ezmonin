package mitra

import (
	"math/rand/v2"
	"testing"
)

func TestWalkStaysWithinLimits(t *testing.T) {
	const base = 44139300 // 4413.9300 IDR per MYR
	const low, high = 43918604, 44359996
	w := NewWalk(base, rand.New(rand.NewPCG(1, 2)))

	prev := int64(base)
	moved := false
	for i := range 100_000 {
		next := w.Next()
		if diff := next - prev; diff > prev/10_000 || -diff > prev/10_000 {
			t.Fatalf("step %d moved %d from %d, more than 0.01%%", i, diff, prev)
		}
		if next < low || next > high {
			t.Fatalf("step %d gave %d, outside %d..%d", i, next, low, high)
		}
		if next != prev {
			moved = true
		}
		prev = next
	}
	if !moved {
		t.Fatal("rate never moved")
	}
}
