package factory

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	QueueStation      = "station"
	QueueGateResource = "gate resource"
	ConstraintHost    = "host"
	ConstraintNone    = "none"
	DefaultResource   = "default"
	InUseWindow       = 24 * time.Hour
)

type Queue struct {
	Kind           string  `json:"kind"`
	Workflow       string  `json:"workflow,omitempty"`
	Station        string  `json:"station,omitempty"`
	Resource       string  `json:"resource,omitempty"`
	Host           string  `json:"host"`
	RunsOn         string  `json:"runs_on,omitempty"`
	StationKind    string  `json:"station_kind,omitempty"`
	Waiting        int     `json:"waiting"`
	Longest        string  `json:"longest_wait,omitempty"`
	LongestSeconds float64 `json:"longest_wait_seconds"`
	Median         string  `json:"median_wait,omitempty"`
	MedianSeconds  float64 `json:"median_wait_seconds"`
	InUse          float64 `json:"in_use_last_day"`
	waits          []float64
	busy           float64
	capacity       int
}

func (q Queue) Name() string {
	if q.Kind == QueueGateResource {
		return "gate resource " + q.Resource
	}
	return fmt.Sprintf("station %s (%s)", q.Station, q.Workflow)
}

func (q Queue) WaitsOn(h HostLoad) bool {
	if q.Host != "" {
		return q.Host == h.Host
	}
	switch {
	case q.Kind == QueueGateResource:
		return true
	case q.StationKind == StationPerformer:
		return h.MaxParallel > 0
	case q.StationKind == StationGate || q.StationKind == StationReview:
		return q.RunsOn == h.Host || q.RunsOn == "" && h.Primary
	}
	return false
}

func HostName(host string) string {
	if host == "" {
		return "any host"
	}
	return host
}

type Constraint struct {
	Kind              string  `json:"kind"`
	Host              string  `json:"host,omitempty"`
	Resource          string  `json:"resource,omitempty"`
	Workflow          string  `json:"workflow,omitempty"`
	Station           string  `json:"station,omitempty"`
	Pressure          float64 `json:"pressure,omitempty"`
	PressureLimit     float64 `json:"pressure_limit,omitempty"`
	Waiting           int     `json:"waiting"`
	MedianWait        string  `json:"median_wait,omitempty"`
	MedianWaitSeconds float64 `json:"median_wait_seconds,omitempty"`
	InUse             float64 `json:"in_use_last_day,omitempty"`
	Why               string  `json:"why,omitempty"`
}

func (c Constraint) Line() string {
	switch c.Kind {
	case ConstraintNone:
		return "constraint: none (" + c.Why + ")"
	case ConstraintHost:
		return fmt.Sprintf("constraint: host %s %s pressure %.1f%% over its limit of %g%% while %d %s on it",
			c.Host, c.Resource, c.Pressure, c.PressureLimit, c.Waiting, waitsOf(c.Waiting))
	}
	q := Queue{Kind: c.Kind, Workflow: c.Workflow, Station: c.Station, Resource: c.Resource}
	return fmt.Sprintf("constraint: %s on %s: %d waiting, median wait %s, capacity in use %.0f%% of the last day",
		q.Name(), HostName(c.Host), c.Waiting, c.MedianWait, c.InUse*100)
}

func waitsOf(n int) string {
	if n == 1 {
		return "story waits"
	}
	return "stories wait"
}

type queueKey struct{ kind, workflow, station, resource, host string }

type gateRun struct {
	workflow, station, gate, host string
	from, to                      time.Time
}

func (s *State) gateResource(gate string) (string, int, bool) {
	if s.Policy == nil {
		return "", 0, false
	}
	g, ok := s.Policy.Gates[gate]
	if !ok || g.Kind != "check" || g.Builtin != "" {
		return "", 0, false
	}
	return cmp.Or(g.Resource, DefaultResource), g.Slots(), true
}

