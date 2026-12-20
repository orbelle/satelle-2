package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpFlowLimit = "flow.limit"

	DefaultPhaseWindow     = 7 * 24 * time.Hour
	DefaultPhaseWindowText = "7d"

	StationPerformer = "performer"
	StationGate      = "gate"
	StationReview    = "review"
	StationWait      = "wait"

	PhaseSlotWait      = "slot_wait"
	PhaseAgent         = "agent"
	PhaseGateWait      = "gate_wait"
	PhaseGate          = "gate"
	PhaseReview        = "review"
	PhaseCandidateWait = "candidate_wait"
	PhaseTrain         = "train"
	PhaseWait          = "wait"

	LimitLeadTime = "lead_time"
	LimitWait     = "wait"
	LimitRounds   = "rounds"
)

var PhaseOrder = []string{PhaseSlotWait, PhaseAgent, PhaseGateWait, PhaseGate, PhaseReview, PhaseCandidateWait, PhaseTrain, PhaseWait}

type Spread struct {
	Count         int     `json:"count"`
	MedianMinutes float64 `json:"median_minutes"`
	P90Minutes    float64 `json:"p90_minutes"`
	TotalMinutes  float64 `json:"total_minutes"`
}

type CountSpread struct {
	Count  int     `json:"count"`
	Median float64 `json:"median"`
	P90    float64 `json:"p90"`
}

type PhaseStation struct {
	Workflow  string `json:"workflow"`
	Station   string `json:"station"`
	Kind      string `json:"kind"`
	Visits    int    `json:"visits"`
	WaitLabel string `json:"wait_label"`
	WorkLabel string `json:"work_label"`
	Wait      Spread `json:"wait"`
	Work      Spread `json:"work"`
}

type StoryPhases struct {
	ID          string             `json:"id"`
	Title       string             `json:"title,omitempty"`
	Done        string             `json:"done"`
	LeadMinutes float64            `json:"lead_minutes"`
	Rounds      int                `json:"rounds"`
	Phases      map[string]float64 `json:"phase_minutes"`
}

type ReturnReason struct {
	Gate    string `json:"gate"`
	Finding string `json:"finding"`
	Count   int    `json:"count"`
}

type Phases struct {
	From     string             `json:"from"`
	To       string             `json:"to"`
	Window   string             `json:"window"`
	Done     int                `json:"done"`
	Lead     Spread             `json:"lead_time"`
	Rounds   CountSpread        `json:"rounds"`
	Totals   map[string]float64 `json:"phase_minutes"`
	Stations []PhaseStation     `json:"stations"`
	Slowest  []StoryPhases      `json:"slowest"`
	Returns  []ReturnReason     `json:"returns"`
}

type FlowBreach struct {
	Item            string  `json:"item"`
	Title           string  `json:"title,omitempty"`
	Limit           string  `json:"limit"`
	Station         string  `json:"station,omitempty"`
	Measured        string  `json:"measured"`
	Allowed         string  `json:"allowed"`
	MeasuredSeconds float64 `json:"measured_seconds,omitempty"`
	MeasuredRounds  int     `json:"measured_rounds,omitempty"`
	Visit           uint64  `json:"visit,omitempty"`
	Key             string  `json:"key"`
	At              string  `json:"at,omitempty"`
}

func (b FlowBreach) Line() string {
	what := b.Limit
	if b.Station != "" {
		what += " at " + b.Station
	}
	return fmt.Sprintf("%s passed its %s limit: %s against %s", b.Item, what, b.Measured, b.Allowed)
}

type flowVisit struct {
	station   string
	seq       uint64
	from, to  time.Time
	open      bool
	final     bool
	claimed   bool
	leased    bool
	idleFrom  time.Time
	idle      time.Duration
	gateMS    int64
	checked   bool
	reviewed  bool
	selected  time.Time
	host      string
	leasedAt  time.Time
	presented time.Time
	spans     []span
}

type span struct {
	host     string
	from, to time.Time
}

func (v *flowVisit) unlease(at time.Time) {
	if v.leased && !v.leasedAt.IsZero() {
		v.spans = append(v.spans, span{v.host, v.leasedAt, at})
	}
	v.leasedAt = time.Time{}
}

