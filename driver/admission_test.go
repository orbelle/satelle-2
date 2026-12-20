package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

var admissionNow = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC).UnixMilli()

func routePolicy() *policy.Policy {
	var p policy.Policy
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "unit", Resource: "unit"}}
	p.Workflows = map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Start: "backlog", Stations: map[string]kernel.Station{
			"backlog":  {Next: "code"},
			"code":     {Task: "code", Worktree: true, Next: "unit"},
			"unit":     {Gates: []string{"unit"}, Failure: "code", Next: "approval"},
			"approval": {Failure: "code", Next: "update"},
			"update":   {Task: "code", Worktree: true, Next: "done"},
			"done":     {Terminal: true}}},
		"docs": {Name: "docs", Kind: "story", Start: "write", Stations: map[string]kernel.Station{
			"write": {Task: "code", Worktree: true, Next: "done"},
			"done":  {Terminal: true}}},
	}
	return &p
}

func routed(id, workflow, station string, session bool) *factory.Item {
	it := &factory.Item{ID: id, Kind: factory.StoryKind, Workflow: workflow, Station: station}
	if session {
		it.Lease = &factory.Lease{Owner: "agent:claude", Epoch: 1, Until: admissionNow + 60_000, Dispatched: true}
	}
	return it
}

func routeState(items ...*factory.Item) *factory.State {
	s := &factory.State{Items: map[string]*factory.Item{}}
	for _, it := range items {
		s.Items[it.ID] = it
	}
	return s
}

