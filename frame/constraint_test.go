package frame

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

var constraintNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type constraintLedger struct{ s *factory.State }

func (l constraintLedger) event(hoursAgo float64, host, op, subject, station, evidence string) {
	at := constraintNow.Add(-time.Duration(hoursAgo * float64(time.Hour)))
	l.s.Events = append(l.s.Events, factory.Event{Sequence: uint64(len(l.s.Events) + 1), At: at.Format(time.RFC3339Nano),
		Actor: "satelle", Host: host, Operation: op, Subject: subject, Station: station, Evidence: evidence})
	if it := l.s.Items[subject]; it != nil && station != "" && op != factory.OpGateResult && op != factory.OpClaim {
		it.Station = station
		it.Done = station == "done"
	}
}

func (l constraintLedger) story(id string, hoursAgo float64) {
	l.s.Items[id] = &factory.Item{ID: id, Kind: factory.StoryKind, Member: "self", Workflow: "delivery", Fields: map[string]string{"title": id}}
	l.event(hoursAgo, "", "story.new", id, "", "{}")
	l.event(hoursAgo, "", "item.place", id, "backlog", "{}")
}

func (l constraintLedger) queueWait(id string, hoursAgo float64) {
	l.event(hoursAgo, "nuc", factory.OpGateResult, id, "unit", `{"gate":"unit","kind":"check","result":"wait","cause":"queue","slots":{"resource":"go-test","busy":1,"capacity":1}}`)
	l.s.Items[id].CheckWait = &factory.CheckWait{Gate: "unit", Cause: "queue", Since: constraintNow.Add(-time.Duration(hoursAgo * float64(time.Hour))),
		Slots: &factory.Slots{Resource: "go-test", Busy: 1, Capacity: 1}}
}

func constraintFixture(waiting bool) *factory.State {
	one := 1
	l := constraintLedger{&factory.State{Blank: true, Items: map[string]*factory.Item{}}}
	l.s.Config.Name = "app"
	l.s.Policy = &factory.AppliedPolicy{Revision: "abcdef1234567890", Name: "app", Mode: "observe", Members: map[string]string{"self": "delivery"},
		Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{
				"backlog":  {Next: "code"},
				"code":     {Task: "code", Next: "unit"},
				"unit":     {Gates: []string{"unit"}, Failure: "code", Next: "approved"},
				"approved": {Next: "done"},
				"done":     {Terminal: true}}}},
		Gates: map[string]kernel.Gate{"unit": {Kind: "check", Resource: "go-test", Capacity: &one}}}
	at := constraintNow.UnixMilli()
	l.s.Drivers = map[string]*factory.DriverReport{
		"nuc":  {Host: "nuc", MaxParallel: 2, Ready: true, Pressure: &factory.Pressure{CPU: 12.5, IO: 3.25}, Admission: limitedAt(12.5, 3.25), At: at},
		"home": {Host: "home", MaxParallel: 3, Ready: true, Pressure: &factory.Pressure{CPU: 4, IO: 1}, Admission: limitedAt(4, 1), At: at},
	}
	adv := factory.OpAdvance
	l.story("sto_a", 30)
	l.event(20, "", adv, "sto_a", "code", "{}")
	l.event(18, "nuc", factory.OpClaim, "sto_a", "code", `{"host":"nuc"}`)
	l.event(12, "nuc", adv, "sto_a", "unit", "{}")
	l.event(10, "nuc", factory.OpGateResult, "sto_a", "unit", `{"gate":"unit","kind":"check","result":"pass","ms":7200000}`)
	l.event(10, "", adv, "sto_a", "approved", "{}")
	l.event(9, "", adv, "sto_a", "done", "{}")
	if waiting {
		l.story("sto_w1", 3)
		l.event(2, "", adv, "sto_w1", "code", "{}")
		l.story("sto_w2", 6)
		l.event(5, "", adv, "sto_w2", "code", "{}")
		l.event(5, "home", factory.OpClaim, "sto_w2", "code", `{"host":"home"}`)
		l.event(4, "home", factory.OpRelease, "sto_w2", "code", "{}")
		for id, h := range map[string]float64{"sto_w3": 5, "sto_w4": 7} {
			l.story(id, h+2)
			l.event(h+1, "", adv, id, "code", "{}")
			l.event(h+1, "nuc", factory.OpClaim, id, "code", `{"host":"nuc"}`)
			l.event(h, "nuc", adv, id, "unit", "{}")
			l.queueWait(id, h)
		}
		l.story("sto_w5", 22)
		l.event(21, "", adv, "sto_w5", "code", "{}")
		l.event(21, "nuc", factory.OpClaim, "sto_w5", "code", `{"host":"nuc"}`)
		l.event(20.5, "nuc", adv, "sto_w5", "unit", "{}")
		l.event(20.4, "nuc", factory.OpGateResult, "sto_w5", "unit", `{"gate":"unit","kind":"check","result":"pass","ms":60000}`)
		l.event(20, "", adv, "sto_w5", "approved", "{}")
	}
	l.s.Sequence = uint64(len(l.s.Events))
	return l.s
}