func (v flowVisit) dwell() time.Duration { return max(v.to.Sub(v.from), 0) }

func (v *flowVisit) idleUntil(at time.Time) {
	if !v.idleFrom.IsZero() {
		v.idle += max(at.Sub(v.idleFrom), 0)
		v.idleFrom = time.Time{}
	}
}

func (v *flowVisit) close(at time.Time) {
	v.unlease(at)
	v.to, v.open, v.leased = at, false, false
	v.idleUntil(at)
}

func (v flowVisit) slotWait() time.Duration {
	v.idleUntil(v.to)
	return min(v.idle, v.dwell())
}

type visitSplit struct {
	kind       string
	wait, work time.Duration
}

func (s *State) flowEvents() (map[string][]Event, map[string][]time.Time) {
	byItem := map[string][]Event{}
	selects := map[string][]time.Time{}
	for _, e := range s.bodies() {
		if e.Operation == OpTrainStep {
			var step TrainStep
			if at, ok := eventTime(e.At); ok && json.Unmarshal([]byte(e.Evidence), &step) == nil && step.Step == "select" {
				for _, id := range step.Stories {
					selects[id] = append(selects[id], at)
				}
			}
		}
		if it := s.Items[e.Subject]; it != nil && it.Workflow != "" && !it.Stubbed() {
			byItem[e.Subject] = append(byItem[e.Subject], e)
		}
	}
	return byItem, selects
}

func (s *State) foldVisits(it *Item, events []Event, selects []time.Time, now time.Time) []flowVisit {
	terminal := s.terminalOf(it.Workflow)
	var out []flowVisit
	var checkMS, reviewMS int64
	batch := map[string]bool{}
	flush := func() {
		if len(batch) > 0 && len(out) > 0 {
			out[len(out)-1].gateMS += checkMS + reviewMS
		}
		checkMS, reviewMS = 0, 0
		clear(batch)
	}
	last := func() *flowVisit {
		if n := len(out); n > 0 && out[n-1].open {
			return &out[n-1]
		}
		return nil
	}
	for _, e := range events {
		at, ok := eventTime(e.At)
		if !ok {
			continue
		}
		switch e.Operation {
		case OpGateResult:
			var r struct {
				Gate string `json:"gate"`
				Kind string `json:"kind"`
				MS   int64  `json:"ms"`
			}
			if json.Unmarshal([]byte(e.Evidence), &r) == nil && len(out) > 0 {
				if batch[r.Gate] {
					flush()
				}
				batch[r.Gate] = true
				out[len(out)-1].checked = true
				if e.Host != "" {
					out[len(out)-1].host = e.Host
				}
				if r.Kind == "judge" || r.Kind == "approval" {
					out[len(out)-1].reviewed = true
					reviewMS = max(reviewMS, r.MS)
				} else {
					checkMS += r.MS
				}
			}
		case "item.place", OpAdvance, OpReturn:
			flush()
			if e.Station == "" {
				continue
			}
			if v := last(); v != nil {
				v.close(at)
			}
			final := terminal(e.Station)
			out = append(out, flowVisit{station: e.Station, seq: e.Sequence, from: at, to: at, open: !final, final: final, idleFrom: at})
		case OpClaim:
			flush()
			if v := last(); v != nil && !v.leased {
				v.idleUntil(at)
				v.claimed, v.leased = true, true
				v.host, v.leasedAt, v.presented = claimHost(e), at, time.Time{}
			}
		case OpLapse, OpRelease, OpHold, OpPark:
			flush()
			if v := last(); v != nil && v.leased {
				v.unlease(at)
				v.leased = false
				v.idleFrom = at
			}
		case OpPresent:
			flush()
			if v := last(); v != nil {
				v.unlease(at)
				v.leased, v.presented = false, at
				v.idleUntil(at)
			}
		case OpStoryClose, OpStoryDone, OpStoryCancel:
			flush()
			if v := last(); v != nil {
				v.close(at)
			}
		}
	}
	flush()
	if v := last(); v != nil {
		v.to = now
		if v.leased && !v.leasedAt.IsZero() {
			v.spans = append(v.spans, span{v.host, v.leasedAt, now})
		}
	}
	for i := range out {
		v := &out[i]
		for _, t := range selects {
			if t.After(v.from) && !t.After(v.to) && v.selected.IsZero() {
				v.selected = t
			}
		}
	}
	return out
}