func admissionHost(t *testing.T, name, local string, pressure map[string]string) *Driver {
	t.Helper()
	control := testutil.TempDir(t)
	dir := filepath.Join(control, "pressure")
	if err := os.MkdirAll(filepath.Join(control, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, avg60 := range pressure {
		body := "some avg10=1.00 avg60=" + avg60 + " avg300=1.00 total=100\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n"
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text := "[driver]\npressure_dir = \"" + dir + "\"\n" + local
	if err := os.WriteFile(filepath.Join(control, ".satelle", policy.HostFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Driver{Control: control, Host: name, Log: &bytes.Buffer{}}
}

func TestAC1AHostAbovePressureLimitStartsNoNewSessionAndLogsThePressureAndTheLimit(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"cpu": 30, "io": 40}
	d := admissionHost(t, "home", "", map[string]string{"cpu": "34.60", "io": "2.00"})
	a := d.admission(pol, routeState(), admissionNow)
	if !strings.Contains(a.pressure, "host home starts no new performer session: cpu pressure some avg60 34.60 is above its limit 30") || strings.Contains(a.pressure, "io pressure") {
		t.Fatalf("AC1: the hold is %q", a.pressure)
	}
	d.notePressure(a.pressure)
	d.notePressure(a.pressure)
	if log := d.Log.(*bytes.Buffer).String(); strings.Count(log, "pressure: host home starts no new performer session: cpu pressure some avg60 34.60 is above its limit 30") != 1 {
		t.Fatalf("AC1: the pressure and the limit are not logged once:\n%s", log)
	}
	under := admissionHost(t, "home", "", map[string]string{"cpu": "12.00", "io": "2.00"})
	if a := under.admission(pol, routeState(), admissionNow); a.pressure != "" || a.report.Holding != "" {
		t.Fatalf("AC1: a host under its limits holds: %q", a.pressure)
	}
	local := admissionHost(t, "home", "pressure = { cpu = 50.0 }\n", map[string]string{"cpu": "34.60", "io": "2.00"})
	if a := local.admission(pol, routeState(), admissionNow); a.pressure != "" {
		t.Fatalf("AC1: host.local.toml's cpu limit 50 does not override the policy's 30: %q", a.pressure)
	}
}

func TestAC1PressureIsReadFromSomeAvg60(t *testing.T) {
	dir := testutil.TempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "cpu"), []byte("some avg10=9.00 avg60=34.60 avg300=1.00 total=1\nfull avg10=0.00 avg60=99.00 avg300=0.00 total=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, err := readPressure(dir, "cpu"); err != nil || v != 34.60 {
		t.Fatalf("AC1: cpu pressure %v %v, want some avg60 34.60", v, err)
	}
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"memory": 10}
	d := admissionHost(t, "home", "", nil)
	a := d.admission(pol, routeState(), admissionNow)
	if a.pressure != "" || len(a.report.Pressure) != 1 || a.report.Pressure[0].Unread == "" {
		t.Fatalf("AC1: an unreadable pressure file holds the host or is not shown unread: %+v", a.report)
	}
}

func TestAC3AFullBufferHoldsNewSessionsOnItsRouteAndTheCauseNamesTheResourceTheCountAndTheBuffer(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Buffers = map[string]int{"unit": 3}
	d := admissionHost(t, "home", "", nil)
	queued := routed("sto_9", "delivery", "code", false)
	s := routeState(routed("sto_1", "delivery", "unit", false), routed("sto_2", "delivery", "unit", false),
		routed("sto_3", "delivery", "code", true), routed("sto_4", "delivery", "code", false), queued)
	a := d.admission(pol, s, admissionNow)
	want := "host home holds new sessions on route delivery: the work bound for unit is 3 of its buffer 3 (2 waiting for it, 1 in sessions upstream of it)"
	if got := a.bufferHold(&pol.Process, queued); got != want {
		t.Fatalf("AC3: the wait cause is %q, want %q", got, want)
	}
	if len(a.report.Buffers) != 1 || a.report.Buffers[0] != (factory.HostBuffer{Name: "unit", Count: 3, Buffer: 3}) || !strings.Contains(a.report.Holding, "buffer unit is full (3 of 3)") {
		t.Fatalf("AC3: the report is %+v", a.report)
	}
	delete(s.Items, "sto_2")
	if got := d.admission(pol, s, admissionNow).bufferHold(&pol.Process, queued); got != "" {
		t.Fatalf("AC3: a buffer with 2 of 3 bound holds: %q", got)
	}
	pol.Driver.Buffers = map[string]int{"unit": 2}
	if got := d.admission(pol, s, admissionNow).bufferHold(&pol.Process, queued); !strings.Contains(got, "unit is 2 of its buffer 2") {
		t.Fatalf("AC3: the buffer reached is not held: %q", got)
	}
}

func TestAC3ABufferNamesAStationAsWellAsAResource(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Buffers = map[string]int{"approval": 1}
	d := admissionHost(t, "home", "", nil)
	queued := routed("sto_9", "delivery", "code", false)
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "approval", false), queued), admissionNow)
	if got := a.bufferHold(&pol.Process, queued); !strings.Contains(got, "the work bound for approval is 1 of its buffer 1") {
		t.Fatalf("AC3: a station's buffer does not hold its upstream: %q", got)
	}
	if got := a.bufferHold(&pol.Process, routed("sto_8", "delivery", "unit", false)); !strings.Contains(got, "approval is 1 of its buffer 1") {
		t.Fatalf("AC3: the station between code and approval is not upstream: %q", got)
	}
}

func TestAC4AStoryPastTheLimitedResourceIsStartedWhenTheBufferIsFull(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Buffers = map[string]int{"unit": 1}
	d := admissionHost(t, "home", "", nil)
	past := routed("sto_5", "delivery", "update", false)
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "unit", false), past), admissionNow)
	if !a.buffers[0].full() {
		t.Fatal("AC4: the buffer is not full")
	}
	if got := a.bufferHold(&pol.Process, past); got != "" {
		t.Fatalf("AC4: a story past unit is held: %q", got)
	}
}