func queueOf(t *testing.T, qs []factory.Queue, kind, name, host string) factory.Queue {
	t.Helper()
	for _, q := range qs {
		if q.Kind == kind && q.Host == host && (q.Station == name || q.Resource == name) {
			return q
		}
	}
	t.Fatalf("no %s %s on %q in %+v", kind, name, host, qs)
	return factory.Queue{}
}

func constraintFrame(t *testing.T, s *factory.State) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(Build(s, Settings{Now: constraintNow, Host: "nuc"}))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAC1StatusJSONListsEachStationAndGateResourceQueuePerHost(t *testing.T) {
	raw := constraintFrame(t, constraintFixture(true))
	var qs []factory.Queue
	if err := json.Unmarshal(raw["queues"], &qs); err != nil {
		t.Fatalf("AC1: queues %s: %v", raw["queues"], err)
	}
	gate := queueOf(t, qs, factory.QueueGateResource, "go-test", "nuc")
	if gate.Waiting != 2 || gate.LongestSeconds != 7*3600 || gate.MedianSeconds != 6*3600 || gate.Longest != "7h0m" || gate.Median != "6h0m" {
		t.Errorf("AC1: gate resource go-test on nuc: %+v", gate)
	}
	if gate.InUse != 0.08 {
		t.Errorf("AC1: go-test on nuc ran 2h01m of its one slot in the last day, in use %v, want 0.08", gate.InUse)
	}
	code := queueOf(t, qs, factory.QueueStation, "code", "")
	if code.Waiting != 2 || code.LongestSeconds != 4*3600 || code.MedianSeconds != 3*3600 {
		t.Errorf("AC1: station code on any host: %+v", code)
	}
	if code.InUse != 0.08 {
		t.Errorf("AC1: code held sessions 6h+1h+1h+1h+0.5h of 5 hosts' slots, in use %v, want 0.08", code.InUse)
	}
	if nuc := queueOf(t, qs, factory.QueueStation, "code", "nuc"); nuc.Waiting != 0 || nuc.InUse != 0.18 {
		t.Errorf("AC1: station code on nuc held 8.5h of 2 slots: %+v", nuc)
	}
	approved := queueOf(t, qs, factory.QueueStation, "approved", "")
	if approved.Waiting != 1 || approved.MedianSeconds != 20*3600 || approved.InUse != 0 {
		t.Errorf("AC1: station approved: %+v", approved)
	}
	if !strings.Contains(string(raw["queues"]), `"in_use_last_day"`) || !strings.Contains(string(raw["queues"]), `"median_wait"`) {
		t.Errorf("AC1: queue JSON %s", raw["queues"])
	}
}