func (s *State) stationKind(workflow, station string) string {
	flow, ok := s.Policy.Workflow(workflow)
	if !ok {
		return ""
	}
	st, ok := flow.Stations[station]
	if !ok {
		return ""
	}
	if st.Performed() {
		return StationPerformer
	}
	if s.Policy != nil {
		for _, g := range st.Gates {
			if k := s.Policy.Gates[g].Kind; k == "judge" || k == "approval" {
				return StationReview
			}
		}
	}
	if len(st.Gates) > 0 {
		return StationGate
	}
	return ""
}

func (s *State) split(it *Item, v flowVisit) visitSplit {
	kind := s.stationKind(it.Workflow, v.station)
	switch {
	case kind != "":
	case v.claimed:
		kind = StationPerformer
	case v.reviewed:
		kind = StationReview
	case v.checked:
		kind = StationGate
	default:
		kind = StationWait
	}
	dwell := v.dwell()
	switch kind {
	case StationPerformer:
		wait := v.slotWait()
		return visitSplit{kind, wait, dwell - wait}
	case StationGate, StationReview:
		work := min(time.Duration(v.gateMS)*time.Millisecond, dwell)
		return visitSplit{kind, dwell - work, work}
	}
	return visitSplit{kind, dwell, 0}
}

func waitLabels(kind string) (string, string) {
	switch kind {
	case StationPerformer:
		return "waiting for a slot", "agent"
	case StationGate:
		return "waiting for the gate", "gate"
	case StationReview:
		return "waiting for review", "review"
	}
	return "waiting", "work"
}

func (s *State) startOf(workflow string) string {
	flow, _ := s.Policy.Workflow(workflow)
	return flow.Start
}

func (s *State) PhasesOf(from, to time.Time, window string) Phases {
	p := Phases{From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339), Window: window,
		Totals: map[string]float64{}, Stations: []PhaseStation{}, Slowest: []StoryPhases{}, Returns: []ReturnReason{}}
	in := func(t time.Time) bool { return !t.IsZero() && t.After(from) && !t.After(to) }
	byItem, selects := s.flowEvents()
	type key struct{ workflow, station string }
	waits, works := map[key][]float64{}, map[key][]float64{}
	kinds := map[key]string{}
	var stories []StoryPhases
	returns := map[[2]string]int{}
	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		it := s.Items[id]
		visits := s.foldVisits(it, byItem[id], selects[id], to)
		for _, v := range visits {
			if v.final || v.open || !in(v.to) {
				continue
			}
			sp := s.split(it, v)
			k := key{it.Workflow, v.station}
			if kinds[k] == "" || kinds[k] == StationWait {
				kinds[k] = sp.kind
			}
			waits[k] = append(waits[k], sp.wait.Seconds())
			works[k] = append(works[k], sp.work.Seconds())
		}
		if it.Kind != StoryKind {
			continue
		}
		s.returnReasons(it, byItem[id], in, returns)
		if sp, ok := s.storyPhases(it, visits); ok && in(mustTime(sp.Done)) {
			stories = append(stories, sp)
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(waits), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.workflow, b.workflow), cmp.Compare(a.station, b.station))
	}) {
		wl, kl := waitLabels(kinds[k])
		p.Stations = append(p.Stations, PhaseStation{Workflow: k.workflow, Station: k.station, Kind: kinds[k], Visits: len(waits[k]),
			WaitLabel: wl, WorkLabel: kl, Wait: spreadOf(waits[k]), Work: spreadOf(works[k])})
	}
	var leads, rounds []float64
	for _, sp := range stories {
		leads = append(leads, sp.LeadMinutes*60)
		rounds = append(rounds, float64(sp.Rounds))
		for ph, m := range sp.Phases {
			p.Totals[ph] = round1(p.Totals[ph] + m)
		}
	}
	p.Done, p.Lead = len(stories), spreadOf(leads)
	p.Rounds = CountSpread{Count: len(rounds)}
	if m, ok := median(rounds); ok {
		p.Rounds.Median, p.Rounds.P90 = m, p90(rounds)
	}
	sort.SliceStable(stories, func(i, j int) bool {
		if stories[i].LeadMinutes != stories[j].LeadMinutes {
			return stories[i].LeadMinutes > stories[j].LeadMinutes
		}
		return stories[i].ID < stories[j].ID
	})
	p.Slowest = append(p.Slowest, stories[:min(10, len(stories))]...)
	for k, n := range returns {
		p.Returns = append(p.Returns, ReturnReason{Gate: k[0], Finding: k[1], Count: n})
	}
	sort.Slice(p.Returns, func(i, j int) bool {
		a, b := p.Returns[i], p.Returns[j]
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Gate, b.Gate), cmp.Compare(a.Finding, b.Finding)) < 0
	})
	return p
}

