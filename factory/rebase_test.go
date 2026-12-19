package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// rebaseLedger applies code -> update (action = "rebase", with gates when
// gated) -> approval -> approved and brings a story presented at code on
// base to the update station with the pushed tip from.
func rebaseLedger(t *testing.T, gated bool, base, from string) (*Factory, string) {
	t.Helper()
	f := ownedLedger(t)
	for name, role := range map[string]string{"claude": "developer", "gemini": "reviewer"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	update := kernel.Station{Action: "rebase", Failure: "code", Rounds: 2, Next: "approval"}
	if gated {
		update.Gates = []string{"unit"}
	}
	flow := kernel.Flow{
		Name: "delivery", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "update"},
			"update":   update,
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 3, Next: "approved"},
			"approved": {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true},
		},
	}
	p := process(flow)
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"unit": "true"}}}
	p.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}, "unit": {Kind: "check", Command: "unit"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "update me"})
	if err != nil {
		t.Fatal(err)
	}
	id := story.ID
	claimed, err := f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := claimed.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("claude", id, n, "story/"+id, base) },
		func() error { return f.Push("claude", id, n, "", from) },
		func() error { return f.PushConfirmed("claude", id, n, from) },
		func() error { _, err := f.Present("claude", id, n, from); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.AdvanceUngated(snap(t, f), id); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Station != "update" {
		t.Fatalf("story at %s, not update", it.Station)
	}
	return f, id
}

func snap(t *testing.T, f *Factory) *State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// AC2, AC5: a clean update records the new tip, base and a presentation of
// them; the review station downstream reviews exactly that revision on the
// new main, and a passing approval records it as the approved revision.
func TestRebaseBindsReviewToTheUpdatedRevision(t *testing.T) {
	oldBase, from := strings.Repeat("1", 40), strings.Repeat("2", 40)
	main, merged := strings.Repeat("5", 40), strings.Repeat("6", 40)
	f, id := rebaseLedger(t, false, oldBase, from)
	before := snap(t, f)
	out, _ := f.PutBlob([]byte("Merge made by the 'ort' strategy."))
	r := Rebase{Station: "update", From: from, Main: main, Revision: merged, Base: main, Merged: true, Output: out}
	if err := f.RecordRebase(before, id, r); err != nil {
		t.Fatal(err)
	}
	// A second record from the same read is stale.
	if err := f.RecordRebase(before, id, r); !errors.Is(err, errChanged) {
		t.Fatalf("a stale rebase was recorded: %v", err)
	}
	s := snap(t, f)
	it := s.Items[id]
	if it.Station != "approval" || it.Git.Pushed != merged || it.Git.Base != main || it.Git.Presented != nil {
		t.Fatalf("after rebase: station %s git %+v", it.Station, it.Git)
	}
	var rebased, presented bool
	for _, e := range s.Events {
		if e.Subject != id {
			continue
		}
		switch {
		case e.Operation == OpRebase:
			rebased = strings.Contains(e.Evidence, merged) && strings.Contains(e.Evidence, `"merged":true`)
		case e.Operation == OpPresent && e.Actor == "satelle":
			presented = e.Epoch == it.Epoch && strings.Contains(e.Evidence, merged)
		}
	}
	if !rebased || !presented {
		t.Fatalf("missing driver.rebase (%v) or satelle's presentation (%v)", rebased, presented)
	}
	// AC5: the review is bound to the updated revision and the new base.
	pres, ok := s.ReviewPresentation(id)
	if !ok || pres.Revision != merged || pres.Base != main || pres.Policy != revA {
		t.Fatalf("review presentation %+v (%v)", pres, ok)
	}
	sum, _ := f.PutBlob([]byte("APPROVED"))
	pass := []CheckResult{{
		Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
		Revision: merged, Base: main, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Prompt: sum, Context: sum, Output: sum, Result: "pass"}},
	}}
	// A review of the old revision is refused.
	stale := []CheckResult{pass[0]}
	stale[0].Revision, stale[0].Base = from, oldBase
	if err := f.RecordReviews(s, id, stale); err == nil {
		t.Fatal("a review of the pre-rebase revision was recorded")
	}
	if err := f.RecordReviews(s, id, pass); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Station != "approved" || it.Revision != merged || it.ApprovedBy != "gemini" {
		t.Fatalf("approved %+v", it)
	}
}