func TestAC2StatusJSONShowsEachHostsLastReportedPressure(t *testing.T) {
	raw := constraintFrame(t, constraintFixture(true))
	var hosts []factory.HostLoad
	if err := json.Unmarshal(raw["hosts"], &hosts); err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Fatalf("AC2: hosts %s", raw["hosts"])
	}
	for _, h := range hosts {
		want := map[string]factory.Pressure{"nuc": {CPU: 12.5, IO: 3.25}, "home": {CPU: 4, IO: 1}}[h.Host]
		if h.Pressure == nil || *h.Pressure != want || h.Admission == nil || h.Admission.Pressure[0].Limit != 30 {
			t.Errorf("AC2: host %s: %+v", h.Host, h)
		}
	}
	if !strings.Contains(string(raw["hosts"]), `"pressure":{"cpu":12.5,"io":3.25}`) {
		t.Errorf("AC2: hosts JSON %s", raw["hosts"])
	}
}

func TestAC3AHostOverItsPressureLimitIsTheConstraintNotTheQueueItCauses(t *testing.T) {
	s := constraintFixture(true)
	s.Drivers["nuc"].Pressure, s.Drivers["nuc"].Admission = &factory.Pressure{CPU: 34.6, IO: 5}, limitedAt(34.6, 5)
	f := Build(s, Settings{Now: constraintNow, Host: "nuc"})
	c := f.Constraint
	if c == nil || c.Kind != factory.ConstraintHost || c.Host != "nuc" || c.Resource != "cpu" || c.Pressure != 34.6 || c.PressureLimit != 30 {
		t.Fatalf("AC3: constraint %+v", c)
	}
	line := c.Line()
	if !strings.Contains(line, "host nuc cpu pressure 34.6% over its limit of 30%") || strings.Contains(line, "go-test") || strings.Contains(line, "station") {
		t.Errorf("AC3: constraint line %q", line)
	}
	s.Drivers["nuc"].Pressure, s.Drivers["nuc"].Admission = &factory.Pressure{CPU: 5, IO: 41}, limitedAt(5, 41)
	if c := Build(s, Settings{Now: constraintNow, Host: "nuc"}).Constraint; c.Kind != factory.ConstraintHost || c.Resource != "io" || c.Host != "nuc" {
		t.Errorf("AC3: io over the limit: %+v", c)
	}
}

func TestAC4WithNoHostOverItsLimitTheLongestMedianWaitInUseIsTheConstraint(t *testing.T) {
	f := Build(constraintFixture(true), Settings{Now: constraintNow, Host: "nuc"})
	c := f.Constraint
	if c == nil || c.Kind != factory.QueueGateResource || c.Resource != "go-test" || c.Host != "nuc" || c.MedianWaitSeconds != 6*3600 || c.Waiting != 2 {
		t.Fatalf("AC4: the gate resource with the longest median wait in use is not the constraint (approved waits 20h but has no capacity): %+v", c)
	}
	if line := c.Line(); line != "constraint: gate resource go-test on nuc: 2 waiting, median wait 6h0m, capacity in use 8% of the last day" {
		t.Errorf("AC4: constraint line %q", line)
	}
	qs := []factory.Queue{
		{Kind: factory.QueueStation, Workflow: "delivery", Station: "code", Host: "", Waiting: 3, MedianSeconds: 100, Median: "1m", InUse: 0.9},
		{Kind: factory.QueueGateResource, Resource: "go-test", Host: "nuc", Waiting: 1, MedianSeconds: 50, Median: "50s", InUse: 0.5},
	}
	c2 := factory.ConstraintOf(qs, nil)
	if c2.Kind != factory.QueueStation || c2.Station != "code" || c2.Line() != "constraint: station code (delivery) on any host: 3 waiting, median wait 1m, capacity in use 90% of the last day" {
		t.Errorf("AC4: %+v %q", c2, c2.Line())
	}
}

