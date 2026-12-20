package kernel

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func admissionProcess() Process {
	var p Process
	p.Gates = map[string]Gate{"unit": {Kind: "check", Command: "unit", Resource: "unit"}}
	p.Workflows = map[string]Flow{"delivery": {Start: "code", Stations: map[string]Station{
		"code":     {Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Failure: "code", Next: "approval"},
		"approval": {Failure: "code", Next: "update"},
		"update":   {Next: "done"},
		"done":     {Terminal: true}}}}
	return p
}

func TestAC3AC4ABuffersRouteIsTheStationsUsingItAndThoseUpstreamOfIt(t *testing.T) {
	p := admissionProcess()
	limited, upstream := p.BufferRoute(p.Workflows["delivery"], "unit")
	if got := slices.Sorted(maps.Keys(limited)); !slices.Equal(got, []string{"unit"}) {
		t.Fatalf("AC3: limited %v", got)
	}
	if got := slices.Sorted(maps.Keys(upstream)); !slices.Equal(got, []string{"code"}) {
		t.Fatalf("AC4: upstream %v, want code only: update is past unit", got)
	}
	limited, upstream = p.BufferRoute(p.Workflows["delivery"], "update")
	if got := slices.Sorted(maps.Keys(upstream)); !limited["update"] || !slices.Equal(got, []string{"approval", "code", "unit"}) {
		t.Fatalf("AC3: a station's route: limited %v upstream %v", limited, got)
	}
	if limited, upstream := p.BufferRoute(p.Workflows["delivery"], "lint"); len(limited) != 0 || len(upstream) != 0 {
		t.Fatalf("AC5: a route that does not use lint is limited %v upstream %v", limited, upstream)
	}
}

func TestAC1AC3PressureLimitsAndBuffersAreValidated(t *testing.T) {
	p := admissionProcess()
	p.Driver.Pressure = map[string]float64{"cpu": 30, "io": 0, "../x": 5}
	p.Driver.Buffers = map[string]int{"unit": 4, "approval": 0, "lint": 2}
	var got []string
	for _, d := range p.diagnoseAdmission() {
		got = append(got, d.Location+": "+d.Message)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{
		"driver.pressure.io: pressure limit io = 0 is not a percentage above 0 and at most 100",
		`driver.pressure.../x: pressure "../x" names no pressure file`,
		"driver.buffers.approval: buffer approval = 0 is not one or more",
		`driver.buffers.lint: buffer names "lint", which is no station and no resource a command check declares`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostics lack %q:\n%s", want, text)
		}
	}
	if len(got) != 4 {
		t.Fatalf("valid entries are refused:\n%s", text)
	}
}
