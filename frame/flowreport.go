package frame

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type StationFlow struct {
	Workflow           string              `json:"workflow"`
	Station            string              `json:"station"`
	Waiting            int                 `json:"waiting"`
	OldestWait         *factory.Aged       `json:"oldest_wait,omitempty"`
	Visits             int                 `json:"visits"`
	MedianDwell        string              `json:"median_dwell,omitempty"`
	MedianDwellSeconds float64             `json:"median_dwell_seconds,omitempty"`
	Returns            []factory.GateCount `json:"returns,omitempty"`
}

type SincePoint struct {
	Point  string         `json:"point"`
	Ref    string         `json:"ref"`
	Before factory.Period `json:"before"`
	After  factory.Period `json:"after"`
}

type FlowReport struct {
	Factory  string             `json:"factory"`
	At       string             `json:"at"`
	Window   string             `json:"window"`
	Open     factory.OpenWork   `json:"open"`
	Velocity factory.Period     `json:"velocity"`
	Stations []StationFlow      `json:"stations"`
	Slots    []factory.SlotFlow `json:"slots"`
	Since    *SincePoint        `json:"since,omitempty"`
	Phases   *factory.Phases    `json:"phases,omitempty"`
}

func FlowReportOf(s *factory.State, now time.Time, since string) (FlowReport, error) {
	window, text := s.FlowWindow()
	from := time.Time{}
	if window > 0 {
		from = now.Add(-window)
	} else {
		text = "all time (no [flow] window)"
	}
	r := FlowReport{Factory: s.Config.Name, At: now.UTC().Format(time.RFC3339), Window: text, Open: s.OpenWork(now),
		Velocity: s.Period(from, now), Stations: []StationFlow{}, Slots: s.SlotWaiters(now)}
	if s.Policy != nil {
		r.Factory = cmp.Or(s.Policy.Name, r.Factory)
	}
	if r.Slots == nil {
		r.Slots = []factory.SlotFlow{}
	}
	periods := map[[2]string]factory.StationPeriod{}
	var order [][2]string
	for _, sp := range r.Velocity.Stations {
		k := [2]string{sp.Workflow, sp.Station}
		periods[k] = sp
		order = append(order, k)
	}
	rows := map[[2]string]*StationFlow{}
	for _, sn := range s.StationsNow(now) {
		k := [2]string{sn.Workflow, sn.Station}
		rows[k] = &StationFlow{Workflow: sn.Workflow, Station: sn.Station, Waiting: sn.Waiting, OldestWait: sn.OldestWait}
		if _, ok := periods[k]; !ok {
			order = append(order, k)
		}
	}
	for _, k := range sortedKeys(order) {
		row := rows[k]
		if row == nil {
			row = &StationFlow{Workflow: k[0], Station: k[1]}
		}
		if sp, ok := periods[k]; ok {
			row.Visits, row.MedianDwell, row.MedianDwellSeconds, row.Returns = sp.Visits, sp.MedianDwell, sp.MedianDwellSeconds, sp.Returns
		}
		r.Stations = append(r.Stations, *row)
	}
	r.Velocity.Stations = nil
	if since == "" {
		return r, nil
	}
	point, err := s.PointInTime(since)
	if err != nil {
		return FlowReport{}, err
	}
	before := time.Time{}
	if window > 0 {
		before = point.Add(-window)
	}
	r.Since = &SincePoint{Point: point.UTC().Format(time.RFC3339), Ref: since, Before: s.Period(before, point), After: s.Period(point, now)}
	return r, nil
}

