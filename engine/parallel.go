package engine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpParallel = "parallel.changed"
	OpLeft     = "parallel.left"
)

const (
	ByLimit   = "limit"
	ByLoad    = "load"
	ByHistory = "history"
)

type Parallel struct {
	Limit   int
	History Duration
	Least   int
	Waiting int
}

type Pace struct {
	Number  int
	Limit   int
	History int
	By      string
	Reason  string
}

type Flow struct {
	Runs    int
	Parked  int
	Waiting int
}

func (p Pace) Says(f Flow) string {
	by := p.By
	if by == ByLimit {
		by = "the hard limit"
	}
	return fmt.Sprintf("%d run and %d are parked, at most %d now of the hard limit %d, by %s: %s", f.Runs, f.Parked, p.Number, p.Limit, by, p.Reason)
}

func (p Pace) same(o Pace) bool {
	p.Reason, o.Reason = "", ""
	return p == o
}

func (p Parallel) free() Pace {
	return Pace{Number: p.Limit, Limit: p.Limit, History: p.Limit, By: ByLimit, Reason: "neither the load nor the history asks for fewer"}
}

func (p Parallel) Now(last Pace) Pace {
	if last.Limit == 0 || last.Number > p.Limit {
		return p.free()
	}
	last.Limit = p.Limit
	return last
}

func (a Applied) Pace(state State, now time.Time, p Parallel, load int, why string) (pace Pace, changed bool) {
	pace = p.free()
	was := p.Limit
	if state.Pace.Limit != 0 {
		was = state.Pace.History
	}
	levels := finished(state, now.Add(-time.Duration(p.History)))
	low, high, slower := bounds(levels, p)
	pace.History = min(max(was, low), high)
	load = max(1, min(load, p.Limit))
	switch pace.Number = min(load, pace.History); {
	case pace.Number == p.Limit:
	case load < pace.History:
		pace.By, pace.Reason = ByLoad, why
	default:
		pace.By, pace.Reason = ByHistory, slower[pace.History+1]
		if last := state.Pace; last.By == ByHistory && last.History == pace.History && (pace.same(last) || pace.Reason == "") {
			pace.Reason = last.Reason
		}
		pace.Reason = cmp.Or(pace.Reason, "more at once finished no more")
	}
	return pace, !pace.same(state.Pace)
}

type level struct {
	at    int
	hours []float64
}

func finished(state State, since time.Time) (levels []level) {
	of := map[int][]float64{}
	for _, it := range state.Items {
		if !it.Ended || it.Queue != "" || it.Trial != nil || it.worked <= 0 || it.Entered.Before(since) {
			continue
		}
		hours := it.worked.Hours()
		if it.Last.Cause != CausePass && it.Last.Cause != CauseSkip {
			hours = math.Inf(1)
		}
		at := int(math.Round(float64(it.crowd) / float64(it.worked)))
		of[at] = append(of[at], hours)
	}
	for _, at := range slices.Sorted(maps.Keys(of)) {
		slices.Sort(of[at])
		levels = append(levels, level{at, of[at]})
	}
	return levels
}

const all = -1

func (l level) rate(without int) float64 {
	n := len(l.hours)
	if without != all {
		n--
	}
	nth := func(i int) float64 {
		if without != all && i >= without {
			i++
		}
		return l.hours[i]
	}
	return float64(l.at) / ((nth((n-1)/2) + nth(n/2)) / 2)
}

func refuted(levels []level, least, of, without int) (found map[int]string) {
	found = map[int]string{}
	best, most := 0, 0.0
	for i, l := range levels {
		out, n := all, len(l.hours)
		if i == of {
			out, n = without, n-1
		}
		if n < least {
			continue
		}
		rate := l.rate(out)
		if most > 0 && rate <= most {
			found[l.at] = fmt.Sprintf("%d at once finish %.2f an hour and %d finish %.2f", l.at, rate, best, most)
		}
		if rate > most {
			best, most = l.at, rate
		}
	}
	return found
}

func bounds(levels []level, p Parallel) (low, high int, ever map[int]string) {
	always := refuted(levels, p.Least, all, all)
	ever = maps.Clone(always)
	for i, l := range levels {
		for without := range l.hours {
			found := refuted(levels, p.Least, i, without)
			maps.DeleteFunc(always, func(at int, _ string) bool { return found[at] == "" })
			for at, why := range found {
				ever[at] = cmp.Or(ever[at], why)
			}
		}
	}
	first := func(of map[int]string) int {
		if len(of) == 0 {
			return p.Limit
		}
		return min(p.Limit, slices.Min(slices.Collect(maps.Keys(of)))-1)
	}
	return first(ever), first(always), ever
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

func (a Applied) Flow(state State, now time.Time) (f Flow) {
	d := deciding(a, state, now)
	for _, it := range state.Items {
		v := d.view(it)
		switch {
		case it.Ended:
		case it.AtWork():
			f.Runs++
		case !v.left():
		default:
			if len(it.Waiting) == 0 && slices.ContainsFunc(d.item(it), Action.advances) {
				f.Parked++
			}
			if it.Queue == "" && it.Place == "" && it.Task == "" && it.Stay == "" && it.Paused == nil && !v.step.Park {
				f.Waiting++
			}
		}
	}
	return f
}

func (f *folder) elapses(at time.Time) {
	if past := at.Sub(f.at); !f.at.IsZero() && past > 0 {
		for _, it := range f.placed {
			it.worked += past
			it.crowd += past * time.Duration(len(f.placed))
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
	if it := f.state.Items[e.Subject]; it != nil {
		f.places(it, e.Operation)
	}
	return nil
}

func (f *folder) places(it *Item, operation string) {
	if it.Place != "" && !it.AtWork() && (slices.Contains([]string{OpLapsed, OpWaited, OpLeft}, operation) || !f.goesOn(it)) {
		it.Place = ""
	}
	if it.Place == "" {
		delete(f.placed, it.ID)
	} else {
		f.placed[it.ID] = it
	}
}

func (a Action) advances() bool { return a.Works() && a.Look == nil }

func (f *folder) goesOn(it *Item) bool {
	return slices.ContainsFunc(deciding(f.applied, f.state, f.at).item(it), func(a Action) bool {
		return a.advances() || a.Kind == KindMove || a.Kind == KindAdopt || a.Kind == KindSkip || a.Kind == KindExpire
	})
}
