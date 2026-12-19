package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// trainLedger is a ledger with a story workflow (code -> approved, a wait)
// and a train workflow: select at approved, merge, a gated isolate
// station, land. Principals: dev (developer), m1 and m2 (driver).
func trainLedger(t *testing.T) (*Factory, *time.Time) {
	t.Helper()
	return trainLedgerMode(t, kernel.Enforce)
}

// trainProcess is trainLedger's policy, its gate it in mode.
func trainProcess(mode kernel.Mode) kernel.Process {
	story := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	train := kernel.Flow{Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
		"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Station: "approved", Max: 2}, Next: "merge"},
		"merge":  {Action: "merge", Extract: "code", Next: "check"},
		"check":  {Action: "isolate", Gates: []string{"it"}, Extract: "code", Failure: "merge", Rounds: 2, Next: "land"},
		"land":   {Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "done"},
		"done":   {Terminal: true}}}
	p := process(story, train)
	p.Gates = map[string]kernel.Gate{"it": {Kind: "check", Command: "it", Mode: mode}}
	p.Members["self"] = kernel.Member{Commands: map[string]string{"it": "true", "land": "true"}}
	return p
}

func trainLedgerMode(t *testing.T, mode kernel.Mode) (*Factory, *time.Time) {
	t.Helper()
	return trainLedgerOf(t, trainProcess(mode))
}

