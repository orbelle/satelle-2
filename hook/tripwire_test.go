package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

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

func TestAC1TripwireKeepsAnIdleSessionsReportAcrossAnotherSessionsCallsPastTheGap(t *testing.T) {
	r := newRepo(t)
	r.apply()
	write(t, filepath.Join(r.root, ".satelle", "runtime.local-2026-12-19", "ledger.db"), "stray\n")
	r.toolCall("orchestrator")
	state := filepath.Join(r.project, "runtime", "hook", "tripwire", "orchestrator.json")
	if err := os.Chtimes(state, r.now, r.now); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(gapAfter + time.Hour)
	r.run("SessionStart", "other", map[string]any{"source": "startup"})
	r.toolCall("other")
	r.toolCall("orchestrator")
	if ev := r.events(factory.OpTripwire); len(ev) != 2 {
		t.Fatalf("want one report per session, the idle orchestrator's not repeated, got %d", len(ev))
	}
}

func TestAC1TripwireRecordsOnceWhenOneSessionsCallsRunConcurrently(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.toolCall("orchestrator")
	write(t, filepath.Join(r.root, ".satelle", "runtime.local-2026-12-19", "ledger.db"), "stray\n")
	in := r.in("PostToolUse", "orchestrator", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = Handle(r.env, "PostToolUse", in)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if ev := r.events(factory.OpTripwire); len(ev) != 1 {
		t.Fatalf("concurrent calls of one session: want one observation, got %d", len(ev))
	}
	left, _ := filepath.Glob(filepath.Join(r.project, "runtime", "hook", "tripwire", "*"))
	if len(left) != 1 || filepath.Base(left[0]) != "orchestrator.json" {
		t.Fatalf("tripwire state: want the session's file alone, got %v", left)
	}
}

func TestAC3TripwireStateOfAnEndedSessionIsRemoved(t *testing.T) {
	r := newRepo(t)
	r.apply()
	write(t, filepath.Join(r.root, ".satelle", "workflows", "sneaky.toml"), "name = \"x\"\n")
	r.toolCall("orchestrator")
	state := filepath.Join(r.project, "runtime", "hook", "tripwire", "orchestrator.json")
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("state after a call: %v", err)
	}
	r.run("SessionEnd", "orchestrator", map[string]any{"reason": "exit"})
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state after the session ended: %v", err)
	}
}
