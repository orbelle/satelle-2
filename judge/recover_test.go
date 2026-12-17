package judge

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// AC1 (story sto_3074b2b2): a reviewer whose probe found it still
// unavailable is not asked before that cooling ends, as one waiting on a
// known reset is not; a cooling with neither (a busy reviewer's cooldown)
// does not hold it back, as before; another host's host-scoped record does
// not count here.
func TestTheRunnerWaitsOnAProbesCooling(t *testing.T) {
	ev := func(u factory.Unavailable) factory.Event {
		b, _ := json.Marshal(u)
		return factory.Event{Operation: factory.OpUnavailable, Evidence: string(b)}
	}
	s := &factory.State{Events: []factory.Event{
		ev(factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Reset: "2026-12-17T07:00:00Z", Until: "2026-12-17T07:00:00Z", Scope: factory.ScopeFactory}),
		ev(factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Until: "2026-12-17T08:00:00Z", Role: factory.ProbeRole, Scope: factory.ScopeFactory}),
		ev(factory.Unavailable{Agent: "busy", Cause: kernel.CauseBusy, Until: "2026-12-17T08:00:00Z", Role: "judge", Scope: factory.ScopeFactory}),
		ev(factory.Unavailable{Agent: "grok", Cause: kernel.CauseExpired, Until: "2026-12-17T08:00:00Z", Role: factory.ProbeRole, Scope: factory.ScopeHost, Host: "other"}),
	}}
	got := waitsOn(s, "nuc")
	if len(got) != 1 || got["gemini"] != "2026-12-17T08:00:00Z" {
		t.Fatalf("waits on: %v", got)
	}
	if got := waitsOn(s, "other"); got["grok"] != "2026-12-17T08:00:00Z" {
		t.Fatalf("on grok's host: %v", got)
	}
}
