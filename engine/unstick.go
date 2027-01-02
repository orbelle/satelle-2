package engine

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
)

func (a Applied) holds(name string) bool {
	return name == Orchestrator || slices.ContainsFunc(a.staff().Names(), func(who string) bool {
		by, _ := a.Person(who)
		return by.is(name) && !a.Service(who)
	})
}

func (v view) isOpen(r Route) bool {
	return len(r.By) == 0 || slices.ContainsFunc(r.By, func(name string) bool { return name == ledger.KindSatelle || v.applied.holds(name) })
}

func (v view) askingNobody(among func(gate string) bool) (persons []string) {
	for _, open := range v.it.Open {
		if open.Kind == KindPerson && among(open.Gate) && !v.applied.holds(open.Person) && !v.set.Gates[open.Gate].lets(open, Client(Orchestrator, "")) {
			persons = append(persons, open.Person)
		}
	}
	return persons
}

func (v view) asksNobody(among func(gate string) bool) bool { return len(v.askingNobody(among)) != 0 }

func anyGate(string) bool { return true }

func (v view) judging() bool {
	return v.it.Request != nil && !v.queues() && !v.asksNobody(func(gate string) bool { return slices.Contains(slices.Concat(v.it.Request.Gates...), gate) })
}

func (v view) with(by Actor) view {
	v.applied = v.applied.madeBy(by.Maker)
	return v
}

func (v view) nobodys() bool {
	waits := v.step.Park || v.asksNobody(anyGate)
	return waits && v.it.Trial == nil && !v.it.Ended && !v.it.Process && !slices.ContainsFunc(v.routes(), v.isOpen)
}

func (v view) unsticker(by Actor) (string, error) {
	if _, named := v.applied.PersonOf(by.account(), by.Maker); !named || by.Kind != ledger.KindPerson {
		return "", refuse("%s is ended or taken on only by a person of this factory with the right %s, and %s is not one", v.it.ID, RightAnswer, by.Name)
	}
	return v.applied.role(by, RightAnswer)
}

func (b *Book) unsticks(id string, by Actor, build func() (entry, error)) error {
	help := ""
	err := b.judged(by, func() (string, error) {
		help = ""
		if v, err := b.view(id); err == nil && v.with(by).nobodys() {
			v = v.with(by)
			help = v.help()
			return v.unsticker(by)
		}
		return b.f.applied.works(by, b.f.item(id))
	}, b.lifts(build))
	var refusal Refusal
	if help == "" || !errors.As(err, &refusal) {
		return err
	}
	refusal += Refusal("; " + help)
	if errors.As(err, new(Crowded)) {
		return Crowded{refusal}
	}
	return refusal
}

func (v view) unstuck(a Action, reason string) (Action, error) {
	if blank(reason) {
		return a, refuse("no route from %s is open to anybody, and to end %s or take it on needs a reason", v.it.Step, v.it.ID)
	}
	a.Reason = noted(reason, fmt.Sprintf("no route from %s was open to anybody", v.it.Step))
	a.Unstuck = true
	return a, nil
}

func (v view) leave(to, step, reason string, by Actor) (entry, error) {
	if !v.flow.Steps[to].End || !v.with(by).nobodys() {
		return v.take(to, step, reason, by)
	}
	v.flow.Routes = slices.Clone(v.flow.Routes)
	for i := range v.flow.Routes {
		v.flow.Routes[i].By = nil
	}
	e, err := v.take(to, step, reason, by)
	if err != nil {
		return entry{}, err
	}
	e.payload, err = v.unstuck(e.payload.(Action), reason)
	return e, err
}

func (v view) adopts(step, reason string, by Actor) (entry, error) {
	to, onto, err := v.resume(step, "")
	if err != nil {
		return entry{}, err
	}
	if err := v.skips(to); err != nil {
		return entry{}, err
	}
	a, err := v.unstuck(v.base("", reason), reason)
	a.To, a.By = to, by.Name
	v.changes(&a, onto)
	return v.admit(entry{OpAdopted, v.it.ID, v.it.Step, a}, err)
}

