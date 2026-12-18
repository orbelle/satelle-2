package factory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func abandonLedger(t *testing.T) (*Factory, *time.Time) {
	t.Helper()
	f, now := trainLedger(t)
	for name, p := range map[string]kernel.Principal{
		"orc":   {Roles: []string{OrchestratorRole}},
		"carol": {Person: true, Roles: []string{"intake"}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	return f, now
}

func heldCandidate(t *testing.T, f *Factory, stories ...string) *Item {
	t.Helper()
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: stories})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Stories: stories}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepHold, Cause: "smoke", Why: "its check migrates the live ledger"}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if s.Items[c.ID].Hold == nil {
		t.Fatalf("candidate not held: %+v", s.Items[c.ID])
	}
	return s.Items[c.ID]
}

func subjectEvent(s *State, subject, op string) (Event, bool) {
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == subject && e.Operation == op {
			return e, true
		}
	}
	return Event{}, false
}

func TestAC1AbandonEndsAHeldCandidateKeepingItsRefAndRunningNothing(t *testing.T) {
	f, _ := abandonLedger(t)
	a := approvedStory(t, f, revC)
	c := heldCandidate(t, f, a)
	ref := TrainBranch(c.Kind, c.ID, revB)
	out, err := f.AbandonTrain("orc", c.ID, "its smoke check migrates the live ledger")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Cancelled || out.Hold != nil || out.Lease != nil || out.Train.Abandoned != "its smoke check migrates the live ledger" {
		t.Fatalf("AC1: abandoned candidate: %+v %+v", out, out.Train)
	}
	s, _ := f.Snapshot()
	it := s.Items[c.ID]
	if !it.Cancelled || it.Train.Refs[ref] != revB || it.Train.Branch != ref || it.Train.Revision != revB {
		t.Fatalf("AC1: the merge ref is not kept for inspection: %+v", it.Train)
	}
	e, ok := subjectEvent(s, c.ID, OpTrainAbandon)
	if !ok || e.Actor != "orc" || !strings.Contains(e.Evidence, ref) || !strings.Contains(e.Evidence, "live ledger") {
		t.Fatalf("AC1: train.abandon event: %+v", e)
	}
	if _, err := f.ClaimTrain("m2", c.ID); err == nil {
		t.Fatal("AC1: an abandoned candidate was claimed")
	}
	if err := f.Unpark("bob", c.ID, "run it"); err == nil {
		t.Fatal("AC1: an abandoned candidate was unparked")
	}
	if _, err := f.AbandonTrain("bob", c.ID, "again"); err == nil || !strings.Contains(err.Error(), "already abandoned") {
		t.Fatalf("AC1: a second abandon: %v", err)
	}
	if got := s.TrainCarrying()[a]; got != "" {
		t.Fatalf("AC1: %s still carried by %s", a, got)
	}
}

func TestAC1AnOwnerPersonAbandonsAndOthersAreRefused(t *testing.T) {
	f, _ := abandonLedger(t)
	a := approvedStory(t, f, revC)
	c := heldCandidate(t, f, a)
	for actor, want := range map[string]string{"dev": "lacks role", "carol": "lacks role", "m1": "lacks role", "nobody": "not declared"} {
		if _, err := f.AbandonTrain(actor, c.ID, "no"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AC1: %s abandoned: %v", actor, err)
		}
	}
	if _, err := f.AbandonTrain("bob", c.ID, "  "); err == nil || !strings.Contains(err.Error(), "--why") {
		t.Fatalf("AC1: an empty reason: %v", err)
	}
	if _, err := f.AbandonTrain("bob", a, "a story"); err == nil || !strings.Contains(err.Error(), "no release candidate") {
		t.Fatalf("AC1: a story abandoned as a candidate: %v", err)
	}
	if _, err := f.AbandonTrain("bob", c.ID, "the owner ends it"); err != nil {
		t.Fatalf("AC1: the owner: %v", err)
	}
}

