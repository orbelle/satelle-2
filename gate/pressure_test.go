package gate

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

// sto_69e4c958 G1: a lowered check that exceeds its timeout while its host
// is over its pressure limit waits and runs again; otherwise it rejects.
func TestAC1ACheckTimingOutWhileItsHostIsOverItsPressureLimitWaitsInsteadOfRejecting(t *testing.T) {
	c := check{command: "sleep 10", timeout: 200 * time.Millisecond}
	over := WithPressure(t.Context(), func() string { return "host nuc was over its pressure limit (cpu 20)" })
	r := factory.CheckResult{Gate: "unit", Result: "pass"}
	out := c.runCommand(over, t.TempDir(), "", nil, &r, nil)
	if r.Result != "wait" || r.Cause != CausePressure || len(r.Findings) != 0 {
		t.Fatalf("G1: over its limit a timed-out check is %s (%s), want a pressure wait", r.Result, r.Cause)
	}
	if !strings.Contains(string(out), "check exceeded 200ms while host nuc was over its pressure limit (cpu 20); it runs again") {
		t.Fatalf("G1: the output does not say why it waits:\n%s", out)
	}
	under := WithPressure(t.Context(), func() string { return "" })
	r = factory.CheckResult{Gate: "unit", Result: "pass"}
	c.runCommand(under, t.TempDir(), "", nil, &r, nil)
	if r.Result != "reject" || r.Cause != "timeout" {
		t.Fatalf("G1: under its limit a timed-out check is %s (%s), want a timeout rejection", r.Result, r.Cause)
	}
}