// trainLedgerOf is a ledger with principals dev, m1 and m2 and policy p.
func trainLedgerOf(t *testing.T, p kernel.Process) (*Factory, *time.Time) {
	t.Helper()
	f := ownedLedger(t)
	now := time.Now()
	f.Clock = func() time.Time { return now }
	for name, roles := range map[string][]string{"dev": {"developer"}, "m1": {DriverRole}, "m2": {DriverRole}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f, &now
}

var raised int

// approvedStory works a story to approved with recorded revision rev.
func approvedStory(t *testing.T, f *Factory, rev string) string {
	t.Helper()
	return approvedStoryOn(t, f, rev, "")
}

// approvedStoryOn works a story on workflow (the default when empty) to
// approved with recorded revision rev.
func approvedStoryOn(t *testing.T, f *Factory, rev, workflow string) string {
	t.Helper()
	return approvedStoryBy(t, f, "dev", rev, workflow)
}

func approvedStoryBy(t *testing.T, f *Factory, dev, rev, workflow string) string {
	t.Helper()
	raised++
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: fmt.Sprintf("story %d", raised), Workflow: workflow, Body: "## Intent\ns\n"})
	if err != nil {
		t.Fatal(err)
	}
	it, err := f.Claim(dev, Claim{Item: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree(dev, r.ID, n, "story/"+r.ID, revB) },
		func() error { return f.Push(dev, r.ID, n, "", rev) },
		func() error { return f.PushConfirmed(dev, r.ID, n, rev) },
		func() error { _, err := f.Present(dev, r.ID, n, rev); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := f.Snapshot()
	if err := f.AdvanceUngated(s, r.ID); err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func passing(gate, rev, base string) CheckResult {
	return CheckResult{Gate: gate, Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: rev, Base: base, Policy: revA,
		GateDigest: BlobDigest([]byte("g")), Output: BlobDigest([]byte("o"))}
}

func TestTrainLockFenceAndLanding(t *testing.T) {
	f, now := trainLedger(t)
	a := approvedStory(t, f, revC)
	b := approvedStory(t, f, revD)
	sel := TrainStep{Step: StepSelect, Stories: []string{a, b}}
	if _, err := f.OpenTrain("bob", "ship", "self", sel); err == nil {
		t.Fatal("a person opened a train")
	}
	if _, err := f.OpenTrain("dev", "ship", "self", sel); err == nil {
		t.Fatal("a principal without role driver opened a train")
	}
	if _, err := f.OpenTrain("m1", "delivery", "self", sel); err == nil {
		t.Fatal("a workflow that does not select opened as a train")
	}
	c, err := f.OpenTrain("m1", "ship", "self", sel)
	if err != nil {
		t.Fatal(err)
	}
	if c.Station != "merge" || len(c.Train.Stories) != 2 || c.Train.Revisions[a] != revC || c.Train.Branch != "" {
		t.Fatalf("opened %+v %+v", c, c.Train)
	}
	if _, err := f.OpenTrain("m2", "ship", "self", TrainStep{}); !errors.Is(err, ErrTrainLocked) {
		t.Fatalf("second candidate for the member main: %v", err)
	}
	if _, err := f.ClaimTrain("m2", c.ID); !errors.Is(err, ErrLeased) {
		t.Fatalf("claimed a live train lease: %v", err)
	}
	merged := TrainStep{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a, b}}
	if err := f.RecordTrain("m2", c.ID, 1, merged); !errors.Is(err, ErrFenced) {
		t.Fatalf("a non-holder recorded a step: %v", err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepLanded, Revision: revB}); err == nil {
		t.Fatal("landed at the merge station")
	}
	// The holder's lease lapses: m2 claims, m1 is fenced.
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	c2, err := f.ClaimTrain("m2", c.ID)
	if err != nil || c2.Lease.Epoch != 2 {
		t.Fatalf("claim after expiry: %v", err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, merged); !errors.Is(err, ErrFenced) {
		t.Fatalf("the fenced holder recorded a step: %v", err)
	}
	if err := f.RecordTrain("m2", c.ID, 2, merged); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m2", c.ID, 2, TrainStep{Step: StepTested, Results: []CheckResult{passing("it", revC, revA)}}); err == nil {
		t.Fatal("evidence of another revision was accepted")
	}
	if err := f.RecordTrain("m2", c.ID, 2, TrainStep{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m2", c.ID, 2, TrainStep{Step: StepLanded, Revision: revC}); err == nil {
		t.Fatal("landed a revision other than the tested one")
	}
	if err := f.RecordTrain("m2", c.ID, 2, TrainStep{Step: StepLanded, Revision: revB}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	for _, id := range []string{a, b} {
		if it := s.Items[id]; !it.Done || it.Revision != revB || it.Station != "done" {
			t.Fatalf("%s after landing: %+v", id, it)
		}
	}
	if it := s.Items[c.ID]; !it.Done || it.Lease != nil || it.Train.Landed != revB {
		t.Fatalf("candidate after landing: %+v", it)
	}
	// The lock is free again.
	d := approvedStory(t, f, revD)
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{d}}); err != nil {
		t.Fatal(err)
	}
}

func TestTrainExtractRebuildAndHold(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	b := approvedStory(t, f, revD)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	// A conflict at merge: the story returns to code with no round; the
	// candidate stays at merge without it.
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: b, Cause: "conflict"}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if s.Items[b].Station != "code" || s.Items[c.ID].Station != "merge" || len(s.Items[c.ID].Train.Stories) != 1 || s.Items[c.ID].Rejections["merge"] != 0 {
		t.Fatalf("after conflict: %s %+v", s.Items[b].Station, s.Items[c.ID])
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
	failing := passing("it", revB, revA)
	failing.Result = "reject"
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{failing}}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[c.ID]; it.Station != "check" || it.Train.Failed != revB {
		t.Fatalf("an enforced rejection did not stay for isolation: %+v", it.Train)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: a, Cause: "integration"}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[c.ID]; !it.Cancelled || it.Lease != nil || len(it.Train.Stories) != 0 || it.Rejections["check"] != 1 {
		t.Fatalf("emptied candidate: %+v %+v", it, it.Train)
	}
	d := approvedStory(t, f, revD)
	held, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{d}})
	if err != nil {
		t.Fatalf("an emptied candidate kept the lock: %v", err)
	}
	if err := f.RecordTrain("m1", held.ID, 1, TrainStep{Step: StepHold, Cause: "interaction"}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[held.ID]; it.Hold == nil || it.Lease != nil {
		t.Fatalf("hold: %+v", it)
	}
	e := approvedStory(t, f, revD)
	if _, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{e}}); err != nil {
		t.Fatalf("a held candidate kept the lock: %v", err)
	}
	if !strings.Contains(s.Items[held.ID].Hold.Obligation, "interaction") {
		t.Fatal(s.Items[held.ID].Hold)
	}
}

// sourcedLedger is trainLedger with a second story workflow, other, that
// also declares approved, and a train whose select rule names workflow.
func sourcedLedger(t *testing.T, workflow string) *Factory {
	t.Helper()
	p := trainProcess(kernel.Enforce)
	other := p.Workflows["delivery"]
	other.Name = "other"
	p.Workflows["other"] = other
	train := p.Workflows["ship"]
	gather := train.Stations["gather"]
	gather.Select.Workflow = workflow
	train.Stations["gather"] = gather
	f, _ := trainLedgerOf(t, p)
	return f
}

