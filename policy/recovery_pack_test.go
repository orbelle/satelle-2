package policy

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1TheRecoveryPackValidatesWithJidokaDeliveryAndReviewsByAJudgeGate(t *testing.T) {
	auth := kernel.Authority{
		"claude": {Roles: []string{"planner", "developer"}},
		"grok":   {Roles: []string{"reviewer"}},
	}
	closure, err := LoadPacks("recovery")
	if err != nil {
		t.Fatal(err)
	}
	if errs := closure.Diagnose(auth).Errors(); len(errs) != 0 {
		t.Fatalf("AC1: the recovery pack with jidoka-delivery does not validate: %v", errs)
	}
	var recovery []string
	for name, f := range closure.Workflows {
		if f.Recovery {
			recovery = append(recovery, name)
		}
	}
	if !slices.Equal(recovery, []string{"recovery"}) {
		t.Fatalf("AC1: the pack closure declares recovery workflows %v, want only recovery", recovery)
	}
	flow := closure.Workflows["recovery"]
	if _, ok := closure.Workflows["delivery"]; !ok {
		t.Fatal("AC1: the recovery pack does not bring the jidoka-delivery workflow it requires")
	}
	if len(flow.Stations["review"].Gates) == 0 {
		t.Fatal("AC1: the recovery review station runs no gate")
	}
	for _, g := range flow.Stations["review"].Gates {
		if closure.Gates[g].Kind != "judge" {
			t.Fatalf("AC1: the recovery review station runs %s of kind %q, want a judge gate", g, closure.Gates[g].Kind)
		}
	}
	for _, g := range slices.Concat(flow.Stations["code"].Gates, flow.Stations["verify"].Gates) {
		if _, ok := closure.Gates[g]; !ok {
			t.Fatalf("AC1: the recovery workflow names gate %s that jidoka-delivery does not declare", g)
		}
	}
}