func sortedKeys(keys [][2]string) [][2]string {
	seen := map[[2]string]bool{}
	var out [][2]string
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j][0] < out[j-1][0] || out[j][0] == out[j-1][0] && out[j][1] < out[j-1][1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (r FlowReport) Lines() []string {
	out := []string{fmt.Sprintf("flow of %s at %s, over %s", r.Factory, r.At, r.Window)}
	limit := "no limit"
	if r.Open.Limit > 0 {
		limit = fmt.Sprintf("limit %d", r.Open.Limit)
	}
	out = append(out, fmt.Sprintf("not started %d (%s): %d active, %d in backlog; oldest in progress %s; oldest in backlog %s",
		r.Open.Open, limit, r.Open.Active, r.Open.Backlog, oldestOf(r.Open.OldestActive), oldestOf(r.Open.OldestBacklog)))
	out = append(out, periodLine("velocity", r.Velocity))
	out = append(out, "stations (waiting now, oldest wait; median dwell and visits over the window; returns to rework by causing gate):")
	for _, st := range r.Stations {
		line := fmt.Sprintf("  %s/%s: %d waiting", st.Workflow, st.Station, st.Waiting)
		if st.OldestWait != nil {
			line += fmt.Sprintf(", oldest %s %s", st.OldestWait.ID, st.OldestWait.Age)
		}
		if st.Visits > 0 {
			line += fmt.Sprintf("; median dwell %s over %d visits", st.MedianDwell, st.Visits)
		}
		if len(st.Returns) > 0 {
			line += "; returns " + gateCounts(st.Returns)
		}
		out = append(out, line)
	}
	out = append(out, "host slots:")
	if len(r.Slots) == 0 {
		out = append(out, "  no item waits for a slot")
	}
	for _, sl := range r.Slots {
		out = append(out, "  "+cmp.Or(sl.Resource, "the default slot")+":")
		if len(sl.Holders) == 0 {
			out = append(out, "    held by: unknown on this host")
		}
		for _, h := range sl.Holders {
			out = append(out, "    held by "+holderOf(h))
		}
		for _, w := range sl.Waiters {
			gate := ""
			if w.Gate != "" {
				gate = " gate " + w.Gate
			}
			out = append(out, fmt.Sprintf("    waiting %s at %s%s for %s", w.Item, w.Station, gate, w.Waited))
		}
	}
	if r.Phases != nil {
		out = append(out, PhaseLines(*r.Phases)...)
	}
	if p := r.Since; p != nil {
		out = append(out, fmt.Sprintf("since %s (%s):", p.Ref, p.Point))
		out = append(out, periodLine("  before", p.Before), periodLine("  after", p.After))
		out = append(out, sinceStations(p.Before.Stations, p.After.Stations)...)
	}
	return out
}

func periodLine(label string, p factory.Period) string {
	return fmt.Sprintf("%s: %.2f done/day (%d), %.2f raised/day (%d), median raise to done %s, median rework %.1f, returns %s",
		label, p.DonePerDay, p.Done, p.RaisedPerDay, p.Raised, cmp.Or(p.MedianToDone, "-"), p.MedianReworkRounds, cmp.Or(gateCounts(p.ReturnsByCausingGate), "none"))
}

func sinceStations(before, after []factory.StationPeriod) []string {
	type pair struct{ before, after *factory.StationPeriod }
	at := map[[2]string]*pair{}
	var keys [][2]string
	for i := range before {
		k := [2]string{before[i].Workflow, before[i].Station}
		at[k] = &pair{before: &before[i]}
		keys = append(keys, k)
	}
	for i := range after {
		k := [2]string{after[i].Workflow, after[i].Station}
		if at[k] == nil {
			at[k] = &pair{}
			keys = append(keys, k)
		}
		at[k].after = &after[i]
	}
	var out []string
	for _, k := range sortedKeys(keys) {
		p := at[k]
		out = append(out, fmt.Sprintf("  %s/%s: dwell %s -> %s, returns %s -> %s", k[0], k[1],
			dwellOf(p.before), dwellOf(p.after), returnsOf(p.before), returnsOf(p.after)))
	}
	return out
}

func dwellOf(sp *factory.StationPeriod) string {
	if sp == nil || sp.MedianDwell == "" {
		return "-"
	}
	return sp.MedianDwell
}

func returnsOf(sp *factory.StationPeriod) string {
	if sp == nil {
		return "none"
	}
	return cmp.Or(gateCounts(sp.Returns), "none")
}

func gateCounts(gs []factory.GateCount) string {
	var parts []string
	for _, g := range gs {
		parts = append(parts, fmt.Sprintf("%s %d", g.Gate, g.Count))
	}
	return strings.Join(parts, ", ")
}

func oldestOf(a *factory.Aged) string {
	if a == nil {
		return "none"
	}
	return fmt.Sprintf("%s %s", a.ID, a.Age)
}

func holderOf(h factory.SlotHolder) string {
	who := h.Key
	switch {
	case who != "":
	case h.PID > 0:
		who = fmt.Sprintf("an unkeyed holder (pid %d)", h.PID)
	default:
		who = "an unrecorded holder"
	}
	if h.Class != "" {
		who += " (" + h.Class + " class)"
	}
	if h.Held == "" {
		return who + " for an unknown time"
	}
	return who + " for " + h.Held
}
