package factory

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func failingAt(rev, base string) CheckResult {
	r := passing("it", rev, base)
	r.Result = "reject"
	return r
}

func failCandidate(t *testing.T, f *Factory, actor, id string, epoch uint64, stories []string, rev string) {
	t.Helper()
	if err := f.RecordTrain(actor, id, epoch, TrainStep{Step: StepMerged, Base: revA, Revision: rev, Stories: stories}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain(actor, id, epoch, TrainStep{Step: StepTested, Results: []CheckResult{failingAt(rev, revA)}}); err != nil {
		t.Fatal(err)
	}
}

func emptiedEvents(s *State, id string) []map[string]any {
	var out []map[string]any
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != OpTrainEmptied {
			continue
		}
		var ev map[string]any
		_ = json.Unmarshal([]byte(e.Evidence), &ev)
		out = append(out, ev)
	}
	return out
}

func reapprove(t *testing.T, f *Factory, id, from, rev string) {
	t.Helper()
	it, err := f.Claim("dev", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.Push("dev", id, n, from, rev) },
		func() error { return f.PushConfirmed("dev", id, n, rev) },
		func() error { _, err := f.Present("dev", id, n, rev); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := f.Snapshot()
	if err := f.AdvanceUngated(s, id); err != nil {
		t.Fatal(err)
	}
	if s, _ = f.Snapshot(); s.Items[id].Station != "approved" {
		t.Fatalf("%s at %s, not approved again", id, s.Items[id].Station)
	}
}

func TestAC1EmptiedCandidateClosesAndReleasesItsLockInTheExtraction(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	failCandidate(t, f, "m1", c.ID, 1, []string{a}, revB)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: a, Cause: "gates", Why: "fails with only " + a}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	it := s.Items[c.ID]
	if !it.Cancelled || it.Lease != nil || it.Hold != nil || it.CheckWait != nil || len(it.Train.Stories) != 0 ||
		!slices.Equal(it.Train.Extracted, []string{a}) || !strings.Contains(it.Train.Emptied, a) {
		t.Fatalf("emptied candidate: %+v %+v", it, it.Train)
	}
	if s.Items[a].Station != "code" {
		t.Fatalf("extracted story at %s", s.Items[a].Station)
	}
	evs := emptiedEvents(s, c.ID)
	if len(evs) != 1 {
		t.Fatalf("%d %s events, want 1", len(evs), OpTrainEmptied)
	}
	why, _ := evs[0]["why"].(string)
	extracted, _ := evs[0]["extracted"].([]any)
	if !strings.Contains(why, "extracted") || len(extracted) != 1 || extracted[0] != a || evs[0]["released"] != true {
		t.Fatalf("the emptied event names no reason or extracted stories: %+v", evs[0])
	}
	if last := s.Events[len(s.Events)-1]; last.Operation != OpTrainEmptied || last.Subject != c.ID {
		t.Fatalf("the extraction did not end with the close: %+v", last)
	}
	if _, err := f.Renew("m1", c.ID, 1); err == nil {
		t.Fatal("the emptied candidate's lease renewed")
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepWait, Cause: "x"}); err == nil {
		t.Fatal("a step was recorded on the closed candidate")
	}
}

func TestAC2EmptiedCandidateLetsTheHeldOneUnparkAndANewOneOpen(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	held, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", held.ID, 1, TrainStep{Step: StepHold, Cause: "interaction"}); err != nil {
		t.Fatal(err)
	}
	b := approvedStory(t, f, revD)
	c, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{b}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.UnparkItem("bob", held.ID, "retry"); !errors.Is(err, ErrTrainLocked) {
		t.Fatalf("unpark while %s runs: %v", c.ID, err)
	}
	failCandidate(t, f, "m2", c.ID, 1, []string{b}, revB)
	if err := f.RecordTrain("m2", c.ID, 1, TrainStep{Step: StepExtract, Story: b, Cause: "gates"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.UnparkItem("bob", held.ID, "retry"); err != nil {
		t.Fatalf("unpark after %s emptied: %v", c.ID, err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[held.ID]; it.Hold != nil || it.Station != "merge" {
		t.Fatalf("unparked candidate: %+v", it)
	}
	if claimed, err := f.ClaimTrain("m1", held.ID); err != nil || claimed.Lease == nil {
		t.Fatalf("the unparked candidate cannot run: %v", err)
	}
	if err := f.RecordTrain("m1", held.ID, 2, TrainStep{Step: StepHold, Cause: "interaction"}); err != nil {
		t.Fatal(err)
	}
	d := approvedStory(t, f, revC)
	if _, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{d}}); err != nil {
		t.Fatalf("a candidate waiting for the lock was refused: %v", err)
	}
}

func TestAC3ReapprovedStoryRidesANewCandidateNeverTheClosedOne(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	failCandidate(t, f, "m1", c.ID, 1, []string{a}, revB)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: a, Cause: "gates"}); err != nil {
		t.Fatal(err)
	}
	reapprove(t, f, a, revC, revD)
	if _, err := f.ClaimTrain("m1", c.ID); err == nil {
		t.Fatal("the closed candidate was claimed again")
	}
	s, _ := f.Snapshot()
	if carrier := s.TrainCarrying()[a]; carrier != "" {
		t.Fatalf("%s is carried by %s before any candidate selected it", a, carrier)
	}
	n, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if n.ID == c.ID || s.TrainCarrying()[a] != n.ID || n.Train.Revisions[a] != revD {
		t.Fatalf("the re-approved story rides %s (%+v), the closed one is %s", s.TrainCarrying()[a], n.Train, c.ID)
	}
	if closed := s.Items[c.ID]; !closed.Cancelled || len(closed.Train.Stories) != 0 {
		t.Fatalf("the closed candidate changed: %+v", closed.Train)
	}
}

func TestAC4CandidateKeepingAStoryKeepsTheLockAndRunsAgain(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	b := approvedStory(t, f, revD)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	failCandidate(t, f, "m1", c.ID, 1, []string{a, b}, revB)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: b, Cause: "gates"}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	it := s.Items[c.ID]
	if it.Cancelled || it.Lease == nil || it.Lease.Epoch != 1 || it.Station != "merge" || !slices.Equal(it.Train.Stories, []string{a}) || it.Train.Emptied != "" {
		t.Fatalf("candidate after one of two extracted: %+v %+v", it, it.Train)
	}
	if len(emptiedEvents(s, c.ID)) != 0 {
		t.Fatal("a candidate still carrying a story was closed as emptied")
	}
	d := approvedStory(t, f, revC)
	if _, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{d}}); !errors.Is(err, ErrTrainLocked) {
		t.Fatalf("the lock was released while %s still carries %s: %v", c.ID, a, err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revC, Stories: []string{a}}); err != nil {
		t.Fatalf("the candidate does not run again: %v", err)
	}
}
