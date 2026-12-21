package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

var gateNow = time.Date(2026, 12, 21, 0, 24, 0, 0, time.UTC)

func TestAC2MaxGatesHoldsAFurtherGateRunAndNamesTheLimit(t *testing.T) {
	pol := routePolicy()
	pol.Driver.MaxGates = 2
	d := &Driver{Host: "nuc", checking: map[string]bool{"sto_a": true, "sto_b": true}}
	it := routed("sto_c", "delivery", "unit", false)
	ok, cause := d.gateAdmit(pol, it, gateNow)
	if ok || cause != MaxGatesWaitCause("nuc", 2) || !strings.Contains(cause, "max_gates 2") {
		t.Fatalf("AC2: with 2 of max_gates 2 in progress a third runs %v (%q)", ok, cause)
	}
	if w := (&factory.CheckWait{Cause: cause}); !strings.Contains(w.Reason(), "host nuc runs at most max_gates 2") {
		t.Fatalf("AC2: satelle status shows the wait as %q", w.Reason())
	}
	delete(d.checking, "sto_b")
	if ok, cause := d.gateAdmit(pol, it, gateNow); !ok {
		t.Fatalf("AC2: with 1 of max_gates 2 in progress the run waits: %q", cause)
	}
	pol.Driver.MaxGates = 0
	d.checking["sto_b"], d.checking["sto_d"] = true, true
	if ok, cause := d.gateAdmit(pol, it, gateNow); !ok {
		t.Fatalf("AC2: with no max_gates (unlimited) the run waits: %q", cause)
	}
}

func TestAC3AGateRunWaitsWhileItsHostIsOverItsPressureLimitUpToTheBound(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"cpu": 20}
	d := admissionHost(t, "nuc", "", map[string]string{"cpu": "40.50"})
	it := routed("sto_c", "delivery", "unit", false)
	ok, cause := d.gateAdmit(pol, it, gateNow)
	if ok || cause != PressureWaitCause("nuc", []string{"cpu 20"}) || !strings.Contains(cause, "host nuc is over its pressure limit (cpu 20)") {
		t.Fatalf("AC3: over its cpu limit the host runs %v (%q)", ok, cause)
	}
	// The cause is stable while the pressure moves, so the wait is recorded once.
	d.pressureDirWrite(t, "cpu", "55.00")
	for m := time.Minute; m < GatePressureWait; m += time.Minute {
		if ok, again := d.gateAdmit(pol, it, gateNow.Add(m)); ok || again != cause {
			t.Fatalf("AC3: %s on the run is %v with %q, want the same wait %q", m, ok, again, cause)
		}
	}
	if ok, _ := d.gateAdmit(pol, it, gateNow.Add(GatePressureWait)); !ok {
		t.Fatalf("AC3: past %s with no other host to run it the run still waits", GatePressureWait)
	}
	if ok, _ := d.gateAdmit(pol, it, gateNow.Add(GatePressureWait+time.Second)); ok {
		t.Fatal("AC3: the bound carried over to the next run of the item")
	}
	d.pressureDirWrite(t, "cpu", "12.00")
	if ok, cause := d.gateAdmit(pol, it, gateNow.Add(GatePressureWait+2*time.Second)); !ok {
		t.Fatalf("AC3: under its limit the host holds the run: %q", cause)
	}
	if len(d.pressureHeld) != 0 {
		t.Fatalf("AC3: an admitted run keeps its pressure wait: %v", d.pressureHeld)
	}
}

func TestAC3ANonPrimaryGateHostLogsItsPressureWaitOnce(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"cpu": 20}
	d := admissionHost(t, "spare", "", map[string]string{"cpu": "40.50"})
	d.AtEpoch = func(uint64) Ledger { return nil }
	it := routed("sto_c", "delivery", "unit", false)
	if d.admitGate(pol, it, gateNow) {
		t.Fatal("AC3: an over-pressure gate host runs the gate")
	}
	if d.admitGate(pol, it, gateNow.Add(time.Minute)) {
		t.Fatal("AC3: an over-pressure gate host runs the gate on the next sweep")
	}
	if log := d.Log.(*bytes.Buffer).String(); strings.Count(log, "sto_c: gates at unit wait: host spare is over its pressure limit (cpu 20)") != 1 {
		t.Fatalf("G5: the hold is not logged once over two sweeps:\n%s", log)
	}
}

