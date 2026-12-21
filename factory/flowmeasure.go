package factory

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	WhereBacklog    = "backlog"
	WhereInProgress = "in progress"
	InboxStation    = "(inbox)"
)

type Aged struct {
	ID      string  `json:"id"`
	Title   string  `json:"title,omitempty"`
	Station string  `json:"station,omitempty"`
	Since   string  `json:"since"`
	Age     string  `json:"age"`
	Seconds float64 `json:"seconds"`
}

type StaleItem struct {
	Aged
	Where    string `json:"where"`
	Recovery string `json:"recovery"`
}

type GateCount struct {
	Gate  string `json:"gate"`
	Count int    `json:"count"`
}

type StationPeriod struct {
	Workflow           string      `json:"workflow"`
	Station            string      `json:"station"`
	Visits             int         `json:"visits"`
	MedianDwell        string      `json:"median_dwell,omitempty"`
	MedianDwellSeconds float64     `json:"median_dwell_seconds,omitempty"`
	Returns            []GateCount `json:"returns,omitempty"`
}

type Complexity struct {
	ID           string   `json:"id"`
	Title        string   `json:"title,omitempty"`
	Done         string   `json:"done"`
	ReworkRounds int      `json:"rework_rounds"`
	Revisited    []string `json:"revisited"`
	Base         string   `json:"base,omitempty"`
	Revision     string   `json:"revision,omitempty"`
	Files        *int     `json:"files,omitempty"`
	Lines        *int     `json:"lines,omitempty"`
}

type Period struct {
	From                 string          `json:"from"`
	To                   string          `json:"to"`
	Days                 float64         `json:"days"`
	Raised               int             `json:"raised"`
	Done                 int             `json:"done"`
	RaisedPerDay         float64         `json:"raised_per_day"`
	DonePerDay           float64         `json:"done_per_day"`
	MedianToDone         string          `json:"median_raise_to_done,omitempty"`
	MedianToDoneSeconds  float64         `json:"median_raise_to_done_seconds,omitempty"`
	Stations             []StationPeriod `json:"stations,omitempty"`
	Complexity           []Complexity    `json:"complexity,omitempty"`
	MedianReworkRounds   float64         `json:"median_rework_rounds"`
	StoriesWithRevisits  int             `json:"stories_with_revisits"`
	ReturnsByCausingGate []GateCount     `json:"returns_by_gate,omitempty"`
}

type OpenWork struct {
	Open          int   `json:"open"`
	Limit         int   `json:"limit,omitempty"`
	Active        int   `json:"active"`
	Backlog       int   `json:"backlog"`
	OldestActive  *Aged `json:"oldest_in_progress,omitempty"`
	OldestBacklog *Aged `json:"oldest_in_backlog,omitempty"`
}

type StationNow struct {
	Workflow   string `json:"workflow"`
	Station    string `json:"station"`
	Waiting    int    `json:"waiting"`
	OldestWait *Aged  `json:"oldest_wait,omitempty"`
}

type SlotWaiter struct {
	Item    string  `json:"item"`
	Station string  `json:"station"`
	Gate    string  `json:"gate,omitempty"`
	Since   string  `json:"since"`
	Waited  string  `json:"waited"`
	Seconds float64 `json:"seconds"`
}

type SlotHolder struct {
	Key   string `json:"key,omitempty"`
	Class string `json:"class,omitempty"`
	PID   int    `json:"pid,omitempty"`
	Since string `json:"since,omitempty"`
	Held  string `json:"held,omitempty"`
}

type SlotFlow struct {
	Resource string       `json:"resource"`
	Holders  []SlotHolder `json:"holders"`
	Waiters  []SlotWaiter `json:"waiters"`
}

func FormatAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func aged(it *Item, since, now time.Time) *Aged {
	d := now.Sub(since)
	return &Aged{ID: it.ID, Title: it.Fields["title"], Station: it.Station, Since: since.UTC().Format(time.RFC3339),
		Age: FormatAge(d), Seconds: d.Seconds()}
}