func TestAC5ARouteThatDoesNotUseTheLimitedResourceStartsAsUsual(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Buffers = map[string]int{"unit": 1}
	pol.Driver.Pressure = map[string]float64{"cpu": 30}
	d := admissionHost(t, "home", "", map[string]string{"cpu": "5.00"})
	docs := routed("sto_7", "docs", "write", false)
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "unit", false), docs), admissionNow)
	if a.pressure != "" || !a.buffers[0].full() {
		t.Fatalf("AC5: pressure %q, buffers %+v", a.pressure, a.buffers)
	}
	if got := a.bufferHold(&pol.Process, docs); got != "" {
		t.Fatalf("AC5: a docs story is held by the unit buffer: %q", got)
	}
}

func TestAC6TheReturnedStoryIsStartedBeforeTheOneNotYetStarted(t *testing.T) {
	pol := routePolicy()
	fresh := routed("sto_1", "delivery", "code", false)
	back := routed("sto_2", "delivery", "code", false)
	back.Rejections = map[string]int{"unit": 1}
	other := &factory.Item{ID: "cnd_1", Kind: "candidate"}
	s := routeState(fresh, back, other)
	queue := []*factory.Item{fresh, back, other}
	reworkFirst(&pol.Process, s, queue)
	if queue[0] != back || queue[1] != fresh || queue[2] != other {
		t.Fatalf("AC6: the queue is %s, %s, %s; want the returned sto_2 first", queue[0].ID, queue[1].ID, queue[2].ID)
	}
	urgent := routed("sto_3", "delivery", "code", false)
	urgent.Tags = []string{"priority:high"}
	queue = []*factory.Item{urgent, fresh, back}
	reworkFirst(&pol.Process, s, queue)
	if queue[0] != urgent || queue[1] != back {
		t.Fatalf("AC6: rework first overrides priority: %s, %s, %s", queue[0].ID, queue[1].ID, queue[2].ID)
	}
}

func TestAC7OnlyTheHostOverALimitOrABufferHoldsItsNewSessions(t *testing.T) {
	pol := routePolicy()
	s := routeState(routed("sto_1", "delivery", "unit", false), routed("sto_2", "delivery", "code", true))
	queued := routed("sto_9", "delivery", "code", false)
	home := admissionHost(t, "home", "pressure = { cpu = 30.0 }\nbuffers = { unit = 2 }\n", map[string]string{"cpu": "40.00"})
	nuc := admissionHost(t, "nuc", "", map[string]string{"cpu": "40.00"})
	h, n := home.admission(pol, s, admissionNow), nuc.admission(pol, s, admissionNow)
	if h.pressure == "" || h.bufferHold(&pol.Process, queued) == "" {
		t.Fatalf("AC7: home, over its limit and its buffer, does not hold: %q, %+v", h.pressure, h.buffers)
	}
	if n.pressure != "" || n.bufferHold(&pol.Process, queued) != "" || n.report != nil {
		t.Fatalf("AC7: nuc, with no limit or buffer, holds: %q %+v", n.pressure, n.report)
	}
	others := []factory.HostLoad{{Host: "home", Running: 0, MaxParallel: 4, Ready: false, Admission: h.report}}
	if _, held := lessLoaded(others, 2); held {
		t.Fatal("AC7: nuc waits for home, which holds its new sessions")
	}
}

func TestAC8NoPressureLimitAndNoBufferChangesNothing(t *testing.T) {
	pol := routePolicy()
	d := admissionHost(t, "home", "", map[string]string{"cpu": "99.00"})
	queued := routed("sto_9", "delivery", "code", false)
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "unit", false), queued), admissionNow)
	if a.pressure != "" || a.buffers != nil || a.report != nil || a.bufferHold(&pol.Process, queued) != "" {
		t.Fatalf("AC8: with nothing set the host holds or reports admission: %+v", a)
	}
	if a.report.Set() {
		t.Fatal("AC8: an unset admission is reported")
	}
	bare := &Driver{Host: "home"}
	if a := bare.admission(pol, routeState(queued), admissionNow); a.report != nil {
		t.Fatalf("AC8: a driver with no control repository reports admission: %+v", a.report)
	}
}