// AC3: a branch that already contains main keeps its tip; AC2: a station
// with gates keeps the presentation for them and does not move yet.
func TestRebaseWithoutMergeKeepsTheTipAndGatesTakeThePresentation(t *testing.T) {
	base, from := strings.Repeat("1", 40), strings.Repeat("2", 40)
	f, id := rebaseLedger(t, true, base, from)
	before := snap(t, f)
	if err := f.RecordRebase(before, id, Rebase{Station: "update", From: from, Main: base, Revision: strings.Repeat("9", 40), Base: base}); err == nil {
		t.Fatal("an unmerged rebase moved the tip")
	}
	if err := f.RecordRebase(before, id, Rebase{Station: "update", From: from, Main: base, Revision: from, Base: base}); err != nil {
		t.Fatal(err)
	}
	s := snap(t, f)
	it := s.Items[id]
	p, ok := s.PresentedRevision(id)
	if it.Station != "update" || it.Git.Pushed != from || !ok || p.Revision != from || p.Base != base || p.Station != "update" {
		t.Fatalf("gated rebase: station %s git %+v presented %+v", it.Station, it.Git, p)
	}
	sum, _ := f.PutBlob(nil)
	unit := []CheckResult{{Gate: "unit", Kind: "check", Result: "pass", Revision: from, Base: base, Policy: revA, Output: sum, GateDigest: sum}}
	if err := f.RecordChecks(s, id, unit); err != nil {
		t.Fatal(err)
	}
	s = snap(t, f)
	if it := s.Items[id]; it.Station != "approval" || it.Git.Presented != nil {
		t.Fatalf("after the rebase station's gates: %s %+v", it.Station, it.Git)
	}
	if pres, ok := s.ReviewPresentation(id); !ok || pres.Revision != from || pres.Base != base {
		t.Fatalf("review presentation %+v (%v)", pres, ok)
	}
}

// AC4: a conflict returns the story to code with a finding naming the
// paths and the evidence blob, counting a round; past its rounds it holds.
func TestRebaseConflictReturnsWithinRoundsThenHolds(t *testing.T) {
	base, from := strings.Repeat("1", 40), strings.Repeat("2", 40)
	main := strings.Repeat("5", 40)
	f, id := rebaseLedger(t, false, base, from)
	out, _ := f.PutBlob([]byte("CONFLICT (content): Merge conflict in README.md\n"))
	c := RebaseConflict{Station: "update", From: from, MainBranch: "main", Main: main, Output: out, Paths: []string{"README.md", "go.mod"}}
	if err := f.RecordRebaseConflict(snap(t, f), id, RebaseConflict{Station: "update", From: from, Main: main}); err == nil {
		t.Fatal("a conflict without evidence was recorded")
	}
	if err := f.RecordRebaseConflict(snap(t, f), id, c); err != nil {
		t.Fatal(err)
	}
	s := snap(t, f)
	it := s.Items[id]
	if it.Station != "code" || it.Hold != nil || it.Rejections["update"] != 1 || it.Git.Pushed != from {
		t.Fatalf("after conflict: %+v", it)
	}
	e := s.Events[len(s.Events)-1]
	var ret struct {
		From, To string
		Round    int
		Failed   []struct {
			Gate     string
			Output   string
			Findings []Finding
		}
		Findings []Finding
	}
	if e.Operation != OpReturn || json.Unmarshal([]byte(e.Evidence), &ret) != nil || ret.From != "update" || ret.To != "code" ||
		len(ret.Failed) != 1 || ret.Failed[0].Output != out || len(ret.Findings) != 1 ||
		!strings.Contains(ret.Findings[0].Text, "README.md, go.mod") || ret.Findings[0].Location != "README.md, go.mod" {
		t.Fatalf("return event %s: %s", e.Operation, e.Evidence)
	}
	// Back at update after rework: the second conflict exhausts rounds = 2.
	if err := f.update(func(s *State) error { s.touch(id); s.Items[id].Station = "update"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordRebaseConflict(snap(t, f), id, c); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Hold == nil || it.Station != "update" || it.Rejections["update"] != 2 {
		t.Fatalf("after rounds: %+v", it)
	}
}
