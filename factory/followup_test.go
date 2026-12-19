package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func followUpLedger(t *testing.T) *Factory {
	t.Helper()
	p := trainProcess(kernel.Enforce)
	p.Workflows["delivery"] = kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "review"},
		"review":   {Gates: []string{"cold", "approve"}, Failure: "code", Rounds: 3, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	p.Workflows["substrate"] = kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":   {Role: "developer", Task: "code", Worktree: true, Next: "review"},
		"review": {Gates: []string{"cold", "approve"}, Failure: "code", Rounds: 3, Next: "land"},
		"land":   {Command: "land", Next: "apply"},
		"apply":  {Action: "apply", Next: "done"},
		"done":   {Terminal: true}}}
	p.Workflows["twostage"] = kernel.Flow{Name: "twostage", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "tests"},
		"tests":    {Gates: []string{"it"}, Next: "review"},
		"review":   {Gates: []string{"cold"}, Failure: "code", Rounds: 3, Next: "approval"},
		"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 1, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	p.Workflows["mixed"] = kernel.Flow{Name: "mixed", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "review"},
		"review":   {Gates: []string{"it", "cold"}, Failure: "code", Rounds: 3, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	p.Gates["cold"] = kernel.Gate{Kind: "judge", Role: "reviewer"}
	p.Gates["approve"] = kernel.Gate{Kind: "approval", Role: "reviewer"}
	f, _ := trainLedgerOf(t, p)
	for _, name := range []string{"gemini", "grok"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{"reviewer"}}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func atReview(t *testing.T, f *Factory, id, workflow, rev string) (string, Presentation) {
	t.Helper()
	if id == "" {
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: "reviewed " + rev[:4], Workflow: workflow})
		if err != nil {
			t.Fatal(err)
		}
		id = r.ID
	}
	it, err := f.Claim("dev", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n, from := it.Lease.Epoch, ""
	if it.Git != nil {
		from = it.Git.Pushed
	}
	var pres Presentation
	for _, step := range []func() error{
		func() error {
			if from != "" {
				return nil
			}
			return f.RecordWorktree("dev", id, n, "story/"+id, revA)
		},
		func() error { return f.Push("dev", id, n, from, rev) },
		func() error { return f.PushConfirmed("dev", id, n, rev) },
		func() error { var err error; pres, err = f.Present("dev", id, n, rev); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := f.Snapshot()
	if err := f.AdvanceUngated(s, id); err != nil {
		t.Fatal(err)
	}
	return id, pres
}

func vote(agent, result string, findings ...Finding) ReviewAttempt {
	sum := BlobDigest([]byte("o"))
	return ReviewAttempt{Agent: agent, Family: agent + "-family", Session: agent + "-s", Prompt: sum, Context: sum, Output: sum,
		Result: result, Findings: findings}
}

func review(gate string, round int, pres Presentation, a ReviewAttempt) CheckResult {
	kind := "judge"
	if gate == "approve" {
		kind = "approval"
	}
	r := CheckResult{Gate: gate, Kind: kind, Mode: kernel.Enforce, Result: "pass", Revision: pres.Revision, Base: pres.Base,
		Policy: revA, GateDigest: BlobDigest([]byte("g")), Output: BlobDigest([]byte("o")), Presented: pres.Seq, Round: round,
		Reviews: []ReviewAttempt{a}}
	for _, f := range a.Findings {
		if Deferred(round, f) {
			r.Deferred = append(r.Deferred, f)
		} else {
			r.Findings = append(r.Findings, f)
		}
	}
	if len(r.Findings) > 0 {
		r.Result = "reject"
	}
	return r
}

func recordReviews(t *testing.T, f *Factory, id string, results ...CheckResult) {
	t.Helper()
	s, _ := f.Snapshot()
	if err := f.RecordReviews(s, id, results); err != nil {
		t.Fatal(err)
	}
}

func land(t *testing.T, f *Factory, id, revision string) {
	t.Helper()
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []TrainStep{
		{Step: StepMerged, Base: revA, Revision: revision, Stories: []string{id}},
		{Step: StepTested, Results: []CheckResult{passing("it", revision, revA)}},
		{Step: StepLanded, Revision: revision},
	} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err != nil {
			t.Fatal(err)
		}
	}
}

func followUps(s *State) []*Item {
	var out []*Item
	for _, e := range s.Events {
		if e.Operation == "story.new" && e.Actor == "satelle" {
			out = append(out, s.Items[e.Subject])
		}
	}
	return out
}

func lastItemEvent(s *State, id, op string) (Event, int) {
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == id && e.Operation == op {
			return e, i
		}
	}
	return Event{}, -1
}