func TestAC2AbandonReturnsEachStoryToApprovedForALaterTrain(t *testing.T) {
	f, _ := abandonLedger(t)
	a := approvedStory(t, f, revC)
	b := approvedStory(t, f, revD)
	c := heldCandidate(t, f, a, b)
	if _, err := f.AbandonTrain("orc", c.ID, "superseded store"); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	for _, id := range []string{a, b} {
		it := s.Items[id]
		if it.Station != "approved" || it.Cancelled || it.Done || it.Hold != nil || it.Lease != nil || s.TrainCarrying()[id] != "" {
			t.Fatalf("AC2: %s after abandon: %+v", id, it)
		}
		e, ok := subjectEvent(s, id, OpTrainRelease)
		var ev struct{ Candidate, Why, Approved string }
		if !ok || json.Unmarshal([]byte(e.Evidence), &ev) != nil || ev.Candidate != c.ID || ev.Why != "superseded store" || e.Station != "approved" {
			t.Fatalf("AC2: %s release event: %+v", id, e)
		}
	}
	later, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{b}})
	if err != nil {
		t.Fatalf("AC2: a later train could not carry %s: %v", b, err)
	}
	if later.ID == c.ID || later.Train.Revisions[b] != revD {
		t.Fatalf("AC2: later train: %+v", later.Train)
	}
}

func TestAC3AbandonRefusesARunningCandidateNamingPark(t *testing.T) {
	f, now := abandonLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.AbandonTrain("orc", c.ID, "stop it")
	if err == nil || !strings.Contains(err.Error(), "satelle park "+c.ID) {
		t.Fatalf("AC3: a running candidate: %v", err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[c.ID]; it.Cancelled || it.Lease == nil {
		t.Fatalf("AC3: the refusal changed the candidate: %+v", it)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	if err := f.Park("orc", c.ID, "hold before abandoning"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AbandonTrain("orc", c.ID, "parked first"); err != nil {
		t.Fatalf("AC3: a parked candidate: %v", err)
	}
}

func TestAC5AbandonedCandidatesStoryIsCancelledSupersededAndLandedOneRefused(t *testing.T) {
	f, _ := abandonLedger(t)
	a := approvedStory(t, f, revC)
	replacement := approvedStory(t, f, revD)
	c := heldCandidate(t, f, a)
	if err := f.CancelStory("orc", a, "superseded", replacement); err == nil || !strings.Contains(err.Error(), "candidate abandon "+c.ID) {
		t.Fatalf("AC5: cancelling a carried story: %v", err)
	}
	if _, err := f.AbandonTrain("orc", c.ID, "its check harms live state"); err != nil {
		t.Fatal(err)
	}
	if err := f.CancelStory("orc", a, "superseded by the Postgres store", replacement); err != nil {
		t.Fatalf("AC5: cancel --superseded-by after abandon: %v", err)
	}
	s, _ := f.Snapshot()
	if !s.Items[a].Cancelled {
		t.Fatalf("AC5: %s not cancelled", a)
	}

	landed, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{replacement}})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []TrainStep{
		{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{replacement}},
		{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}},
		{Step: StepLanded, Revision: revB},
	} {
		if err := f.RecordTrain("m1", landed.ID, 1, step); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.AbandonTrain("bob", landed.ID, "too late"); err == nil || !strings.Contains(err.Error(), "landed") {
		t.Fatalf("AC5: a landed candidate: %v", err)
	}
}

func TestAC1AnOrchestratorWhoPerformedACarriedStoryIsRefused(t *testing.T) {
	f, _ := abandonLedger(t)
	if err := f.AddPrincipal("bob", "orcdev", kernel.Principal{Roles: []string{"developer", OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	a := approvedStory(t, f, revC)
	mine := approvedStoryBy(t, f, "orcdev", revD, "")
	c := heldCandidate(t, f, a, mine)
	_, err := f.AbandonTrain("orcdev", c.ID, "my own work")
	if err == nil || !strings.Contains(err.Error(), "performed or reviewed "+mine) {
		t.Fatalf("AC1: an orchestrator abandoned a candidate carrying its own work: %v", err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[c.ID]; it.Cancelled || it.Hold == nil || s.TrainCarrying()[mine] != c.ID {
		t.Fatalf("AC1: the refusal changed the candidate: %+v", it)
	}
	if _, err := f.AbandonTrain("orc", c.ID, "another orchestrator ends it"); err != nil {
		t.Fatalf("AC1: another orchestrator: %v", err)
	}
}