func (s *State) storyPhases(it *Item, visits []flowVisit) (StoryPhases, bool) {
	if !it.Done || len(visits) == 0 || !visits[len(visits)-1].final {
		return StoryPhases{}, false
	}
	sp := StoryPhases{ID: it.ID, Title: it.Fields["title"], Done: visits[len(visits)-1].from.UTC().Format(time.RFC3339), Phases: map[string]float64{}}
	start := s.startOf(it.Workflow)
	var began time.Time
	add := func(phase string, d time.Duration) {
		if d > 0 {
			sp.Phases[phase] = round1(sp.Phases[phase] + d.Minutes())
		}
	}
	for _, v := range visits {
		if v.final || v.station == start && began.IsZero() {
			continue
		}
		if began.IsZero() {
			began = v.from
		}
		x := s.split(it, v)
		switch x.kind {
		case StationPerformer:
			sp.Rounds++
			add(PhaseSlotWait, x.wait)
			add(PhaseAgent, x.work)
		case StationGate:
			add(PhaseGateWait, x.wait)
			add(PhaseGate, x.work)
		case StationReview:
			add(PhaseReview, x.wait+x.work)
		default:
			if v.selected.IsZero() {
				add(PhaseWait, x.wait)
				continue
			}
			add(PhaseCandidateWait, v.selected.Sub(v.from))
			add(PhaseTrain, v.to.Sub(v.selected))
		}
	}
	if began.IsZero() {
		return StoryPhases{}, false
	}
	sp.LeadMinutes = round1(visits[len(visits)-1].from.Sub(began).Minutes())
	return sp, true
}

func (s *State) returnReasons(it *Item, events []Event, in func(time.Time) bool, into map[[2]string]int) {
	for _, e := range events {
		at, ok := eventTime(e.At)
		if e.Operation != OpReturn || !ok || !in(at) {
			continue
		}
		if k := s.stationKind(it.Workflow, e.Station); k != "" && k != StationPerformer {
			continue
		}
		var ev struct {
			Gate   json.RawMessage `json:"gate"`
			Cause  string          `json:"cause"`
			Failed []struct {
				Gate     string    `json:"gate"`
				Findings []Finding `json:"findings"`
			} `json:"failed"`
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			continue
		}
		seen := map[[2]string]bool{}
		count := func(gate, finding string) {
			k := [2]string{cmp.Or(gate, "?"), cmp.Or(finding, "-")}
			if !seen[k] {
				seen[k] = true
				into[k]++
			}
		}
		for _, f := range ev.Failed {
			if len(f.Findings) == 0 {
				count(f.Gate, "")
			}
			for _, x := range f.Findings {
				count(f.Gate, x.ID)
			}
		}
		if len(ev.Failed) == 0 {
			var gate string
			_ = json.Unmarshal(ev.Gate, &gate)
			count(cmp.Or(gate, ev.Cause), "")
		}
	}
}

func (s *State) flowLimitKeys() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, e := range s.bodies() {
		if e.Operation != OpFlowLimit {
			continue
		}
		var b FlowBreach
		if json.Unmarshal([]byte(e.Evidence), &b) != nil {
			continue
		}
		if out[e.Subject] == nil {
			out[e.Subject] = map[string]bool{}
		}
		out[e.Subject][b.Key] = true
	}
	return out
}

