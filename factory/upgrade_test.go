package factory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	digOld = "1111111111111111111111111111111111111111111111111111111111111111"
	digNew = "2222222222222222222222222222222222222222222222222222222222222222"
)

// upgradeLedger is postLandLedger's train whose post-land station is an
// install that settles on the upgrade, with [driver] reload = ["binary"],
// and a candidate landed and at install under m1's lease (epoch 1). now
// moves the ledger's clock.
func upgradeLedger(t *testing.T) (*Factory, string, string, *time.Time) {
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
	train.Stations["land"] = kernel.Station{Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "install"}
	train.Stations["install"] = kernel.Station{Action: "run", Command: "install", Settle: kernel.SettleUpgrade, Rounds: 2, Next: "done"}
	p.Members["self"] = kernel.Member{Commands: map[string]string{"it": "true", "land": "true", "install": "true"}}
	p.Driver.Reload = []string{kernel.ReloadBinary}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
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
	return f, c.ID, a, &now
}

func latestOf(s *State, op string) *Event {
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Operation == op {
			return &s.Events[i]
		}
	}
	return nil
}

// AC2, AC4 (story 13): at a settle = "upgrade" station a passing install
// step records the installed executable's digest and the candidate stays at
// the station, in flight, awaiting that upgrade: no claim and no other step
// is accepted for it (RecordTrain refuses another install step), until
// driver.upgraded for that digest moves it to the station's next. A ran
// step without the digests is refused.
func TestInstallStepAwaitsTheUpgradeThenMovesOnDriverUpgraded_AC2_AC4(t *testing.T) {
	f, id, _, _ := upgradeLedger(t)
	ran := TrainStep{Step: StepRan, Revision: revB, Evidence: BlobDigest([]byte("installed"))}
	if err := f.RecordTrain("m1", id, 1, ran); err == nil || !strings.Contains(err.Error(), "settles on the upgrade") {
		t.Fatalf("a ran step without digests at a settle = upgrade station: %v", err)
	}
	ran.Installed, ran.Running = digNew, digOld
	if err := f.RecordTrain("m1", id, 1, ran); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	c := s.Items[id]
	if c.Station != "install" || c.Done || c.Hold != nil || c.Train.Upgrade == nil || c.Train.Upgrade.Digest != digNew || c.Train.Upgrade.From != digOld {
		t.Fatalf("after the install step: at %s done %v hold %+v upgrade %+v", c.Station, c.Done, c.Hold, c.Train.Upgrade)
	}
	if e := latestOf(s, OpTrainStep); e == nil || !strings.Contains(e.Evidence, `"installed":"`+digNew) || !strings.Contains(e.Evidence, `"awaiting":true`) {
		t.Fatalf("the ran step does not record the installed digest: %+v", e)
	}
	if got := s.Awaiting(digNew); got == nil || got.ID != id {
		t.Fatalf("Awaiting(%s) = %v", digNew[:12], got)
	}
	// Another install step, a failure or any other step is refused; so is a claim.
	for _, step := range []TrainStep{ran, {Step: StepFailed, Cause: "post-land"}, {Step: StepWait, Cause: "place"}} {
		if err := f.RecordTrain("m1", id, 1, step); err == nil || !strings.Contains(err.Error(), "awaits the upgrade") {
			t.Fatalf("%s while awaiting the upgrade: %v", step.Step, err)
		}
	}
	if err := f.Release("m1", id, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ClaimTrain("m1", id); err == nil || !strings.Contains(err.Error(), "awaits the upgrade") {
		t.Fatalf("claim while awaiting the upgrade: %v", err)
	}
	// driver.upgraded for another digest settles nothing.
	if err := f.Upgraded("satelle", Upgrade{Host: "h", From: digOld, To: digOld}); err != nil {
		t.Fatal(err)
	}
	if s, _ = f.Snapshot(); s.Items[id].Train.Upgrade == nil {
		t.Fatal("driver.upgraded for another digest settled the candidate")
	}
	u := Upgrade{Host: "factory-host", From: digOld, To: digNew, Commit: revB, Candidate: id}
	if err := f.Upgraded("satelle", u); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	c = s.Items[id]
	if !c.Done || c.Station != "done" || c.Train.Upgrade != nil || c.Lease != nil {
		t.Fatalf("after driver.upgraded: done %v at %s upgrade %+v lease %+v", c.Done, c.Station, c.Train.Upgrade, c.Lease)
	}
	e := latestOf(s, OpDriverUpgraded)
	var ev map[string]any
	if e == nil || e.Subject != id || json.Unmarshal([]byte(e.Evidence), &ev) != nil ||
		ev["host"] != "factory-host" || ev["from"] != digOld || ev["to"] != digNew || ev["commit"] != revB || ev["candidate"] != id {
		t.Fatalf("driver.upgraded event %+v", e)
	}
}

// AC3 (story 13): an install step whose installed digest equals the one
// the driver runs (an install that installs nothing) moves the candidate to
// next in the same transaction, without waiting for driver.upgraded, and
// the member's train lock is released (another candidate may open).
func TestAnInstallThatInstallsNothingSettlesAtOnce_AC3(t *testing.T) {
	f, id, _, _ := upgradeLedger(t)
	ran := TrainStep{Step: StepRan, Revision: revB, Installed: digOld, Running: digOld}
	if err := f.RecordTrain("m1", id, 1, ran); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	c := s.Items[id]
	if !c.Done || c.Station != "done" || c.Train.Upgrade != nil || c.Lease != nil {
		t.Fatalf("an unchanged install: done %v at %s upgrade %+v lease %+v", c.Done, c.Station, c.Train.Upgrade, c.Lease)
	}
	if e := latestOf(s, OpTrainStep); e == nil || !strings.Contains(e.Evidence, `"unchanged":true`) {
		t.Fatalf("the ran step does not say nothing new was installed: %+v", e)
	}
	b := approvedStory(t, f, revD)
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{b}}); err != nil {
		t.Fatalf("the member's train lock was not released: %v", err)
	}
}

