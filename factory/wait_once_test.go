package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// waitStory is a story at a station gated by one fields check, the gate the
// tests report as waiting on the host slot, with a clock the test moves.
func waitStory(t *testing.T) (*Factory, string, *time.Duration) {
	t.Helper()
	f := ownedLedger(t)
	var skew time.Duration
	f.Clock = func() time.Time { return time.Now().Add(skew) }
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"unit"}, Next: "done", Failure: flow.Start, Rounds: 2}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	return f, story.ID, &skew
}

func queueWait(t *testing.T, f *Factory, result, cause string) []CheckResult {
	t.Helper()
	sum, err := f.PutBlob([]byte(result + cause))
	if err != nil {
		t.Fatal(err)
	}
	return []CheckResult{{Kind: "check", Gate: "unit", Result: result, Cause: cause, Policy: revA, Output: sum,
		GateDigest: BlobDigest([]byte("unit")), QueuedMS: 60000}}
}

func itemEvents(s *State, id string) int {
	n := 0
	for _, e := range s.Events {
		if e.Subject == id {
			n++
		}
	}
	return n
}

// AC4: the same queue wait again before WaitBound appends nothing and keeps
// the first wait's start. AC5: a wait on another cause is recorded, and a
// pass afterwards records and advances the story as before.
func TestRecordChecksRecordsAnUnchangedWaitOnce(t *testing.T) {
	f, id, skew := waitStory(t)
	record := func(results []CheckResult) *State {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.RecordChecks(s, id, results); err != nil {
			t.Fatal(err)
		}
		if s, err = f.Snapshot(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := record(queueWait(t, f, "wait", "queue"))
	first := *s.Items[id].CheckWait
	events := itemEvents(s, id)
	for sweep := 1; sweep <= 3; sweep++ {
		*skew = time.Duration(sweep) * time.Minute
		s = record(queueWait(t, f, "wait", "queue"))
		if got := itemEvents(s, id); got != events {
			t.Fatalf("AC4: sweep %d appended %d events for an unchanged wait", sweep, got-events)
		}
		if w := s.Items[id].CheckWait; !w.Unchanged(&first) {
			t.Fatalf("AC4: sweep %d changed the wait %+v, was %+v", sweep, w, first)
		}
	}
	// AC5: another cause is a new wait, recorded; its bound still runs
	// from the first wait on this presentation.
	s = record(queueWait(t, f, "wait", "launch"))
	if got := itemEvents(s, id); got != events+1 {
		t.Fatalf("AC5: a wait on another cause appended %d events, want 1", got-events)
	}
	if w := s.Items[id].CheckWait; w == nil || w.Cause != "launch" || !w.Since.Equal(first.Since) {
		t.Fatalf("AC5: wait after a new cause: %+v", w)
	}
	// AC5: the gate passes: recorded, and the story advances.
	s = record(queueWait(t, f, "pass", ""))
	it := s.Items[id]
	if it.CheckWait != nil || !it.Done || s.Events[len(s.Events)-1].Operation != OpAdvance {
		t.Fatalf("AC5: a pass after the wait did not advance: %+v", it)
	}
}

// AC5: the same wait reaching WaitBound is recorded and settles the item
// (observe: would_refuse, then the normal edge), as before.
func TestRecordChecksRecordsAWaitPastItsBound(t *testing.T) {
	f, id, skew := waitStory(t)
	s, _ := f.Snapshot()
	if err := f.RecordChecks(s, id, queueWait(t, f, "wait", "queue")); err != nil {
		t.Fatal(err)
	}
	*skew = WaitBound + time.Minute
	s, _ = f.Snapshot()
	events := itemEvents(s, id)
	if err := f.RecordChecks(s, id, queueWait(t, f, "wait", "queue")); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	it := s.Items[id]
	if itemEvents(s, id) <= events || it.CheckWait != nil || !it.Done {
		t.Fatalf("AC5: an expired wait was not recorded and settled: %+v", it)
	}
	var refusal bool
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == OpWouldRefuse && strings.Contains(e.Evidence, `"cause":"infrastructure"`) {
			refusal = true
		}
	}
	if !refusal {
		t.Fatal("AC5: the expired wait recorded no infrastructure would_refuse")
	}
}

// AC4: RecordReviews records an unchanged review wait (an unavailable
// judge, no fresh verdict) once and keeps its start.
func TestRecordReviewsRecordsAnUnchangedWaitOnce(t *testing.T) {
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{
		Name: "delivery", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":   {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "review"},
			"review": {Gates: []string{"judge"}, Failure: "code", Rounds: 2, Next: "done"},
			"done":   {Terminal: true},
		},
	}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"judge": {Kind: "judge", Role: "reviewer"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("unavailable"))
	if err != nil {
		t.Fatal(err)
	}
	base, rev := strings.Repeat("1", 40), strings.Repeat("2", 40)
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := f.Claim("claude", Claim{Item: story.ID})
	if err != nil {
		t.Fatal(err)
	}
	n := claimed.Lease.Epoch
	if err := f.RecordWorktree("claude", story.ID, n, "story/"+story.ID, base); err != nil {
		t.Fatal(err)
	}
	if err := f.Push("claude", story.ID, n, "", rev); err != nil {
		t.Fatal(err)
	}
	if err := f.PushConfirmed("claude", story.ID, n, rev); err != nil {
		t.Fatal(err)
	}
	pres, err := f.Present("claude", story.ID, n, rev)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if err := f.AdvanceUngated(s, story.ID); err != nil {
		t.Fatal(err)
	}
	wait := []CheckResult{{
		Gate: "judge", Kind: "judge", Mode: kernel.Enforce, Result: "wait", Cause: "unavailable",
		Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Prompt: sum, Context: sum, Output: sum, Result: "wait"}},
	}}
	s, _ = f.Snapshot()
	if err := f.RecordReviews(s, story.ID, wait); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	first, events := *s.Items[story.ID].CheckWait, itemEvents(s, story.ID)
	if err := f.RecordReviews(s, story.ID, wait); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if got := itemEvents(s, story.ID); got != events || !s.Items[story.ID].CheckWait.Unchanged(&first) {
		t.Fatalf("AC4: an unchanged review wait appended %d events, wait %+v", got-events, s.Items[story.ID].CheckWait)
	}
}