func (s *State) FlowBreaches(now time.Time) []FlowBreach {
	if s.Policy == nil || s.Policy.FlowLimits == nil {
		return nil
	}
	recorded := s.flowLimitKeys()
	byItem, selects := s.flowEvents()
	var out []FlowBreach
	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" {
			continue
		}
		for _, b := range s.itemBreaches(it, s.foldVisits(it, byItem[id], selects[id], now), now) {
			if !recorded[id][b.Key] {
				out = append(out, b)
			}
		}
	}
	return out
}

func (s *State) itemBreaches(it *Item, visits []flowVisit, now time.Time) []FlowBreach {
	l := s.Policy.FlowLimits
	var out []FlowBreach
	breach := func(b FlowBreach) {
		b.Item, b.Title = it.ID, it.Fields["title"]
		out = append(out, b)
	}
	start := s.startOf(it.Workflow)
	var began time.Time
	count := map[string]int{}
	for _, v := range visits {
		if v.final {
			continue
		}
		if began.IsZero() && v.station != start {
			began = v.from
		}
		count[v.station]++
	}
	if limit, _ := kernel.ParseWindow(l.LeadTime); limit > 0 && !began.IsZero() {
		if lead := now.Sub(began); lead > limit {
			breach(FlowBreach{Limit: LimitLeadTime, Measured: FormatAge(lead), Allowed: l.LeadTime, MeasuredSeconds: math.Round(lead.Seconds()), Key: LimitLeadTime})
		}
	}
	for _, station := range slices.Sorted(maps.Keys(l.Rounds)) {
		if n, limit := count[station], l.Rounds[station]; limit > 0 && n > limit {
			breach(FlowBreach{Limit: LimitRounds, Station: station, Measured: fmt.Sprintf("%d rounds", n), Allowed: fmt.Sprintf("%d rounds", limit),
				MeasuredRounds: n, Key: LimitRounds + ":" + station})
		}
	}
	if n := len(visits); n > 0 && visits[n-1].open {
		v := visits[n-1]
		if limit, _ := kernel.ParseWindow(l.Wait[v.station]); limit > 0 {
			if wait := s.split(it, v).wait; wait > limit {
				breach(FlowBreach{Limit: LimitWait, Station: v.station, Measured: FormatAge(wait), Allowed: l.Wait[v.station],
					MeasuredSeconds: math.Round(wait.Seconds()), Visit: v.seq, Key: fmt.Sprintf("%s:%s:%d", LimitWait, v.station, v.seq)})
			}
		}
	}
	return out
}

func (f *Factory) RecordFlowLimits(id string) ([]FlowBreach, error) {
	var wrote []FlowBreach
	err := f.update(func(s *State) error {
		wrote = nil
		it := s.Items[id]
		if it == nil || it.Kind != StoryKind || it.Finished() != "" {
			return errUnchanged
		}
		for _, b := range s.FlowBreaches(f.now()) {
			if b.Item != id {
				continue
			}
			s.record("satelle", OpFlowLimit, id, it.Station, mustJSON(b))
			b.At = s.Events[len(s.Events)-1].At
			wrote = append(wrote, b)
		}
		if len(wrote) == 0 {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

func (s *State) FlowLimitEvents() []FlowBreach {
	var out []FlowBreach
	for _, e := range s.bodies() {
		if e.Operation != OpFlowLimit {
			continue
		}
		it := s.Items[e.Subject]
		if it == nil || it.Finished() != "" {
			continue
		}
		var b FlowBreach
		if json.Unmarshal([]byte(e.Evidence), &b) != nil {
			continue
		}
		b.At = e.At
		out = append(out, b)
	}
	slices.Reverse(out)
	return out
}

func spreadOf(seconds []float64) Spread {
	sp := Spread{Count: len(seconds)}
	m, ok := median(seconds)
	if !ok {
		return sp
	}
	total := 0.0
	for _, x := range seconds {
		total += x
	}
	sp.MedianMinutes, sp.P90Minutes, sp.TotalMinutes = round1(m/60), round1(p90(seconds)/60), round1(total/60)
	return sp
}

func p90(xs []float64) float64 {
	ys := slices.Clone(xs)
	slices.Sort(ys)
	return ys[max(int(math.Ceil(0.9*float64(len(ys))))-1, 0)]
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }
