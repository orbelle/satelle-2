package kernel

import (
	"strings"
	"testing"
)

func TestAC1GateHostsNameDeclaredResourcesAndReportedHosts(t *testing.T) {
	var p Process
	p.Gates = map[string]Gate{"unit": {Kind: "check", Command: "test", Resource: "unit"}}
	p.Driver.GateHosts = map[string][]string{"unit": {"agents"}}
	if ds := p.diagnoseGateHosts(); len(ds) != 0 {
		t.Fatalf("AC1: a valid gate_hosts is refused: %+v", ds)
	}
	p.Driver.GateHosts = map[string][]string{"pr": {"agents"}, "unit": {}, "perf": {" agents", "a:b"}}
	p.Gates["perf"] = Gate{Kind: "check", Command: "perf", Resource: "perf"}
	var got []string
	for _, d := range p.diagnoseGateHosts() {
		got = append(got, d.Location+": "+d.Message)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{
		`driver.gate_hosts.pr: gate_hosts names resource "pr", which no command check declares`,
		`driver.gate_hosts.unit: gate_hosts names no host for resource "unit"`,
		`driver.gate_hosts.perf[0]: invalid gate host " agents"`,
		`driver.gate_hosts.perf[1]: invalid gate host "a:b"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC1: diagnostics lack %q:\n%s", want, text)
		}
	}
}
