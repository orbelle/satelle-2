package engine

import "time"

func NextTurn(applied Applied, state State, now time.Time) (next time.Time) {
	turns := func(at time.Time) {
		if at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	after := func(limit Duration, since time.Time) {
		if limit != 0 && !since.IsZero() {
			turns(since.Add(time.Duration(limit)))
		}
	}
	d, windows := deciding(applied, state, now), map[Duration]bool{}
	current := applied.set(applied.Current)
	if current.Waiting != nil {
		windows[current.Waiting.Window] = true
	}
	for _, id := range state.Live {
		v := d.view(state.Items[id])
		it := v.it
		for _, since := range []time.Time{it.Began, it.Entered.Add(it.Rested)} {
			after(v.step.stay(), since)
		}
		after(v.step.Limit, it.Since)
		after(current.issueAfter(it), it.Quiet)
		for _, set := range []*Set{current, v.set} {
			after(set.Queues[v.step.Queue].Wait, it.Since)
		}
		if v.flow.Look != nil {
			after(v.flow.Look.After, it.Fresh.At)
		}
		if it.Paused != nil {
			turns(it.Paused.Until)
		}
		for _, open := range it.Open {
			after(v.set.Gates[open.Gate].most(open.Asked), open.Started)
		}
		if len(it.Waiting) == 0 {
			continue
		}
		waits := func(gate string, part int) {
			for _, asked := range []bool{false, true} {
				if left, _, set := v.patience(gate, part, asked); set {
					turns(now.Add(left))
				}
			}
		}
		waits("", 0)
		waits(ReviewGate, 0)
		for name, g := range v.set.Gates {
			for part := range max(1, len(g.Agents)) {
				waits(name, part)
			}
		}
	}
	for _, x := range state.Exceptions {
		if x.Ended == nil {
			turns(x.Until)
		}
	}
	for name, s := range current.Schedules {
		t := state.Schedules[name]
		if t == nil || t.Held != nil {
			continue
		}
		turns(s.comes(t, "", now))
		for machine := range t.Runs {
			turns(s.comes(t, machine, now))
		}
	}
	for _, set := range applied.Sets {
		for _, g := range set.Gates {
			if g.Room != 0 {
				windows[g.Room] = true
			}
		}
	}
	for window := range windows {
		since := now.Add(-time.Duration(window))
		for _, it := range state.back(func(e End) bool { return e.since(since) }, func(it *Item) bool { return it.Finished() && it.Entered.After(since) }) {
			after(window, it.Entered)
		}
	}
	return next
}
