package main

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC5ValidateRefusesADependencyCycleInTheLedger(t *testing.T) {
	story := func(id, source, depends string) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Source: source, Fields: map[string]string{"title": id, factory.DependsOnField: depends}}
	}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_a": story("sto_a", "a.md", "b.md"),
		"sto_b": story("sto_b", "b.md", "sto_a"),
		"sto_c": story("sto_c", "c.md", "a.md"),
	}}
	err := dependencyCycles(s)
	if err == nil || !strings.Contains(err.Error(), "cycle: sto_a -> sto_b -> sto_a") || strings.Contains(err.Error(), "sto_c") {
		t.Fatalf("want the cycle of sto_a and sto_b named, got %v", err)
	}
	delete(s.Items, "sto_b")
	if err := dependencyCycles(s); err != nil {
		t.Fatalf("no cycle, got %v", err)
	}
	if err := dependencyCycles(nil); err != nil {
		t.Fatal(err)
	}
}