func TestAC9StatusShowsEachHostsPressureLimitsBuffersAndWhetherItHolds(t *testing.T) {
	d, f := reportingDriver(t, false)
	pol := routePolicy()
	pol.Driver.Pressure = map[string]float64{"cpu": 30}
	pol.Driver.Buffers = map[string]int{"unit": 1}
	local := admissionHost(t, "nuc", "", map[string]string{"cpu": "34.60"})
	d.Control = local.Control
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "unit", false)), admissionNow)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.report(s, 4, 2, false, a.report, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	hosts := s.Hosts(f.Now().UnixMilli())
	line := frame.HostsLine(hosts)
	for _, want := range []string{"nuc 0/4 sessions", "cpu pressure 34.60 of limit 30", "buffer unit 1 of 1",
		"holding sessions back: host nuc starts no new performer session: cpu pressure some avg60 34.60 is above its limit 30"} {
		if !strings.Contains(line, want) {
			t.Fatalf("AC9: the hosts line lacks %q:\n%s", want, line)
		}
	}
	if !strings.Contains(frame.HostsLine([]factory.HostLoad{{Host: "home", MaxParallel: 2, Ready: true,
		Admission: &factory.HostAdmission{Buffers: []factory.HostBuffer{{Name: "unit", Count: 0, Buffer: 2}}}}}), "buffer unit 0 of 2; holding no session back") {
		t.Fatal("AC9: a host under its buffer does not say it holds nothing back")
	}
	if line := frame.HostsLine([]factory.HostLoad{{Host: "home", MaxParallel: 2, Ready: true}}); line != "hosts: home 0/2 sessions" {
		t.Fatalf("AC8: a host with no admission set shows %q", line)
	}
	limit := 4
	if !s.ReportDue("nuc", factory.DriverClaim{MaxParallel: &limit, MaxReviewers: 2, Admission: &factory.HostAdmission{Buffers: []factory.HostBuffer{{Name: "unit", Count: 0, Buffer: 1}}}}, f.Now().UnixMilli()) {
		t.Fatal("AC9: a buffer count that changed is not reported again")
	}
	if s.ReportDue("nuc", factory.DriverClaim{MaxParallel: &limit, MaxReviewers: 2, Admission: a.report}, f.Now().UnixMilli()) {
		t.Fatal("AC9: an unchanged admission is reported again before its minute")
	}
}

func TestAC3EachSessionStartedInASweepCountsTowardsTheBuffer(t *testing.T) {
	pol := routePolicy()
	pol.Driver.Buffers = map[string]int{"unit": 2}
	d := admissionHost(t, "home", "", nil)
	first, second, third := routed("sto_2", "delivery", "code", false), routed("sto_3", "delivery", "code", false), routed("sto_4", "delivery", "code", false)
	a := d.admission(pol, routeState(routed("sto_1", "delivery", "unit", false), first, second, third), admissionNow)
	if got := a.bufferHold(&pol.Process, first); got != "" {
		t.Fatalf("AC3: a buffer with 1 of 2 bound holds: %q", got)
	}
	a.started(&pol.Process, first)
	want := "the work bound for unit is 2 of its buffer 2 (1 waiting for it, 1 in sessions upstream of it)"
	for _, it := range []*factory.Item{second, third} {
		if got := a.bufferHold(&pol.Process, it); !strings.Contains(got, want) {
			t.Fatalf("AC3: %s after a session started in the same sweep: %q, want %q", it.ID, got, want)
		}
	}
	if a.report.Buffers[0].Count != 2 || !strings.Contains(a.report.Holding, "buffer unit is full (2 of 2)") {
		t.Fatalf("AC3: the report is %+v", a.report)
	}
	a.started(&pol.Process, routed("sto_5", "docs", "write", false))
	if a.buffers[0].upstream != 1 {
		t.Fatalf("AC5: a session off the unit route counts towards its buffer: %+v", a.buffers[0])
	}
}
