package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

var (
	resumeBase = strings.Repeat("1", 40)
	resumeFrom = strings.Repeat("2", 40)
	resumeMain = strings.Repeat("5", 40)
	resumeTip  = strings.Repeat("6", 40)
)

func roundsHeld(t *testing.T) (*Factory, string) {
	t.Helper()
	f, id := rebaseLedger(t, true, resumeBase, resumeFrom)
	err := f.update(func(s *State) error {
		it := s.Items[id]
		flow, _ := s.Policy.Workflow(it.Workflow)
		it.Rejections = map[string]int{"update": 2, "code": 1}
		return s.settleFailure(it, flow, flow.Stations["update"], true, 2, resumeFrom, s.Policy.Revision,
			[]map[string]any{{"gate": "unit", "kind": "check"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Hold == nil || ResumeCause(it) != ResumeRounds {
		t.Fatalf("not held for rounds: %+v", it.Hold)
	}
	return f, id
}

func rebaseHeld(t *testing.T) (*Factory, string) {
	t.Helper()
	f, id := rebaseLedger(t, false, resumeBase, resumeFrom)
	out, _ := f.PutBlob([]byte("CONFLICT (content): Merge conflict in a_test.go\n"))
	c := RebaseConflict{Station: "update", From: resumeFrom, MainBranch: "main", Main: resumeMain, Output: out, Paths: []string{"a_test.go", "b_test.go"}}
	for range 2 {
		if err := f.update(func(s *State) error { s.Items[id].Station = "update"; return nil }); err != nil {
			t.Fatal(err)
		}
		if err := f.RecordRebaseConflict(snap(t, f), id, c); err != nil {
			t.Fatal(err)
		}
	}
	if it := snap(t, f).Items[id]; it.Hold == nil || ResumeCause(it) != ResumeRebase {
		t.Fatalf("not held for rebase: %+v", it.Hold)
	}
	return f, id
}

func resumeEvent(t *testing.T, f *Factory) (Event, map[string]any) {
	t.Helper()
	s := snap(t, f)
	e := s.Events[len(s.Events)-1]
	var ev map[string]any
	if e.Operation != OpResume || json.Unmarshal([]byte(e.Evidence), &ev) != nil {
		t.Fatalf("last event %s: %s", e.Operation, e.Evidence)
	}
	return e, ev
}

func TestAC1ResumeReleasesARoundsHoldAtItsStation(t *testing.T) {
	f, id := roundsHeld(t)
	if err := f.Resume("bob", id, Resume{Why: "  flaky unit test fixed on main  "}); err != nil {
		t.Fatal(err)
	}
	it := snap(t, f).Items[id]
	if it.Station != "update" || it.Hold != nil || it.CheckWait != nil || it.Rejections["update"] != 0 || it.Rejections["code"] != 1 {
		t.Fatalf("after resume: %+v", it)
	}
	e, ev := resumeEvent(t, f)
	if e.Actor != "bob" || e.Subject != id || e.Station != "update" || ev["hold"] != "unit" || ev["cause"] != ResumeRounds ||
		ev["station"] != "update" || ev["to"] != "update" || ev["person"] != "bob" || ev["why"] != "flaky unit test fixed on main" {
		t.Fatalf("item.resume %+v: %v", e, ev)
	}
}

func TestAC1AC2ResumeOfARebaseHoldNeedsTheResolvedTipAndUpdatesFromIt(t *testing.T) {
	f, id := rebaseHeld(t)
	before := len(snap(t, f).Events)
	for _, r := range []Resume{{Why: "resolved"}, {Why: "resolved", Tip: resumeTip}, {Why: "resolved", Main: resumeMain}} {
		if err := f.Resume("bob", id, r); !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), "merge cleanly with main") {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	if s := snap(t, f); len(s.Events) != before || s.Items[id].Hold == nil {
		t.Fatal("a refused resume recorded or released the hold")
	}
	if err := f.Resume("bob", id, Resume{Why: "conflicts in two test files resolved and pushed", Tip: resumeTip, Main: resumeMain}); err != nil {
		t.Fatal(err)
	}
	it := snap(t, f).Items[id]
	if it.Station != "update" || it.Hold != nil || it.Rejections != nil || it.Git.Pushed != resumeTip || it.Git.Presented != nil {
		t.Fatalf("after resume: %+v %+v", it, it.Git)
	}
	_, ev := resumeEvent(t, f)
	if ev["cause"] != ResumeRebase || ev["hold"] != "rebase" || ev["tip"] != resumeTip || ev["main"] != resumeMain || ev["recorded"] != resumeFrom {
		t.Fatalf("item.resume %v", ev)
	}
}

func TestAC1ResumeReleasesAnAbandonedHold(t *testing.T) {
	f, id := rebaseLedger(t, false, resumeBase, resumeFrom)
	if err := f.Return("bob", id, "code", "rework"); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := f.Lapse(id, claimed.Lease.Epoch, LapseEnded, 0, nil); !held || err != nil {
		t.Fatalf("lapse held %v: %v", held, err)
	}
	it := snap(t, f).Items[id]
	if ResumeCause(it) != ResumeAbandoned || !strings.Contains(it.Hold.Recovery, "satelle resume "+id) {
		t.Fatalf("abandoned hold %+v", it.Hold)
	}
	if err := f.Resume("bob", id, Resume{Why: "the harness crash is fixed"}); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Station != "code" || it.Hold != nil {
		t.Fatalf("after resume: %+v", it)
	}
	if _, ev := resumeEvent(t, f); ev["cause"] != ResumeAbandoned || ev["hold"] != "abandoned" || ev["station"] != "code" {
		t.Fatalf("item.resume %v", ev)
	}
	if n := snap(t, f).Lapses(id); n != 0 {
		t.Fatalf("lapses after resume: %d", n)
	}
}

func TestAC3ResumeQueuesAtAnEarlierStationOnly(t *testing.T) {
	f, id := roundsHeld(t)
	before := len(snap(t, f).Events)
	for _, to := range []string{"approval", "done", "nowhere"} {
		if err := f.Resume("bob", id, Resume{To: to, Why: "x"}); !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), "not a station on") {
			t.Fatalf("to %s: %v", to, err)
		}
	}
	if s := snap(t, f); len(s.Events) != before || s.Items[id].Hold == nil {
		t.Fatal("a refused resume recorded or released the hold")
	}
	if err := f.Resume("bob", id, Resume{To: "code", Why: "the story needs another pass"}); err != nil {
		t.Fatal(err)
	}
	it := snap(t, f).Items[id]
	if it.Station != "code" || it.Hold != nil || it.Rejections != nil || it.Revision != "" {
		t.Fatalf("after resume: %+v", it)
	}
	if e, ev := resumeEvent(t, f); e.Station != "code" || ev["station"] != "update" || ev["to"] != "code" {
		t.Fatalf("item.resume %+v %v", e, ev)
	}
}

func TestAC4ResumeRefusesAnUnheldParkedOrLeasedStory(t *testing.T) {
	f, id := rebaseLedger(t, false, resumeBase, resumeFrom)
	check := func(want string) {
		t.Helper()
		before := len(snap(t, f).Events)
		if err := f.Resume("bob", id, Resume{Why: "x"}); !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q: %v", want, err)
		}
		if len(snap(t, f).Events) != before {
			t.Fatal("a refused resume recorded")
		}
	}
	check("is not held")
	if err := f.Park("bob", id, "hands off"); err != nil {
		t.Fatal(err)
	}
	check("satelle unpark " + id)
	if err := f.Unpark("bob", id, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.Return("bob", id, "code", "rework"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	check("live lease")
	if err := f.Resume("bob", "sto_00000000", Resume{Why: "x"}); !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), "not an active") {
		t.Fatalf("unknown item: %v", err)
	}
}

func TestAC5ResumeNeedsAnOwnerOrAnOrchestrator(t *testing.T) {
	f, id := roundsHeld(t)
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
		t.Fatal(err)
	}
	before := len(snap(t, f).Events)
	for _, c := range []struct{ actor, why, want string }{
		{"alice", "x", "not a person with role owner"},
		{"claude", "x", "(an agent) lacks role orchestrator"},
		{"mallory", "x", "not declared"},
		{"bob", "  ", "names why"},
	} {
		if err := f.Resume(c.actor, id, Resume{Why: c.why}); !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if s := snap(t, f); len(s.Events) != before || s.Items[id].Hold == nil {
		t.Fatal("a refused resume recorded or released the hold")
	}
}

func TestAC6AHeldStorysRecoveryNamesResume(t *testing.T) {
	f, id := roundsHeld(t)
	it := snap(t, f).Items[id]
	for _, text := range []string{it.Hold.Recovery, HoldRecovery(it)} {
		if !strings.Contains(text, "satelle resume "+id) || strings.Contains(text, "not built") {
			t.Fatalf("recovery %q", text)
		}
	}
	it.Hold.Recovery = "fix the cause, then resume the story (satelle resume is not built yet)"
	if text := HoldRecovery(it); !strings.Contains(text, "satelle resume "+id) || strings.Contains(text, "not built") {
		t.Fatalf("a hold recorded before resume was built shows %q", text)
	}
	f, id = rebaseHeld(t)
	if text := HoldRecovery(snap(t, f).Items[id]); !strings.Contains(text, "merge main into the story branch") || !strings.Contains(text, "satelle resume "+id) {
		t.Fatalf("rebase recovery %q", text)
	}
	if err := f.update(func(s *State) error {
		it := s.Items[id]
		it.Hold, it.Rejections = nil, nil
		s.parkItem("bob", it, "")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if text := HoldRecovery(snap(t, f).Items[id]); text != "satelle unpark "+id {
		t.Fatalf("parked recovery %q", text)
	}
}
