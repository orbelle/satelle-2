package engine

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

type reach struct {
	decider
	queued func(string) bool
	names  map[string]bool
	flows  map[string]bool
}

func Needs(applied Applied, state State, id string, brings bool, queued func(string) bool) []string {
	r := reach{deciding(applied, state, time.Time{}), queued, map[string]bool{}, map[string]bool{}}
	if it := state.Items[id]; !it.Process {
		r.walk(it, brings)
	}
	delete(r.names, "")
	return slices.Sorted(maps.Keys(r.names))
}

func (r reach) walk(it *Item, brings bool) {
	v := r.view(it)
	settled := brings
	if it.Call != nil && it.Call.For == ForReview {
		r.reviewers(v.set.Actions)
	}
	fits := func(w When) bool {
		if !settled {
			w.Paths = nil
		}
		return v.unmet(w) == ""
	}
	judged := func(gates ...string) {
		for _, name := range gates {
			g := v.set.Gates[name]
			if !fits(g.When) {
				continue
			}
			if verdict, _, _ := v.gate(name, 0, false); settled && verdict == Passed {
				continue
			}
			for _, agent := range g.Agents {
				r.names[agent] = true
			}
		}
	}
	seen := map[string]bool{}
	next := []string{it.Step}
	if !brings && v.letIn() {
		next = append(next, v.flow.Start)
	}
	for len(next) != 0 {
		name := next[0]
		next = next[1:]
		s, ok := v.flow.Steps[name]
		if !ok || s.End || s.Park || seen[name] {
			continue
		}
		seen[name] = true
		next = append(next, s.Pass)
		here := name == it.Step
		if !fits(s.When) && !(here && (!it.Began.IsZero() || it.Task != "")) {
			continue
		}
		if !brings || !here {
			r.names[s.Agent] = true
			judged(s.Needs...)
			if s.Agent != "" || s.Command != "" {
				r.reviewers(v.set.Actions)
			}
		}
		if s.revises() && !(here && it.Work != nil) {
			settled = false
		}
		judged(slices.Concat(s.Gates...)...)
		carried := brings && here && it.Task != ""
		if s.Queue != "" && !carried && !r.queued(s.Queue) && !r.flows[s.Queue] {
			r.flows[s.Queue] = true
			flow := v.set.Queues[s.Queue].Workflow
			r.walk(&Item{Version: it.Version, Workflow: flow, Step: v.set.Workflows[flow].Start}, false)
		}
		if brings {
			continue
		}
		next = append(next, s.Fail, cmp.Or(s.Stuck, v.flow.Stuck))
		if s.Hold != nil {
			next = append(next, s.Hold.To)
		}
		if s.Stories != nil {
			next = append(next, s.Stories.Cancelled)
		}
		if l := v.flow.Look; l != nil && name == v.flow.Place() {
			judged(l.Gate)
			next = slices.AppendSeq(next, maps.Values(l.To))
		}
		for _, route := range v.flow.Routes {
			if v.flow.covers(route, name) && fits(route.When) {
				judged(slices.Concat(route.Gates...)...)
				next = append(next, route.To)
			}
		}
	}
}

func (r reach) reviewers(a *Actions) {
	for _, kind := range CallKinds {
		if by := a.Of(kind); by != nil {
			r.names[by.Agent] = true
		}
	}
}

func (s Step) revises() bool {
	return s.Command != "" || s.Person != "" || len(s.Writes)+len(s.Commands) != 0
}
