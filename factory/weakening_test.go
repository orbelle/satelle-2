package factory

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// Story 25 AC4: after a weakening check with findings, an approval that
// passed on one reviewer's word is refused at record time and the item
// stays at its review station; two different reviewers advance it. A
// weakening report with no findings leaves one approval enough.
func TestWeakeningFindingsNeedASecondApproval(t *testing.T) {
	f := ownedLedger(t)
	for name, role := range map[string]string{"claude": "developer", "gemini": "reviewer", "grok": "reviewer"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	flow := kernel.Flow{
		Name: "substrate", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "propose",
		Stations: map[string]kernel.Station{
			"propose":  {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "validate"},
			"validate": {Gates: []string{"weakening"}, Failure: "propose", Rounds: 2, Next: "review"},
			"review":   {Gates: []string{"approve"}, Failure: "propose", Rounds: 2, Next: "land"},
			"land":     {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true},
		},
	}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}, "weakening": {Kind: "check", Builtin: "weakening"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("report"))
	if err != nil {
		t.Fatal(err)
	}
	base, rev := strings.Repeat("1", 40), strings.Repeat("2", 40)
	vote := func(agent, family string) ReviewAttempt {
		return ReviewAttempt{Agent: agent, Family: family, Session: agent + "-s", Prompt: sum, Context: sum, Output: sum, Result: "pass"}
	}
	// atReview presents a story, records its weakening report and returns it
	// at the review station with its presentation.
	atReview := func(title string, findings []Finding) (string, Presentation) {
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
		for _, step := range []func() error{
			func() error { return f.RecordWorktree("claude", story.ID, epoch, "story/"+story.ID, base) },
			func() error { return f.Push("claude", story.ID, epoch, "", rev) },
			func() error { return f.PushConfirmed("claude", story.ID, epoch, rev) },
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		pres, err := f.Present("claude", story.ID, epoch, rev)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := f.Snapshot()
		if err := f.AdvanceUngated(s, story.ID); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		report := []CheckResult{{Gate: "weakening", Kind: "check", Mode: kernel.Enforce, Result: "pass", Findings: findings,
			Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum}}
		if err := f.RecordChecks(s, story.ID, report); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		if st := s.Items[story.ID].Station; st != "review" {
			t.Fatalf("%s at %s after its weakening report", story.ID, st)
		}
		return story.ID, pres
	}
	approval := func(pres Presentation, votes ...ReviewAttempt) []CheckResult {
		return []CheckResult{{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
			Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq, Reviews: votes}}
	}

	removed := []Finding{{ID: "gate-removed", Location: "delivery/test/test", Text: "gate test removed"}}
	id, pres := atReview("drop a gate", removed)
	s, _ := f.Snapshot()
	if got := s.WeakeningFindings(id, rev); len(got) != 1 || got[0].ID != "gate-removed" {
		t.Fatalf("findings %+v", got)
	}
	if err := f.RecordReviews(s, id, approval(pres, vote("gemini", "google"))); err == nil || !strings.Contains(err.Error(), "second reviewer") {
		t.Fatalf("one approval of a weakening: %v", err)
	}
	s, _ = f.Snapshot()
	if st := s.Items[id].Station; st != "review" {
		t.Fatalf("one approval moved the item to %s", st)
	}
	if err := f.RecordReviews(s, id, approval(pres, vote("gemini", "google"), vote("grok", "xai"))); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[id]; it.Station != "land" || !strings.Contains(it.ApprovedBy, "gemini") || !strings.Contains(it.ApprovedBy, "grok") {
		t.Fatalf("two approvals: %+v", it)
	}

	// Round 2: a reviewer whose vote carries only unchanged findings
	// (deferred to follow-up work, so not blocking) approves as the panel
	// counts it, and two such reviewers advance the item.
	deferred := []Finding{{ID: "style", Location: "a.go:1", Criteria: []string{"AC1"}, Scope: "unchanged", Text: "untouched"}}
	second, pres := atReview("drop another gate", removed)
	s, _ = f.Snapshot()
	unchanged := vote("grok", "xai")
	unchanged.Result, unchanged.Findings = "reject", deferred
	round2 := approval(pres, vote("gemini", "google"), unchanged)
	round2[0].Round, round2[0].Deferred = 2, deferred
	if err := f.RecordReviews(s, second, round2); err != nil {
		t.Fatalf("round 2 with a deferred-only vote: %v", err)
	}
	s, _ = f.Snapshot()
	if st := s.Items[second].Station; st != "land" {
		t.Fatalf("round 2 approvals left the item at %s", st)
	}

	// No findings: one approval suffices as today.
	plain, pres := atReview("change no gate", nil)
	s, _ = f.Snapshot()
	if err := f.RecordReviews(s, plain, approval(pres, vote("gemini", "google"))); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if st := s.Items[plain].Station; st != "land" {
		t.Fatalf("one approval without findings left the item at %s", st)
	}
}

// Story 25 AC4: a vote approves when it has no findings, or from round 2
// when every finding is unchanged (deferred), as the review panel counts
// it; a blocking finding, an unavailable reviewer or round 1 does not.
func TestApprovesCountsAsThePanelDoes(t *testing.T) {
	unchanged := []Finding{{ID: "x", Scope: "unchanged"}}
	introduced := []Finding{{ID: "x", Scope: "unchanged"}, {ID: "y", Scope: "introduced"}}
	for _, tt := range []struct {
		round int
		vote  ReviewAttempt
		want  bool
	}{
		{1, ReviewAttempt{Result: "pass"}, true},
		{2, ReviewAttempt{Result: "pass"}, true},
		{1, ReviewAttempt{Result: "reject", Findings: unchanged}, false},
		{2, ReviewAttempt{Result: "reject", Findings: unchanged}, true},
		{2, ReviewAttempt{Result: "reject", Findings: introduced}, false},
		{2, ReviewAttempt{Result: "reject"}, false},
		{2, ReviewAttempt{Result: "wait"}, false},
	} {
		if got := Approves(tt.round, tt.vote); got != tt.want {
			t.Errorf("round %d %+v: got %v", tt.round, tt.vote, got)
		}
	}
}

func TestRiskelleAC11AWeakeningNeedsItsSecondApprovalAtEitherLevel(t *testing.T) {
	f := ownedLedger(t)
	for name, role := range map[string]string{"claude": "developer", "gemini": "reviewer", "grok": "reviewer"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	flow := kernel.Flow{
		Name: "substrate", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "propose",
		Stations: map[string]kernel.Station{
			"propose":  {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "validate"},
			"validate": {Gates: []string{"weakening"}, Failure: "propose", Rounds: 2, Next: "review"},
			"review":   {Gates: []string{"process-approve"}, Failure: "propose", Rounds: 2, Next: "land"},
			"land":     {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true},
		},
		Risk: kernel.FlowRisk{Levels: map[string]kernel.RiskLevel{
			"normal": {AtRaise: kernel.AtRaiseProceed, AtApproval: kernel.AtApprovalProceed},
			"high":   {AtRaise: kernel.AtRaiseReturn, AtApproval: kernel.AtApprovalAndon, Request: "risk-approval"},
		}},
	}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"process-approve": {Kind: "approval", Role: "reviewer", Skill: "approve"}, "weakening": {Kind: "check", Builtin: "weakening"}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"risk-approval": {Mode: "approval", Role: "operator", Version: 1}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("report"))
	if err != nil {
		t.Fatal(err)
	}
	base, rev := strings.Repeat("1", 40), strings.Repeat("2", 40)
	removed := []Finding{{ID: "gate-removed", Location: "delivery/pr/riskelle", Text: "gate riskelle removed"}}
	for _, level := range []string{"normal", "high"} {
		story, err := raiseConfirmed(f, "bob", StoryFile{Title: "drop the riskelle check at " + level})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := f.Claim("claude", Claim{Item: story.ID})
		if err != nil {
			t.Fatal(err)
		}
		epoch := claimed.Lease.Epoch
		for _, step := range []func() error{
			func() error { return f.RecordWorktree("claude", story.ID, epoch, "story/"+story.ID, base) },
			func() error { return f.Push("claude", story.ID, epoch, "", rev) },
			func() error { return f.PushConfirmed("claude", story.ID, epoch, rev) },
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		pres, err := f.Present("claude", story.ID, epoch, rev)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := f.Snapshot()
		if err := f.AdvanceUngated(s, story.ID); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		if err := f.RecordChecks(s, story.ID, []CheckResult{{Gate: "weakening", Kind: "check", Mode: kernel.Enforce, Result: "pass", Findings: removed,
			Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum}}); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		vote := ReviewAttempt{Agent: "gemini", Family: "google", Session: "gemini-" + level, Prompt: sum, Context: sum, Output: sum, Result: "pass",
			Risk: &RiskVerdict{Level: level, Reason: "rated " + level, Rank: slices.Index([]string{"normal", "high"}, level), Highest: "high"}}
		one := []CheckResult{{Gate: "process-approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
			Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq, Reviews: []ReviewAttempt{vote}}}
		if err := f.RecordReviews(s, story.ID, one); err == nil || !strings.Contains(err.Error(), "second reviewer") {
			t.Fatalf("one approval of a weakening at %s: %v", level, err)
		}
		s, _ = f.Snapshot()
		if st := s.Items[story.ID].Station; st != "review" {
			t.Fatalf("one approval at %s moved the item to %s", level, st)
		}
	}
}