func TestAC5WithNoWorkWaitingStatusReportsNoConstraint(t *testing.T) {
	s := constraintFixture(false)
	s.Drivers["nuc"].Pressure, s.Drivers["nuc"].Admission = &factory.Pressure{CPU: 90, IO: 90}, limitedAt(90, 90)
	f := Build(s, Settings{Now: constraintNow, Host: "nuc"})
	if c := f.Constraint; c == nil || c.Kind != factory.ConstraintNone || c.Line() != "constraint: none (no work waits)" {
		t.Fatalf("AC5: constraint %+v", c)
	}
	raw := constraintFrame(t, s)
	if !strings.Contains(string(raw["constraint"]), `"kind":"none"`) {
		t.Errorf("AC5: constraint JSON %s", raw["constraint"])
	}
}

func TestAC6AFinishedStoryShowsItsWaitApartFromItsWorkAtEachStation(t *testing.T) {
	s := constraintFixture(false)
	v, err := ItemOf(s, "sto_a", constraintNow, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]float64{"backlog": {10 * 3600, 0}, "code": {2 * 3600, 6 * 3600}, "unit": {0, 2 * 3600}, "approved": {3600, 0}}
	if len(v.StationTimes) != len(want) {
		t.Fatalf("AC6: station times %+v", v.StationTimes)
	}
	for _, st := range v.StationTimes {
		w := want[st.Station]
		if st.WaitSeconds != w[0] || st.WorkSeconds != w[1] || st.Visits != 1 {
			t.Errorf("AC6: %s waited %v worked %v, want %v", st.Station, st.WaitSeconds, st.WorkSeconds, w)
		}
	}
	code := v.StationTimes[1]
	if code.Station != "code" || code.Line() != "code: waited 2h0m (waiting for a slot), worked 6h0m (agent), 1 visit" {
		t.Errorf("AC6: code line %q", code.Line())
	}
}

func TestAC1AC4AGateOrReviewStationWaitingBeforeItsFirstRunCountsItsCapacityInUse(t *testing.T) {
	s := constraintFixture(true)
	s.Policy.Workflows["delivery"].Stations["review"] = kernel.Station{Gates: []string{"cold"}, Failure: "code", Next: "done"}
	s.Policy.Gates["cold"] = kernel.Gate{Kind: "judge"}
	s.Drivers["nuc"].MaxReviewers, s.Drivers["home"].MaxReviewers = 3, 3
	s.DriverLease = &factory.DriverLease{Host: "home", Until: constraintNow.Add(time.Minute).UnixMilli()}
	l := constraintLedger{s}
	l.story("sto_r1", 30)
	l.event(12, "", factory.OpAdvance, "sto_r1", "review", "{}")
	l.event(6, "home", factory.OpGateResult, "sto_r1", "review", `{"gate":"cold","kind":"judge","result":"pass","ms":21600000}`)
	l.event(6, "", factory.OpAdvance, "sto_r1", "done", "{}")
	l.story("sto_r2", 10)
	l.event(9, "", factory.OpAdvance, "sto_r2", "review", "{}")
	qs := s.Queues(constraintNow)
	review := queueOf(t, qs, factory.QueueStation, "review", "")
	if review.Waiting != 1 || review.MedianSeconds != 9*3600 || review.InUse != 0.08 || review.StationKind != factory.StationReview || review.RunsOn != "home" {
		t.Errorf("AC1: review runs on primary home, ran 6h of its 3 review slots and waits 9h: %+v", review)
	}
	if home := queueOf(t, qs, factory.QueueStation, "review", "home"); home.InUse != 0.08 {
		t.Errorf("AC1: review on home ran 6h of its 3 review slots: %+v", home)
	}
	c := factory.ConstraintOf(qs, s.Hosts(constraintNow.UnixMilli()))
	if c.Kind != factory.QueueStation || c.Station != "review" || c.Host != "home" || c.MedianWaitSeconds != 9*3600 ||
		!strings.Contains(c.Line(), "station review (delivery) on home") {
		t.Errorf("AC4: a backed-up review station is not the constraint: %+v", c)
	}
}

