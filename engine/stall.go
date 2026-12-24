package engine

import (
	"maps"
	"slices"
	"time"
)

type Stall struct {
	Queue    string
	Workflow string
	Step     string
	For      string
	Waits    []string
	Since    time.Time
	After    Duration
	Holds    int
}

func (s Stall) Late() time.Time { return s.Since.Add(time.Duration(s.After)) }

func Stalls(applied Applied, state State, due []Action) (all []Stall) {
	d := deciding(applied, state, time.Time{})
	set := applied.set(applied.Current)
	add := func(s Stall, waits []*Item) {
		if len(waits) == 0 {
			return
		}
		slices.SortStableFunc(waits, func(a, b *Item) int { return a.Since.Compare(b.Since) })
		s.Since = waits[0].Since
		if moved := state.Moved[Spot{s.Queue, s.Workflow, s.Step}]; moved.After(s.Since) {
			s.Since = moved
		}
		var from []string
		for _, it := range waits {
			s.Waits = append(s.Waits, it.ID)
			from = append(from, it.ID)
			for _, c := range it.Carries {
				from = append(from, c.Item)
			}
		}
		s.Holds = d.behind(from)
		all = append(all, s)
	}
	for _, name := range slices.Sorted(maps.Keys(set.Queues)) {
		q := set.Queues[name]
		if q.IssueAfter == 0 {
			continue
		}
		var waits []*Item
		for _, a := range due {
			if it := state.Items[a.Item]; it != nil && a.Kind == KindWait && a.Queue == name && it.Trial == nil {
				waits = append(waits, it)
			}
		}
		s := Stall{Queue: name, For: ForOrchestrator, After: q.IssueAfter}
		if q.Start == ForPerson {
			s.For = ForPerson
		}
		add(s, waits)
	}
	for _, workflow := range slices.Sorted(maps.Keys(set.Workflows)) {
		steps := set.Workflows[workflow].Steps
		for _, name := range slices.Sorted(maps.Keys(steps)) {
			step := steps[name]
			if step.IssueAfter == 0 || !step.Park {
				continue
			}
			s, waits := Stall{Workflow: workflow, Step: name, For: step.For, After: step.IssueAfter}, []*Item(nil)
			for _, id := range state.Order {
				if it := state.Items[id]; it.Workflow == workflow && it.Step == name && !it.Ended && it.Paused == nil && it.Trial == nil {
					waits = append(waits, it)
				}
			}
			if s.For == "" {
				s.For = ForOrchestrator
				if slices.ContainsFunc(waits, func(it *Item) bool { return d.view(it).mover() == Operator }) {
					s.For = ForPerson
				}
			}
			add(s, waits)
		}
	}
	return all
}