func (s *State) FlowWindow() (time.Duration, string) {
	if s.Policy == nil || s.Policy.FlowWindow == "" {
		return 0, ""
	}
	d, err := kernel.ParseWindow(s.Policy.FlowWindow)
	if err != nil || d <= 0 {
		return 0, ""
	}
	return d, s.Policy.FlowWindow
}

func (s *State) StaleAgeLimit() (time.Duration, string) {
	if s.Policy == nil || s.Policy.StaleAge == "" {
		return 0, ""
	}
	d, err := kernel.ParseWindow(s.Policy.StaleAge)
	if err != nil || d <= 0 {
		return 0, ""
	}
	return d, s.Policy.StaleAge
}

type storyTimes struct {
	raised, started, done time.Time
}

func (s *State) storyTimes() map[string]*storyTimes {
	out := map[string]*storyTimes{}
	for _, r := range s.IndexByOperation("story.new", OpAdvance, OpStoryClose, OpStoryDone) {
		it := s.Items[r.Item]
		if it == nil || it.Kind != StoryKind {
			continue
		}
		at, ok := eventTime(r.At)
		if !ok {
			continue
		}
		t := out[r.Item]
		if t == nil {
			t = &storyTimes{}
			out[r.Item] = t
		}
		switch r.Operation {
		case "story.new":
			t.raised = at
		case OpAdvance:
			if t.started.IsZero() {
				t.started = at
			}
			if it.Done {
				t.done = at
			}
		case OpStoryClose, OpStoryDone:
			if it.Done {
				t.done = at
			}
		}
	}
	return out
}

func (s *State) inBacklog(it *Item) bool {
	if it.InInbox() {
		return true
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	return ok && it.Station == flow.Start
}

func (s *State) OpenWork(now time.Time) OpenWork {
	w := OpenWork{Open: s.UnstartedStories(), Limit: s.OpenLimitAt(now).Limit}
	times := s.storyTimes()
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" {
			continue
		}
		since, backlog := s.openSince(it, times[id])
		if since.IsZero() {
			continue
		}
		oldest := &w.OldestActive
		if backlog {
			w.Backlog++
			oldest = &w.OldestBacklog
		} else {
			w.Active++
		}
		if *oldest == nil || since.Before(mustTime((*oldest).Since)) || since.Equal(mustTime((*oldest).Since)) && id < (*oldest).ID {
			*oldest = aged(it, since, now)
		}
	}
	return w
}

func (s *State) openSince(it *Item, t *storyTimes) (time.Time, bool) {
	if t == nil {
		return time.Time{}, s.inBacklog(it)
	}
	if s.inBacklog(it) || t.started.IsZero() {
		return t.raised, s.inBacklog(it)
	}
	return t.started, false
}

func mustTime(at string) time.Time {
	t, _ := time.Parse(time.RFC3339, at)
	return t
}

func (s *State) Stale(now time.Time) []StaleItem {
	limit, _ := s.StaleAgeLimit()
	if limit <= 0 {
		return nil
	}
	times := s.storyTimes()
	var out []StaleItem
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" {
			continue
		}
		since, backlog := s.openSince(it, times[id])
		if since.IsZero() || now.Sub(since) <= limit {
			continue
		}
		x := StaleItem{Aged: *aged(it, since, now), Where: WhereInProgress,
			Recovery: fmt.Sprintf("resume it (satelle resume %s --why REASON) or recover its session (satelle open %s)", id, id)}
		if backlog {
			x.Where = WhereBacklog
			x.Recovery = fmt.Sprintf("cancel it (satelle story cancel %s) or park it in backlog (satelle park %s)", id, id)
		}
		out = append(out, x)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seconds > out[j].Seconds })
	return out
}

