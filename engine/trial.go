package engine

import (
	"cmp"
	"slices"
	"time"
)

type Trials struct {
	Ends    []string
	Secrets []string
}

type Commit struct {
	Title string    `json:",omitempty"`
	Date  time.Time `json:",omitzero"`
}

type Trial struct {
	Commit  string
	By      string
	Ends    []string
	Secrets []string `json:",omitempty"`
	Result  Verdict  `json:",omitempty"`
	Reason  string   `json:",omitempty"`
}

type triedEvent struct {
	Created
	Set     *Set
	Head    Commit   `json:",omitzero"`
	Ends    []string `json:",omitempty"`
	Secrets []string `json:",omitempty"`
}

func (it *Item) ends(v Verdict, reason string) {
	it.Trial.Result, it.Trial.Reason = v, reason
}

func (b *Book) Try(id string, c Created, set *Set, by Actor) error {
	if _, err := Check(set); err != nil {
		return err
	}
	return b.record(by, RightChange, func() (entry, error) {
		allowed := b.f.applied.set(b.f.applied.Current).Trial
		if allowed == nil {
			return entry{}, refuse("a trial is refused: what is applied does not say at which step one ends and which secrets it may use")
		}
		c.Workflow, c.Version = cmp.Or(c.Workflow, set.Choose(c.Category, c.Tags, c.Repository)), set.Version()
		flow, ok := set.Workflows[c.Workflow]
		if !ok {
			return entry{}, refuse("%s has no workflow: commit %s has no workflow %q", id, set.Source, c.Workflow)
		}
		if err := set.fits(flow, allowed.Ends, allowed.Secrets); err != nil {
			return entry{}, err
		}
		if id == "" || b.f.state.Items[id] != nil {
			return entry{}, refuse("a new item needs an ID of its own, and %q is not one", id)
		}
		return entry{OpTried, id, flow.Start, triedEvent{c, set, set.Commit, allowed.Ends, allowed.Secrets}}, nil
	})
}

func (s *Set) fits(w Workflow, ends, secrets []string) error {
	unfit := func(step, format string, args ...any) error {
		return refuse("a trial cannot run on commit %s: workflow %s, step %s: %s", s.Source, w.Name, step, refuse(format, args...))
	}
	seen, order := map[string]bool{}, []string{}
	reach := func(names ...string) {
		for _, name := range names {
			if name != "" && name != Prior && !seen[name] {
				seen[name] = true
				order = append(order, name)
			}
		}
	}
	reach(w.Start)
	stops := false
	for i := 0; i < len(order); i++ {
		name := order[i]
		step, last := w.Steps[name], slices.Contains(ends, order[i])
		if end := w.after(name, ends); end != "" {
			return unfit(name, "a trial ends at %s, which leads to it, and it is reached another way", end)
		}
		uses := []string{}
		of := func(gates [][]string) {
			for _, gate := range slices.Concat(gates...) {
				uses = append(uses, s.Gates[gate].Secrets...)
			}
		}
		uses = append(uses, step.Secrets...)
		of(append(slices.Clone(step.Gates), step.Needs))
		reach(step.Fail)
		if step.Hold != nil {
			reach(step.Hold.To)
		}
		if step.Stories != nil {
			reach(step.Stories.Cancelled)
		}
		if !step.End && !step.Park {
			reach(cmp.Or(step.Stuck, w.Stuck))
		}
		for _, r := range w.Routes {
			if w.covers(r, name) {
				of(r.Gates)
				reach(r.To)
			}
		}
		for _, secret := range uses {
			if !slices.Contains(secrets, secret) {
				return unfit(name, "it uses secret %s, which a trial may not", secret)
			}
		}
		switch {
		case last:
			stops = true
		case step.Queue != "":
			return unfit(name, "it enters queue %s, and a trial enters none", step.Queue)
		case w.Steps[step.Pass].End:
			return unfit(name, "it passes to %s before a step where a trial ends", step.Pass)
		default:
			reach(step.Pass)
		}
	}
	if !stops {
		return refuse("a trial cannot run on commit %s: workflow %s reaches no step where a trial ends", s.Source, w.Name)
	}
	return nil
}

func (w Workflow) after(name string, ends []string) string {
	for _, end := range ends {
		if _, ok := w.Steps[end]; ok && w.passes(end, name) && !w.passes(name, end) {
			return end
		}
	}
	return ""
}

func (w Workflow) passes(from, to string) bool {
	seen := []string{}
	for at := w.Steps[from].Pass; at != "" && !slices.Contains(seen, at); at = w.Steps[at].Pass {
		if at == to {
			return true
		}
		seen = append(seen, at)
	}
	return false
}

func (v view) last() bool { return v.it.Trial != nil && slices.Contains(v.it.Trial.Ends, v.it.Step) }

func (v view) onto() string {
	if v.it.Trial != nil {
		return v.it.Version
	}
	return v.applied.Current
}

func (v view) changes(a *Action, onto string) {
	if a.Onto = onto; onto != v.it.Version {
		a.Commit = v.applied.set(onto).Source
	}
}

func (a Applied) Strays(it *Item) bool {
	return it.Trial == nil && !it.Ended && !it.Process && a.set(it.Version).Workflows[it.Workflow].has(it.Step) && !a.set(a.Current).Workflows[it.Workflow].has(it.Step)
}
