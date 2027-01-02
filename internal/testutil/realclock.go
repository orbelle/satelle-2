package testutil

import "testing"

const realClocks = 4

var (
	clocks      = make(chan struct{}, realClocks)
	countsClock = func(*testing.T) {}
)

func OnTheRealClock(t *testing.T, why string) {
	t.Helper()
	if why == "" {
		t.Fatal("a test stays on the real clock only for a reason, and none is given")
	}
	t.Parallel()
	clocks <- struct{}{}
	t.Cleanup(func() { <-clocks })
	countsClock(t)
}
