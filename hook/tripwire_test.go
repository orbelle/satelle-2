package hook

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

type tripped struct {
	Count     int  `json:"count"`
	Truncated bool `json:"truncated"`
	Paths     []struct {
		Path, Rule string
	} `json:"paths"`
}

func trippedOf(t *testing.T, e factory.Event) tripped {
	t.Helper()
	var x tripped
	if err := json.Unmarshal([]byte(e.Evidence), &x); err != nil {
		t.Fatalf("evidence %s: %v", e.Evidence, err)
	}
	return x
}

func (r *repo) toolCall(session string) {
	r.t.Helper()
	r.run("PostToolUse", session, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
}

func TestAC1TripwireRecordsAnUntrackedSatellePathOnceAcrossFiftyCalls(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.toolCall("orchestrator")
	if ev := r.events(factory.OpTripwire); len(ev) != 0 {
		t.Fatalf("a clean checkout tripped: %+v", ev)
	}
	write(t, filepath.Join(r.root, ".satelle", "runtime.local-2026-12-19", "ledger.db"), "stray\n")
	r.toolCall("orchestrator")
	ev := r.events(factory.OpTripwire)
	if len(ev) != 1 {
		t.Fatalf("the first call after the path appeared: want one observation, got %+v", ev)
	}
	x := trippedOf(t, ev[0])
	if x.Count != 1 || len(x.Paths) != 1 || x.Paths[0].Path != ".satelle/runtime.local-2026-12-19/ledger.db" || x.Paths[0].Rule != "control" {
		t.Fatalf("observation: %s", ev[0].Evidence)
	}
	for range 49 {
		r.toolCall("orchestrator")
	}
	if ev = r.events(factory.OpTripwire); len(ev) != 1 {
		t.Fatalf("fifty calls: want one observation, got %d", len(ev))
	}
}

func TestAC2TripwireRecordsFiveHundredPathsOfOneCallAsOneObservationNamingFifty(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.toolCall("orchestrator")
	for i := range 500 {
		write(t, filepath.Join(r.root, ".satelle", "stray", fmt.Sprintf("f%03d.txt", i)), "x\n")
	}
	r.toolCall("orchestrator")
	ev := r.events(factory.OpTripwire)
	if len(ev) != 1 {
		t.Fatalf("want one observation for one call, got %d", len(ev))
	}
	x := trippedOf(t, ev[0])
	if x.Count != 500 || len(x.Paths) != 50 || !x.Truncated {
		t.Fatalf("want a count of 500 naming 50 paths, got count %d naming %d (truncated %v)", x.Count, len(x.Paths), x.Truncated)
	}
}

func TestAC3TripwireReportsAReportedPathChangedAgainOnceMore(t *testing.T) {
	r := newRepo(t)
	r.apply()
	stray := filepath.Join(r.root, ".satelle", "workflows", "sneaky.toml")
	write(t, stray, "name = \"x\"\n")
	r.toolCall("orchestrator")
	r.toolCall("orchestrator")
	if ev := r.events(factory.OpTripwire); len(ev) != 1 {
		t.Fatalf("want the first report only, got %d", len(ev))
	}
	write(t, stray, "name = \"changed again\"\n")
	r.toolCall("orchestrator")
	ev := r.events(factory.OpTripwire)
	if len(ev) != 2 {
		t.Fatalf("the path changed again: want it reported again, got %d observations", len(ev))
	}
	if x := trippedOf(t, ev[1]); x.Count != 1 || x.Paths[0].Path != ".satelle/workflows/sneaky.toml" {
		t.Fatalf("second report: %s", ev[1].Evidence)
	}
	for range 5 {
		r.toolCall("orchestrator")
	}
	if ev = r.events(factory.OpTripwire); len(ev) != 2 {
		t.Fatalf("reported again more than once: %d observations", len(ev))
	}
}
