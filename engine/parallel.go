package engine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpParallel = "parallel.changed"
	OpLeft     = "parallel.left"
)

const (
	ByLimit    = "limit"
	ByMachines = "machines"
	ByLoad     = "load"
	ByHistory  = "history"
)

type Parallel struct {
	Limit   int
	History Duration
	Least   int
	Raise   Duration
	Waiting int
	Reach   int `toml:"-"`
}

type Pace struct {
	Number  int
	Limit   int
	History int
	Reach   int `json:",omitempty"`
	By      string
	Reason  string

	noted   time.Time
	changed time.Time
	held    time.Duration
}

type Flow struct {
	Runs    int
	Parked  int
	Waiting int
}

func (p Pace) Says(f Flow) string {
	by := p.By
	if p.Reach != 0 {
		if by == ByMachines {
			by = "the machines"
		}
		return fmt.Sprintf("%d run and %d are parked, at most %d now of the %d places of the machines that serve, with no hard limit, by %s: %s", f.Runs, f.Parked, p.Number, p.Limit, by, p.Reason)
	}
	if by == ByLimit {
		by = "the hard limit"
	}
	return fmt.Sprintf("%d run and %d are parked, at most %d now of the hard limit %d, by %s: %s", f.Runs, f.Parked, p.Number, p.Limit, by, p.Reason)
}

func (p Pace) same(o Pace) bool {
	return p.Number == o.Number && p.Limit == o.Limit && p.History == o.History && p.Reach == o.Reach && p.By == o.By
}

func (p Pace) most() int { return cmp.Or(p.Reach, p.Limit) }

func (p Pace) Allows() int { return min(p.History, p.most()) }

func (p Pace) Short() bool { return p.By == ByLoad || p.By == ByMachines }

func (p Pace) allowed(most int) int {
	if p.Limit == 0 {
		return most
	}
	return min(p.History, most)
}

func (p Pace) after(last Pace, at time.Time) Pace {
	p.noted, p.changed, p.held = at, last.changed, last.held
	if last.By == ByHistory {
		p.held += at.Sub(last.noted)
	}
	if p.History != last.allowed(p.most()) {
		p.changed, p.held = at, 0
	}
	return p
}

func (p Parallel) free() Pace {
	pace := Pace{Number: p.Limit, Limit: p.Limit, Reach: p.Reach, By: ByLimit, Reason: "neither the load nor the history asks for fewer"}
	if pace.History = pace.most(); p.Reach != 0 {
		pace.By = ByMachines
	}
	return pace
}

func (p Parallel) Now(last Pace) Pace {
	if last.Limit == 0 || p.Reach == 0 && (last.Reach != 0 || last.Number > p.Limit) {
		return p.free()
	}
	last.Limit, last.Reach = p.Limit, p.Reach
	if p.Reach != 0 {
		last.Number, last.History = min(last.Number, p.Limit), last.Allows()
		if last.By == ByLimit {
			last.By = ByMachines
		}
	}
	return last
}

func (a Applied) Pace(state State, now time.Time, p Parallel, load int, why string) (pace Pace, changed bool) {
	pace = p.free()
	most := pace.most()
	was := state.Pace.allowed(most)
	pace.History = was
	still := pace.after(state.Pace, now)
	allowed, slower := p.allows(state, now.Add(-time.Duration(p.History)))
	switch {
	case was < allowed:
		pace.History = allowed
	case was < most && still.held >= time.Duration(p.Raise):
		pace.History++
	case was > allowed && state.endedAfter(still.changed) >= p.Least:
		pace.History--
	}
	load = max(1, min(load, p.Limit))
	switch pace.Number = min(load, pace.History); {
	case pace.History < most && pace.History <= load:
		pace.By, pace.Reason = ByHistory, slower
	case load < p.Limit:
		pace.By, pace.Reason = ByLoad, why
	}
	return pace.after(state.Pace, now), !pace.same(state.Pace)
}

func (it *Item) counts() bool {
	return it.Ended && !it.IsTask() && it.Trial == nil && it.worked > 0
}

func (s State) endedAfter(at time.Time) int {
	return len(s.back(func(e End) bool { return e.since(at) }, func(it *Item) bool { return it.counts() && it.Entered.After(at) }))
}

type done struct{ among, hours float64 }

func rate(stories []done) float64 {
	among, hours := 0.0, []float64{}
	for _, s := range stories {
		among += s.among
		hours = append(hours, s.hours)
	}
	slices.Sort(hours)
	n := len(hours)
	return among / float64(n) / ((hours[(n-1)/2] + hours[n/2]) / 2)
}

