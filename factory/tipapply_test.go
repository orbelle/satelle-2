package factory

import (
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3AnApplyPendingViaTheOneStoryTheTipCarriesIsNotMovedToTheSameTip(t *testing.T) {
	x := newOrchestration(t)
	x.candidate.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true", "test": "go test ./...", "lint": "true"}}
	change := x.landedAtApply("a process change")
	busy := x.raise("bob", "waits on its gates", "substrate")
	x.perform("dev", busy)
	rep, err := x.applyWhenClear(change)
	if err != nil || rep.Pending == nil || rep.Pending.Via != change || len(rep.Pending.Items) != 0 {
		t.Fatalf("AC3: the when-clear apply via %s is not pending: %+v %v", change, rep.Pending, err)
	}
	was := *rep.Pending
	rep, err = x.f.RecordTipApply([]string{change}, source(x.candidate, revC, nil))
	if err != nil || rep.Pending == nil || rep.Pending.Seq != was.Seq {
		t.Fatalf("AC3: the tip apply of %s carrying %s: %+v %v", revC, change, rep.Pending, err)
	}
	s := x.state()
	for _, e := range s.Events {
		if e.Operation == OpApplyMoved {
			t.Fatalf("AC3: the pending apply via %s moved to the same tip: %+v", change, e)
		}
	}
	if p := s.Pending; p == nil || p.Seq != was.Seq || p.Via != change || p.By != was.By {
		t.Fatalf("AC3: the pending apply %+v changed from %+v", p, was)
	}
}
