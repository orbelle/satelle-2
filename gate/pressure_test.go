package gate

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const pressureWhy = "host nuc was over its pressure limit (cpu 20)"

func timedOut(ctx context.Context, t *testing.T, revision string) (factory.CheckResult, string) {
	t.Helper()
	c := check{command: "sleep 10", timeout: 200 * time.Millisecond}
	r := factory.CheckResult{Gate: "unit", Result: "pass", Revision: revision}
	out := c.runCommand(ctx, t.TempDir(), "", nil, &r, nil)
	return r, string(out)
}

// sto_69e4c958 G1: a lowered check that exceeds its timeout while its host
// is over its pressure limit waits and runs again; otherwise it rejects.
func TestAC1ACheckTimingOutWhileItsHostIsOverItsPressureLimitWaitsInsteadOfRejecting(t *testing.T) {
	over := WithPressure(t.Context(), func() string { return pressureWhy })
	r, out := timedOut(over, t, "rev-g1-over")
	if r.Result != "wait" || r.Cause != CausePressure || len(r.Findings) != 0 {
		t.Fatalf("G1: over its limit a timed-out check is %s (%s), want a pressure wait", r.Result, r.Cause)
	}
	if !strings.Contains(out, "check exceeded 200ms while "+pressureWhy+" (pressure wait 1 of 2); it runs again") {
		t.Fatalf("G1: the output does not say why it waits:\n%s", out)
	}
	under := WithPressure(t.Context(), func() string { return "" })
	if r, _ := timedOut(under, t, "rev-g1-under"); r.Result != "reject" || r.Cause != "timeout" {
		t.Fatalf("G1: under its limit a timed-out check is %s (%s), want a timeout rejection", r.Result, r.Cause)
	}
}

// G7, G9: a gate that always times out under pressure waits twice on a
// revision and is rejected as a timeout on the third, naming the pressure.
func TestAC1AGateThatAlwaysTimesOutUnderPressureIsRejectedOnTheThirdTimeout(t *testing.T) {
	over := WithPressure(t.Context(), func() string { return pressureWhy })
	for i := 1; i <= MaxPressureWaits; i++ {
		if r, _ := timedOut(over, t, "rev-g7"); r.Result != "wait" || r.Cause != CausePressure {
			t.Fatalf("G7: timeout %d under pressure is %s (%s), want a pressure wait", i, r.Result, r.Cause)
		}
	}
	r, _ := timedOut(over, t, "rev-g7")
	if r.Result != "reject" || r.Cause != "timeout" {
		t.Fatalf("G7: the third timeout under pressure is %s (%s), want a timeout rejection", r.Result, r.Cause)
	}
	if len(r.Findings) != 1 || !strings.Contains(r.Findings[0].Text, "check exceeded 200ms on 3 runs of this revision, each while "+pressureWhy) {
		t.Fatalf("G7: the rejection does not name the pressure on each run: %+v", r.Findings)
	}
	if r, _ := timedOut(over, t, "rev-g7"); r.Result != "wait" {
		t.Fatalf("G7: after the rejection the count does not start again: %s", r.Result)
	}
}

// G7: a host over its limit only at the end of the run did not starve the
// check: its timeout rejects.
func TestAC1ATimeoutWithPressureOnlyAtTheEndRejects(t *testing.T) {
	// The sampler reads about 20 times in a 200ms run (every 10ms) and once
	// at the end; pressure from the 15th reading on is over for a minority.
	var reads atomic.Int32
	late := WithPressure(t.Context(), func() string {
		if reads.Add(1) >= 15 {
			return pressureWhy
		}
		return ""
	})
	if r, _ := timedOut(late, t, "rev-g7-late"); r.Result != "reject" || r.Cause != "timeout" {
		t.Fatalf("G7: pressure only at the end gives %s (%s), want a timeout rejection", r.Result, r.Cause)
	}
}