func (p Parallel) allows(state State, since time.Time) (number int, slower string) {
	of := map[string][]done{}
	ended := state.back(func(e End) bool { return e.since(since) }, func(it *Item) bool { return it.counts() && !it.Entered.Before(since) })
	slices.SortFunc(ended, func(a, b *Item) int { return strings.Compare(a.ID, b.ID) })
	for _, it := range ended {
		hours := it.worked.Hours()
		if it.Last.Cause != CausePass && it.Last.Cause != CauseSkip {
			hours = math.Inf(1)
		}
		of[it.Workflow] = append(of[it.Workflow], done{float64(it.crowd) / float64(it.worked), hours})
	}
	names := slices.Sorted(maps.Keys(of))
	most := p.free().most()
	for n := 2; n <= most; n++ {
		for _, name := range names {
			var more, fewer []done
			for _, s := range of[name] {
				if int(math.Round(s.among)) >= n {
					more = append(more, s)
				} else {
					fewer = append(fewer, s)
				}
			}
			if len(more) < p.Least || len(fewer) < p.Least {
				continue
			}
			if upper, lower := rate(more), rate(fewer); upper <= lower {
				return n - 1, fmt.Sprintf("of workflow %s, %d stories with %d or more at once finish %.2f an hour and %d with fewer finish %.2f", name, len(more), n, upper, len(fewer), lower)
			}
		}
	}
	return most, ""
}

func (a Applied) New(it *Item) bool {
	return deciding(a, State{}, time.Time{}).view(it).rank() == 2
}

func (it *Item) AtWork() bool {
	for _, open := range it.Open {
		if open.Worker != "" {
			return true
		}
	}
	return false
}

func (it *Item) usesPlace() bool {
	for _, open := range it.Open {
		if open.Worker != "" && !open.NoPlace {
			return true
		}
	}
	return false
}

func (it *Item) needsNoPlace(due []Action) bool {
	if it.Place != "" || slices.ContainsFunc(due, Action.advances) {
		return false
	}
	for _, open := range it.Open {
		if open.NoPlace && !open.Asked {
			return true
		}
	}
	return slices.ContainsFunc(due, func(a Action) bool { return a.NoPlace })
}

func (a Applied) Flow(state State, now time.Time) Flow {
	return a.FlowWithout(state, now, func(Action) bool { return false })
}

func OnlyWaits(due []Action, waits func(Action) bool) (only bool) {
	for _, a := range due {
		if a.advances() {
			if !waits(a) {
				return false
			}
			only = true
		}
	}
	return only
}

func (a Applied) FlowWithout(state State, now time.Time, waits func(Action) bool) (f Flow) {
	d := deciding(a, state, now)
	for _, id := range state.Live {
		it := state.Items[id]
		v := d.view(it)
		switch {
		case it.usesPlace():
			f.Runs++
		case !v.left():
		default:
			due := d.item(it)
			if it.needsNoPlace(due) || OnlyWaits(due, waits) {
				continue
			}
			if len(it.Waiting) == 0 && slices.ContainsFunc(due, Action.advances) {
				f.Parked++
			}
			if !it.IsTask() && it.Place == "" && it.Task == "" && it.Stay == "" && it.Paused == nil && it.Call == nil && !v.step.Park {
				f.Waiting++
			}
		}
	}
	return f
}

func (f *folder) elapses(at time.Time) {
	if f.live != nil && f.live.again && at.Before(f.at) {
		return
	}
	if past := at.Sub(f.at); !f.at.IsZero() && past > 0 {
		at := time.Duration(len(f.placed))
		if f.live != nil {
			at += time.Duration(f.live.others)
			f.live.worked += past
			f.live.crowd += past * at
		}
		for _, it := range f.placed {
			it.worked += past
			it.crowd += past * at
		}
	}
	f.at = at
}

func (f *folder) left(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	f.elapses(at)
	it := f.item(e.Subject)
	if it == nil {
		return nil
	}
	f.goesAt(it, e.Operation)
	return with(e, func(v Action) {
		if v.Cause == CauseTurn && it.Yielded.IsZero() && !it.usesPlace() && f.goesOn(it) {
			it.Yielded = at
		}
	})
}

func (it *Item) yields() bool {
	return !it.Yielded.IsZero() && len(it.Waiting) == 0 && it.Paused == nil
}

func (it *Item) yieldsFrom(at time.Time) {
	if !it.Yielded.IsZero() {
		it.Yielded = at
	}
}

func (it *Item) began(now time.Time) time.Time {
	from := it.Yielded
	if it.Began.After(from) {
		from = it.Began
	}
	if it.Began.IsZero() || !it.yields() || !now.After(from) {
		return it.Began
	}
	return it.Began.Add(now.Sub(from))
}

func (it *Item) standsStill(at time.Time) {
	if it.yields() && at.After(it.Yielded) {
		it.Began, it.Yielded = it.began(at), at
	}
}

func (f *folder) goesAt(it *Item, operation string) {
	if it.Place != "" && !it.usesPlace() && (it.AtWork() || slices.Contains([]string{OpLapsed, OpWaited, OpLeft}, operation) || !f.goesOn(it)) {
		it.Place = ""
	}
	if !it.Yielded.IsZero() && it.Paused == nil && !f.goesOn(it) {
		it.Yielded = time.Time{}
	}
	if it.Place == "" {
		delete(f.placed, it.ID)
	} else {
		f.placed[it.ID] = it
	}
}

func (a Action) advances() bool {
	return a.Works() && !a.NoPlace && a.Look == nil && a.Gate != ReviewGate
}

func (f *folder) goesOn(it *Item) bool {
	next := f.nextOf(it)
	return slices.ContainsFunc(next, func(a Action) bool {
		return a.advances() || a.Kind == KindMove || a.Kind == KindAdopt || a.Kind == KindSkip || a.Kind == KindStand || a.Kind == KindExpire
	})
}