func (s *State) waitResource(w *CheckWait) (string, bool) {
	if w == nil || w.Cause != "queue" {
		return "", false
	}
	if w.Slots != nil {
		return cmp.Or(w.Slots.Resource, DefaultResource), true
	}
	resource, _, ok := s.gateResource(w.Gate)
	return resource, ok
}

func (s *State) liveDrivers(now time.Time) []*DriverReport {
	var out []*DriverReport
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		if r := s.Drivers[host]; r.live(now.UnixMilli()) {
			out = append(out, r)
		}
	}
	return out
}

func (s *State) performerSlots(host string, now time.Time) int {
	if host != "" {
		if r := s.Drivers[host]; r != nil {
			return max(r.MaxParallel, 1)
		}
		return 1
	}
	n := 0
	for _, r := range s.liveDrivers(now) {
		n += r.MaxParallel
	}
	return max(n, 1)
}

func reviewSlots(r *DriverReport) int { return cmp.Or(r.MaxReviewers, kernel.DefaultMaxReviewers) }

func (s *State) gateStationSlots(workflow, station string) int {
	slots := 1
	flow, ok := s.Policy.Workflow(workflow)
	if !ok {
		return slots
	}
	for _, g := range flow.Stations[station].Gates {
		if _, n, ok := s.gateResource(g); ok {
			slots = max(slots, n)
		}
	}
	return slots
}

func (s *State) primaryHost(now time.Time) string {
	if s.DriverLease.Live(now.UnixMilli()) {
		return s.DriverLease.Host
	}
	return ""
}

func (s *State) gateStationRunner(workflow, station, primary string, now time.Time) string {
	if s.Policy == nil {
		return primary
	}
	proc := kernel.Process{GateDeclarations: kernel.GateDeclarations{Gates: s.Policy.Gates},
		Repository: kernel.Repository{Driver: kernel.Driver{GateHosts: s.Policy.GateHosts}}}
	hosts, named := proc.StationGateHosts(s.Policy.Workflows[workflow].Stations[station])
	if !named {
		return primary
	}
	for _, h := range hosts {
		if r := s.Drivers[h]; r != nil && r.live(now.UnixMilli()) {
			return h
		}
	}
	return primary
}

func (s *State) stationCapacity(q Queue, now time.Time) int {
	switch q.StationKind {
	case StationPerformer:
		return s.performerSlots(q.Host, now)
	case StationReview:
		host := cmp.Or(q.Host, q.RunsOn)
		if r := s.Drivers[host]; host != "" && r != nil {
			return max(reviewSlots(r), 1)
		}
		return kernel.DefaultMaxReviewers
	case StationGate:
		return s.gateStationSlots(q.Workflow, q.Station)
	}
	return 1
}

func overlap(from, to, wFrom, wTo time.Time) time.Duration {
	if to.After(wTo) {
		to = wTo
	}
	if from.Before(wFrom) {
		from = wFrom
	}
	return max(to.Sub(from), 0)
}

