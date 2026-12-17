package kernel

import (
	"strings"
	"testing"
)

func capacityProcess(gates map[string]Gate) Process {
	p := Process{}
	p.Name = "x"
	p.Members = map[string]Member{"self": {Commands: map[string]string{"test": "go test ./...", "lint": "go vet ./..."}}}
	p.Rosters = map[string][]string{"review": {"judge"}}
	p.Gates = gates
	return p
}

func capacityErrors(p Process) []Diagnostic {
	var out []Diagnostic
	for _, d := range p.Diagnose(Authority{}) {
		if d.Severity == SeverityError && strings.HasSuffix(d.Location, ".capacity") {
			out = append(out, d)
		}
	}
	return out
}

func capacity(n int) *int {
	return &n
}

func TestAC1GateSlotsAreItsCapacityOrOne(t *testing.T) {
	if got := (Gate{}).Slots(); got != 1 {
		t.Errorf("AC1: no capacity gives %d slots, want 1", got)
	}
	for _, tc := range []struct {
		capacity, want int
	}{{0, 1}, {1, 1}, {4, 4}, {16, 16}, {17, MaxCapacity}, {-3, 1}} {
		if got := (Gate{Capacity: capacity(tc.capacity)}).Slots(); got != tc.want {
			t.Errorf("AC1: capacity %d gives %d slots, want %d", tc.capacity, got, tc.want)
		}
	}
	p := capacityProcess(map[string]Gate{
		"unit":   {Kind: "check", Command: "test", Resource: "go-test", Capacity: capacity(4)},
		"lint":   {Kind: "check", Command: "lint", Resource: "go-test", Capacity: capacity(4)},
		"single": {Kind: "check", Command: "test", Resource: "pr"},
		"top":    {Kind: "check", Command: "test", Resource: "top", Capacity: capacity(16)},
	})
	if ds := capacityErrors(p); len(ds) != 0 {
		t.Fatalf("AC1: valid capacities refused: %+v", ds)
	}
}

func TestAC2GatesSharingAResourceWithDifferentCapacitiesFailValidation(t *testing.T) {
	for _, gates := range []map[string]Gate{
		{"unit": {Kind: "check", Command: "test", Resource: "go-test", Capacity: capacity(4)},
			"update": {Kind: "check", Command: "lint", Resource: "go-test", Capacity: capacity(2)}},
		{"unit": {Kind: "check", Command: "test", Resource: "go-test", Capacity: capacity(4)},
			"update": {Kind: "check", Command: "lint", Resource: "go-test"}},
	} {
		ds := capacityErrors(capacityProcess(gates))
		if len(ds) != 1 {
			t.Fatalf("AC2: %+v: want one capacity error, got %+v", gates, ds)
		}
		d := ds[0]
		if !strings.Contains(d.Message, "unit") || !strings.Contains(d.Message, "update") || !strings.Contains(d.Message, `"go-test"`) || d.Suggestion == "" {
			t.Fatalf("AC2: the error does not name both gates and the resource: %+v", d)
		}
	}
	same := capacityProcess(map[string]Gate{
		"unit":   {Kind: "check", Command: "test", Resource: "go-test", Capacity: capacity(1)},
		"update": {Kind: "check", Command: "lint", Resource: "go-test"},
	})
	if ds := capacityErrors(same); len(ds) != 0 {
		t.Fatalf("AC2: capacity 1 and none are the same capacity: %+v", ds)
	}
}

func TestAC3CapacityWithoutAResourceOrOffACommandCheckFailsWithARepairHint(t *testing.T) {
	for _, g := range []Gate{
		{Kind: "check", Command: "test", Capacity: capacity(2)},
		{Kind: "check", Builtin: "scope", Resource: "r", Capacity: capacity(2)},
		{Kind: "check", Builtin: "fields", Shape: true, Capacity: capacity(2)},
		{Kind: "judge", Skill: "review", Roster: "review", Capacity: capacity(2)},
		{Kind: "approval", Role: "reviewer", Resource: "r", Capacity: capacity(2)},
		{Kind: "word", Role: "owner", Capacity: capacity(2)},
		{Kind: "check", Command: "test", Resource: "r", Capacity: capacity(17)},
		{Kind: "check", Command: "test", Resource: "r", Capacity: capacity(-1)},
		{Kind: "check", Command: "test", Resource: "r", Capacity: capacity(0)},
		{Kind: "check", Command: "test", Capacity: capacity(0)},
		{Kind: "judge", Skill: "review", Roster: "review", Capacity: capacity(0)},
	} {
		ds := capacityErrors(capacityProcess(map[string]Gate{"g": g}))
		if len(ds) != 1 || ds[0].Location != "gates.g.capacity" || ds[0].Suggestion == "" || ds[0].Consequence == "" {
			t.Errorf("AC3: %+v: want one error at gates.g.capacity with a repair hint, got %+v", g, ds)
		}
	}
	ds := capacityErrors(capacityProcess(map[string]Gate{"g": {Kind: "check", Command: "test", Capacity: capacity(2)}}))
	if len(ds) == 1 && !strings.Contains(ds[0].Suggestion, "resource") {
		t.Errorf("AC3: the hint for capacity without a resource does not say to name one: %+v", ds[0])
	}
}
