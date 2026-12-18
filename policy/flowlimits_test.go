package policy

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4FlowLimitsAreReadFromSatelleToml(t *testing.T) {
	p, _, err := flowPolicy(t, "[flow.limits]\nlead_time = '1d'\n[flow.limits.wait]\ncode = '2h'\nunit = '30m'\n[flow.limits.rounds]\ncode = 4\n")
	if err != nil {
		t.Fatal(err)
	}
	l := p.FlowLimits()
	if l == nil || l.LeadTime != "1d" || l.Wait["code"] != "2h" || l.Wait["unit"] != "30m" || l.Rounds["code"] != 4 {
		t.Fatalf("AC4: limits %+v", l)
	}
	for _, flow := range []string{"", "[flow]\nwindow = '7d'\n", "[flow.limits]\n"} {
		if p, _, err := flowPolicy(t, flow); err != nil || p.FlowLimits() != nil {
			t.Fatalf("AC4: %q: limits %+v, %v", flow, p.FlowLimits(), err)
		}
	}
}

func TestAC4MalformedFlowLimitsNameTheirKey(t *testing.T) {
	for flow, key := range map[string]string{
		"[flow.limits]\nlead_time = 'soon'\n":      "flow.limits.lead_time",
		"[flow.limits.wait]\ncode = '0h'\n":        "flow.limits.wait.code",
		"[flow.limits.wait]\ncode = ''\n":          "flow.limits.wait.code",
		"[flow.limits.rounds]\ncode = 0\n":         "flow.limits.rounds.code",
		"[flow.limits.rounds]\ncode = -2\n":        "flow.limits.rounds.code",
		"[flow.limits]\nrounds = 3\n":              "",
		"[flow.limits]\nwaits = { code = '1h' }\n": "",
	} {
		_, _, err := flowPolicy(t, flow)
		if err == nil {
			t.Fatalf("AC4: %q was accepted", flow)
		}
		var d kernel.Diagnostic
		if key != "" && (!errors.As(err, &d) || d.Location != key) {
			t.Fatalf("AC4: %q: %v does not name %s", flow, err, key)
		}
	}
}

func TestAC4AFlowLimitNamesADeclaredStation(t *testing.T) {
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {}}}}}
	p.Name = "press"
	p.Flow = &kernel.FlowSettings{Limits: &kernel.FlowLimits{Wait: map[string]string{"code": "1h", "cod": "1h"}, Rounds: map[string]int{"review": 2}}}
	var where []string
	for _, d := range p.Diagnose(nil).Errors() {
		if strings.HasPrefix(d.Location, "flow.limits") {
			where = append(where, d.Location)
		}
	}
	if strings.Join(where, " ") != "flow.limits.wait.cod flow.limits.rounds.review" {
		t.Fatalf("AC4: undeclared stations diagnosed at %v", where)
	}
}