func TestAC3AStandbyOverItsLimitIsNotTheConstraintForReviewOrGateWorkThatRunsOnThePrimary(t *testing.T) {
	qs := []factory.Queue{
		{Kind: factory.QueueStation, Workflow: "delivery", Station: "review", StationKind: factory.StationReview, RunsOn: "home", Waiting: 2, MedianSeconds: 600, Median: "10m", InUse: 0.5},
		{Kind: factory.QueueStation, Workflow: "delivery", Station: "unit", StationKind: factory.StationGate, RunsOn: "home", Waiting: 1, MedianSeconds: 300, Median: "5m", InUse: 0.5},
	}
	home := factory.HostLoad{Host: "home", Primary: true, Admission: limitedAt(10, 0)}
	standby := factory.HostLoad{Host: "nuc", MaxParallel: 2, Admission: limitedAt(80, 0)}
	if c := factory.ConstraintOf(qs, []factory.HostLoad{home, standby}); c.Kind != factory.QueueStation || c.Station != "review" {
		t.Errorf("AC3: standby nuc over its limit while only primary review and gate work waits: %+v", c)
	}
	home.Admission = limitedAt(70, 0)
	if c := factory.ConstraintOf(qs, []factory.HostLoad{home, standby}); c.Kind != factory.ConstraintHost || c.Host != "home" || c.Waiting != 3 {
		t.Errorf("AC3: primary home over its limit while review and gate work waits on it: %+v", c)
	}
	qs[1].RunsOn = ""
	home.Admission = limitedAt(10, 0)
	if c := factory.ConstraintOf(qs, []factory.HostLoad{home, standby}); c.Kind != factory.QueueStation {
		t.Errorf("AC3: a gate with no known runner waits on the primary, not standby nuc: %+v", c)
	}
}

func TestAC1PerformerCapacityCountsOnlyTheLiveHostsPerformerSlots(t *testing.T) {
	s := constraintFixture(true)
	s.Drivers["gatebox"] = &factory.DriverReport{Host: "gatebox", MaxParallel: 0, Ready: true, At: constraintNow.UnixMilli()}
	s.Drivers["gone"] = &factory.DriverReport{Host: "gone", MaxParallel: 4, At: constraintNow.Add(-time.Hour).UnixMilli()}
	if code := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "code", ""); code.InUse != 0.08 {
		t.Errorf("AC1: code held 9.5h of the 5 slots of live hosts, in use %v, want 0.08", code.InUse)
	}
}

func TestAC1AStoryPresentedAtAPerformerStationWaitsFromItsPresentationNotItsClaim(t *testing.T) {
	s := constraintFixture(true)
	s.Policy.Workflows["delivery"].Stations["code"] = kernel.Station{Task: "code", Gates: []string{"scope"}, Next: "unit"}
	s.Policy.Gates["scope"] = kernel.Gate{Kind: "check", Builtin: "scope"}
	l := constraintLedger{s}
	l.story("sto_p", 11)
	l.event(10, "", factory.OpAdvance, "sto_p", "code", "{}")
	l.event(10, "nuc", factory.OpClaim, "sto_p", "code", `{"host":"nuc"}`)
	l.event(1, "nuc", factory.OpPresent, "sto_p", "code", "{}")
	code := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "code", "")
	if code.Waiting != 3 || code.LongestSeconds != 4*3600 || code.MedianSeconds != 2*3600 {
		t.Errorf("AC1: a story presented 1h ago after 9h of agent work waits 1h, not 10h: %+v", code)
	}
}

