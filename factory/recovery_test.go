package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	recoveredSHA = "1111111111111111111111111111111111111111"
	mergedSHA    = "2222222222222222222222222222222222222222"
	recoveryBlob = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

func recoveryOf(id string) Recovery {
	return Recovery{Story: id, Member: "self", Workflow: "recovery", Step: "present",
		Request:  RecoveryRequest{ID: "rcv_0a1b2c3d", Kind: "approval", Approver: "bob"},
		Revision: recoveredSHA,
		Sessions: []RecoverySession{{Agent: "claude", Family: "anthropic", Epoch: 1, Revision: recoveredSHA, Log: recoveryBlob}},
		Checks:   []CheckResult{{Gate: "unit", Kind: "check", Result: "pass", Mode: kernel.Enforce, Revision: recoveredSHA}},
		Reviews: []CheckResult{{Gate: "review", Kind: "judge", Result: "pass", Mode: kernel.Enforce, Revision: recoveredSHA,
			Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Result: "pass", Output: recoveryBlob}}}},
		PullRequest: &PullRequest{Action: "open", Revision: recoveredSHA, Branch: "recovery/" + id},
		Merge:       &RecoveryRequest{ID: "rcv_4e5f6a7b", Kind: "action"},
		Merged:      mergedSHA}
}

func recoveryFixture(t *testing.T) (*Factory, string) {
	t.Helper()
	f := closeFixture(t)
	if err := f.AddPrincipal("bob", "driver-a", kernel.Principal{Roles: []string{DriverRole}}); err != nil {
		t.Fatal(err)
	}
	return f, raiseStory(t, f, "recover the hub")
}

func TestAC3ARecoveryRecordedByTheDriverMarksTheStoryDoneAtTheMergeWithItsEvents(t *testing.T) {
	f, id := recoveryFixture(t)
	s, _ := f.Snapshot()
	before := len(s.Events)
	it, err := f.RecordRecovery("driver-a", id, recoveryOf(id))
	if err != nil {
		t.Fatal(err)
	}
	if !it.Done || it.Revision != mergedSHA {
		t.Fatalf("AC3: the recovered story is not done at the merge: %+v", it)
	}
	s, _ = f.Snapshot()
	events := s.Events[before:]
	if len(events) != 2 || events[0].Operation != OpStoryRecovered || events[1].Operation != OpStoryDone || events[0].Actor != "driver-a" {
		t.Fatalf("AC3: want story.recovered then story.done by the driver, got %+v", events)
	}
	rec, ok := s.Recovery(id)
	if !ok || rec.Merged != mergedSHA || len(rec.Sessions) != 1 || len(rec.Checks) != 1 || len(rec.Reviews) != 1 || rec.Request.Approver != "bob" {
		t.Fatalf("AC3: the recorded recovery lost its sessions, results or approval: %+v", rec)
	}
	var done map[string]string
	if err := json.Unmarshal([]byte(events[1].Evidence), &done); err != nil || done["origin"] != OriginRecovery || done["request"] != "rcv_0a1b2c3d" {
		t.Fatalf("AC3: story.done does not name the recovery: %s", events[1].Evidence)
	}
	if _, err := f.RecordRecovery("driver-a", id, recoveryOf(id)); err != nil {
		t.Fatalf("AC3: a resent recovery is refused: %v", err)
	}
	if s, _ = f.Snapshot(); len(s.Events) != before+2 {
		t.Fatalf("AC3: a resent recovery recorded %d more events", len(s.Events)-before-2)
	}
}