var (
	unchangedStyle = Finding{ID: "style", Location: "a.go:3", Criteria: []string{"AC1"}, Scope: "unchanged", Text: "rename x"}
	unchangedDoc   = Finding{ID: "docs", Location: "docs/SPEC.md:9", Criteria: []string{"AC2"}, Scope: "unchanged", Text: "stale line"}
	introducedBug  = Finding{ID: "bug", Location: "b.go:7", Criteria: []string{"AC1"}, Scope: "introduced", Text: "off by one"}
)

func TestFollowUpAC1RejectedReviewReturnsDeferredFindingsAndRaisesNone(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "delivery", revB)
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "reject", introducedBug, unchangedDoc)),
		review("approve", 2, pres, vote("grok", "reject", unchangedStyle)))
	s, _ := f.Snapshot()
	if it := s.Items[id]; it.Station != "code" {
		t.Fatalf("AC1: a rejected review left the story at %s", it.Station)
	}
	ret, _ := lastItemEvent(s, id, OpReturn)
	var ev struct {
		Findings []Finding
		Failed   []struct {
			Gate     string
			Findings []Finding
			Deferred bool
		}
	}
	if err := json.Unmarshal([]byte(ret.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	ids := func(list []Finding) []string {
		var out []string
		for _, x := range list {
			out = append(out, x.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(ev.Findings); !slices.Equal(got, []string{"bug", "docs", "style"}) {
		t.Fatalf("AC1: the return carries %v, not every finding of the review", got)
	}
	if len(ev.Failed) != 2 || ev.Failed[0].Gate != "cold" || len(ev.Failed[0].Findings) != 2 ||
		ev.Failed[1].Gate != "approve" || !ev.Failed[1].Deferred || ids(ev.Failed[1].Findings)[0] != "style" {
		t.Fatalf("AC1: failed obligations %+v", ev.Failed)
	}
	if got := followUps(s); len(got) != 0 || len(s.PendingFollowUps(id)) != 0 {
		t.Fatalf("AC1: a rejected review raised or kept follow-ups: %+v", got)
	}

	id, pres = atReview(t, f, id, "delivery", revC)
	recordReviews(t, f, id, review("cold", 3, pres, vote("gemini", "pass")), review("approve", 3, pres, vote("grok", "pass")))
	land(t, f, id, revD)
	s, _ = f.Snapshot()
	if it := s.Items[id]; !it.Done {
		t.Fatalf("the reworked story did not land: %+v", it)
	}
	if got := followUps(s); len(got) != 0 {
		t.Fatalf("AC1: the rejected review's findings were raised as follow-ups on landing: %+v", got)
	}
}

func TestFollowUpAC2PassedReviewRaisesFollowUpsOnlyFromTheLandedRevision(t *testing.T) {
	t.Run("release train", func(t *testing.T) {
		f := followUpLedger(t)
		id, pres := atReview(t, f, "", "delivery", revB)
		recordReviews(t, f, id,
			review("cold", 2, pres, vote("gemini", "reject", unchangedDoc)),
			review("approve", 2, pres, vote("grok", "pass")))
		s, _ := f.Snapshot()
		if it := s.Items[id]; it.Station != "approved" {
			t.Fatalf("a review with only deferred findings left the story at %s", it.Station)
		}
		if got := followUps(s); len(got) != 0 {
			t.Fatalf("AC2: a follow-up was raised before the parent landed: %+v", got)
		}
		land(t, f, id, revD)
		s, _ = f.Snapshot()
		got := followUps(s)
		if len(got) != 1 {
			t.Fatalf("AC2: %d follow-ups after landing, want 1", len(got))
		}
		child := got[0]
		if child.Station != "" || !child.AwaitsConfirmation() || child.FollowUpOf != id || child.Workflow != "delivery" || child.Fields["origin"] != "review" ||
			!strings.Contains(child.Fields["body"], revD) || strings.Contains(child.Fields["body"], revB) ||
			!strings.Contains(child.Fields["body"], "stale line") || !strings.Contains(child.Fields["body"], id) {
			t.Fatalf("AC2: follow-up %+v", child)
		}
		_, landedAt := lastItemEvent(s, id, OpAdvance)
		fu, raisedAt := lastItemEvent(s, id, OpFollowUp)
		if raisedAt < landedAt || !strings.Contains(fu.Evidence, `"revision":"`+revD+`"`) || !strings.Contains(fu.Evidence, child.ID) {
			t.Fatalf("AC2: follow-up event %d (%s) against landing %d", raisedAt, fu.Evidence, landedAt)
		}
	})
	t.Run("land station", func(t *testing.T) {
		f := followUpLedger(t)
		id, pres := atReview(t, f, "", "substrate", revB)
		recordReviews(t, f, id,
			review("cold", 2, pres, vote("gemini", "pass")),
			review("approve", 2, pres, vote("grok", "reject", unchangedStyle)))
		s, _ := f.Snapshot()
		if got := followUps(s); len(got) != 0 || s.Items[id].Station != "land" {
			t.Fatalf("AC2: before landing: %+v at %s", got, s.Items[id].Station)
		}
		if err := f.RecordLanding("bob", id, 0, revD); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		if got := followUps(s); len(got) != 1 || got[0].Workflow != "substrate" || !strings.Contains(got[0].Fields["body"], revD) {
			t.Fatalf("AC2: after the land station: %+v", got)
		}
	})
}

func TestFollowUpAC2AMixedStationRecordsTheReviewedPresentationWhenACheckComesFirst(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "mixed", revB)
	recordReviews(t, f, id, passing("it", pres.Revision, pres.Base), review("cold", 2, pres, vote("gemini", "reject", unchangedDoc)))
	s, _ := f.Snapshot()
	if it := s.Items[id]; it.Station != "approved" {
		t.Fatalf("a mixed station with only deferred findings left the story at %s", it.Station)
	}
	e, at := lastItemEvent(s, id, OpReviewDeferred)
	if at < 0 {
		t.Fatal("AC2: no review.deferred was recorded")
	}
	var ev struct {
		Presented uint64     `json:"presented"`
		Revision  string     `json:"revision"`
		FollowUps []FollowUp `json:"follow_ups"`
	}
	if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if pres.Seq == 0 || ev.Presented != pres.Seq || ev.Revision != revB || len(ev.FollowUps) != 1 {
		t.Fatalf("AC2: review.deferred %s, want presented %d", e.Evidence, pres.Seq)
	}
}

func TestFollowUpAC3OneStoryPerFindingNamingEveryReviewer(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "delivery", revB)
	again := unchangedDoc
	again.Text = "the same line, worded otherwise"
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "reject", unchangedDoc, unchangedStyle)),
		review("approve", 2, pres, vote("grok", "reject", again)))
	land(t, f, id, revD)
	s, _ := f.Snapshot()
	got := followUps(s)
	if len(got) != 2 {
		t.Fatalf("AC3: %d follow-ups, want one per distinct finding (2)", len(got))
	}
	var doc, style *Item
	for _, child := range got {
		switch {
		case strings.Contains(child.Fields["title"], "docs at docs/SPEC.md:9"):
			doc = child
		case strings.Contains(child.Fields["title"], "style at a.go:3"):
			style = child
		}
	}
	if doc == nil || style == nil {
		t.Fatalf("AC3: follow-ups %v, %v", got[0].Fields["title"], got[1].Fields["title"])
	}
	if body := doc.Fields["body"]; !strings.Contains(body, "gemini and grok") {
		t.Fatalf("AC3: the shared finding's story does not name both reviewers: %s", body)
	}
	if body := style.Fields["body"]; !strings.Contains(body, "gemini") || strings.Contains(body, "grok") {
		t.Fatalf("AC3: a finding of one reviewer names %s", body)
	}
	pending := s.PendingFollowUps(id)
	if len(pending) != 2 || !slices.Equal(pending[0].Reviewers, []string{"gemini", "grok"}) || !slices.Equal(pending[0].Gates, []string{"cold", "approve"}) {
		t.Fatalf("AC3: pending %+v", pending)
	}
}

