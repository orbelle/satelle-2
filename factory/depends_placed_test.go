package factory

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func placedLedger(t *testing.T) *Factory {
	t.Helper()
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	flow := storyFlow("delivery", "sto")
	flow.Stations["backlog"] = kernel.Station{Gates: []string{"probe"}, Next: "code"}
	flow.Stations["code"] = kernel.Station{Role: "developer", Task: "code", Worktree: true, Next: "done"}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

func placedSnapshot(t *testing.T, f *Factory) *State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func placedRaise(t *testing.T, f *Factory, source, depends, superseding string) string {
	t.Helper()
	body := "## Description\n" + source + "\n"
	if depends != "" {
		body += "\n## Depends on\n" + depends + "\n"
	}
	st, err := ParseStory([]byte("+++\ntitle = \"" + source + "\"\n+++\n" + body))
	if err != nil {
		t.Fatal(err)
	}
	st.Source, st.Superseding = source, superseding
	r, err := raiseConfirmed(f, "bob", st)
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func passStart(t *testing.T, f *Factory, id string) {
	t.Helper()
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{{Kind: "check", Gate: "probe", Result: "pass", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("probe"))}}
	if err := f.RecordChecks(placedSnapshot(t, f), id, results); err != nil {
		t.Fatal(err)
	}
	if at := placedSnapshot(t, f).Items[id].Station; at != "code" {
		t.Fatalf("%s is at %q, not past its start", id, at)
	}
}

func finish(t *testing.T, f *Factory, id string) {
	t.Helper()
	if err := f.Park("bob", id, "closing"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", id, strings.Repeat("a", 40), "landed"); err != nil {
		t.Fatal(err)
	}
}

func waitsAtCode(t *testing.T, f *Factory, id string, deps ...string) {
	t.Helper()
	deps = slices.Sorted(slices.Values(deps))
	if _, err := f.Claim("dev", Claim{Item: id}); err == nil || !strings.Contains(err.Error(), DependencyWaitCause(deps)) {
		t.Fatalf("%s was claimable past its start with dependencies %v open: %v", id, deps, err)
	}
	if w := placedSnapshot(t, f).DependencyWait(placedSnapshot(t, f).Items[id]); w == nil || !slices.Equal(w.WaitsFor, deps) || w.Reason() != DependencyWaitCause(deps) {
		t.Fatalf("%s does not show its wait before any sweep: %+v", id, w)
	}
	if _, err := f.RecordDependencies(id); err != nil {
		t.Fatal(err)
	}
	it := placedSnapshot(t, f).Items[id]
	if it.Station != "code" || it.Hold != nil || it.Lease != nil || it.CheckWait == nil || !slices.Equal(it.CheckWait.WaitsFor, deps) ||
		it.CheckWait.Reason() != DependencyWaitCause(deps) {
		t.Fatalf("%s: station %q hold %+v lease %+v wait %+v", id, it.Station, it.Hold, it.Lease, it.CheckWait)
	}
}

func TestAC1AStoryPlacedPastItsStartWaitsForItsDependencyAndIsNotClaimed(t *testing.T) {
	f := placedLedger(t)
	dep := placedRaise(t, f, "dep.md", "", "")
	main := placedRaise(t, f, "main.md", "dep.md", "")
	passStart(t, f, main)
	if !placedSnapshot(t, f).DependencyGated(placedSnapshot(t, f).Items[main]) {
		t.Fatal("AC1: the dependency gate does not cover a story past its start")
	}
	waitsAtCode(t, f, main, dep)
	if err := f.Park("bob", main, "parked by the orchestrator"); err != nil {
		t.Fatal(err)
	}
	if err := f.Unpark("bob", main, "unparked"); err != nil {
		t.Fatal(err)
	}
	waitsAtCode(t, f, main, dep)
}

func TestAC1AStartedStoryResumedWithAnOpenDependencyWaits(t *testing.T) {
	f := placedLedger(t)
	main := placedRaise(t, f, "main.md", "dep.md", "")
	passStart(t, f, main)
	dep := placedRaise(t, f, "dep.md", "", "")
	if err := f.update(func(s *State) error {
		s.touch(main)
		it := s.Items[main]
		it.Hold = &Hold{Station: it.Station, Obligation: ResumeAbandoned, Evidence: "two sessions ended without presenting"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Resume("bob", main, Resume{Why: "the harness crash is fixed"}); err != nil {
		t.Fatal(err)
	}
	if it := placedSnapshot(t, f).Items[main]; it.Station != "code" || it.Hold != nil {
		t.Fatalf("AC1: after resume at %q hold %+v", it.Station, it.Hold)
	}
	waitsAtCode(t, f, main, dep)
}

func TestAC2ASupersedingStoryFollowsItsInheritedDependencyToItsSuperseder(t *testing.T) {
	f := placedLedger(t)
	old := placedRaise(t, f, "old.md", "", "")
	held := placedRaise(t, f, "held.md", old, "")
	replacement := placedRaise(t, f, "new.md", "", old)
	main := placedRaise(t, f, "main2.md", old, held)
	s := placedSnapshot(t, f)
	if !s.Items[old].Cancelled || !s.Items[held].Cancelled {
		t.Fatalf("superseded stories are open: old %+v held %+v", s.Items[old].Cancelled, s.Items[held].Cancelled)
	}
	passStart(t, f, main)
	if b := placedSnapshot(t, f).DependencyBlockOf(main); b.Cancelled != "" || !slices.Equal(b.WaitsFor, []string{replacement}) {
		t.Fatalf("AC2: %+v", b)
	}
	waitsAtCode(t, f, main, replacement)
}

func TestAC3AStoryWaitingPastItsStartIsClaimableOnceItsLastDependencyIsDone(t *testing.T) {
	f := placedLedger(t)
	one := placedRaise(t, f, "one.md", "", "")
	two := placedRaise(t, f, "two.md", "", "")
	main := placedRaise(t, f, "main.md", "one.md\ntwo.md", "")
	passStart(t, f, main)
	waitsAtCode(t, f, main, one, two)
	finish(t, f, one)
	waitsAtCode(t, f, main, two)
	finish(t, f, two)
	b, err := f.RecordDependencies(main)
	if err != nil {
		t.Fatal(err)
	}
	if it := placedSnapshot(t, f).Items[main]; !b.Wrote || b.Blocked() || it.CheckWait != nil || it.Hold != nil {
		t.Fatalf("AC3: block %+v wait %+v hold %+v", b, it.CheckWait, it.Hold)
	}
	if _, err := f.Claim("dev", Claim{Item: main}); err != nil {
		t.Fatalf("AC3: not claimable once its dependencies are done: %v", err)
	}
}