// AC1 (ledger side), AC2 (sto_b609940b): a select rule naming workflow
// delivery accepts a delivery story and refuses a story waiting at
// approved on workflow other, naming the workflow it expects, both when
// OpenTrain selects and when RecordTrain records the select step.
func TestTrainSelectsOnlyFromTheNamedWorkflow(t *testing.T) {
	f := sourcedLedger(t, "delivery")
	a := approvedStoryOn(t, f, revC, "delivery")
	o := approvedStoryOn(t, f, revD, "other")
	s, _ := f.Snapshot()
	if s.Items[a].Workflow != "delivery" || s.Items[o].Workflow != "other" || s.Items[o].Station != "approved" {
		t.Fatalf("fixture: %+v %+v", s.Items[a], s.Items[o])
	}
	_, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a, o}})
	if err == nil || !strings.Contains(err.Error(), o) || !strings.Contains(err.Error(), "not on workflow delivery") {
		t.Fatalf("OpenTrain selected a story of workflow other: %v", err)
	}
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{})
	if err != nil {
		t.Fatal(err)
	}
	err = f.RecordTrain("m1", c.ID, c.Epoch, TrainStep{Step: StepSelect, Stories: []string{o}})
	if err == nil || !strings.Contains(err.Error(), "not on workflow delivery") {
		t.Fatalf("RecordTrain selected a story of workflow other: %v", err)
	}
	if err := f.RecordTrain("m1", c.ID, c.Epoch, TrainStep{Step: StepSelect, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if got := s.Items[c.ID].Train.Stories; len(got) != 1 || got[0] != a {
		t.Fatalf("carried %v", got)
	}
	if s.Items[o].Station != "approved" || s.TrainCarrying()[o] != "" {
		t.Fatalf("the other story moved or is carried: %+v", s.Items[o])
	}
}

// AC5 (sto_b609940b): with no select.workflow and a single supplying
// workflow, the ledger selects from it as before.
func TestTrainSelectsWithoutWorkflowFromTheOnlySource(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
}

// AC5 (sto_b609940b): a train policy that omits select.workflow seals the
// same snapshot bytes as before Selection.Workflow existed, so a ledger
// sealed by the earlier release still verifies instead of reading as
// tampered.
func TestTrainSelectWithoutWorkflowKeepsTheSealedEncoding(t *testing.T) {
	f, _ := trainLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// The Selection encoding before the Workflow field was added.
	legacy, err := json.Marshal(struct {
		Kind, Station string
		Min, Max      int
		MaxWait       string
	}{Kind: "story", Station: "approved", Max: 2})
	if err != nil {
		t.Fatal(err)
	}
	fold := *s
	fold.Integrity, fold.Events = "", nil
	b, err := json.Marshal(fold)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, legacy) || bytes.Contains(b, []byte(`"Workflow":""`)) {
		t.Fatalf("select encoding changed; want %s in the sealed snapshot", legacy)
	}
	if err := VerifyReplica(s); err != nil {
		t.Fatal(err)
	}
}

// AC4: a candidate's same gate wait again before WaitBound appends no
// train event and keeps its start. AC5: a wait on another cause, a wait
// past its bound and then a pass are each recorded, the pass advancing the
// candidate as before.
func TestTrainTestedRecordsAnUnchangedWaitOnce(t *testing.T) {
	f, now := trainLedger(t)
	c, _, _ := openMerged(t, f)
	waiting := func(cause string) TrainStep {
		r := passing("it", revB, revA)
		r.Result, r.Cause, r.Exit = "wait", cause, -1
		return TrainStep{Step: StepTested, Results: []CheckResult{r}}
	}
	events := func() int {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return itemEvents(s, c.ID)
	}
	if err := f.RecordTrain("m1", c.ID, 1, waiting("queue")); err != nil {
		t.Fatal(err)
	}
	first := *candidate(t, f, c.ID).CheckWait
	n := events()
	for sweep := 1; sweep <= 3; sweep++ {
		*now = now.Add(time.Second)
		if err := f.RecordTrain("m1", c.ID, 1, waiting("queue")); err != nil {
			t.Fatal(err)
		}
		if got := events(); got != n {
			t.Fatalf("AC4: sweep %d appended %d events for an unchanged wait", sweep, got-n)
		}
		if w := candidate(t, f, c.ID).CheckWait; !w.Unchanged(&first) {
			t.Fatalf("AC4: sweep %d changed the wait %+v, was %+v", sweep, w, first)
		}
	}
	if err := f.RecordTrain("m1", c.ID, 1, waiting("launch")); err != nil {
		t.Fatal(err)
	}
	if got := events(); got != n+1 {
		t.Fatalf("AC5: a wait on another cause appended %d events, want 1", got-n)
	}
	n = events()
	// The wait reaches its bound (moved back, so the train lease holds).
	if err := f.update(func(s *State) error {
		s.touch(c.ID)
		s.Items[c.ID].CheckWait.Since = now.Add(-WaitBound - time.Second)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, waiting("launch")); err != nil {
		t.Fatal(err)
	}
	if got := events(); got != n+1 {
		t.Fatalf("AC5: a wait past WaitBound appended %d events, want 1", got-n)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}}); err != nil {
		t.Fatal(err)
	}
	if it := candidate(t, f, c.ID); it.Station != "land" || it.CheckWait != nil {
		t.Fatalf("AC5: a pass after the wait did not advance: %s %+v", it.Station, it.CheckWait)
	}
}
