//go:build !race

package driver

import (
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"testing"
	"time"
)

// AC1: the cause of a failed probe is read as a launch's end is (01): a
// SATELLE-WAIT first line, exit 75, a program that cannot run, the
// agent's output patterns, else the cause it cooled under.
func TestAFailedProbesCause(t *testing.T) {
	a := kernel.Agent{Unavailable: kernel.Unavailability{Output: []string{"(?i)rate.?limit"}}}
	cooled := factory.Unavailable{Cause: kernel.CauseExpired}
	for _, c := range []struct {
		o            ProbeOutcome
		cause, reset string
	}{
		{ProbeOutcome{Output: []byte("SATELLE-WAIT quota 2026-12-17T07:00:00Z\n"), Exit: 1}, kernel.CauseQuota, "2026-12-17T07:00:00Z"},
		{ProbeOutcome{Exit: 75}, kernel.CauseQuota, ""},
		{RunProbe(t.Context(), []string{"/nonexistent/agy"}, t.TempDir(), time.Second), kernel.CauseLaunch, ""},
		{ProbeOutcome{Output: []byte("429 rate limit"), Exit: 1}, kernel.CauseRateLimit, ""},
		{ProbeOutcome{Output: []byte("something else"), Exit: 2}, kernel.CauseExpired, ""},
		{ProbeOutcome{Exit: -1, TimedOut: true}, kernel.CauseExpired, ""},
	} {
		if cause, reset, why := probeCause(c.o, a, cooled, time.Second); cause != c.cause || reset != c.reset || why == "" {
			t.Errorf("%+v: %q %q %q", c.o, cause, reset, why)
		}
	}
	// A probe that outlives its timeout is stopped with its group.
	start := time.Now()
	o := RunProbe(t.Context(), []string{"sh", "-c", "sleep 30"}, t.TempDir(), 100*time.Millisecond)
	if !o.TimedOut || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %+v", o)
	}
}
