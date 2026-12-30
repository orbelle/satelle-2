package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

const OpOrdered = "line.ordered"

const (
	RoomFree  = "room"
	RoomAbove = "above"
	RoomFull  = "full"
)

var roomWords = map[Verdict][]string{Passed: {"", RoomFree, RoomAbove}, Failed: {"", RoomFull}}

type ordered struct{ Items []string }

type Backlog struct {
	Ready     []string       `json:",omitempty"`
	Dependent []string       `json:",omitempty"`
	OnHold    []string       `json:",omitempty"`
	Stopped   []string       `json:",omitempty"`
	Finished  []string       `json:",omitempty"`
	HoldsBack map[string]int `json:",omitempty"`
}

type Next struct {
	Ready     int
	Dependent int
	Full      *Full     `json:",omitempty"`
	Stories   []Blocker `json:",omitempty"`
	Above     []Above   `json:",omitempty"`
	Order     []string  `json:",omitempty"`
}

type Full struct {
	Step   string
	Gate   string
	Reason string
	Waits  []string
}

type Blocker struct {
	ID      string
	Title   string
	Step    string
	Holds   int
	Since   time.Time
	Stopped bool `json:",omitempty"`
}

type Above struct {
	ID     string
	Title  string
	Step   string
	At     time.Time
	Reason string
}

type known struct {
	waiters map[string][]string
	facts   map[Duration]*Backlog
	line    []string
	lined   bool
	urgent  map[string]bool
	early   map[[2]string]map[string]bool

	narrow, short bool
}

func (d decider) falls() bool {
	d.known.short = d.known.short || d.known.narrow
	return d.known.narrow
}

func (d decider) waiters() map[string][]string {
	if d.known.waiters != nil || d.falls() {
		return d.known.waiters
	}
	of := map[string][]string{}
	for _, id := range d.state.Live {
		v := d.view(d.state.Items[id])
		tag := v.depending().Tag
		if tag == "" || !v.toBegin() {
			continue
		}
		for _, t := range v.it.Tags {
			if on, ok := strings.CutPrefix(t, tag+":"); ok && !slices.Contains(of[on], id) {
				of[on] = append(of[on], id)
			}
		}
	}
	d.known.waiters = of
	return of
}

func (v view) toBegin() bool {
	return !v.it.Ended && (v.held() || v.it.Step == v.flow.Place() && v.it.Began.IsZero() || v.step.Park && v.it.Prior == v.flow.Place())
}

func Ahead(applied Applied, state State, now time.Time, id string) (awaits string, on []string) {
	it := state.Items[id]
	if it == nil || it.Ended {
		return "", nil
	}
	v := deciding(applied, state, now).view(it)
	if awaits, _ = v.awaits(); it.Task != "" {
		awaits = fmt.Sprintf("waits for %s, which carries it", it.Task)
	}
	d := v.depending()
	if d.Tag == "" || !v.toBegin() {
		return awaits, nil
	}
	for _, tag := range it.Tags {
		other, ok := strings.CutPrefix(tag, d.Tag+":")
		if ok && !v.met(other) && !slices.Contains(on, other) {
			on = append(on, other)
		}
	}
	return awaits, on
}

func (d decider) holds(it *Item) int {
	from := []string{it.ID}
	for _, c := range it.Carries {
		from = append(from, c.Item)
	}
	return d.behind(from)
}

func (d decider) behind(from []string) int {
	waiters, seen := d.waiters(), map[string]bool{}
	for _, id := range from {
		seen[id] = true
	}
	own := len(seen)
	for next := slices.Clone(from); len(next) != 0; next = next[1:] {
		for _, id := range waiters[next[0]] {
			if !seen[id] && d.state.Items[id].Trial == nil {
				seen[id] = true
				next = append(next, id)
			}
		}
	}
	return len(seen) - own
}

func HoldsBack(applied Applied, state State) map[string]int {
	d := deciding(applied, state, time.Time{})
	all := map[string]int{}
	for _, id := range state.Live {
		if n := d.holds(state.Items[id]); n != 0 {
			all[id] = n
		}
	}
	return all
}

func (d decider) passes() *int {
	return d.applied.set(d.applied.Current).Depends.Passes
}

func (v view) passesOver(a Action) (ids []string) {
	most := v.passes()
	if most == nil || !a.advances() || v.holds(v.it) == 0 || v.it.PassedOver >= *most || v.isUrgent(v.it) || v.state.orders(v.it) != 0 {
		return nil
	}
	rows := v.rows()
	mine := rows[slices.IndexFunc(rows, func(r row) bool { return r.it == v.it })]
	for _, r := range rows {
		if r.rank == mine.rank && r.order == 0 && !r.urgent && len(r.it.Waiting) == 0 && slices.ContainsFunc(r.next, Action.Works) && r.holds < mine.holds && r.it.waited().Before(v.it.waited()) {
			ids = append(ids, r.it.ID)
		}
	}
	return ids
}

