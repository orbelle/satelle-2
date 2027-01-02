package engine

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

const (
	InActions = "needs"
	InRunning = "running"
	InStopped = "stopped"
	InBefore  = "before"
	InHold    = "hold"
	InStart   = "start"
	InQueue   = "queues"
	InWaiting = "waiting"
	InNext    = "next"
)

const (
	StandsBacklog = "backlog"
	StandsOnHold  = "on hold"
	StandsNext    = "next"
)

type View struct {
	Kind    string
	Name    string `json:",omitempty"`
	Label   string
	Room    *Intake `json:",omitempty"`
	Entries []Entry `json:",omitempty"`
}

type Entry struct {
	ID     string    `json:",omitempty"`
	Title  string    `json:",omitempty"`
	Step   string    `json:",omitempty"`
	Queue  string    `json:",omitempty"`
	What   string    `json:",omitempty"`
	Asks   string    `json:",omitempty"`
	Stands string    `json:",omitempty"`
	Runs   []Working `json:",omitempty"`
	Since  time.Time `json:",omitzero"`
	Call   *OpenCall `json:"-"`
	Fault  bool      `json:"-"`

	Trouble *Trouble `json:",omitempty"`

	Origin  Origin   `json:",omitzero"`
	From    []string `json:",omitempty"`
	Stories []Linked `json:",omitempty"`
}

func (e Entry) Line() string {
	if e.Call != nil && e.Call.Judges() {
		return e.Call.Title
	}
	if e.Trouble != nil {
		return e.Trouble.Heading()
	}
	return cmp.Or(e.Title, e.What)
}

type Working struct {
	Who     string
	Worker  string
	Since   time.Time
	Event   uint64 `json:"-"`
	NoPlace bool   `json:",omitempty"`
}

type viewing struct {
	decider
	held   map[string]bool
	asides map[string]Aside
	queued map[string]string
}

func Views(applied Applied, state State, due []Action, now time.Time, gone []string) []View {
	v := viewing{deciding(applied, state, now), map[string]bool{}, map[string]Aside{}, map[string]string{}}
	for _, h := range Holding(applied, state, now) {
		v.held[h.ID] = h.Asks
	}
	offers := map[string][]Entry{}
	for _, a := range due {
		if a.Item == "" {
			if a.Kind == KindOffer {
				kind := listed(a.Person)
				e := Entry{Queue: a.Queue, What: a.Reason, Asks: Operator, Stands: Operator}
				if kind == InStopped {
					e.Asks, e.Stands = Orchestrator, Orchestrator
				}
				offers[kind] = append(offers[kind], e)
			}
			continue
		}
		if a.Queue != "" {
			v.queued[a.Item] = a.Queue
		}
		if _, held := v.held[a.Item]; a.Kind == KindWait && !held {
			if aside, ok := SetAside(applied, state, a.Item); ok {
				v.asides[a.Item] = aside
			}
		}
	}
	used, entries := map[string][]string{}, map[[2]string][]Entry{}
	for _, id := range state.Order {
		it := state.Items[id]
		if it.Ended {
			continue
		}
		kind, name := v.place(it)
		used[kind] = append(used[kind], name)
		at := [2]string{kind, name}
		entries[at] = append(entries[at], v.entry(it, kind))
	}
	back, limited := HoldsBack(applied, state), false
	views := v.empty(used)
	for i := range views {
		view := &views[i]
		view.Entries = entries[[2]string{view.Kind, view.Name}]
		if view.Kind == InStopped {
			view.Entries = append(view.Entries, Failures(applied, state, gone)...)
		}
		switch view.Kind {
		case InActions, InStopped:
			view.Entries = append(view.Entries, offers[view.Kind]...)
			InTurn(view.Entries)
		case InBefore, InStart, InQueue, InWaiting:
			slices.SortStableFunc(view.Entries, func(a, b Entry) int { return back[b.ID] - back[a.ID] })
		}
		if view.Kind == InStart && len(view.Entries) != 0 && !limited {
			view.Room, limited = applied.Intake(state, now), true
		}
	}
	return views
}