func (s *State) Period(from, to time.Time) Period {
	times := s.storyTimes()
	if from.IsZero() {
		for _, t := range times {
			if !t.raised.IsZero() && (from.IsZero() || t.raised.Before(from)) {
				from = t.raised.Add(-time.Nanosecond)
			}
		}
		if from.IsZero() {
			from = to
		}
	}
	p := Period{From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339), Days: to.Sub(from).Hours() / 24}
	in := func(t time.Time) bool { return !t.IsZero() && t.After(from) && !t.After(to) }
	var toDone []float64
	var doneIDs []string
	for _, id := range slices.Sorted(maps.Keys(times)) {
		t := times[id]
		if in(t.raised) {
			p.Raised++
		}
		if in(t.done) {
			p.Done++
			doneIDs = append(doneIDs, id)
			if !t.raised.IsZero() {
				toDone = append(toDone, t.done.Sub(t.raised).Seconds())
			}
		}
	}
	if p.Days > 0 {
		p.RaisedPerDay, p.DonePerDay = round2(float64(p.Raised)/p.Days), round2(float64(p.Done)/p.Days)
	}
	if m, ok := median(toDone); ok {
		p.MedianToDoneSeconds, p.MedianToDone = m, FormatAge(time.Duration(m*float64(time.Second)))
	}
	p.Stations, p.ReturnsByCausingGate = s.stationPeriods(from, to, in)
	var rework []float64
	sort.SliceStable(doneIDs, func(i, j int) bool { return times[doneIDs[i]].done.Before(times[doneIDs[j]].done) })
	for _, id := range doneIDs {
		c, ok := s.complexity(s.Items[id], times[id].done)
		if !ok {
			continue
		}
		rework = append(rework, float64(c.ReworkRounds))
		if len(c.Revisited) > 0 {
			p.StoriesWithRevisits++
		}
		p.Complexity = append(p.Complexity, c)
	}
	if m, ok := median(rework); ok {
		p.MedianReworkRounds = m
	}
	return p
}

func (s *State) complexity(it *Item, done time.Time) (Complexity, bool) {
	if it.Stubbed() {
		return Complexity{}, false
	}
	c := Complexity{ID: it.ID, Title: it.Fields["title"], Done: done.UTC().Format(time.RFC3339), Revisited: []string{}}
	visits := map[string]int{}
	events := s.ItemEvents(it.ID)
	for _, e := range events {
		switch e.Operation {
		case OpReturn:
			c.ReworkRounds++
		case OpPresent:
			var ev struct{ Revision, Base string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Revision != "" {
				c.Revision, c.Base = ev.Revision, cmp.Or(ev.Base, c.Base)
			}
		}
	}
	for _, v := range stationVisits(events, done, s.terminalOf(it.Workflow)) {
		visits[v.Station]++
	}
	for _, name := range slices.Sorted(maps.Keys(visits)) {
		if visits[name] > 1 {
			c.Revisited = append(c.Revisited, name)
		}
	}
	return c, true
}

func (s *State) stationPeriods(from, to time.Time, in func(time.Time) bool) ([]StationPeriod, []GateCount) {
	type key struct{ workflow, station string }
	dwell := map[key][]float64{}
	returns := map[key]map[string]int{}
	total := map[string]int{}
	byItem := map[string][]Event{}
	for _, e := range s.bodies() {
		if it := s.Items[e.Subject]; it != nil && it.Kind == StoryKind {
			byItem[e.Subject] = append(byItem[e.Subject], e)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		it := s.Items[id]
		for _, v := range stationVisits(byItem[id], to, s.terminalOf(it.Workflow)) {
			if v.Final || v.Open || !in(v.To) {
				continue
			}
			k := key{it.Workflow, v.Station}
			dwell[k] = append(dwell[k], v.To.Sub(v.From).Seconds())
		}
		for _, e := range byItem[id] {
			at, ok := eventTime(e.At)
			if e.Operation != OpReturn || !ok || !in(at) {
				continue
			}
			var ev struct {
				From string          `json:"from"`
				Gate json.RawMessage `json:"gate"`
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
				continue
			}
			var named string
			_ = json.Unmarshal(ev.Gate, &named)
			gate := cmp.Or(named, "?")
			k := key{it.Workflow, cmp.Or(ev.From, "?")}
			if returns[k] == nil {
				returns[k] = map[string]int{}
			}
			returns[k][gate]++
			total[gate]++
		}
	}
	keys := map[key]bool{}
	for k := range dwell {
		keys[k] = true
	}
	for k := range returns {
		keys[k] = true
	}
	ordered := slices.SortedFunc(maps.Keys(keys), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.workflow, b.workflow), cmp.Compare(a.station, b.station))
	})
	var out []StationPeriod
	for _, k := range ordered {
		sp := StationPeriod{Workflow: k.workflow, Station: k.station, Visits: len(dwell[k])}
		if m, ok := median(dwell[k]); ok {
			sp.MedianDwellSeconds, sp.MedianDwell = m, FormatAge(time.Duration(m*float64(time.Second)))
		}
		sp.Returns = gateCounts(returns[k])
		out = append(out, sp)
	}
	return out, gateCounts(total)
}