func (v view) marked() bool {
	if v.flow.Urgent {
		return true
	}
	r := v.set.rule(v.it.Category, v.it.Tags, v.it.Repository)
	return r != nil && r.Urgent && r.Workflow == v.it.Workflow
}

func (d decider) isUrgent(it *Item) bool {
	if d.known.urgent == nil && !d.falls() {
		d.known.urgent = map[string]bool{}
		most := d.applied.set(d.applied.Current).Rules.Urgent
		for _, id := range d.state.Live {
			if len(d.known.urgent) >= most {
				break
			}
			v := d.view(d.state.Items[id])
			if it := v.it; !it.IsTask() && !it.Process && it.Trial == nil && it.Paused == nil && it.Call == nil && it.Stay == "" && !v.step.Park && v.marked() && !v.held() && v.depends() == "" {
				d.known.urgent[id] = true
			}
		}
	}
	return d.known.urgent[it.ID] || slices.ContainsFunc(it.Carries, func(c Carried) bool { return d.known.urgent[c.Item] })
}

func (a Applied) Urgent(state State, now time.Time, id string) bool {
	it := state.Items[id]
	return it != nil && deciding(a, state, now).isUrgent(it)
}

func (d decider) backlog(within Duration) *Backlog {
	if b := d.known.facts[within]; b != nil {
		return b
	}
	b := &Backlog{}
	if d.falls() {
		return b
	}
	since := d.now.Add(-time.Duration(within))
	for _, it := range d.state.back(func(e End) bool { return e.since(since) }, func(it *Item) bool { return it.Finished() && it.Entered.After(since) }) {
		b.Finished = append(b.Finished, it.ID)
	}
	for _, id := range d.state.Live {
		v := d.view(d.state.Items[id])
		it := v.it
		if it.IsTask() {
			continue
		}
		if n := d.holds(it); n != 0 {
			if b.HoldsBack == nil {
				b.HoldsBack = map[string]int{}
			}
			b.HoldsBack[id] = n
		}
		if v.held() || it.Trial != nil {
			continue
		}
		if d.applied.waits(it) {
			if v.depends() == "" {
				b.Ready = append(b.Ready, id)
			} else {
				b.Dependent = append(b.Dependent, id)
			}
		}
		if aside, ok := SetAside(d.applied, d.state, id); ok && aside.For == ForHold {
			b.OnHold = append(b.OnHold, id)
		} else if ok {
			b.Stopped = append(b.Stopped, id)
		}
	}
	if d.known.facts == nil {
		d.known.facts = map[Duration]*Backlog{}
	}
	d.known.facts[within] = b
	return b
}

func (v view) roomGate() string {
	it, groups, since := v.it, v.step.Gates, v.it.EnteredBy
	if it.Process || it.Paused != nil || it.Call != nil || it.Ended || it.Revision.ID == "" {
		return ""
	}
	if it.Request != nil {
		groups, since = it.Request.Gates, it.Request.seq
	}
	name := v.judgesRoom(groups)
	if name == "" {
		return ""
	}
	if it.Request == nil {
		if it.Stay != "" || it.Task != "" || v.unmet(v.step.When) != "" && it.Began.IsZero() || v.step.works() && (it.Work == nil || it.Work.Verdict != Passed) {
			return ""
		}
		groups = slices.Concat([][]string{v.step.Needs}, groups)
	}
	if verdict, _, _ := v.judge(groups[:len(groups)-1], since, it.Request != nil); verdict != Passed {
		return ""
	}
	return name
}

func (v view) queues() bool { return v.it.Request != nil && len(v.it.Open) == 0 && v.roomGate() != "" }

func (v view) refusal(name string) *Outcome {
	since := v.it.EnteredBy
	if v.it.Request != nil {
		since = v.it.Request.seq
	}
	r, ok := v.it.Results[key(name, 0)]
	if !ok || r.Verdict != Failed || !v.stands(name, v.set.Gates[name], r, since, v.it.Request != nil) {
		return nil
	}
	return &r
}

func (v view) roomFor() string {
	said := "room at " + v.flow.Place()
	if r := v.refusal(v.roomGate()); r != nil && r.Reason != "" {
		said += ": " + r.Reason
	}
	return said
}

func (d decider) line() []string {
	if d.known.lined || d.falls() {
		return d.known.line
	}
	for _, ids := range [][]string{d.state.Line, d.state.Live} {
		for _, id := range ids {
			if it := d.state.Items[id]; it.Trial == nil && !slices.Contains(d.known.line, id) && d.view(it).roomGate() != "" {
				d.known.line = append(d.known.line, id)
			}
		}
	}
	d.known.lined = true
	return d.known.line
}

