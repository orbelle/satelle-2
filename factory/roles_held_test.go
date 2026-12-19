package factory

import (
	"strings"
	"testing"
)

func replicaHeld(t *testing.T, s *State) *State {
	t.Helper()
	r := Reduce(s)
	items, stubs := r.HeldItems()
	header := *s
	header.Items = items
	held := Held(&header, stubs, r.IndexSince(0), r.HeldEvents(), r.PinnedSequences())
	if held.Events != nil || !held.Reduced() {
		t.Fatalf("Held kept the chain: %d events, reduced %v", len(held.Events), held.Reduced())
	}
	return held
}

func TestAC1MayLandOnAReplicaHeldStateAcceptsAnItemWhoseHeldEventsPassEveryGate(t *testing.T) {
	x := newOrchestration(t)
	change := x.raise("bob", "a process change", "substrate")
	x.perform("dev", change)
	x.check(change)
	held := replicaHeld(t, x.state())
	if it := held.Items[change]; it == nil || it.Stubbed() || it.Station != "land" {
		t.Fatalf("the change is not held active at land: %+v", it)
	}
	if err := held.MayLand("orc", change); err != nil {
		t.Fatalf("MayLand refused an item whose held gate results pass: %v", err)
	}
	if err := held.MayLand("dev", change); err == nil || !strings.Contains(err.Error(), "lacks role orchestrator") {
		t.Fatalf("MayLand let a developer land: %v", err)
	}
}

func TestAC1MayLandOnAReplicaHeldStateStillRefusesTheOrchestratorThatPerformedTheItem(t *testing.T) {
	x := newOrchestration(t)
	own := x.raise("bob", "the orchestrator's own change", "substrate")
	x.perform("orc2", own)
	x.check(own)
	s := x.state()
	s.Items[own].Performer = ""
	held := replicaHeld(t, s)
	if err := held.MayLand("orc2", own); err == nil || !strings.Contains(err.Error(), "performed or reviewed "+own) {
		t.Fatalf("MayLand on a held state let the performer land its own work: %v", err)
	}
	if err := held.MayLand("orc", own); err != nil {
		t.Fatalf("another orchestrator was refused: %v", err)
	}
}

func TestAC2MayLandOnAReplicaHeldStateRefusesNamingAFailingGate(t *testing.T) {
	x := newOrchestration(t)
	failed := x.raise("bob", "failed lint in observe mode", "substrate")
	x.perform("dev", failed)
	x.check(failed, "pass", "reject")
	held := replicaHeld(t, x.state())
	if err := held.MayLand("orc", failed); err == nil || !strings.Contains(err.Error(), "has not passed gate lint at check") {
		t.Fatalf("MayLand on a held state allowed a failed gate: %v", err)
	}
}

func TestAC2MayLandOnAReplicaHeldStateRefusesNamingAMissingGate(t *testing.T) {
	x := newOrchestration(t)
	skipped := x.raise("bob", "moved past its gates", "substrate")
	x.perform("dev", skipped)
	s := x.state()
	s.Items[skipped].Station = "land"
	held := replicaHeld(t, s)
	if err := held.MayLand("orc", skipped); err == nil || !strings.Contains(err.Error(), "has not passed gate unit at check") {
		t.Fatalf("MayLand on a held state allowed a gate with no result: %v", err)
	}
}
