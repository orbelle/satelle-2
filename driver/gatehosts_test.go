package driver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func gateHostsPolicy(hosts map[string][]string) *policy.Policy {
	p := &policy.Policy{}
	p.Gates = map[string]kernel.Gate{
		"scope": {Kind: "check", Builtin: "scope"},
		"unit":  {Kind: "check", Command: "unit", Resource: "unit"},
		"perf":  {Kind: "check", Command: "perf", Resource: "perf"},
		"lint":  {Kind: "check", Command: "lint"},
	}
	p.Driver.GateHosts = hosts
	return p
}

func TestAC1AStationsNamedResourcesChooseItsGateHosts(t *testing.T) {
	p := gateHostsPolicy(map[string][]string{"unit": {"agents", "spare"}, "perf": {"spare", "agents"}})
	hosts, named := p.StationGateHosts(kernel.Station{Gates: []string{"scope", "unit", "lint"}})
	if !named || !slices.Equal(hosts, []string{"agents", "spare"}) {
		t.Fatalf("AC1: unit station gate hosts %v (named %v), want agents, spare", hosts, named)
	}
	hosts, named = p.StationGateHosts(kernel.Station{Gates: []string{"unit", "perf"}})
	if !named || !slices.Equal(hosts, []string{"agents", "spare"}) {
		t.Fatalf("AC1: unit and perf station gate hosts %v (named %v), want the hosts both name", hosts, named)
	}
	p.Driver.GateHosts["perf"] = []string{"spare"}
	if hosts, _ = p.StationGateHosts(kernel.Station{Gates: []string{"unit", "perf"}}); !slices.Equal(hosts, []string{"spare"}) {
		t.Fatalf("AC1: unit and perf station gate hosts %v, want spare, the only host both name", hosts)
	}
}

func TestAC1TheFirstLiveNamedHostRunsTheGate(t *testing.T) {
	live := []factory.HostLoad{{Host: "home", Primary: true}, {Host: "spare"}}
	if got := gateRunner([]string{"agents", "spare"}, live, "home", false, nil); got != "spare" {
		t.Fatalf("AC1: runner %q, want spare, the first named host that is live", got)
	}
	if got := gateRunner([]string{"agents", "spare"}, live, "agents", false, nil); got != "agents" {
		t.Fatalf("AC1: runner %q on agents itself, want agents", got)
	}
	if got := gateRunner([]string{"agents"}, live, "home", false, nil); got != "" {
		t.Fatalf("AC1: runner %q, want none while agents is not live", got)
	}
}

func TestAC2TheWaitBoundRunsFromTheLastMomentAGateHostWasLive(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	s := &factory.State{Drivers: map[string]*factory.DriverReport{
		"agents": {Host: "agents", At: at.UnixMilli()},
		"spare":  {Host: "spare", At: at.Add(-time.Hour).UnixMilli()},
	}}
	if got := lastLive(s, []string{"agents", "spare"}); !got.Equal(at.Add(factory.HostLive)) {
		t.Fatalf("AC2: last live %v, want %v", got, at.Add(factory.HostLive))
	}
	if got := lastLive(s, []string{"never"}); !got.IsZero() {
		t.Fatalf("AC2: a host that never reported was last live at %v", got)
	}
	cause := GateHostWaitCause("unit", []string{"agents"})
	if !strings.Contains(cause, "gate host agents") || !strings.Contains(cause, gate.QueueWait.String()) {
		t.Fatalf("AC2: the wait does not name the gate host and the bound: %s", cause)
	}
}

func TestAC3WithoutGateHostsThePrimaryRunsEveryGateAsToday(t *testing.T) {
	p := gateHostsPolicy(nil)
	st := kernel.Station{Gates: []string{"scope", "unit", "perf", "lint"}}
	if hosts, named := p.StationGateHosts(st); named || hosts != nil {
		t.Fatalf("AC3: a policy with no gate_hosts names hosts %v", hosts)
	}
	d := &Driver{Host: "home"}
	it := &factory.Item{ID: "sto_1", Station: "unit"}
	run, fallback := d.gateRoute(p, &factory.State{Items: map[string]*factory.Item{"sto_1": it}}, it, st, time.Now())
	if !run || fallback != "" {
		t.Fatalf("AC3: the primary runs %v with fallback %q, want it to run with none", run, fallback)
	}
	if d.runsGatesHere(p, &factory.State{}, it, st, time.Now()) {
		t.Fatal("AC3: a host that is not the primary runs gates with no gate_hosts")
	}
	p.Driver.GateHosts = map[string][]string{"perf": {"agents"}}
	if _, named := p.StationGateHosts(kernel.Station{Gates: []string{"unit"}}); named {
		t.Fatal("AC3: a station whose resources gate_hosts does not name is routed to a gate host")
	}
}

func TestAC2APrimaryThatFellBackRetriesItsOwnQueueWaitWithoutWaitingTheBoundAgain(t *testing.T) {
	p := gateHostsPolicy(map[string][]string{"unit": {"agents"}})
	st := kernel.Station{Gates: []string{"unit"}}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	d := &Driver{Host: "home"}
	it := &factory.Item{ID: "sto_1", Station: "unit", CheckWait: &factory.CheckWait{
		Cause: GateHostWaitCause("unit", []string{"agents"}), Since: now.Add(-gate.QueueWait - time.Second)}}
	s := &factory.State{Items: map[string]*factory.Item{"sto_1": it}}
	run, fallback := d.gateRoute(p, s, it, st, now)
	if !run || !strings.Contains(fallback, "primary host home ran its gates") {
		t.Fatalf("AC2: past the bound the primary runs %v with fallback %q", run, fallback)
	}
	it.CheckWait = &factory.CheckWait{Gate: "unit", Cause: "queue", Since: now}
	if run, again := d.gateRoute(p, s, it, st, now); !run || again != fallback {
		t.Fatalf("AC2: the primary's own queue wait runs %v with fallback %q, want it retried with %q", run, again, fallback)
	}
	s.Drivers = map[string]*factory.DriverReport{"agents": {Host: "agents", At: now.UnixMilli()}}
	if run, _ := d.gateRoute(p, s, it, st, now); run || d.fellBackAt(it) {
		t.Fatalf("AC2: the primary runs %v once gate host agents is live again, or still falls back", run)
	}
}