func MayCome(kind string) bool {
	return slices.Contains([]string{InBefore, InStart, InQueue, InWaiting}, kind)
}

func Coming(applied Applied, state State, due []Action, now time.Time, idle []string) (ids []string) {
	d, line := deciding(applied, state, now), map[string]int{}
	for i, a := range due {
		if _, there := line[a.Item]; !there && a.Kind != KindWait && a.Kind != KindCheck {
			line[a.Item] = i
		}
	}
	free := map[string]bool{}
	for _, id := range idle {
		free[id] = true
	}
	for _, id := range state.Order {
		if free[id] && d.view(state.Items[id]).comes() {
			ids = append(ids, id)
		}
	}
	slices.SortStableFunc(ids, func(a, b string) int {
		first, taken := line[a]
		second, other := line[b]
		switch {
		case taken && other:
			return first - second
		case taken:
			return -1
		case other:
			return 1
		}
		return state.Items[a].Since.Compare(state.Items[b].Since)
	})
	return ids
}

func (v view) comes() bool {
	at := v.it.Step
	if v.step.Park {
		at = v.it.Prior
	}
	if !v.it.IsTask() && (!v.left() || v.held() || at == v.flow.Place()) {
		return false
	}
	if _, _, stuck := v.stuck(); stuck {
		return false
	}
	_, asks := v.awaits()
	return !asks || v.step.Park || v.it.Call != nil || len(v.it.Open) != 0
}

func InTurn(entries []Entry) {
	slices.SortStableFunc(entries, func(a, b Entry) int { return a.after() - b.after() })
}

func (e Entry) after() int {
	switch {
	case e.Call != nil && e.Call.Mark != "":
		return 0
	case e.Asks == Operator:
		return 1
	}
	return 2
}

func listed(of string) string {
	switch of {
	case ForOrchestrator:
		return InStopped
	case ForHold:
		return InHold
	}
	return InActions
}

func (v viewing) place(it *Item) (kind, name string) {
	flow := v.applied.set(it.Version).Workflows[it.Workflow]
	queue := it.Queue
	if task := v.state.Items[it.Task]; queue == "" && task != nil {
		queue = task.Queue
	}
	queue = cmp.Or(queue, v.queued[it.ID])
	aside, set := v.asides[it.ID]
	at := v.view(it)
	_, _, stuck := at.stuck()
	is := func(of func(Attempt) bool) bool { return slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), of) }
	switch {
	case it.Process:
		return InWaiting, ""
	case is(worked):
		return InRunning, ""
	case stuck && it.Paused == nil:
		return InStopped, ""
	case is(person), v.held[it.ID], it.AsksOnHold(), set && listed(aside.For) == InActions:
		return InActions, ""
	case set && listed(aside.For) == InStopped:
		return InStopped, ""
	case it.Paused != nil:
		return InHold, ""
	case it.Run != nil:
		return InWaiting, ""
	case at.early(it.Step):
		return InBefore, it.Step
	case it.Step == flow.Place():
		return InStart, it.Step
	case queue != "":
		return InQueue, queue
	}
	return InWaiting, ""
}

func (it *Item) AsksOnHold() bool {
	return it.Paused != nil && it.Trial == nil && it.Call != nil && it.Call.For != ForReview && it.Call.Waits == 0
}

func worked(open Attempt) bool { return open.Worker != "" }

func person(open Attempt) bool { return open.Kind == KindPerson }