func (v view) turn() (first string) {
	if v.falls() {
		return ""
	}
	for _, id := range v.state.Live {
		other := v.view(v.state.Items[id])
		for _, open := range other.it.Open {
			if other.it != v.it && open.Backlog != nil {
				return id
			}
		}
	}
	for _, id := range v.line() {
		if id == v.it.ID {
			return ""
		}
		other := v.view(v.state.Items[id])
		name := other.roomGate()
		r := other.refusal(name)
		if len(other.it.Waiting) == 0 && (r == nil || !reflect.DeepEqual(r.Backlog, v.backlog(other.set.Gates[name].Room))) {
			return id
		}
	}
	return ""
}

func (v view) roomed(name string, g Gate, since uint64, fresh bool) (Verdict, string, []Action) {
	k := key(name, 0)
	if open, ok := v.it.Open[k]; ok {
		return "", "", []Action{v.pending(name, 0, g, open)}
	}
	r, ok := v.it.Results[k]
	ok = ok && v.stands(name, g, r, since, fresh)
	if ok && r.Verdict != Failed {
		return r.Verdict, r.Reason, nil
	}
	if left, limit, set := v.patience(name, 0, fresh); len(g.Agents) != 0 && set && left <= 0 {
		return Cannot, outwaited(g.Agents[0], limit), nil
	}
	facts := v.backlog(g.Room)
	if ok && reflect.DeepEqual(r.Backlog, facts) {
		return "", "", v.wait("there is no room at %s: %s", v.flow.Place(), r.Reason)
	}
	if first := v.turn(); first != "" {
		return "", "", v.wait("waits for room at %s, and %s is first", v.flow.Place(), first)
	}
	a := v.ask(name, 0, g)
	a.Backlog = facts
	return "", "", []Action{a}
}

func WhatNext(applied Applied, state State, now time.Time) *Next {
	d := deciding(applied, state, now)
	n := &Next{}
	for _, id := range state.Line {
		if it := state.Items[id]; it != nil && !it.Ended {
			n.Order = append(n.Order, id)
		}
	}
	for _, id := range state.Order {
		v := d.view(state.Items[id])
		it := v.it
		if it.Ended || it.IsTask() {
			continue
		}
		if applied.waits(it) {
			if v.depends() == "" {
				n.Ready++
			} else {
				n.Dependent++
			}
		}
		if it.Above != nil && it.Trial == nil && !v.held() {
			n.Above = append(n.Above, Above{id, it.Title, it.Step, it.Above.At, it.Above.Reason})
		}
		if holds := d.holds(it); holds != 0 {
			n.Stories = append(n.Stories, Blocker{id, it.Title, it.Step, holds, it.Entered, v.stopped()})
		}
	}
	slices.SortStableFunc(n.Stories, func(a, b Blocker) int {
		switch {
		case a.Stopped == b.Stopped:
			return b.Holds - a.Holds
		case a.Stopped:
			return -1
		}
		return 1
	})
	newest := uint64(0)
	for _, id := range d.line() {
		v := d.view(state.Items[id])
		name := v.roomGate()
		if r := v.refusal(name); r != nil && r.Seq > newest {
			newest = r.Seq
			n.Full = &Full{v.flow.Place(), name, r.Reason, d.line()}
		}
	}
	if n.Full == nil {
		n.Full = d.fullByTable()
	}
	return n
}

func (d decider) fullByTable() (full *Full) {
	i := d.applied.Intake(d.state, d.now)
	if i == nil || i.Waiting < i.Limit {
		return nil
	}
	for _, id := range d.state.Live {
		v := d.view(d.state.Items[id])
		if !v.held() {
			continue
		}
		if next := d.item(v.it); len(next) != 1 || next[0].crowded == "" {
			continue
		}
		if full == nil {
			full = &Full{Step: v.flow.Place(), Reason: i.String()}
		}
		full.Waits = append(full.Waits, id)
	}
	return full
}

func (v view) stopped() bool {
	if _, aside := SetAside(v.applied, v.state, v.it.ID); aside {
		return true
	}
	for _, open := range v.it.Open {
		if open.Kind == KindPerson {
			return true
		}
	}
	_, asks := v.awaits()
	return asks && v.held()
}

func (f Full) String() string {
	said := f.Step + " is full"
	if f.Gate != "" {
		said += ", says gate " + f.Gate
	}
	return strings.TrimSuffix(said+": "+f.Reason, ": ")
}

func (n Next) String() string {
	if n.Ready+n.Dependent+len(n.Above) == 0 {
		return ""
	}
	said := fmt.Sprintf("ready to start: %d, waiting for another story: %d", n.Ready, n.Dependent)
	if len(n.Above) != 0 {
		said += fmt.Sprintf(", let in above the limit: %d", len(n.Above))
	}
	return said
}