func TestAC3AHostOverItsLimitIsNotTheConstraintForWorkThatCannotRunOnIt(t *testing.T) {
	qs := []factory.Queue{
		{Kind: factory.QueueStation, Workflow: "delivery", Station: "approved", StationKind: factory.StationWait, Waiting: 4, MedianSeconds: 9000, Median: "2h30m"},
		{Kind: factory.QueueStation, Workflow: "delivery", Station: "code", StationKind: factory.StationPerformer, Waiting: 2, MedianSeconds: 600, Median: "10m", InUse: 0.5},
	}
	gatebox := factory.HostLoad{Host: "gatebox", MaxParallel: 0, Admission: limitedAt(80, 0)}
	if c := factory.ConstraintOf(qs, []factory.HostLoad{gatebox}); c.Kind != factory.QueueStation || c.Station != "code" {
		t.Errorf("AC3: a host with no performer slots over its limit while only performer and release waits wait: %+v", c)
	}
	nuc := factory.HostLoad{Host: "nuc", MaxParallel: 2, Admission: limitedAt(80, 0)}
	if c := factory.ConstraintOf(qs, []factory.HostLoad{gatebox, nuc}); c.Kind != factory.ConstraintHost || c.Host != "nuc" || c.Waiting != 2 {
		t.Errorf("AC3: nuc over its limit while code waits for its slots: %+v", c)
	}
}

func TestAC1AGateStationsCapacityIsItsGateResourcesSlots(t *testing.T) {
	s := constraintFixture(true)
	two := 2
	s.Policy.Gates["unit"] = kernel.Gate{Kind: "check", Resource: "go-test", Capacity: &two}
	qs := s.Queues(constraintNow)
	if nuc := queueOf(t, qs, factory.QueueStation, "unit", "nuc"); nuc.InUse != 0.04 || nuc.StationKind != factory.StationGate {
		t.Errorf("AC1: unit on nuc ran 2h01m of its 2 go-test slots: %+v", nuc)
	}
	s.Policy.GateHosts = map[string][]string{"go-test": {"nuc"}}
	if all := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "unit", ""); all.InUse != 0.04 || all.RunsOn != "nuc" {
		t.Errorf("AC1: unit runs on its gate host nuc alone and ran 2h01m of its 2 go-test slots: %+v", all)
	}
}

func TestAC3AnUnroutedGateStationWaitsOnTheCurrentPrimaryNotTheHostThatLastRanIt(t *testing.T) {
	s := constraintFixture(true)
	s.DriverLease = &factory.DriverLease{Host: "home", Until: constraintNow.Add(time.Minute).UnixMilli()}
	s.Drivers["nuc"].Admission = limitedAt(80, 0)
	l := constraintLedger{s}
	l.story("sto_u", 3)
	l.event(2, "", factory.OpAdvance, "sto_u", "unit", "{}")
	unit := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "unit", "")
	if unit.RunsOn != "home" {
		t.Errorf("AC3: unit has no gate_hosts, so it runs on primary home though nuc ran it last: %+v", unit)
	}
	gateOnly := []factory.Queue{unit}
	if c := factory.ConstraintOf(gateOnly, s.Hosts(constraintNow.UnixMilli())); c.Kind == factory.ConstraintHost {
		t.Errorf("AC3: standby nuc over its limit is not the constraint for unit work waiting on primary home: %+v", c)
	}
	s.Drivers["home"].Admission = limitedAt(70, 0)
	if c := factory.ConstraintOf(gateOnly, s.Hosts(constraintNow.UnixMilli())); c.Kind != factory.ConstraintHost || c.Host != "home" {
		t.Errorf("AC3: primary home over its limit while unit work waits on it: %+v", c)
	}
	s.Policy.GateHosts = map[string][]string{"go-test": {"gatebox", "nuc"}}
	if unit := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "unit", ""); unit.RunsOn != "nuc" {
		t.Errorf("AC3: unit routed to gate hosts gatebox and nuc runs on nuc, the first live one: %+v", unit)
	}
	s.Drivers["nuc"].At = constraintNow.Add(-time.Hour).UnixMilli()
	if unit := queueOf(t, s.Queues(constraintNow), factory.QueueStation, "unit", ""); unit.RunsOn != "home" {
		t.Errorf("AC3: with no gate host live, the primary runs unit: %+v", unit)
	}
}

