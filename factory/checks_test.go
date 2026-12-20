package factory

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestCheckCommitRevalidatesInputsAndBoundsWait(t *testing.T) {
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"probe"}, Next: "done"}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() *State {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{{Kind: "check", Gate: "probe", Result: "pass", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("probe"))}}
	before := snapshot()
	changed := process(flow)
	changed.Gates = map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}, {Field: "body", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(changed, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(before, story.ID, results); !errors.Is(err, errChanged) {
		t.Fatal("accepted stale policy", err)
	}
	before = snapshot()
	results[0].Policy = revB
	results[0].Result, results[0].Cause = "wait", "busy"
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(before, story.ID, results); err != nil {
		t.Fatal("unrelated work invalidated check", err)
	}
	if err := f.RecordChecks(before, story.ID, results); !errors.Is(err, errChanged) {
		t.Fatal("accepted late result", err)
	}
	if err := f.update(func(s *State) error {
		s.touch(story.ID)
		s.Items[story.ID].CheckWait.Since = time.Now().UTC().Add(-7 * time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(snapshot(), story.ID, results); err != nil {
		t.Fatal(err)
	}
	s := snapshot()
	it := s.Items[story.ID]
	if !it.Done || it.Hold != nil || it.CheckWait != nil || len(it.Rejections) > 0 {
		t.Fatal(it)
	}
	e := s.Events[len(s.Events)-2]
	if e.Operation != OpWouldRefuse || !strings.Contains(e.Evidence, `"cause":"infrastructure"`) || !strings.Contains(e.Evidence, `"action":"hold"`) {
		t.Fatal(e)
	}
}

func TestMixedWaitRefusesOnlyOnCompletion(t *testing.T) {
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"a", "b"}, Next: "done", Failure: flow.Start, Rounds: 2}
	p := process(flow)
	field := kernel.Gate{Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}
	p.Gates = map[string]kernel.Gate{"a": field, "b": field}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{
		{Kind: "check", Gate: "a", Result: "reject", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("a"))},
		{Kind: "check", Gate: "b", Result: "wait", Cause: "queue", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("b"))},
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var firstWait string
	for attempt := 1; attempt <= 4; attempt++ {
		want := 0
		if attempt == 4 {
			results[1].Result, results[1].Cause = "pass", ""
			want = 1
		}
		if err := f.RecordChecks(s, story.ID, results); err != nil {
			t.Fatal(err)
		}
		s, err = f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		runs, refusals := 0, 0
		for _, e := range s.Events {
			switch e.Operation {
			case OpGateResult:
				runs++
			case OpWouldRefuse:
				refusals++
				if !strings.Contains(e.Evidence, `"round":1`) || !strings.Contains(e.Evidence, `"gate":"a"`) {
					t.Fatal(e)
				}
			}
		}
		it := s.Items[story.ID]
		if attempt == 1 {
			firstWait = s.Events[len(s.Events)-1].At
		}
		if want == 0 && (it.CheckWait == nil || it.CheckWait.Since.Format(time.RFC3339Nano) != firstWait) {
			t.Fatalf("wait window changed: %+v, first event at %s", it.CheckWait, firstWait)
		}
		// AC4: the same queue wait again is recorded once, not per sweep;
		// AC5: the completing run is recorded and settles the item.
		wantRuns := 2
		if attempt == 4 {
			wantRuns = 4
		}
		if runs != wantRuns || refusals != want || it.Rejections[flow.Start] != want || it.Done != (want == 1) {
			t.Fatalf("attempt %d: runs=%d refusals=%d item=%+v", attempt, runs, refusals, it)
		}
	}
}

// D7: an approved item records its approved revision and approver; a rejected
// approval in observe mode does not, and a new pushed revision invalidates it.
func TestApprovalRecordsRevisionAndApprover(t *testing.T) {
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "gemini", kernel.Principal{Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{
		Name: "delivery", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "approval"},
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 2, Next: "approved"},
			"approved": {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true},
		},
	}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("APPROVED"))
	if err != nil {
		t.Fatal(err)
	}
	base := strings.Repeat("1", 40)
	rev1 := strings.Repeat("2", 40)
	rev2 := strings.Repeat("3", 40)

	setupAtApproval := func(title string) (string, *State, Presentation) {
		t.Helper()
		story, err := raiseConfirmed(f, "bob", StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := f.Claim("claude", Claim{Item: story.ID})
		if err != nil {
			t.Fatal(err)
		}
		epoch := claimed.Lease.Epoch
		if err := f.RecordWorktree("claude", story.ID, epoch, "story/"+story.ID, base); err != nil {
			t.Fatal(err)
		}
		if err := f.Push("claude", story.ID, epoch, "", rev1); err != nil {
			t.Fatal(err)
		}
		if err := f.PushConfirmed("claude", story.ID, epoch, rev1); err != nil {
			t.Fatal(err)
		}
		pres, err := f.Present("claude", story.ID, epoch, rev1)
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.AdvanceUngated(s, story.ID); err != nil {
			t.Fatal(err)
		}
		s, err = f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return story.ID, s, pres
	}

	// Passing approval records Revision and ApprovedBy on the item.
	id, s, pres := setupAtApproval("approved story")
	passRes := []CheckResult{{
		Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
		Revision: rev1, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Prompt: sum, Context: sum, Output: sum, Result: "pass"}},
	}}
	if err := f.RecordReviews(s, id, passRes); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[id]; it.Station != "approved" || it.Revision != rev1 || it.ApprovedBy != "gemini" {
		t.Fatalf("approved item missing revision/approver: %+v", it)
	}

	// A rejected approval in observe mode advances without marking the item approved.
	id2, s2, pres2 := setupAtApproval("observe rejected")
	rejRes := []CheckResult{{
		Gate: "approve", Kind: "approval", Mode: kernel.Observe, Result: "reject",
		Revision: rev1, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres2.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s2", Prompt: sum, Context: sum, Output: sum, Result: "reject"}},
	}}
	if err := f.RecordReviews(s2, id2, rejRes); err != nil {
		t.Fatal(err)
	}
	s2, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s2.Items[id2]; it.Station != "approved" || it.Revision != "" || it.ApprovedBy != "" {
		t.Fatalf("observe-rejected item falsely marked approved: %+v", it)
	}

	// A new commit pushed on a reworked story invalidates the recorded approval.
	if err := f.update(func(st *State) error {
		st.touch(id)
		st.Items[id].Station = "code"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Push("claude", id, claimed.Lease.Epoch, rev1, rev2); err != nil {
		t.Fatal(err)
	}
	if err := f.PushConfirmed("claude", id, claimed.Lease.Epoch, rev2); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[id]; it.Revision != "" || it.ApprovedBy != "" {
		t.Fatalf("new commit did not invalidate approval: %+v", it)
	}
}

// AC1: approvedBy counts a vote as the review panel does (Approves): from
// round 2 a rejecting vote whose every finding is deferred (unchanged code)
// approves, so its agent is recorded; a vote with a finding that still
// blocks, or the same vote in round 1, does not.
func TestApprovedByCountsDeferredOnlyVotes(t *testing.T) {
	deferred := []Finding{{ID: "f1", Text: "old code", Scope: "unchanged"}}
	blocking := []Finding{{ID: "f2", Text: "new code", Scope: "changed"}}
	gate := func(round int, reviews ...ReviewAttempt) []CheckResult {
		return []CheckResult{{Gate: "approve", Kind: "approval", Result: "pass", Round: round, Reviews: reviews}}
	}
	cases := []struct {
		name    string
		results []CheckResult
		want    string
	}{
		{"round 2 deferred-only vote approves", gate(2,
			ReviewAttempt{Agent: "gemini", Result: "reject", Findings: deferred}), "gemini"},
		{"round 2 pass and deferred-only votes both approve", gate(2,
			ReviewAttempt{Agent: "gemini", Result: "pass"},
			ReviewAttempt{Agent: "codex", Result: "reject", Findings: deferred}), "gemini,codex"},
		{"round 2 blocking finding does not approve", gate(2,
			ReviewAttempt{Agent: "gemini", Result: "pass"},
			ReviewAttempt{Agent: "codex", Result: "reject", Findings: append(deferred, blocking...)}), "gemini"},
		{"round 1 unchanged finding is not deferred", gate(1,
			ReviewAttempt{Agent: "gemini", Result: "reject", Findings: deferred}), ""},
		{"failed gate records no approver", []CheckResult{{Gate: "approve", Kind: "approval", Result: "reject", Round: 2,
			Reviews: []ReviewAttempt{{Agent: "gemini", Result: "reject", Findings: deferred}}}}, ""},
	}
	for _, c := range cases {
		if got := approvedBy(c.results); got != c.want {
			t.Errorf("%s: approvedBy = %q, want %q", c.name, got, c.want)
		}
	}
}
