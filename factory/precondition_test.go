package factory

import (
	"errors"
	"strings"
	"testing"
)

func TestAC5PreconditionCarriesTheValuesTheCheckCompares(t *testing.T) {
	s := &State{HubID: "hub", Policy: &AppliedPolicy{Revision: "p1"}, Items: map[string]*Item{
		"sto_1": {ID: "sto_1", Epoch: 3, Station: "code", Git: &StoryGit{Presented: &Presentation{Revision: "r1"}}},
	}}
	pre := PreconditionOf(s, "sto_1")
	if pre.Hub != "hub" || pre.Policy != "p1" || pre.Epoch != 3 || pre.Presented != "r1" || pre.Item != PreconditionItemDigest(s.Items["sto_1"]) {
		t.Fatalf("precondition: %+v", pre)
	}
	if err := pre.Check(s, "sto_1"); err != nil {
		t.Fatal(err)
	}
	s.Items["sto_1"].Run = &Run{State: RunLive}
	if err := pre.Check(s, "sto_1"); err != nil {
		t.Fatalf("a session state change is not an item change: %v", err)
	}
	for name, move := range map[string]func(*State){
		"epoch 4":      func(s *State) { s.Items["sto_1"].Epoch = 4 },
		"presents":     func(s *State) { s.Items["sto_1"].Git.Presented.Revision = "r2" },
		"policy":       func(s *State) { s.Policy.Revision = "p2" },
		"hub":          func(s *State) { s.HubID = "other" },
		"changed":      func(s *State) { s.Items["sto_1"].CheckWait = &CheckWait{Cause: "x"} },
		"not the item": func(s *State) { delete(s.Items, "sto_1") },
	} {
		now := &State{HubID: s.HubID, Policy: &AppliedPolicy{Revision: s.Policy.Revision}, Items: map[string]*Item{}}
		it := *s.Items["sto_1"]
		g := *it.Git
		p := *g.Presented
		g.Presented, it.Git = &p, &g
		now.Items["sto_1"] = &it
		move(now)
		err := pre.Check(now, "sto_1")
		if !errors.Is(err, errChanged) || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := (Precondition{}).Check(s, "sto_1"); !errors.Is(err, errChanged) {
		t.Fatalf("an empty precondition holds: %v", err)
	}
}