func TestAC3AnotherLiveGateHostUnderItsLimitTakesTheRun(t *testing.T) {
	over := &factory.HostAdmission{Pressure: []factory.HostPressure{{Resource: "cpu", Avg60: 40.5, Limit: 20}}}
	under := &factory.HostAdmission{Pressure: []factory.HostPressure{{Resource: "cpu", Avg60: 3, Limit: 20}}}
	live := []factory.HostLoad{{Host: "nuc", Primary: true, Admission: over}, {Host: "spare", Admission: under}}
	for _, self := range []string{"nuc", "spare"} {
		if got := gateRunner([]string{"nuc", "spare"}, live, self, false, nil); got != "spare" {
			t.Fatalf("AC3: on %s the runner is %q, want spare, the live host under its limit", self, got)
		}
	}
	live[1].Admission = over
	if got := gateRunner([]string{"nuc", "spare"}, live, "spare", false, nil); got != "nuc" {
		t.Fatalf("AC3: with every host over its limit the runner is %q, want nuc, the first live one", got)
	}
	if got := gateRunner([]string{"agents", "spare"}, live[:1], "nuc", false, nil); got != "" {
		t.Fatalf("AC3: the runner is %q while no named host is live", got)
	}
}

// pressureDirWrite sets the some avg60 of resource in an admissionHost's
// pressure directory.
func (d *Driver) pressureDirWrite(t *testing.T, resource, avg60 string) {
	t.Helper()
	body := "some avg10=1.00 avg60=" + avg60 + " avg300=1.00 total=100\n"
	if err := os.WriteFile(filepath.Join(d.Control, "pressure", resource), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// G4: a hold the sweep stopped renewing (the item left the station and came
// back) starts its bound afresh instead of admitting the run at once.
func TestAC3AHoldNotRenewedStartsItsBoundAfresh(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"cpu": 20}
	d := admissionHost(t, "nuc", "", map[string]string{"cpu": "40.50"})
	it := routed("sto_c", "delivery", "unit", false)
	if ok, _ := d.gateAdmit(pol, it, gateNow); ok {
		t.Fatal("AC3: over its limit the run starts")
	}
	if ok, _ := d.gateAdmit(pol, it, gateNow.Add(GatePressureWait+time.Minute)); ok {
		t.Fatal("G4: a run back at the station after a gap is admitted on its stale bound")
	}
}

// G2: the pressure a run raises never moves it: a named host whose report
// shows it checking the item keeps it, and so does this host while it runs it.
func TestAC3AGateHostRunningTheItemKeepsItWhenItGoesOverItsLimit(t *testing.T) {
	over := &factory.HostAdmission{Pressure: []factory.HostPressure{{Resource: "cpu", Avg60: 40.5, Limit: 20}}}
	live := []factory.HostLoad{{Host: "nuc", Admission: over}, {Host: "spare"}}
	running := func(h string) bool { return h == "nuc" }
	for _, self := range []string{"nuc", "spare"} {
		if got := gateRunner([]string{"nuc", "spare"}, live, self, false, running); got != "nuc" {
			t.Fatalf("G2: on %s the runner is %q, want nuc, which runs the gates now", self, got)
		}
	}
	s := &factory.State{Drivers: map[string]*factory.DriverReport{
		"nuc":   {Host: "nuc", Checking: []string{"sto_c"}, Admission: over, At: gateNow.UnixMilli()},
		"spare": {Host: "spare", At: gateNow.UnixMilli()},
	}}
	pol := routePolicy()
	d := &Driver{Host: "spare"}
	it := routed("sto_c", "delivery", "unit", false)
	if got := d.runnerFor(pol, s, it, []string{"nuc", "spare"}, gateNow); got != "nuc" {
		t.Fatalf("G2: spare names %q the runner of sto_c, which nuc reports checking", got)
	}
	if got := d.runnerFor(pol, s, routed("sto_d", "delivery", "unit", false), []string{"nuc", "spare"}, gateNow); got != "spare" {
		t.Fatalf("G2: a new run goes to %q, want spare, under its limit", got)
	}
}

// G3: a host not yet in the live list goes by its own reading.
func TestAC3AnUnreportedHostOverItsLimitLeavesTheRunToAnotherHost(t *testing.T) {
	live := []factory.HostLoad{{Host: "spare"}}
	if got := gateRunner([]string{"nuc", "spare"}, live, "nuc", true, nil); got != "spare" {
		t.Fatalf("G3: the runner is %q, want spare while unreported nuc is over its limit", got)
	}
	if got := gateRunner([]string{"nuc", "spare"}, live, "nuc", false, nil); got != "nuc" {
		t.Fatalf("G3: the runner is %q, want nuc under its limit", got)
	}
}
