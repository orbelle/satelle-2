package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// postLandLedger is trainLedger's policy with a post-land station after
// land: rebuild runs the member's rebuild command, rounds 2, then done.
func postLandLedger(t *testing.T) *Factory {
	t.Helper()
	f := ownedLedger(t)
	now := time.Now()
	f.Clock = func() time.Time { return now }
	for name, roles := range map[string][]string{"dev": {"developer"}, "m1": {DriverRole}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	p := trainProcess(kernel.Enforce)
	train := p.Workflows["ship"]
	train.Stations["land"] = kernel.Station{Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "rebuild"}
	train.Stations["rebuild"] = kernel.Station{Action: "run", Command: "rebuild", Rounds: 2, Next: "done"}
	p.Members["self"] = kernel.Member{Commands: map[string]string{"it": "true", "land": "true", "rebuild": "true"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

// AC2 (ledger): a landing whose next station is a post-land station records
// the carried stories done at the landed revision first, and the candidate
// moves on to the post-land station keeping its lease. There, only ran,
// failed, hold and wait are recorded: a rebuild, an extraction or a second
// landing is refused, so nothing un-lands. A failed command counts a round
// and holds past the station's rounds with the stories still done; unpark
// keeps the candidate at the post-land station; ran moves it to done and
// releases its lease.
func TestPostLandStationKeepsTheLandingAndHoldsOnFailure(t *testing.T) {
	f := postLandLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []TrainStep{
		{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a}},
		{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}},
		{Step: StepLanded, Revision: revB},
	} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err != nil {
			t.Fatalf("%s: %v", step.Step, err)
		}
	}
	s, _ := f.Snapshot()
	story, cand := s.Items[a], s.Items[c.ID]
	if !story.Done || story.Revision != revB {
		t.Fatalf("the landed story is not done at the landed revision: done %v at %s revision %s", story.Done, story.Station, story.Revision)
	}
	if cand.Station != "rebuild" || cand.Done || cand.Train.Landed != revB || cand.Lease == nil || cand.Lease.Epoch != 1 || cand.Lease.Owner != "m1" {
		t.Fatalf("candidate after landing: at %s done %v landed %s lease %+v", cand.Station, cand.Done, cand.Train.Landed, cand.Lease)
	}
	for _, step := range []TrainStep{
		{Step: StepRebuild, Cause: "main moved"},
		{Step: StepExtract, Story: a, Cause: "gates"},
		{Step: StepLanded, Revision: revB},
		{Step: StepMerged, Base: revA, Revision: revD, Stories: []string{a}},
	} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err == nil || !strings.Contains(err.Error(), "after the landing only") {
			t.Fatalf("%s after the landing: %v", step.Step, err)
		}
	}
	out := BlobDigest([]byte("make: *** [build] Error 1"))
	failed := TrainStep{Step: StepFailed, Cause: "post-land", Why: "rebuild failed", Evidence: out}
	if err := f.RecordTrain("m1", c.ID, 1, failed); err != nil {
		t.Fatal(err)
	}
	if s, _ = f.Snapshot(); s.Items[c.ID].Hold != nil || s.Items[c.ID].Rejections["rebuild"] != 1 {
		t.Fatalf("first failure within rounds: hold %+v rejections %v", s.Items[c.ID].Hold, s.Items[c.ID].Rejections)
	}
	if err := f.RecordTrain("m1", c.ID, 1, failed); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	cand, story = s.Items[c.ID], s.Items[a]
	if cand.Hold == nil || cand.Hold.Station != "rebuild" || !strings.Contains(cand.Hold.Obligation, "post-land") ||
		!strings.Contains(cand.Hold.Recovery, "stay done") || cand.Lease != nil {
		t.Fatalf("past its rounds the candidate holds at rebuild: %+v lease %+v", cand.Hold, cand.Lease)
	}
	if !story.Done || story.Revision != revB || cand.Train.Landed != revB {
		t.Fatalf("a failed post-land command reverted the landing: story done %v revision %s, landed %s", story.Done, story.Revision, cand.Train.Landed)
	}
	if !strings.Contains(cand.Hold.Evidence, out) {
		t.Fatalf("the hold does not carry the command's output blob: %s", cand.Hold.Evidence)
	}
	if err := f.Unpark("bob", c.ID, "fixed the build"); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	cand = s.Items[c.ID]
	if cand.Station != "rebuild" || cand.Train.Landed != revB || cand.Train.Revision != revB || cand.Rejections["rebuild"] != 0 {
		t.Fatalf("unpark rebuilt a landed candidate: at %s train %+v rejections %v", cand.Station, cand.Train, cand.Rejections)
	}
	claimed, err := f.ClaimTrain("m1", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	ran := BlobDigest([]byte("built"))
	if err := f.RecordTrain("m1", c.ID, claimed.Epoch, TrainStep{Step: StepRan, Revision: revD, Evidence: ran}); err == nil {
		t.Fatal("a post-land step naming another revision was recorded")
	}
	if err := f.RecordTrain("m1", c.ID, claimed.Epoch, TrainStep{Step: StepRan, Revision: revB, Evidence: ran}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if cand = s.Items[c.ID]; !cand.Done || cand.Station != "done" || cand.Lease != nil {
		t.Fatalf("after ran: done %v at %s lease %+v", cand.Done, cand.Station, cand.Lease)
	}
	last := s.Events[len(s.Events)-2] // the train.step before the advance
	if last.Operation != OpTrainStep || !strings.Contains(last.Evidence, `"step":"ran"`) || !strings.Contains(last.Evidence, ran) {
		t.Fatalf("the ran step does not carry its evidence: %+v", last)
	}
}

// AC2 (ledger): a landing whose next station is terminal still releases
// the lease and finishes the candidate at once; ran is refused anywhere but
// a post-land station.
func TestLandingToDoneIsUnchanged(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepRan, Revision: revB}); err == nil {
		t.Fatal("ran was recorded at a station that runs no post-land command")
	}
	for _, step := range []TrainStep{{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}}, {Step: StepLanded, Revision: revB}} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := f.Snapshot()
	if cand := s.Items[c.ID]; !cand.Done || cand.Lease != nil {
		t.Fatalf("landing to done: done %v lease %+v", cand.Done, cand.Lease)
	}
}