func TestFollowUpAC4CancelledParentRaisesNoneAndKeepsItsFindings(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "delivery", revB)
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "reject", unchangedDoc)),
		review("approve", 2, pres, vote("grok", "pass")))
	if err := f.CancelStory("bob", id, "superseded", ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if got := followUps(s); len(got) != 0 || !s.Items[id].Cancelled {
		t.Fatalf("AC4: a cancelled parent raised %+v", got)
	}
	if _, i := lastItemEvent(s, id, OpFollowUp); i >= 0 {
		t.Fatal("AC4: a follow-up event was recorded for a cancelled parent")
	}
	pending := s.PendingFollowUps(id)
	if len(pending) != 1 || pending[0].Finding.Text != "stale line" {
		t.Fatalf("AC4: the cancelled story's record lost its findings: %+v", pending)
	}
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{id}}); err == nil {
		t.Fatal("AC4: a train selected the cancelled story")
	}
}

func TestFollowUpAC1HoldNamesOnlyTheGatesThatFailed(t *testing.T) {
	f := followUpLedger(t)
	id := ""
	for round, rev := range []string{revB, revC} {
		var pres Presentation
		id, pres = atReview(t, f, id, "delivery", rev)
		recordReviews(t, f, id,
			review("cold", round+1, pres, vote("gemini", "reject", introducedBug)),
			review("approve", round+1, pres, vote("grok", "pass")))
	}
	id, pres := atReview(t, f, id, "delivery", revD)
	recordReviews(t, f, id,
		review("cold", 3, pres, vote("gemini", "reject", introducedBug)),
		review("approve", 3, pres, vote("grok", "reject", unchangedStyle)))
	s, _ := f.Snapshot()
	it := s.Items[id]
	if it.Hold == nil {
		t.Fatalf("AC1: rounds exhausted, yet the story is at %s with no hold", it.Station)
	}
	if it.Hold.Obligation != "cold" {
		t.Fatalf("AC1: the hold blames %q, want only the gate that failed (cold)", it.Hold.Obligation)
	}
	var ev struct{ Failed []struct{ Gate string } }
	if err := json.Unmarshal([]byte(it.Hold.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.Failed) != 1 || ev.Failed[0].Gate != "cold" {
		t.Fatalf("AC1: the hold's failed obligations %+v include a passing gate", ev.Failed)
	}
}

const revE = "5555555555555555555555555555555555555555"

func reworked(t *testing.T, f *Factory, workflow string) (string, Presentation) {
	t.Helper()
	id, pres := atReview(t, f, "", workflow, revB)
	recordReviews(t, f, id, review("cold", 1, pres, vote("gemini", "reject", introducedBug)), review("approve", 1, pres, vote("grok", "pass")))
	if s, _ := f.Snapshot(); s.Items[id].Station != "code" {
		t.Fatalf("round one did not return the story: %s", s.Items[id].Station)
	}
	return atReview(t, f, id, workflow, revC)
}

func tested(t *testing.T, f *Factory, id string, pres Presentation) {
	t.Helper()
	s, _ := f.Snapshot()
	if err := f.RecordChecks(s, id, []CheckResult{passing("it", pres.Revision, pres.Base)}); err != nil {
		t.Fatal(err)
	}
}

func TestFollowUpAC2AResumeToAnEarlierStationRaisesOnlyFromItsLatestPass(t *testing.T) {
	for _, to := range []string{"code"} {
		t.Run("to "+to, func(t *testing.T) {
			f := followUpLedger(t)
			id, pres := atReview(t, f, "", "twostage", revB)
			tested(t, f, id, pres)
			recordReviews(t, f, id, review("cold", 1, pres, vote("gemini", "reject", introducedBug)))
			id, pres = atReview(t, f, id, "twostage", revC)
			tested(t, f, id, pres)
			recordReviews(t, f, id, review("cold", 2, pres, vote("gemini", "reject", unchangedDoc)))
			if s, _ := f.Snapshot(); len(s.PendingFollowUps(id)) != 1 || s.Items[id].Station != "approval" {
				t.Fatalf("AC2: the deferred finding is not pending at %s", s.Items[id].Station)
			}
			recordReviews(t, f, id, review("approve", 1, pres, vote("grok", "reject", introducedBug)))
			s, _ := f.Snapshot()
			if it := s.Items[id]; it.Hold == nil {
				t.Fatalf("the approval's rejection did not hold the story at %s", it.Station)
			}
			if err := f.Resume("bob", id, Resume{Rework: true, Why: "review again"}); err != nil {
				t.Fatal(err)
			}
			if to == "code" {
				id, pres = atReview(t, f, id, "twostage", revD)
			}
			tested(t, f, id, pres)
			recordReviews(t, f, id, review("cold", 2, pres, vote("gemini", "pass")))
			recordReviews(t, f, id, review("approve", 1, pres, vote("grok", "pass")))
			land(t, f, id, revE)
			s, _ = f.Snapshot()
			if !s.Items[id].Done {
				t.Fatalf("the story did not land: %+v", s.Items[id])
			}
			if got := followUps(s); len(got) != 0 {
				t.Fatalf("AC2: a clean review after a resume to %s raised the earlier pass's findings: %+v", to, got[0].Fields["title"])
			}
		})
	}
}

func TestFollowUpAC2AResumedStationRaisesOnlyFromItsReviewAfterTheResume(t *testing.T) {
	f := followUpLedger(t)
	id, pres := reworked(t, f, "delivery")
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "pass", unchangedDoc)),
		review("approve", 2, pres, vote("grok", "reject", introducedBug)))
	id, pres = atReview(t, f, id, "delivery", revD)
	recordReviews(t, f, id,
		review("cold", 3, pres, vote("gemini", "pass", unchangedDoc)),
		review("approve", 3, pres, vote("grok", "reject", introducedBug)))
	s, _ := f.Snapshot()
	if s.Items[id].Hold == nil {
		t.Fatalf("rounds exhausted, yet the story is at %s with no hold", s.Items[id].Station)
	}
	if err := f.Resume("bob", id, Resume{Why: "review again"}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if s.Items[id].Station != "review" || len(s.PendingFollowUps(id)) != 0 {
		t.Fatalf("AC2: after the resume: %+v at %s", s.PendingFollowUps(id), s.Items[id].Station)
	}
	recordReviews(t, f, id, review("cold", 1, pres, vote("gemini", "pass")), review("approve", 1, pres, vote("grok", "pass")))
	land(t, f, id, revE)
	s, _ = f.Snapshot()
	if !s.Items[id].Done {
		t.Fatalf("the story did not land: %+v", s.Items[id])
	}
	if got := followUps(s); len(got) != 0 {
		t.Fatalf("AC2: a clean review after the resume raised the held review's findings: %+v", got[0].Fields["title"])
	}
}