// AC2 (story 13): driver.rolled-back for the awaited digest records a fault
// with cause upgrade on the candidate and holds it at the station with the
// evidence (the to digest and the exit status the service reported); the
// landing stands.
func TestDriverRolledBackFaultsAndHoldsTheCandidate_AC2(t *testing.T) {
	f, id, story, _ := upgradeLedger(t)
	if err := f.RecordTrain("m1", id, 1, TrainStep{Step: StepRan, Revision: revB, Installed: digNew, Running: digOld}); err != nil {
		t.Fatal(err)
	}
	u := Upgrade{Host: "factory-host", From: digOld, To: digNew, Candidate: id, Status: "exit-code: exited 75"}
	if err := f.RolledBack("satelle", u); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	c := s.Items[id]
	if c.Hold == nil || c.Hold.Station != "install" || c.Hold.Obligation != UpgradeCause || c.Train.Upgrade != nil || c.Done {
		t.Fatalf("after driver.rolled-back: hold %+v upgrade %+v done %v", c.Hold, c.Train.Upgrade, c.Done)
	}
	if !strings.Contains(c.Hold.Evidence, digNew[:12]) || !strings.Contains(c.Hold.Evidence, "exited 75") {
		t.Fatalf("the hold lacks the evidence: %s", c.Hold.Evidence)
	}
	fault := latestOf(s, OpFault)
	if fault == nil || fault.Subject != id || !strings.Contains(fault.Evidence, `"cause":"upgrade"`) || !strings.Contains(fault.Evidence, digNew) {
		t.Fatalf("fault %+v", fault)
	}
	rb := latestOf(s, OpDriverRolledBack)
	if rb == nil || rb.Subject != id || !strings.Contains(rb.Evidence, `"status":"exit-code: exited 75"`) || !strings.Contains(rb.Evidence, `"to":"`+digNew) {
		t.Fatalf("driver.rolled-back event %+v", rb)
	}
	if st := s.Items[story]; !st.Done || c.Train.Landed != revB {
		t.Fatal("a rollback un-landed the candidate")
	}
	if err := f.RolledBack("satelle", Upgrade{From: "x", To: digNew}); err == nil {
		t.Fatal("an upgrade naming no digest was recorded")
	}
	if err := f.Upgraded("dev", Upgrade{From: digOld, To: digNew}); err == nil {
		t.Fatal("a principal without role driver recorded driver.upgraded")
	}
}

// AC4 (story 13): an upgrade still awaited after the infrastructure bound
// (6h) holds the candidate as infrastructure naming the digest; within the
// bound nothing changes.
func TestAnUpgradeAwaitedPastTheBoundHoldsAsInfrastructure_AC4(t *testing.T) {
	f, id, _, now := upgradeLedger(t)
	if err := f.RecordTrain("m1", id, 1, TrainStep{Step: StepRan, Revision: revB, Installed: digNew, Running: digOld}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(WaitBound - time.Minute)
	if held, err := f.HoldOverdueUpgrade("m1", id); err != nil || held {
		t.Fatalf("within the bound: held %v %v", held, err)
	}
	*now = now.Add(2 * time.Minute)
	if held, err := f.HoldOverdueUpgrade("m1", id); err != nil || !held {
		t.Fatalf("past the bound: held %v %v", held, err)
	}
	s, _ := f.Snapshot()
	c := s.Items[id]
	if c.Hold == nil || c.Hold.Obligation != "infrastructure" || c.Hold.Station != "install" || !strings.Contains(c.Hold.Evidence, digNew) {
		t.Fatalf("overdue hold %+v", c.Hold)
	}
	if held, err := f.HoldOverdueUpgrade("m1", id); err != nil || held {
		t.Fatalf("a second overdue hold: %v %v", held, err)
	}
}
