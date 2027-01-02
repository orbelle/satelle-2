package testutil

import (
	"slices"
	"testing"
)

const realClocks = 4

var clocks = make(chan struct{}, realClocks)

type beside bool

const Alone beside = false

func OnTheRealClock(t *testing.T, why string, others ...beside) {
	t.Helper()
	if why == "" {
		t.Fatal("a test stays on the real clock only for a reason, and none is given")
	}
	if !slices.Contains(others, Alone) {
		t.Parallel()
	}
	clocks <- struct{}{}
	t.Cleanup(func() { <-clocks })
}
