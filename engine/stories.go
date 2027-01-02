package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

type Given struct {
	New  []NewStory `json:",omitempty"`
	Open []string   `json:",omitempty"`
}

type NewStory struct {
	ID string
	Created
}

type Linked struct {
	ID   string
	Step string
}

func (s State) Linked(ids []string) (all []Linked) {
	for _, id := range ids {
		if it := s.Items[id]; it != nil {
			all = append(all, Linked{id, it.Step})
		}
	}
	return all
}

func (c Created) Fault(known func(repository string) bool) error {
	if c.Title == "" {
		return refuse("title is missing")
	}
	if c.Repository != "" && !known(c.Repository) {
		return refuse("repository %q is not in satelle.toml", c.Repository)
	}
	return nil
}

func (it *Item) Source(means func(kind, host string) string) Origin {
	return it.raisedBy(means).With(it.Origin)
}

func (it *Item) raisedBy(means func(kind, host string) string) Origin {
	switch {
	case it.Queue != "":
		return Origin{Source: "a queue", Name: it.Queue}
	case it.Run != nil:
		return Origin{Source: "a schedule", Name: it.Run.Schedule}
	case it.Raised.Item != "" && it.Raised.Kind == ledger.KindSatelle:
		return Origin{Source: "a step", Name: it.Raised.Item}
	}
	return Origin{Source: means(it.Raised.Kind, it.Raised.Host), Name: it.Raised.By}
}

func (it *Item) joins(from *Item) {
	it.From = include(slices.Clone(it.From), from.ID)
	from.Stories = include(slices.Clone(from.Stories), it.ID)
}

func (b *Book) raises(v view, r Result, by Actor) (raised []entry, err error) {
	may, all := v.step.Raises, slices.Clone(v.it.Stories)
	if may == nil || r.Gate != "" {
		return nil, refuse("it gave stories, and step %s has no raises", v.it.Step)
	}
	for _, id := range r.Stories.Open {
		if slices.Contains(all, id) {
			continue
		}
		if why := v.unjoined(id); why != "" {
			return nil, refuse("story %q cannot be joined: %s", id, why)
		}
		all = append(all, id)
	}
	set := b.f.applied.set(b.f.applied.Current)
	ahead := 0
	for i, s := range r.Stories.New {
		at := func(err error) error { return refuse("story %d, %q, cannot be raised: %v", i+1, s.Title, err) }
		if err := s.Fault(func(name string) bool { return len(set.Repositories) == 0 || slices.Contains(set.Repositories, name) }); err != nil {
			return nil, at(err)
		}
		s.From = v.it.ID
		n, err := b.raise(s.ID, s.Created, by, "", ahead)
		if err != nil {
			return nil, at(err)
		}
		if slices.Contains(all, s.ID) {
			return nil, at(refuse("its ID %s is given twice", s.ID))
		}
		workflow := n.payload.(Created).Workflow
		if !slices.Contains(may.Workflows, workflow) {
			return nil, at(refuse("it comes to workflow %s, and this step raises only for %s", workflow, strings.Join(may.Workflows, ", ")))
		}
		if flow := set.Workflows[workflow]; flow.Place() == flow.Start {
			ahead++
		}
		all, raised = append(all, s.ID), append(raised, n)
	}
	if len(all) > may.Most && len(all) > len(v.it.Stories) {
		return nil, refuse("%s would have %d stories, and the most is %d", v.it.ID, len(all), may.Most)
	}
	return raised, nil
}

func (v view) unjoined(id string) string {
	it := v.state.Items[id]
	switch {
	case it == nil:
		return "there is no such story"
	case id == v.it.ID:
		return "it is the item itself"
	case it.IsTask():
		return "it is a task"
	case it.Trial != nil:
		return "it is a trial"
	case it.Process:
		return "it is a request about the process"
	case it.Ended:
		return "it has ended at " + it.Step
	case v.state.within(it, v.it.ID, map[string]bool{}):
		return fmt.Sprintf("%s is one of its own stories, and each would wait for the other", v.it.ID)
	}
	return ""
}

func (s State) within(it *Item, id string, seen map[string]bool) bool {
	return slices.ContainsFunc(it.Stories, func(of string) bool {
		if of == id || seen[of] {
			return of == id
		}
		seen[of] = true
		return s.within(s.Items[of], id, seen)
	})
}

func (v view) open() []Linked {
	return slices.DeleteFunc(v.state.Linked(v.it.Stories), func(l Linked) bool { return v.state.Items[l.ID].Ended })
}

func AwaitsStories(applied Applied, state State, id string) bool {
	it := state.Items[id]
	if it == nil || it.Ended {
		return false
	}
	v := deciding(applied, state, time.Time{}).view(it)
	return v.step.Stories != nil && len(v.open()) != 0
}

func said(stories []Linked) string {
	var all []string
	for _, l := range stories {
		all = append(all, l.ID+" at "+l.Step)
	}
	return strings.Join(all, ", ")
}

func (v view) awaitsStories() string { return "waits for its stories: " + said(v.open()) }

func (v view) gathers() []Action {
	if len(v.open()) != 0 {
		var on []string
		for _, l := range v.open() {
			on = append(on, l.ID)
		}
		return v.wait(v.forItems(on...), "%s", v.awaitsStories())
	}
	all := v.state.Linked(v.it.Stories)
	reason := "its stories have ended: " + said(all)
	if slices.ContainsFunc(all, func(l Linked) bool { return slices.Contains(v.step.Stories.Done, l.Step) }) {
		return v.settle(Passed, []string{reason}, nil)
	}
	if len(all) == 0 {
		reason = "it has no stories"
	}
	if v.last() {
		return []Action{v.base(KindEnd, reason)}
	}
	return v.move(v.step.Stories.Cancelled, CauseNone, reason, "", nil)
}