func (s *State) Queues(now time.Time) []Queue {
	from := now.Add(-InUseWindow)
	at := map[queueKey]*Queue{}
	get := func(k queueKey) *Queue {
		q := at[k]
		if q == nil {
			q = &Queue{Kind: k.kind, Workflow: k.workflow, Station: k.station, Resource: k.resource, Host: k.host}
			at[k] = q
		}
		return q
	}
	byItem, selects := s.flowEvents()
	queueHost := map[string]string{}
	var runs []gateRun
	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		it := s.Items[id]
		for _, e := range byItem[id] {
			if e.Operation != OpGateResult {
				continue
			}
			var r CheckResult
			end, ok := eventTime(e.At)
			if !ok || json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			if r.Cause == "queue" {
				queueHost[id] = e.Host
				continue
			}
			runs = append(runs, gateRun{workflow: it.Workflow, station: e.Station, gate: r.Gate, host: e.Host,
				from: end.Add(-time.Duration(r.MS) * time.Millisecond), to: end})
		}
		visits := s.foldVisits(it, byItem[id], selects[id], now)
		for _, v := range visits {
			kind := s.split(it, v).kind
			if kind != StationPerformer {
				continue
			}
			for _, sp := range v.spans {
				d := overlap(sp.from, sp.to, from, now).Seconds()
				if d <= 0 {
					continue
				}
				if sp.host != "" {
					get(queueKey{QueueStation, it.Workflow, v.station, "", sp.host}).busy += d
				}
				get(queueKey{QueueStation, it.Workflow, v.station, "", ""}).busy += d
			}
		}
		if it.Kind != StoryKind || it.Finished() != "" || it.Hold != nil || len(visits) == 0 {
			continue
		}
		v := visits[len(visits)-1]
		if !v.open || v.final {
			continue
		}
		if resource, ok := s.waitResource(it.CheckWait); ok {
			w := it.CheckWait
			q := get(queueKey{QueueGateResource, "", "", resource, queueHost[id]})
			q.waits = append(q.waits, max(now.Sub(w.Since), 0).Seconds())
			if w.Slots != nil && w.Slots.Capacity > 0 {
				q.capacity = w.Slots.Capacity
			}
			continue
		}
		sp := s.split(it, v)
		var wait time.Duration
		switch sp.kind {
		case StationPerformer:
			if v.leased {
				continue
			}
			switch {
			case !v.idleFrom.IsZero():
				wait = now.Sub(v.idleFrom)
			case !v.presented.IsZero():
				wait = now.Sub(v.presented)
			default:
				wait = now.Sub(v.from)
			}
		default:
			wait = sp.wait
		}
		q := get(queueKey{QueueStation, it.Workflow, v.station, "", ""})
		q.StationKind = sp.kind
		q.waits = append(q.waits, max(wait, 0).Seconds())
	}
	for _, r := range runs {
		d := overlap(r.from, r.to, from, now).Seconds()
		if d <= 0 {
			continue
		}
		if resource, slots, ok := s.gateResource(r.gate); ok {
			q := get(queueKey{QueueGateResource, "", "", resource, r.host})
			q.busy += d
			q.capacity = max(q.capacity, slots)
		}
		if s.stationKind(r.workflow, r.station) == StationPerformer {
			continue
		}
		if r.host != "" {
			get(queueKey{QueueStation, r.workflow, r.station, "", r.host}).busy += d
		}
		get(queueKey{QueueStation, r.workflow, r.station, "", ""}).busy += d
	}
	primary := s.primaryHost(now)
	var out []Queue
	for _, k := range slices.SortedFunc(maps.Keys(at), func(a, b queueKey) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.workflow, b.workflow), cmp.Compare(a.station, b.station),
			cmp.Compare(a.resource, b.resource), cmp.Compare(a.host, b.host))
	}) {
		q := at[k]
		if len(q.waits) == 0 && q.busy <= 0 {
			continue
		}
		capacity := max(q.capacity, 1)
		if q.Kind == QueueStation {
			q.StationKind = cmp.Or(s.stationKind(q.Workflow, q.Station), q.StationKind)
			if q.Host == "" {
				switch q.StationKind {
				case StationReview:
					q.RunsOn = primary
				case StationGate:
					q.RunsOn = s.gateStationRunner(q.Workflow, q.Station, primary, now)
				}
			}
			capacity = s.stationCapacity(*q, now)
		}
		q.InUse = round2(min(q.busy/(InUseWindow.Seconds()*float64(capacity)), 1))
		q.Waiting = len(q.waits)
		if m, ok := median(q.waits); ok {
			q.LongestSeconds = round2(slices.Max(q.waits))
			q.MedianSeconds = round2(m)
			q.Longest = FormatAge(time.Duration(q.LongestSeconds * float64(time.Second)))
			q.Median = FormatAge(time.Duration(q.MedianSeconds * float64(time.Second)))
		}
		out = append(out, *q)
	}
	return out
}

