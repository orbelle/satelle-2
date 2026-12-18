package factory_test

import (
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

var phaseNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

type phaseLedger struct {
	s  *factory.State
	t0 time.Time
}

func (l *phaseLedger) at(minute int) time.Time { return l.t0.Add(time.Duration(minute) * time.Minute) }

func (l *phaseLedger) event(at time.Time, op, subject, station, evidence string) {
	l.s.Events = append(l.s.Events, factory.Event{Sequence: uint64(len(l.s.Events) + 1), At: at.UTC().Format(time.RFC3339Nano),
		Actor: "satelle", Operation: op, Subject: subject, Station: station, Evidence: evidence})
	if it := l.s.Items[subject]; it != nil && station != "" {
		it.Station = station
		it.Done = station == "done"
	}
}

func (l *phaseLedger) story(id string) {
	l.s.Items[id] = &factory.Item{ID: id, Kind: factory.StoryKind, Member: "self", Workflow: "delivery", Fields: map[string]string{"title": "title " + id}}
	l.event(l.at(0), "story.new", id, "", "{}")
	l.event(l.at(0), "item.place", id, "backlog", "{}")
}

const (
	unitReject = `{"gate":"unit","kind":"check","result":"reject","ms":60000,"findings":[{"id":"unit:test","text":"t"}]}`
	returned   = `{"from":"unit","to":"code","gate":"unit","failed":[{"gate":"unit","findings":[{"id":"unit:test","text":"t"}]}]}`
)

func gateMS(gate, kind string, ms int) string {
	return `{"gate":"` + gate + `","kind":"` + kind + `","result":"pass","ms":` + strconv.Itoa(ms) + `}`
}

func phaseFixture(limits *kernel.FlowLimits) *factory.State {
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-48 * time.Hour)}
	l.s.Config.Name = "app"
	l.s.Policy = &factory.AppliedPolicy{Revision: "abcdef1234567890", Name: "app", Mode: "observe", Members: map[string]string{"self": "delivery"},
		Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{
				"backlog":  {Next: "code"},
				"code":     {Task: "code", Next: "unit"},
				"unit":     {Gates: []string{"unit"}, Failure: "code", Next: "approval"},
				"approval": {Gates: []string{"cold-review"}, Failure: "code", Next: "approved"},
				"approved": {Next: "done"},
				"done":     {Terminal: true}}}},
		Gates:      map[string]kernel.Gate{"unit": {Kind: "check"}, "cold-review": {Kind: "judge"}},
		FlowLimits: limits}
	adv, ret := factory.OpAdvance, factory.OpReturn
	l.story("sto_a")
	l.event(l.at(0), adv, "sto_a", "code", "{}")
	l.event(l.at(10), factory.OpClaim, "sto_a", "code", "{}")
	l.event(l.at(40), adv, "sto_a", "unit", "{}")
	l.event(l.at(45), factory.OpGateResult, "sto_a", "unit", gateMS("unit", "check", 120000))
	l.event(l.at(45), adv, "sto_a", "approval", "{}")
	l.event(l.at(50), factory.OpSelected, "sto_a", "approval", "{}")
	l.event(l.at(50), factory.OpGateResult, "sto_a", "approval", gateMS("cold-review", "judge", 60000))
	l.event(l.at(50), factory.OpGateResult, "sto_a", "approval", gateMS("approve", "judge", 30000))
	l.event(l.at(50), adv, "sto_a", "approved", "{}")
	l.event(l.at(60), factory.OpTrainStep, "cnd_1", "merge-candidate", `{"step":"select","stories":["sto_a"]}`)
	l.event(l.at(70), adv, "sto_a", "done", "{}")

	l.story("sto_b")
	l.event(l.at(100), adv, "sto_b", "code", "{}")
	l.event(l.at(130), factory.OpClaim, "sto_b", "code", "{}")
	l.event(l.at(160), adv, "sto_b", "unit", "{}")
	l.event(l.at(170), factory.OpGateResult, "sto_b", "unit", unitReject)
	l.event(l.at(170), factory.OpGateResult, "sto_b", "unit", gateMS("unit", "check", 60000))
	l.event(l.at(170), ret, "sto_b", "code", returned)
	l.event(l.at(200), factory.OpClaim, "sto_b", "code", "{}")
	l.event(l.at(220), adv, "sto_b", "unit", "{}")
	l.event(l.at(222), factory.OpGateResult, "sto_b", "unit", gateMS("unit", "check", 60000))
	l.event(l.at(222), adv, "sto_b", "approval", "{}")
	l.event(l.at(230), factory.OpGateResult, "sto_b", "approval", gateMS("cold-review", "judge", 120000))
	l.event(l.at(230), adv, "sto_b", "approved", "{}")
	l.event(l.at(240), factory.OpTrainStep, "cnd_2", "merge-candidate", `{"step":"select","stories":["sto_b"]}`)
	l.event(l.at(250), adv, "sto_b", "done", "{}")

	l.story("sto_c")
	c := phaseNow.Add(-6 * time.Hour)
	l.event(c, adv, "sto_c", "code", "{}")
	l.event(c.Add(10*time.Minute), factory.OpClaim, "sto_c", "code", "{}")
	l.event(c.Add(30*time.Minute), adv, "sto_c", "unit", "{}")
	l.event(c.Add(60*time.Minute), factory.OpGateResult, "sto_c", "unit", unitReject)
	l.event(c.Add(60*time.Minute), ret, "sto_c", "code", returned)
	l.s.Sequence = uint64(len(l.s.Events))
	return l.s
}

func spread(count int, median, p90, total float64) factory.Spread {
	return factory.Spread{Count: count, MedianMinutes: median, P90Minutes: p90, TotalMinutes: total}
}

func TestAC1AC6PerStationWaitAndWorkFromAFixtureLedger(t *testing.T) {
	s := phaseFixture(nil)
	p := s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	want := map[string]factory.PhaseStation{
		"backlog":  {Kind: factory.StationWait, Visits: 3, Wait: spread(3, 100, 2520, 2620), Work: spread(3, 0, 0, 0)},
		"code":     {Kind: factory.StationPerformer, Visits: 4, Wait: spread(4, 20, 30, 80), Work: spread(4, 25, 30, 100)},
		"unit":     {Kind: factory.StationGate, Visits: 4, Wait: spread(4, 5.5, 29, 41), Work: spread(4, 1.5, 2, 6)},
		"approval": {Kind: factory.StationReview, Visits: 2, Wait: spread(2, 5, 6, 10), Work: spread(2, 1.5, 2, 3)},
		"approved": {Kind: factory.StationWait, Visits: 2, Wait: spread(2, 20, 20, 40), Work: spread(2, 0, 0, 0)},
	}
	if len(p.Stations) != len(want) {
		t.Fatalf("AC1: stations %+v", p.Stations)
	}
	for _, st := range p.Stations {
		w := want[st.Station]
		if st.Workflow != "delivery" || st.Kind != w.Kind || st.Visits != w.Visits || st.Wait != w.Wait || st.Work != w.Work {
			t.Errorf("AC1: %s: %+v, want %+v", st.Station, st, w)
		}
	}
	code := p.Stations[slices.IndexFunc(p.Stations, func(st factory.PhaseStation) bool { return st.Station == "code" })]
	unit := p.Stations[slices.IndexFunc(p.Stations, func(st factory.PhaseStation) bool { return st.Station == "unit" })]
	if code.WaitLabel != "waiting for a slot" || code.WorkLabel != "agent" || unit.WaitLabel != "waiting for the gate" || unit.WorkLabel != "gate" {
		t.Errorf("AC1: labels code %q/%q unit %q/%q", code.WaitLabel, code.WorkLabel, unit.WaitLabel, unit.WorkLabel)
	}
	if p.Done != 2 || p.Lead != spread(2, 110, 150, 220) || p.Rounds != (factory.CountSpread{Count: 2, Median: 1.5, P90: 2}) {
		t.Errorf("AC6: done %d lead %+v rounds %+v", p.Done, p.Lead, p.Rounds)
	}
	totals := map[string]float64{factory.PhaseSlotWait: 70, factory.PhaseAgent: 80, factory.PhaseGateWait: 12, factory.PhaseGate: 5,
		factory.PhaseReview: 13, factory.PhaseCandidateWait: 20, factory.PhaseTrain: 20}
	if !maps.Equal(p.Totals, totals) {
		t.Errorf("AC6: phase totals %v, want %v", p.Totals, totals)
	}
}

func TestAC2SlowestStoriesWithTheirPhasesAndReturnReasons(t *testing.T) {
	s := phaseFixture(nil)
	p := s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	if len(p.Slowest) != 2 || p.Slowest[0].ID != "sto_b" || p.Slowest[1].ID != "sto_a" {
		t.Fatalf("AC2: slowest %+v", p.Slowest)
	}
	b, a := p.Slowest[0], p.Slowest[1]
	wantB := map[string]float64{factory.PhaseSlotWait: 60, factory.PhaseAgent: 50, factory.PhaseGateWait: 9, factory.PhaseGate: 3,
		factory.PhaseReview: 8, factory.PhaseCandidateWait: 10, factory.PhaseTrain: 10}
	if b.LeadMinutes != 150 || b.Rounds != 2 || b.Title != "title sto_b" || !maps.Equal(b.Phases, wantB) {
		t.Errorf("AC2: sto_b %+v", b)
	}
	wantA := map[string]float64{factory.PhaseSlotWait: 10, factory.PhaseAgent: 30, factory.PhaseGateWait: 3, factory.PhaseGate: 2,
		factory.PhaseReview: 5, factory.PhaseCandidateWait: 10, factory.PhaseTrain: 10}
	if a.LeadMinutes != 70 || a.Rounds != 1 || !maps.Equal(a.Phases, wantA) {
		t.Errorf("AC2: sto_a %+v", a)
	}
	if want := []factory.ReturnReason{{Gate: "unit", Finding: "unit:test", Count: 2}}; !slices.Equal(p.Returns, want) {
		t.Errorf("AC2: returns %+v, want %+v", p.Returns, want)
	}
	narrow := s.PhasesOf(phaseNow.Add(-24*time.Hour), phaseNow, "1d")
	if narrow.Done != 0 || len(narrow.Slowest) != 0 || len(narrow.Returns) != 1 || narrow.Returns[0].Count != 1 {
		t.Errorf("AC2: a one-day window: done %d slowest %+v returns %+v", narrow.Done, narrow.Slowest, narrow.Returns)
	}
}

func TestAC2OnlyTheTenLongestLeadTimesAreListed(t *testing.T) {
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-24 * time.Hour)}
	l.s.Policy = phaseFixture(nil).Policy
	for i := range 12 {
		id := "sto_" + string(rune('a'+i))
		l.story(id)
		l.event(l.at(0), factory.OpAdvance, id, "code", "{}")
		l.event(l.at(10+i), factory.OpAdvance, id, "done", "{}")
	}
	p := l.s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	if p.Done != 12 || len(p.Slowest) != 10 || p.Slowest[0].ID != "sto_l" || p.Slowest[0].LeadMinutes != 21 || p.Slowest[9].ID != "sto_c" {
		t.Fatalf("AC2: slowest of 12: %+v", p.Slowest)
	}
}

func TestAC4AC6LimitBreachesFromAFixtureLedger(t *testing.T) {
	limits := &kernel.FlowLimits{LeadTime: "4h", Wait: map[string]string{"code": "2h", "unit": "2h"}, Rounds: map[string]int{"code": 1}}
	s := phaseFixture(limits)
	got := s.FlowBreaches(phaseNow)
	want := []factory.FlowBreach{
		{Item: "sto_c", Title: "title sto_c", Limit: factory.LimitLeadTime, Measured: "6h0m", Allowed: "4h", MeasuredSeconds: 6 * 3600, Key: "lead_time"},
		{Item: "sto_c", Title: "title sto_c", Limit: factory.LimitRounds, Station: "code", Measured: "2 rounds", Allowed: "1 rounds", MeasuredRounds: 2, Key: "rounds:code"},
	}
	if len(got) != 3 || !slices.Equal(got[:2], want) {
		t.Fatalf("AC4: breaches %+v", got)
	}
	w := got[2]
	if w.Limit != factory.LimitWait || w.Station != "code" || w.Measured != "5h0m" || w.Allowed != "2h" || w.MeasuredSeconds != 5*3600 || w.Visit == 0 {
		t.Fatalf("AC4: wait breach %+v", w)
	}
	if b := s.FlowBreaches(phaseNow.Add(-5 * time.Hour)); len(b) != 1 || b[0].Key != "rounds:code" {
		t.Fatalf("AC4: an hour after the return only the rounds limit is passed: %+v", b)
	}
	s.Events = append(s.Events, factory.Event{Sequence: uint64(len(s.Events) + 1), At: phaseNow.Format(time.RFC3339Nano), Actor: "satelle",
		Operation: factory.OpFlowLimit, Subject: "sto_c", Station: "code", Evidence: `{"item":"sto_c","limit":"lead_time","key":"lead_time","measured":"6h0m","allowed":"4h"}`})
	if again := s.FlowBreaches(phaseNow); len(again) != 2 || slices.ContainsFunc(again, func(b factory.FlowBreach) bool { return b.Key == "lead_time" }) {
		t.Fatalf("AC4: a recorded limit is passed again: %+v", again)
	}
	listed := s.FlowLimitEvents()
	if len(listed) != 1 || listed[0].Item != "sto_c" || listed[0].Limit != factory.LimitLeadTime || listed[0].At == "" {
		t.Fatalf("AC4: recorded limit events %+v", listed)
	}
	if none := phaseFixture(nil).FlowBreaches(phaseNow); none != nil {
		t.Fatalf("AC4: breaches with no limits declared: %+v", none)
	}
}