func (v view) skips(step string) error {
	v.set = v.applied.set(v.onto())
	flow := v.set.Workflows[v.it.Workflow]
	if step == flow.Start {
		return nil
	}
	lacks := func(groups [][]string) string {
		for _, name := range slices.Concat(groups...) {
			if v.unmet(v.set.Gates[name].When) != "" {
				continue
			}
			if verdict, _, _ := v.gate(name, 0, false); verdict != Passed {
				return name
			}
		}
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(flow.Steps)) {
		s := flow.Steps[name]
		before := flow.passes(name, step) && !flow.passes(step, name) || !flow.reach(flow.Start, name)[step]
		if name == step || !before {
			continue
		}
		if gate := lacks(append(slices.Clone(s.Gates), s.Needs)); gate != "" {
			return refuse("%s cannot go on at %s: gate %s of step %s has not passed for its revision", v.it.ID, step, gate, name)
		}
	}
	reached := flow
	reached.Routes = slices.DeleteFunc(slices.Clone(flow.Routes), func(r Route) bool { return lacks(r.Gates) != "" })
	if flow.reach(flow.Start, "")[step] && !reached.reach(flow.Start, "")[step] {
		return refuse("%s cannot go on at %s: only a route leads there whose gates have not passed for its revision", v.it.ID, step)
	}
	return nil
}

func (v view) ways() (ends, steps []string) {
	if v.judging() {
		return nil, nil
	}
	for _, r := range v.routes() {
		if v.flow.Steps[r.To].End && (v.it.Request == nil || v.queues()) {
			ends = include(ends, r.To)
		}
	}
	if v.it.Version != v.applied.Current {
		flow := v.applied.set(v.onto()).Workflows[v.it.Workflow]
		for _, name := range slices.Sorted(maps.Keys(flow.Steps)) {
			if flow.has(name) && v.skips(name) == nil {
				steps = append(steps, name)
			}
		}
	}
	return ends, steps
}

func (v view) help() string {
	ends, steps := v.ways()
	var ways []string
	for _, to := range ends {
		ways = append(ways, fmt.Sprintf("satelle move %s %s REASON", v.it.ID, to))
	}
	if len(steps) != 0 {
		ways = append(ways, fmt.Sprintf("satelle move %s STEP --adopt REASON, where STEP is %s", v.it.ID, strings.Join(steps, " or ")))
	}
	if len(ways) == 0 {
		return ""
	}
	return fmt.Sprintf("no route from %s is open to anybody, so a person with the right %s can use %s", v.it.Step, RightAnswer, strings.Join(ways, ", or "))
}

func (v view) sticking() string {
	names := v.askingNobody(anyGate)
	for _, r := range v.routes() {
		names = append(names, r.By...)
	}
	slices.Sort(names)
	whom := strings.Join(slices.Compact(names), " or ")
	said := fmt.Sprintf("%s is stuck at %s, which waits for %s: ", v.it.ID, v.it.Step, whom)
	if v.judging() {
		said += fmt.Sprintf("its move to %s is being judged, and if that does not pass: ", v.it.Request.To)
		it := *v.it
		it.Request = nil
		v.it = &it
	}
	return said + cmp.Or(v.help(), "satelle move can neither end it nor take it on now, and it can go on once a commit is applied whose people hold "+whom)
}

func (d decider) sticks(version string, set *Set, by Actor) (notes []string) {
	after := deciding(d.applied, d.state, d.now)
	after.applied.Current = version
	after.applied.Sets = maps.Clone(d.applied.Sets)
	after.applied.Sets[version] = set
	for _, id := range d.state.Live {
		it := d.state.Items[id]
		if v := after.view(it).with(by); v.nobodys() && !d.view(it).with(by).nobodys() {
			notes = append(notes, v.sticking())
		}
	}
	return notes
}
