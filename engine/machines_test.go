package engine

import (
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

func TestOnlyWhoManagesTheFactoryOrTheOrchestratorMovesTheLead(t *testing.T) {
	set := far()
	set.Roles = map[string][]string{"admin": {RightManage}, "maker": {RightAnswer, RightChange}}
	set.People = map[string][]string{"ann": {"admin"}, "bo": {"maker"}}
	w := newWorld(t, set)
	move := Led{From: "nut", To: "attic"}
	moves := func(by Actor) error {
		err := w.book.Led(move, by)
		if may := w.book.f.applied.MayMoveRole(by); (may == nil) != (err == nil) {
			t.Errorf("%s may: %v, and does: %v", by.Name, may, err)
		}
		return err
	}
	w.refused(moves(bystander), "this needs the right manage")
	for _, by := range []Actor{{Name: "coder", Kind: ledger.KindAgent}, Client("Claude for ann", "ann")} {
		w.refused(moves(by), "which only a person has")
	}
	for role, by := range map[string]Actor{"admin": owner, Orchestrator: orchestrator} {
		w.must(moves(by))
		if got := roleOf(t, w.store); got != role {
			t.Errorf("%s moves it as %q", by.Name, got)
		}
	}
}
