package driver

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func stepAt(t *testing.T, f *factory.Factory, tr *Train, p kernel.Process, id string) *step {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	flow := p.Workflows[it.Workflow]
	return &step{t: tr, ctx: t.Context(), s: s, pol: &policy.Policy{Process: p, Revision: revA}, it: it, flow: flow, st: flow.Stations[it.Station], epoch: 1}
}

func within(t *testing.T, what string, got, from, to time.Time) {
	t.Helper()
	if got.IsZero() || got.Before(from) || got.After(to) {
		t.Fatalf("AC1: after %s Train.Next is %v, want a deadline between %v and %v", what, got, from, to)
	}
}

func TestAC1TrainNextHoldsTheRetryOfACandidateThatWaited(t *testing.T) {
	f, p, _, c := trainAtCheck(t)
	tr := &Train{Ledger: f, Actor: "m1", Control: t.TempDir(), RetryWait: 3 * time.Minute}
	if !tr.Next().IsZero() {
		t.Fatalf("AC1: a train that has done nothing has a deadline %v", tr.Next())
	}
	before := time.Now()
	if _, err := stepAt(t, f, tr, p, c.ID).wait("place", "no checkout"); err != nil {
		t.Fatal(err)
	}
	within(t, "a wait", tr.Next(), before.Add(3*time.Minute), time.Now().Add(3*time.Minute))
}

func TestAC1TrainNextHoldsTheGateTimeoutOfAProbesFirstWait(t *testing.T) {
	f, p, story, c := trainAtCheck(t)
	failing := factory.CheckResult{Gate: "it", Kind: "check", Mode: kernel.Enforce, Result: "reject", Revision: revB, Base: revA, Policy: revA,
		GateDigest: factory.BlobDigest([]byte("g")), Output: factory.BlobDigest([]byte("o"))}
	if err := f.RecordTrain("m1", c.ID, 1, factory.TrainStep{Step: factory.StepTested, Results: []factory.CheckResult{failing}}); err != nil {
		t.Fatal(err)
	}
	tr := &Train{Ledger: f, Actor: "m1", Control: t.TempDir(), RetryWait: 24 * time.Hour}
	x := stepAt(t, f, tr, p, c.ID)
	if x.it.Train.Failed != revB {
		t.Fatalf("the candidate is not isolating: %+v", x.it.Train)
	}
	if x.it.CheckWait != nil {
		t.Fatalf("the candidate already waits: %+v", x.it.CheckWait)
	}
	before := time.Now()
	waits := []factory.CheckResult{{Gate: "it", Kind: "check", Mode: kernel.Enforce, Result: "wait", Cause: "queue"}}
	if _, err := x.probeWait(factory.TrainProbe{Without: story}, waits); err != nil {
		t.Fatal(err)
	}
	timeout := factory.GatesTimeout(p.Gates, x.st.Gates)
	within(t, "a probe's first wait", tr.Next(), before.Add(timeout), time.Now().Add(timeout))
}

func TestAC1TrainNextHoldsTheBoundOfAnAwaitedUpgrade(t *testing.T) {
	f, p, _, c := trainAtCheckOf(t, func(p *kernel.Process) {
		ship := p.Workflows["ship"]
		ship.Stations["land"] = kernel.Station{Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "install"}
		ship.Stations["install"] = kernel.Station{Action: "run", Command: "install", Settle: kernel.SettleUpgrade, Rounds: 2, Next: "done"}
		p.Members["self"] = kernel.Member{Commands: map[string]string{"it": "true", "land": "true", "install": "true"}}
		p.Driver.Reload = []string{kernel.ReloadBinary}
	})
	passed := factory.CheckResult{Gate: "it", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: revB, Base: revA, Policy: revA,
		GateDigest: factory.BlobDigest([]byte("g")), Output: factory.BlobDigest([]byte("o"))}
	for _, st := range []factory.TrainStep{{Step: factory.StepTested, Results: []factory.CheckResult{passed}}, {Step: factory.StepLanded, Revision: revB}} {
		if err := f.RecordTrain("m1", c.ID, 1, st); err != nil {
			t.Fatalf("%s: %v", st.Step, err)
		}
	}
	bin := filepath.Join(t.TempDir(), "satelle")
	if err := os.WriteFile(bin, []byte("a newer build"), 0700); err != nil {
		t.Fatal(err)
	}
	running := filepath.Join(t.TempDir(), "satelle")
	if err := os.WriteFile(running, []byte("the running build"), 0700); err != nil {
		t.Fatal(err)
	}
	digest, err := Digest(running)
	if err != nil {
		t.Fatal(err)
	}
	tr := &Train{Ledger: f, Actor: "m1", Control: t.TempDir(), RetryWait: 24 * time.Hour, Bin: bin,
		Running: func() string { return digest }}
	x := stepAt(t, f, tr, p, c.ID)
	if x.it.Station != "install" {
		t.Fatalf("the candidate is at %s, not install", x.it.Station)
	}
	before := time.Now()
	moved, err := x.settleUpgrade(factory.TrainStep{Step: factory.StepRan, Revision: revB, Evidence: factory.BlobDigest([]byte("installed"))})
	if err != nil || moved {
		t.Fatalf("an install of a newer build did not await its upgrade: moved %v, %v", moved, err)
	}
	within(t, "an awaited upgrade", tr.Next(), before.Add(factory.WaitBound), time.Now().Add(factory.WaitBound))
}