func gateCounts(m map[string]int) []GateCount {
	var out []GateCount
	for _, g := range slices.Sorted(maps.Keys(m)) {
		out = append(out, GateCount{Gate: g, Count: m[g]})
	}
	return out
}

func (s *State) StationsNow(now time.Time) []StationNow {
	type key struct{ workflow, station string }
	at := map[key]*StationNow{}
	entered := map[string]time.Time{}
	for _, r := range s.IndexByOperation("story.new", "item.place", OpAdvance, OpReturn) {
		if t, ok := eventTime(r.At); ok {
			entered[r.Item] = t
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" {
			continue
		}
		k := key{it.Workflow, it.Station}
		if it.Station == "" {
			if !it.InInbox() {
				continue
			}
			k.station = InboxStation
		}
		x := at[k]
		if x == nil {
			x = &StationNow{Workflow: k.workflow, Station: k.station}
			at[k] = x
		}
		x.Waiting++
		since, ok := entered[id]
		if !ok {
			continue
		}
		if x.OldestWait == nil || since.Before(mustTime(x.OldestWait.Since)) {
			x.OldestWait = aged(it, since, now)
		}
	}
	var out []StationNow
	for _, k := range slices.SortedFunc(maps.Keys(at), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.workflow, b.workflow), cmp.Compare(a.station, b.station))
	}) {
		out = append(out, *at[k])
	}
	return out
}

func (s *State) SlotWaiters(now time.Time) []SlotFlow {
	by := map[string]*SlotFlow{}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		w := it.CheckWait
		if w == nil || w.Cause != "queue" || it.Done || it.Cancelled {
			continue
		}
		resource := ""
		if w.Slots != nil {
			resource = w.Slots.Resource
		}
		x := by[resource]
		if x == nil {
			x = &SlotFlow{Resource: resource, Holders: []SlotHolder{}, Waiters: []SlotWaiter{}}
			by[resource] = x
		}
		d := now.Sub(w.Since)
		x.Waiters = append(x.Waiters, SlotWaiter{Item: id, Station: it.Station, Gate: w.Gate,
			Since: w.Since.UTC().Format(time.RFC3339), Waited: FormatAge(d), Seconds: d.Seconds()})
	}
	var out []SlotFlow
	for _, r := range slices.Sorted(maps.Keys(by)) {
		x := by[r]
		sort.SliceStable(x.Waiters, func(i, j int) bool { return x.Waiters[i].Seconds > x.Waiters[j].Seconds })
		out = append(out, *x)
	}
	return out
}

func (s *State) PointInTime(ref string) (time.Time, error) {
	ref = strings.TrimSpace(ref)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, ref); err == nil {
			return t, nil
		}
	}
	if len(ref) >= 7 {
		for _, r := range s.IndexByOperation("policy.apply") {
			if strings.HasPrefix(r.Item, ref) {
				if t, ok := eventTime(r.At); ok {
					return t, nil
				}
			}
		}
	}
	return time.Time{}, fmt.Errorf("%q is neither a time (2026-12-17 or RFC 3339) nor an applied policy revision", ref)
}

func median(xs []float64) (float64, bool) {
	if len(xs) == 0 {
		return 0, false
	}
	ys := slices.Clone(xs)
	slices.Sort(ys)
	n := len(ys)
	if n%2 == 1 {
		return ys[n/2], true
	}
	return (ys[n/2-1] + ys[n/2]) / 2, true
}

func round2(x float64) float64 {
	return float64(int64(x*100+0.5)) / 100
}