func TestFollowUpAC2AReusedVerdictAfterALaunchHoldKeepsItsFindings(t *testing.T) {
	f := followUpLedger(t)
	id, pres := reworked(t, f, "delivery")
	cold := review("cold", 2, pres, vote("gemini", "reject", unchangedDoc))
	unlaunched := review("approve", 2, pres, vote("grok", "wait"))
	unlaunched.Result, unlaunched.Cause = "wait", "exec"
	unlaunched.Reviews[0].Cause = "exec"
	recordReviews(t, f, id, cold, unlaunched)
	if wrote, err := f.LaunchHold(id, "review", "grok cannot be launched", nil); err != nil || !wrote {
		t.Fatalf("launch hold: %v %v", wrote, err)
	}
	if wrote, err := f.ReleaseLaunchHold(id, "grok installed"); err != nil || !wrote {
		t.Fatalf("release: %v %v", wrote, err)
	}
	cold.Reviews[0].Reused = true
	recordReviews(t, f, id, cold, review("approve", 2, pres, vote("grok", "pass")))
	s, _ := f.Snapshot()
	if s.Items[id].Station != "approved" {
		t.Fatalf("the reviewed story is at %s", s.Items[id].Station)
	}
	land(t, f, id, revE)
	s, _ = f.Snapshot()
	got := followUps(s)
	if len(got) != 1 || !strings.Contains(got[0].Fields["title"], "docs at docs/SPEC.md:9") || !strings.Contains(got[0].Fields["body"], "gemini") {
		t.Fatalf("AC2: the reused verdict's deferred finding was not raised on landing: %d follow-ups", len(got))
	}
}