func ConstraintOf(queues []Queue, hosts []HostLoad) Constraint {
	total := 0
	for _, q := range queues {
		total += q.Waiting
	}
	if total == 0 {
		return Constraint{Kind: ConstraintNone, Why: "no work waits"}
	}
	var best *Constraint
	for _, h := range hosts {
		p, over := h.OverLimit()
		if !over {
			continue
		}
		waiting := 0
		for _, q := range queues {
			if q.WaitsOn(h) {
				waiting += q.Waiting
			}
		}
		if waiting == 0 {
			continue
		}
		c := Constraint{Kind: ConstraintHost, Host: h.Host, Resource: p.Resource, Pressure: p.Avg60, PressureLimit: p.Limit, Waiting: waiting}
		if best == nil || c.Pressure-c.PressureLimit > best.Pressure-best.PressureLimit {
			best = &c
		}
	}
	if best != nil {
		return *best
	}
	var top *Queue
	for i := range queues {
		q := &queues[i]
		if q.Waiting == 0 || q.InUse <= 0 && q.busy <= 0 {
			continue
		}
		if top == nil || q.MedianSeconds > top.MedianSeconds || q.MedianSeconds == top.MedianSeconds && q.Waiting > top.Waiting {
			top = q
		}
	}
	if top == nil {
		return Constraint{Kind: ConstraintNone, Waiting: total,
			Why: fmt.Sprintf("%d waiting, none of it on a station or gate resource whose capacity was in use in the last day", total)}
	}
	return Constraint{Kind: top.Kind, Host: cmp.Or(top.Host, top.RunsOn), Resource: top.Resource, Workflow: top.Workflow, Station: top.Station,
		Waiting: top.Waiting, MedianWait: top.Median, MedianWaitSeconds: top.MedianSeconds, InUse: top.InUse}
}

type StationSplit struct {
	Station     string  `json:"station"`
	Kind        string  `json:"kind"`
	Visits      int     `json:"visits"`
	WaitLabel   string  `json:"wait_label"`
	WorkLabel   string  `json:"work_label"`
	Waited      string  `json:"waited"`
	WaitSeconds float64 `json:"wait_seconds"`
	Worked      string  `json:"worked"`
	WorkSeconds float64 `json:"work_seconds"`
}

func (t StationSplit) Line() string {
	visits := "visit"
	if t.Visits != 1 {
		visits = "visits"
	}
	return fmt.Sprintf("%s: waited %s (%s), worked %s (%s), %d %s", t.Station, t.Waited, t.WaitLabel, t.Worked, t.WorkLabel, t.Visits, visits)
}

func (s *State) StationSplits(id string, now time.Time) []StationSplit {
	it := s.Items[id]
	if it == nil || it.Workflow == "" {
		return nil
	}
	byItem, selects := s.flowEvents()
	var out []StationSplit
	index := map[string]int{}
	for _, v := range s.foldVisits(it, byItem[id], selects[id], now) {
		if v.final {
			continue
		}
		sp := s.split(it, v)
		i, ok := index[v.station]
		if !ok {
			wl, kl := waitLabels(sp.kind)
			i = len(out)
			index[v.station] = i
			out = append(out, StationSplit{Station: v.station, Kind: sp.kind, WaitLabel: wl, WorkLabel: kl})
		}
		t := &out[i]
		t.Visits++
		t.WaitSeconds += sp.wait.Seconds()
		t.WorkSeconds += sp.work.Seconds()
	}
	for i := range out {
		t := &out[i]
		t.WaitSeconds, t.WorkSeconds = round2(t.WaitSeconds), round2(t.WorkSeconds)
		t.Waited = FormatAge(time.Duration(t.WaitSeconds * float64(time.Second)))
		t.Worked = FormatAge(time.Duration(t.WorkSeconds * float64(time.Second)))
	}
	return out
}

func claimHost(e Event) string {
	var c struct {
		Host string `json:"host"`
	}
	if json.Unmarshal([]byte(e.Evidence), &c) == nil && c.Host != "" {
		return c.Host
	}
	return e.Host
}