func TestAC1AC6ChecksAtAGateAddTheirMSAndParallelJudgesTakeTheLongest(t *testing.T) {
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-24 * time.Hour)}
	l.s.Policy = phaseFixture(nil).Policy
	l.story("sto_g")
	l.event(l.at(0), factory.OpAdvance, "sto_g", "unit", "{}")
	for i, ms := range []int{60000, 120000, 180000} {
		l.event(l.at(20), factory.OpGateResult, "sto_g", "unit", gateMS([]string{"unit", "lint", "vet"}[i], "check", ms))
	}
	l.event(l.at(20), factory.OpAdvance, "sto_g", "approval", "{}")
	l.event(l.at(30), factory.OpGateResult, "sto_g", "approval", gateMS("cold-review", "judge", 240000))
	l.event(l.at(30), factory.OpWouldRefuse, "sto_g", "approval", "{}")
	l.event(l.at(30), factory.OpUnavailable, "sto_g", "approval", "{}")
	l.event(l.at(30), factory.OpGateResult, "sto_g", "approval", gateMS("approve", "judge", 120000))
	l.event(l.at(30), factory.OpRecovered, "sto_g", "approval", "{}")
	l.event(l.at(30), factory.OpGateResult, "sto_g", "approval", gateMS("security", "judge", 60000))
	l.event(l.at(30), factory.OpAdvance, "sto_g", "done", "{}")
	p := l.s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	byStation := map[string]factory.PhaseStation{}
	for _, st := range p.Stations {
		byStation[st.Station] = st
	}
	if u := byStation["unit"]; u.Work != spread(1, 6, 6, 6) || u.Wait != spread(1, 14, 14, 14) {
		t.Errorf("AC1: three sequential checks of 1, 2 and 3 minutes: %+v", u)
	}
	if a := byStation["approval"]; a.Work != spread(1, 4, 4, 4) || a.Wait != spread(1, 6, 6, 6) {
		t.Errorf("AC1: three parallel judges of 4, 2 and 1 minutes, with refusals and agent events between them: %+v", a)
	}
}

func TestAC1AC4SlotWaitResumesWhenALeaseLapsesOrIsReleased(t *testing.T) {
	limits := &kernel.FlowLimits{Wait: map[string]string{"code": "2h"}}
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-24 * time.Hour)}
	l.s.Policy = phaseFixture(limits).Policy
	l.story("sto_d")
	l.event(l.at(0), factory.OpAdvance, "sto_d", "code", "{}")
	l.event(l.at(10), factory.OpClaim, "sto_d", "code", "{}")
	l.event(l.at(20), factory.OpLapse, "sto_d", "code", "{}")
	l.event(l.at(50), factory.OpClaim, "sto_d", "code", "{}")
	l.event(l.at(60), factory.OpRelease, "sto_d", "code", "{}")
	l.event(l.at(90), factory.OpClaim, "sto_d", "code", "{}")
	l.event(l.at(100), factory.OpPresent, "sto_d", "code", "{}")
	l.event(l.at(105), factory.OpAdvance, "sto_d", "done", "{}")

	lapsed := phaseNow.Add(-5 * time.Hour)
	l.story("sto_e")
	l.event(lapsed, factory.OpAdvance, "sto_e", "code", "{}")
	l.event(lapsed.Add(10*time.Minute), factory.OpClaim, "sto_e", "code", "{}")
	l.event(lapsed.Add(time.Hour), factory.OpLapse, "sto_e", "code", "{}")

	l.story("sto_f")
	l.event(lapsed, factory.OpAdvance, "sto_f", "code", "{}")
	l.event(lapsed.Add(10*time.Minute), factory.OpClaim, "sto_f", "code", "{}")
	l.event(lapsed.Add(20*time.Minute), factory.OpPresent, "sto_f", "code", "{}")

	l.story("sto_h")
	l.event(lapsed, factory.OpAdvance, "sto_h", "code", "{}")
	l.event(lapsed.Add(10*time.Minute), factory.OpClaim, "sto_h", "code", "{}")
	l.event(lapsed.Add(20*time.Minute), factory.OpRelease, "sto_h", "code", "{}")
	l.event(lapsed.Add(4*time.Hour+50*time.Minute), factory.OpClaim, "sto_h", "code", "{}")
	l.s.Sequence = uint64(len(l.s.Events))

	p := l.s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	if len(p.Slowest) != 1 || p.Slowest[0].Phases[factory.PhaseSlotWait] != 70 || p.Slowest[0].Phases[factory.PhaseAgent] != 35 {
		t.Fatalf("AC1: a lapse and a release between three claims: %+v", p.Slowest)
	}
	got := l.s.FlowBreaches(phaseNow)
	if len(got) != 2 || got[0].Item != "sto_e" || got[0].Limit != factory.LimitWait || got[0].Measured != "4h10m" ||
		got[1].Item != "sto_h" || got[1].Measured != "4h40m" {
		t.Fatalf("AC4: wait after a lapse or a release passes the code limit, a presented story does not: %+v", got)
	}
}

func TestAC1AC4AFaultUnderALiveLeaseIsAgentTimeAndAHoldEndsTheLease(t *testing.T) {
	limits := &kernel.FlowLimits{Wait: map[string]string{"code": "1h"}}
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-24 * time.Hour)}
	l.s.Policy = phaseFixture(limits).Policy
	l.story("sto_i")
	l.event(l.at(0), factory.OpAdvance, "sto_i", "code", "{}")
	l.event(l.at(10), factory.OpClaim, "sto_i", "code", "{}")
	l.event(l.at(20), factory.OpFault, "sto_i", "code", `{"cause":"diverged","mode":"observe"}`)
	l.event(l.at(200), factory.OpPresent, "sto_i", "code", "{}")
	l.event(l.at(205), factory.OpAdvance, "sto_i", "done", "{}")

	held := phaseNow.Add(-3 * time.Hour)
	l.story("sto_j")
	l.event(held, factory.OpAdvance, "sto_j", "code", "{}")
	l.event(held.Add(10*time.Minute), factory.OpClaim, "sto_j", "code", "{}")
	l.event(held.Add(20*time.Minute), factory.OpFault, "sto_j", "code", `{"cause":"abandoned"}`)
	l.event(held.Add(20*time.Minute), factory.OpHold, "sto_j", "code", `{"cause":"abandoned"}`)
	l.s.Sequence = uint64(len(l.s.Events))

	p := l.s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	byID := map[string]factory.StoryPhases{}
	for _, sp := range p.Slowest {
		byID[sp.ID] = sp
	}
	if i := byID["sto_i"]; i.Phases[factory.PhaseSlotWait] != 10 || i.Phases[factory.PhaseAgent] != 195 {
		t.Fatalf("AC1: a fault that keeps the lease leaves the rest of the session as agent time: %+v", p.Slowest)
	}
	got := l.s.FlowBreaches(phaseNow)
	if len(got) != 1 || got[0].Item != "sto_j" || got[0].Measured != "2h50m" {
		t.Fatalf("AC4: only the held story waits past the code limit: %+v", got)
	}
}

func TestAC1AC6AJudgeRunAgainAtTheSameStationAddsItsMS(t *testing.T) {
	l := &phaseLedger{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, t0: phaseNow.Add(-24 * time.Hour)}
	l.s.Policy = phaseFixture(nil).Policy
	l.story("sto_k")
	l.event(l.at(0), factory.OpAdvance, "sto_k", "approval", "{}")
	l.event(l.at(10), factory.OpGateResult, "sto_k", "approval", gateMS("cold-review", "judge", 120000))
	l.event(l.at(10), factory.OpGateResult, "sto_k", "approval", gateMS("approve", "judge", 60000))
	l.event(l.at(30), factory.OpGateResult, "sto_k", "approval", gateMS("cold-review", "judge", 180000))
	l.event(l.at(30), factory.OpGateResult, "sto_k", "approval", gateMS("approve", "judge", 60000))
	l.event(l.at(30), factory.OpAdvance, "sto_k", "done", "{}")
	l.s.Sequence = uint64(len(l.s.Events))

	p := l.s.PhasesOf(phaseNow.Add(-7*24*time.Hour), phaseNow, "7d")
	for _, st := range p.Stations {
		if st.Station == "approval" && (st.Work != spread(1, 5, 5, 5) || st.Wait != spread(1, 25, 25, 25)) {
			t.Fatalf("AC1: two runs of the same judges take 2 then 3 minutes: %+v", st)
		}
	}
}
