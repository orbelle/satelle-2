package main

import (
	"encoding/json"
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

func TestAC5ValidateJSONReportsADependencyCycleAsAnError(t *testing.T) {
	control, _ := policyControl(t, "release-train")
	story := func(id, source, depends string) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Source: source, Fields: map[string]string{"title": id, factory.DependsOnField: depends}}
	}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_a": story("sto_a", "a.md", "b.md"),
		"sto_b": story("sto_b", "b.md", "sto_a"),
	}}
	out, err := stdout(t, func() error { return printValidateJSON(control, "HEAD", nil, s, "", s) })
	var r validateReport
	if jerr := json.Unmarshal([]byte(out), &r); jerr != nil {
		t.Fatalf("%v: %s", jerr, out)
	}
	var cycles []string
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, "cycle") {
			cycles = append(cycles, d.Message)
		}
	}
	if err == nil || len(cycles) != 1 || !strings.Contains(cycles[0], "sto_a -> sto_b -> sto_a") || !r.Diagnostics.HasErrors() {
		t.Fatalf("want one cycle error and a failing exit, got %v %q", err, cycles)
	}
	delete(s.Items, "sto_b")
	if _, err := stdout(t, func() error { return printValidateJSON(control, "HEAD", nil, s, "", s) }); err != nil {
		t.Fatalf("no cycle, yet %v", err)
	}
}

func TestAC5ALedgerCycleIsNoFreshIncompatibilityOfACandidate(t *testing.T) {
	control, rev := policyControl(t, "release-train")
	story := func(id, source, depends string) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Source: source, Fields: map[string]string{"title": id, factory.DependsOnField: depends}}
	}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_a": story("sto_a", "a.md", "b.md"),
		"sto_b": story("sto_b", "b.md", "sto_a"),
	}}
	out, _ := stdout(t, func() error { return printValidateJSON(control, rev, nil, s, "", s) })
	var candidate validateReport
	if err := json.Unmarshal([]byte(out), &candidate); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !candidate.Diagnostics.HasErrors() {
		t.Fatalf("the candidate's report lacks the cycle: %s", out)
	}
	current, err := currentDiagnostics(control, rev, nil, s)
	if err != nil {
		t.Fatal(err)
	}
	if fresh := freshErrors(current, candidate.Diagnostics); len(fresh) != 0 {
		t.Fatalf("the ledger's cycle was reported as fresh: %+v", fresh)
	}
}
