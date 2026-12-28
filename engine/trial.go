package engine

import (
	"cmp"
	"fmt"
	"maps"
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
	Story   string `json:",omitempty"`
	Step    string `json:",omitempty"`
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
	Raiser  raiser   `json:",omitzero"`
}

type raiser struct{ Item, Step string }

func (it *Item) ends(v Verdict, reason string) {
	it.Trial.Result, it.Trial.Reason = v, reason
}

func (s State) under(commit string) string {
	for _, id := range slices.Backward(s.Live) {
		if it := s.Items[id]; !it.IsTask() && it.Trial == nil && it.Revision.ID == commit && !it.Revision.bare() {
			return id
		}
	}
	return ""
}

func (v view) unwanted() string {
	if v.it.Trial == nil {
		return ""
	}
	story, commit := v.state.Items[v.it.Trial.Story], v.it.Trial.Commit
	switch {
	case story == nil:
		return ""
	case story.Ended:
		return fmt.Sprintf("the trial is over: %s ended at %s", story.ID, story.Step)
	case story.Revision.ID != "" && story.Revision.ID != commit:
		return fmt.Sprintf("the trial is over: commit %.12s of %s was replaced by %.12s", commit, story.ID, story.Revision.ID)
	}
	return ""
}

func (v view) stuck() (reason string, since time.Time, is bool) {
	it := v.it
	if it.Trial == nil || it.Ended {
		return "", time.Time{}, false
	}
	awaits, asks := v.awaits()
	aside, set := SetAside(v.applied, v.state, it.ID)
	if since = aside.Since; since.IsZero() {
		since = it.Entered
	}
	switch {
	case it.Paused != nil:
		return v.onHold(), since, true
	case it.Call != nil:
		return awaits, since, set
	}
	for _, key := range slices.Sorted(maps.Keys(it.Open)) {
		if open := it.Open[key]; person(open) {
			return WorkOf(open.Gate) + " asks " + open.Person, open.Started, true
		}
	}
	switch {
	case it.Request != nil:
		return "", time.Time{}, false
	case it.Stay != "":
		return it.Stay, since, true
	case set:
		return cmp.Or(it.Last.Reason, awaits), since, true
	}
	return awaits, since, asks
}

func UnderTrial(applied Applied, state State, id string) *Item {
	it := state.Items[id]
	if it == nil || it.Trial == nil || deciding(applied, state, time.Time{}).view(it).unwanted() != "" {
		return nil
	}
	return state.Items[it.Trial.Story]
}

func CannotGoOn(trial, step, reason string) string {
	return fmt.Sprintf("its trial %s at %s cannot go on: %s", trial, step, reason)
}

func StuckTrials(applied Applied, state State, now time.Time) (all []Entry) {
	d := deciding(applied, state, now)
	for _, id := range state.Order {
		v := d.view(state.Items[id])
		reason, since, is := v.stuck()
		if story := UnderTrial(applied, state, id); is && story != nil {
			all = append(all, Entry{ID: story.ID, Title: story.Title, Step: story.Step, What: CannotGoOn(id, v.it.Step, reason), Since: since})
		}
	}
	return all
}

func MayTry(applied Applied, state State, item string) error {
	_, err := deciding(applied, state, time.Time{}).raiser(item)
	return err
}

func (d decider) raiser(item string) (view, error) {
	v, err := d.open(item)
	switch {
	case err != nil:
		return v, err
	case v.it.Trial != nil:
		return v, refuse("%s is a trial, and a trial raises none", item)
	case v.step.Trials == 0:
		return v, refuse("step %s of workflow %s has no trials, so its script raises none", v.it.Step, v.it.Workflow)
	case v.it.Open[""].Kind != KindCommand:
		return v, refuse("the command of step %s of %s is not under way, and only that raises a trial", v.it.Step, item)
	}
	return v, nil
}

func (v view) mayRaise(commit string) error {
	it := v.it
	if it.Revision.ID == "" || it.Revision.bare() {
		return refuse("%s has no commit of its own to try", it.ID)
	}
	if commit != it.Revision.ID {
		return refuse("commit %.12s is not the one of %s, which is at %.12s, and its script raises trials of no other", commit, it.ID, it.Revision.ID)
	}
	raised := 0
	for _, other := range v.state.Items {
		if t := other.Trial; t != nil && t.Step != "" && t.Commit == commit {
			raised++
		}
	}
	if raised >= v.step.Trials {
		return refuse("scripts have raised %d trials of commit %.12s, and step %s allows %d", raised, commit, it.Step, v.step.Trials)
	}
	return nil
}

func (b *Book) Admit(item, id, to, reason string, by Actor) error {
	return b.leaving(id, by, func(v view) (entry, error) {
		if _, err := v.raiser(item); err != nil {
			return entry{}, err
		}
		if t := v.it.Trial; t == nil || t.Step == "" || t.Story != item {
			return entry{}, refuse("%s is no trial that a script of %s raised, and it moves nothing else", id, item)
		}
		if why := v.unwanted(); why != "" {
			return entry{}, refuse("%s", why)
		}
		if to != v.flow.Place() || !v.flow.Before(v.it.Step) {
			return entry{}, refuse("%s is at %s, and a script only lets a trial in to %s, from a step before it", id, v.it.Step, v.flow.Place())
		}
		if !v.reviewed() {
			return entry{}, refuse("%s is not let in: what step %s asks for has not passed", id, v.it.Step)
		}
		if err := v.applied.MayLead(by, v.it); err != nil {
			return entry{}, err
		}
		return v.admit(v.take(to, "", reason, by))
	})
}

func (v view) reviewed() bool {
	it, groups := v.it, append([][]string{v.step.Needs}, v.step.Gates...)
	if !v.step.works() && len(slices.Concat(groups...)) == 0 || len(it.Open) != 0 || it.Stay != "" {
		return false
	}
	if v.step.works() && (it.Work == nil || it.Work.Verdict != Passed) {
		return false
	}
	verdict, _, _ := v.judge(groups, it.EnteredBy, false)
	return verdict == Passed
}

func (b *Book) Try(id string, c Created, set *Set, by Actor) error {
	return b.try(id, c, set, by, func() (raiser, error) { return raiser{}, nil })
}

func (b *Book) TryFor(item, id string, c Created, set *Set, by Actor) error {
	return b.try(id, c, set, by, func() (raiser, error) {
		v, err := deciding(b.f.applied, b.f.state, b.now()).raiser(item)
		if err == nil {
			err = v.mayRaise(set.Source)
		}
		if err != nil {
			return raiser{}, err
		}
		return raiser{item, v.it.Step}, nil
	})
}

func (b *Book) try(id string, c Created, set *Set, by Actor, raises func() (raiser, error)) error {
	if _, err := Check(set); err != nil {
		return err
	}
	return b.record(by, RightChange, func() (entry, error) {
		allowed := b.f.applied.set(b.f.applied.Current).Trial
		if allowed == nil {
			return entry{}, refuse("a trial is refused: what is applied does not say at which step one ends and which secrets it may use")
		}
		from, err := raises()
		if err != nil {
			return entry{}, err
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
		return entry{OpTried, id, flow.Start, triedEvent{c, set, set.Commit, allowed.Ends, allowed.Secrets, from}}, nil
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
		of(append(slices.Clone(step.Gates), step.Needs, step.BeforePush))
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