func (v viewing) entry(it *Item, kind string) Entry {
	e := Entry{ID: it.ID, Title: it.Title, Step: it.Step, Since: it.Entered, Fault: v.view(it).faulted()}
	if aside, ok := SetAside(v.applied, v.state, it.ID); ok && !aside.Since.IsZero() {
		e.Since = aside.Since
	}
	if it.AsksOnHold() {
		e.Since = it.Call.At
	}
	if it.Call != nil && (it.Call.First || it.Call.Mark != "") && it.Call.For != ForReview && (kind == InActions || kind == InStopped) {
		e.Call = it.Call
	}
	if open := it.questions(); e.Call == nil && len(open) != 0 {
		e.Call = open[0]
	}
	switch kind {
	case InActions:
		e.Asks = v.asks(it)
	case InStopped:
		e.Asks = Orchestrator
	}
	var began time.Time
	for _, key := range slices.Sorted(maps.Keys(it.Open)) {
		open := it.Open[key]
		switch {
		case kind == InRunning && worked(open):
			e.Runs = append(e.Runs, Working{open.Who(), open.Where(), open.Started, open.Event(), open.NoPlace})
		case kind == InActions && person(open):
		default:
			continue
		}
		if began.IsZero() || open.Started.Before(began) {
			began = open.Started
		}
	}
	if !began.IsZero() {
		e.Since = began
	}
	e.Stands = v.view(it).whose(kind, e.Asks)
	return e
}

func (v viewing) asks(it *Item) string {
	if it.AsksOnHold() && it.Call.For == ForOrchestrator {
		return Orchestrator
	}
	var calls []*OpenCall
	if it.Call != nil && it.Call.For == ForPerson {
		calls = append(calls, it.Call)
	}
	for _, open := range it.Open {
		if person(open) {
			calls = append(calls, open.Call)
		}
	}
	switch {
	case len(calls) == 0:
		return Mover(v.applied, v.state, it.ID)
	case slices.ContainsFunc(calls, func(c *OpenCall) bool { return c == nil || !c.Unmarked() }):
		return Operator
	}
	return Orchestrator
}

func (v view) whose(kind, asks string) string {
	switch {
	case kind == InRunning:
		return ""
	case asks != "":
		return asks
	case v.it.Paused != nil:
		return StandsOnHold
	case v.it.Process:
		return Operator
	case MayCome(kind) && v.comes():
		return StandsNext
	case kind == InBefore, kind == InStart:
		return StandsBacklog
	case v.step.Park:
		return StandsOnHold
	}
	return StandsNext
}

func (v viewing) empty(used map[string][]string) []View {
	views := []View{{Kind: InActions, Label: "Actions"}, {Kind: InRunning, Label: "Running"}, {Kind: InStopped, Label: "Stopped"}}
	var before, start, queues []string
	if set := v.applied.Sets[v.applied.Current]; set != nil {
		queues = slices.Collect(maps.Keys(set.Queues))
		for _, name := range set.order() {
			flow := set.Workflows[name]
			early := flow.before()
			for _, step := range slices.Concat(flow.Chain(), slices.Sorted(maps.Keys(flow.Steps))) {
				if early[step] {
					before = append(before, step)
				}
			}
			if !set.onlyScheduled(name) {
				start = append(start, flow.Place())
			}
		}
	}
	add := func(kind string, names []string) {
		for i, name := range names {
			if name != "" && !slices.Contains(names[:i], name) {
				views = append(views, View{Kind: kind, Name: name, Label: name})
			}
		}
	}
	add(InBefore, slices.Concat(before, slices.Sorted(slices.Values(used[InBefore]))))
	views = append(views, View{Kind: InHold, Label: "On hold"})
	add(InStart, slices.Concat(start, slices.Sorted(slices.Values(used[InStart]))))
	add(InQueue, slices.Sorted(slices.Values(slices.Concat(queues, used[InQueue]))))
	return append(views, View{Kind: InWaiting, Label: "Waiting"})
}

func (s *Set) order() []string {
	names := slices.Sorted(maps.Keys(s.Workflows))
	rank := func(name string) int {
		switch {
		case name == s.Rules.Default:
			return 0
		case slices.ContainsFunc(slices.Collect(maps.Values(s.Queues)), func(q Queue) bool { return q.Workflow == name }):
			return 2
		}
		return 1
	}
	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })
	return names
}

func (w Workflow) Chain() (steps []string) {
	for step := w.Start; step != "" && !slices.Contains(steps, step); {
		steps = append(steps, step)
		next := w.Steps[step].Pass
		if next == "" && w.Before(step) {
			next = w.Place()
		}
		step = next
	}
	return steps
}