func TestAC1AC4AReviewQueueWaitIsTheReviewStationsQueueNotAGateResource(t *testing.T) {
	s := constraintFixture(true)
	s.Policy.Workflows["delivery"].Stations["review"] = kernel.Station{Gates: []string{"cold"}, Failure: "code", Next: "done"}
	s.Policy.Gates["cold"] = kernel.Gate{Kind: "judge"}
	s.DriverLease = &factory.DriverLease{Host: "home", Until: constraintNow.Add(time.Minute).UnixMilli()}
	l := constraintLedger{s}
	l.story("sto_r1", 30)
	l.event(12, "", factory.OpAdvance, "sto_r1", "review", "{}")
	l.event(1, "home", factory.OpGateResult, "sto_r1", "review", `{"gate":"cold","kind":"judge","result":"pass","ms":600000}`)
	l.event(1, "", factory.OpAdvance, "sto_r1", "done", "{}")
	l.story("sto_q", 20)
	l.event(19, "", factory.OpAdvance, "sto_q", "review", "{}")
	l.event(18, "home", factory.OpGateResult, "sto_q", "review", `{"gate":"cold","kind":"judge","result":"wait","cause":"queue"}`)
	s.Items["sto_q"].CheckWait = &factory.CheckWait{Gate: "cold", Cause: "queue", Since: constraintNow.Add(-18 * time.Hour)}
	qs := s.Queues(constraintNow)
	for _, q := range qs {
		if q.Kind == factory.QueueGateResource && q.Resource == factory.DefaultResource {
			t.Errorf("AC1: a review queue wait is not a wait for gate resource default: %+v", q)
		}
	}
	review := queueOf(t, qs, factory.QueueStation, "review", "")
	if review.Waiting != 1 || review.InUse != 0 || review.RunsOn != "home" {
		t.Errorf("AC1: sto_q waits at review, which ran 10m on home: %+v", review)
	}
	if c := factory.ConstraintOf(qs, s.Hosts(constraintNow.UnixMilli())); c.Kind != factory.QueueStation || c.Station != "review" || c.Host != "home" {
		t.Errorf("AC4: review waits longest and ran under 1%% of the last day, so it is the constraint: %+v", c)
	}
}

func TestAC3AGateStationWaitsOnItsCurrentRunnerNotAHostThatEarlierReturnedAResult(t *testing.T) {
	s := constraintFixture(true)
	s.DriverLease = &factory.DriverLease{Host: "home", Until: constraintNow.Add(time.Minute).UnixMilli()}
	s.Drivers["nuc"].Admission = limitedAt(80, 0)
	l := constraintLedger{s}
	l.story("sto_u", 3)
	l.event(2, "", factory.OpAdvance, "sto_u", "unit", "{}")
	l.event(1.5, "nuc", factory.OpGateResult, "sto_u", "unit", `{"gate":"unit","kind":"check","result":"wait","cause":"unavailable"}`)
	qs := s.Queues(constraintNow)
	unit := queueOf(t, qs, factory.QueueStation, "unit", "")
	if unit.Waiting != 1 || unit.RunsOn != "home" {
		t.Errorf("AC3: sto_u waits at unit for primary home: %+v", unit)
	}
	for _, q := range qs {
		if q.Kind == factory.QueueStation && q.Station == "unit" && q.Host == "nuc" && q.Waiting > 0 {
			t.Errorf("AC3: sto_u does not wait on nuc, which returned its last result: %+v", q)
		}
	}
	if c := factory.ConstraintOf([]factory.Queue{unit}, s.Hosts(constraintNow.UnixMilli())); c.Kind == factory.ConstraintHost {
		t.Errorf("AC3: standby nuc over its limit is not the constraint for unit work on primary home: %+v", c)
	}
}

func limitedAt(cpu, io float64) *factory.HostAdmission {
	return &factory.HostAdmission{Pressure: []factory.HostPressure{{Resource: "cpu", Avg60: cpu, Limit: 30}, {Resource: "io", Avg60: io, Limit: 30}}}
}
