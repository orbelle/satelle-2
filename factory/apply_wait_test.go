package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	olderApplyWait = "the apply action is not built yet; a person with role owner runs satelle land "
	applyWait      = "the apply action is not built yet; an orchestrator, or a person with role owner, runs SATELLE_ITEM="
)

func (x *orchestration) landedAtApply(title string) string {
	x.t.Helper()
	change := x.raise("bob", title, "substrate")
	x.perform("dev", change)
	x.check(change)
	if err := x.f.RecordLanding("orc", change, 0, revC); err != nil {
		x.t.Fatal(err)
	}
	if it := x.state().Items[change]; it.Station != "apply" {
		x.t.Fatalf("%s at %s, not apply", change, it.Station)
	}
	return change
}

func (x *orchestration) driverWaits(id, cause string) {
	x.t.Helper()
	if wrote, err := x.f.DriverWait(id, "apply", cause); err != nil || !wrote {
		x.t.Fatalf("driver wait at apply: %v %v", wrote, err)
	}
}

func (x *orchestration) applyWhenClear(id string) (ApplyReport, error) {
	return x.f.ApplyPolicyWhen("orc", ApplyRequest{Via: id, WhenClear: true}, source(x.candidate, revC, nil))
}

func TestAC1AnOrchestratorAppliesAnItemWaitingAtApplyForItsApply(t *testing.T) {
	x := newOrchestration(t)
	change := x.landedAtApply("a process change")
	x.driverWaits(change, applyWait+change+" satelle policy apply "+revC+" --when-clear")
	if err := x.state().MayApply("orc", change); err != nil {
		t.Fatalf("AC1: MayApply refused the driver's apply wait: %v", err)
	}
	rep, err := x.applyWhenClear(change)
	if err != nil || rep.Via != change || rep.Revision != revC || rep.Pending != nil {
		t.Fatalf("AC1: apply %+v %v", rep, err)
	}
	x.recordedBy("policy.apply", revC, "orc")
	it := x.state().Items[change]
	if !it.Done || it.Station != "done" || it.CheckWait != nil {
		t.Fatalf("AC1: after apply %s at %s, done %v, wait %+v", change, it.Station, it.Done, it.CheckWait)
	}
}

func TestAC1AnOrchestratorsApplyThroughTheApplyWaitIsPendingThenAdvances(t *testing.T) {
	x := newOrchestration(t)
	x.candidate.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true", "test": "go test ./...", "lint": "true"}}
	change := x.landedAtApply("a process change")
	busy := x.raise("bob", "waits on its gates", "substrate")
	x.perform("dev", busy)
	x.driverWaits(change, applyWait+change+" satelle policy apply "+revC+" --when-clear")
	rep, err := x.applyWhenClear(change)
	if err != nil || rep.Pending == nil || rep.Pending.Via != change || len(rep.Pending.Waits) != 1 || rep.Pending.Waits[0] != busy {
		t.Fatalf("AC1: apply while %s waits: %+v %v", busy, rep.Pending, err)
	}
	x.driverWaits(change, "its policy apply of "+short(revC)+" is pending; the driver applies it once no gate run it changes is in flight")
	rep, err = x.applyWhenClear(change)
	if err != nil || rep.Pending == nil || rep.Pending.Via != change {
		t.Fatalf("AC1: the same command again while pending: %+v %v", rep.Pending, err)
	}
	x.check(busy)
	if _, err := x.f.ApplyPending(source(x.candidate, revC, nil)); err != nil {
		t.Fatalf("AC1: pending apply: %v", err)
	}
	if it := x.state().Items[change]; !it.Done || it.CheckWait != nil {
		t.Fatalf("AC1: once applied %s at %s, done %v, wait %+v", change, it.Station, it.Done, it.CheckWait)
	}
}

func TestAC2AnItemAtApplyWaitingOnAGateOrHeldIsRefusedNamingIt(t *testing.T) {
	for name, c := range map[string]struct {
		wait  *CheckWait
		hold  bool
		names string
	}{
		"a gate of the apply station": {wait: &CheckWait{Gate: "unit", Cause: "the runner is busy"}, names: "unit: the runner is busy"},
		"the andon cord":              {wait: &CheckWait{Gate: "andon", Cause: "req_12345678 is open"}, names: "andon: req_12345678 is open"},
		"held":                        {hold: true, names: "is held at apply"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newOrchestration(t)
			change := x.landedAtApply("a process change")
			if c.hold {
				if _, err := x.f.DriverHold(change, "apply", "the apply is wrong"); err != nil {
					t.Fatal(err)
				}
			} else if err := x.f.update(func(s *State) error { s.touch(change); s.Items[change].CheckWait = c.wait; return nil }); err != nil {
				t.Fatal(err)
			}
			before := len(x.state().Events)
			if err := x.state().MayApply("orc", change); err == nil || !strings.Contains(err.Error(), c.names) {
				t.Fatalf("AC2: MayApply: %v", err)
			}
			if _, err := x.applyWhenClear(change); err == nil || !strings.Contains(err.Error(), "passed every gate") || !strings.Contains(err.Error(), c.names) {
				t.Fatalf("AC2: apply: %v", err)
			}
			if after := len(x.state().Events); after != before {
				t.Fatalf("AC2: a refused apply recorded %d events", after-before)
			}
			if it := x.state().Items[change]; it.Station != "apply" {
				t.Fatalf("AC2: %s moved to %s", change, it.Station)
			}
		})
	}
}

func TestAC2AnItemWaitingOnTheDriverAtAnotherStationIsStillRefused(t *testing.T) {
	x := newOrchestration(t)
	change := x.raise("bob", "waits at land", "substrate")
	x.perform("dev", change)
	x.check(change)
	if _, err := x.f.DriverWait(change, "land", "the main checkout is busy"); err != nil {
		t.Fatal(err)
	}
	if err := x.state().MayLand("orc", change); err == nil || !strings.Contains(err.Error(), "the main checkout is busy") {
		t.Fatalf("AC2: MayLand through a driver wait at land: %v", err)
	}
}

func TestAC4AnItemWaitingAtApplyUnderAnOlderBuildAppliesWithTheSameCommand(t *testing.T) {
	x := newOrchestration(t)
	change := x.landedAtApply("a process change")
	x.driverWaits(change, olderApplyWait+change)
	rep, err := x.applyWhenClear(change)
	if err != nil || rep.Via != change || rep.Pending != nil {
		t.Fatalf("AC4: apply through the older wait: %+v %v", rep, err)
	}
	if it := x.state().Items[change]; !it.Done || it.CheckWait != nil {
		t.Fatalf("AC4: after apply %s at %s, done %v, wait %+v", change, it.Station, it.Done, it.CheckWait)
	}
}