func TestAC3ARecoveredMergeIsATraceableLandingBesideEarlierOnes(t *testing.T) {
	f, id := recoveryFixture(t)
	earlier := raiseStory(t, f, "landed before the recovery")
	const landedSHA = "4444444444444444444444444444444444444444"
	if err := f.Park("bob", earlier, "merged by a PR"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", earlier, landedSHA, "merged by a PR"); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	member := s.Items[id].Member
	if got := s.TraceableMains(member); !slices.Contains(got, landedSHA) || slices.Contains(got, mergedSHA) {
		t.Fatalf("AC3: before the recovery the traceable mains are %v", got)
	}
	if _, err := f.RecordRecovery("driver-a", id, recoveryOf(id)); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if got := s.TraceableMains(member); !slices.Contains(got, landedSHA) || !slices.Contains(got, mergedSHA) {
		t.Fatalf("AC3: the recovery's merge is not a traceable landing of %s: %v", member, got)
	}
}

func TestAC3ARecoveryIsRecordedOnlyWithTheOwnersApprovalAPassingReviewAndAMerge(t *testing.T) {
	f, id := recoveryFixture(t)
	cases := map[string]struct {
		actor  string
		change func(*Recovery)
		want   string
	}{
		"an approver who is not the owner":  {"driver-a", func(r *Recovery) { r.Request.Approver = "ann" }, "lacks role owner"},
		"no approval":                       {"driver-a", func(r *Recovery) { r.Request.Approver = "" }, "approved by the owner"},
		"an actor neither driver nor owner": {"ann", func(*Recovery) {}, "needs the driver role or the owner"},
		"a rejected review":                 {"driver-a", func(r *Recovery) { r.Reviews[0].Result = "reject" }, "checks and review passed"},
		"no merge":                          {"driver-a", func(r *Recovery) { r.Merged = "" }, "merge revision"},
		"no pull request":                   {"driver-a", func(r *Recovery) { r.PullRequest = nil }, "pull request"},
		"a review with no attempt":          {"driver-a", func(r *Recovery) { r.Reviews[0].Reviews = nil }, "another model family"},
		"a same-family review":              {"driver-a", func(r *Recovery) { r.Reviews[0].Reviews[0].Family = "anthropic" }, "another model family"},
		"a rejecting attempt":               {"driver-a", func(r *Recovery) { r.Reviews[0].Reviews[0].Result = "reject" }, "another model family"},
		"a check gate as the review":        {"driver-a", func(r *Recovery) { r.Reviews[0].Kind = "check" }, "another model family"},
		"a check of another commit":         {"driver-a", func(r *Recovery) { r.Checks[0].Revision = mergedSHA }, "on its revision"},
		"a review of another commit":        {"driver-a", func(r *Recovery) { r.Reviews[0].Revision = mergedSHA }, "on its revision"},
		"a pull request of another commit":  {"driver-a", func(r *Recovery) { r.PullRequest.Revision = mergedSHA }, "not the recovered revision"},
		"a pull request not opened":         {"driver-a", func(r *Recovery) { r.PullRequest.Action = "close" }, "pull request was opened"},
		"a session with no family":          {"driver-a", func(r *Recovery) { r.Sessions[0].Family = "" }, "names its model family"},
		"another story":                     {"driver-a", func(r *Recovery) { r.Story = "sto_other" }, "names sto_other"},
	}
	for name, c := range cases {
		r := recoveryOf(id)
		c.change(&r)
		if _, err := f.RecordRecovery(c.actor, id, r); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AC3: %s: %v, want a refusal naming %q", name, err, c.want)
		}
	}
	if s, _ := f.Snapshot(); s.Items[id].Done {
		t.Fatal("AC3: a refused recovery marked the story done")
	}
}

func TestAC1ARecoveryWorkflowIsNeverWhereAStoryIsPlaced(t *testing.T) {
	p := &AppliedPolicy{Workflows: map[string]kernel.Flow{"delivery": {Kind: StoryKind}, "recovery": {Kind: StoryKind, Recovery: true}}}
	if got, err := p.workflowFor(StoryKind, "self", "", ""); err != nil || got != "delivery" {
		t.Fatalf("AC1: a story is placed on %q (%v), want delivery: the recovery workflow is no default", got, err)
	}
	if _, err := p.workflowFor(StoryKind, "self", "", "recovery"); err == nil || !strings.Contains(err.Error(), "satelle serve --recovery") {
		t.Fatalf("AC1: a story named onto the recovery workflow was placed: %v", err)
	}
}