func TestFollowUpAC2AReducedStateKeepsAnActiveItemsPendingFollowUps(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "delivery", revB)
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "pass", unchangedDoc)),
		review("approve", 2, pres, vote("grok", "pass")))
	s, _ := f.Snapshot()
	full := s.PendingFollowUps(id)
	if len(full) != 1 || full[0].Finding.ID != "docs" {
		t.Fatalf("AC2: pending follow-ups %+v", full)
	}
	got := Reduce(s).PendingFollowUps(id)
	if len(got) != 1 || got[0].Finding.ID != "docs" || !slices.Equal(got[0].Reviewers, full[0].Reviewers) {
		t.Fatalf("AC2: a reduced state's pending follow-ups %+v, want %+v", got, full)
	}
}

func TestFollowUpAC1AFindingOutsideAResolutionReviewIsAFollowUpWhenItPasses(t *testing.T) {
	outside := Finding{ID: "bug", Location: "feature.go:4", Text: "outside the resolution", Scope: "introduced"}
	r := CheckResult{Gate: "cold", Kind: "judge", Result: "pass", Round: 1, Resolves: revB, Deferred: []Finding{outside},
		Reviews: []ReviewAttempt{{Agent: "gemini", Result: "reject", Findings: []Finding{outside}}}}
	got := deferredFollowUps([]CheckResult{r})
	if len(got) != 1 || got[0].Finding.Location != outside.Location || !slices.Equal(got[0].Reviewers, []string{"gemini"}) || !slices.Equal(got[0].Gates, []string{"cold"}) {
		t.Fatalf("AC1: a finding the resolution review set aside was dropped on pass: %+v", got)
	}
}
