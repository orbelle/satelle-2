package engine

import (
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpShareLeft  = "share.left"
	OpShareEnded = "share.ended"
)

type sharing struct {
	Overdue bool `json:",omitempty"`
	Reason  string
}

func (a Applied) Leaves(machine, workflow string) (Duration, bool) {
	d, leaves := a.set(a.Current).MachinesLeave[machine][workflow]
	return d, leaves
}

func (a Applied) LeftByAny(workflow string) bool {
	for _, leaves := range a.set(a.Current).MachinesLeave {
		if _, left := leaves[workflow]; left {
			return true
		}
	}
	return false
}

func (c *checker) leaves() {
	for _, name := range slices.Sorted(maps.Keys(c.set.MachinesLeave)) {
		for _, workflow := range slices.Sorted(maps.Keys(c.set.MachinesLeave[name])) {
			if _, there := c.set.Workflows[workflow]; !there {
				c.faults.add("machines.%s.leaves names workflow %q, which is not there", name, workflow)
			}
		}
	}
}

func (b *Book) LeavesToOthers(a Action, by Actor) error {
	return b.shares(a.Item, OpShareLeft, sharing{Reason: "its work is ready, and no machine has taken it"}, by, func(applied Applied, it *Item) bool {
		return applied.LeftByAny(it.Workflow) && it.LeftSince.IsZero() && !it.Overdue && !it.Ended && !it.AtWork() && !it.rests(a)
	})
}

func (b *Book) Looks(id string, overdue bool, by Actor) error {
	return b.shares(id, OpShareEnded, sharing{overdue, "a machine looks for an answer"}, by, func(_ Applied, it *Item) bool {
		return !it.LeftSince.IsZero() || overdue && !it.Overdue
	})
}

func (b *Book) rests(due []Action, by Actor) error {
	var ids []string
	b.View(func(_ Applied, state State) {
		for _, id := range state.Live {
			it := state.Items[id]
			if !it.LeftSince.IsZero() && !slices.ContainsFunc(due, func(a Action) bool { return a.Item == id && !it.rests(a) }) {
				ids = append(ids, id)
			}
		}
	})
	for _, id := range ids {
		if err := b.shares(id, OpShareEnded, sharing{Reason: "none of its work is ready"}, by, func(_ Applied, it *Item) bool { return !it.LeftSince.IsZero() }); err != nil {
			return err
		}
	}
	return nil
}

func (b *Book) shares(id, op string, v sharing, by Actor, so func(Applied, *Item) bool) error {
	is := false
	b.View(func(applied Applied, state State) {
		it := state.Items[id]
		is = it != nil && so(applied, it)
	})
	if !is {
		return nil
	}
	return b.recordAll(by, "", func() ([]entry, error) {
		it := b.f.item(id)
		if it == nil || !so(b.f.applied, it) {
			return nil, nil
		}
		return []entry{{op, id, it.Step, v}}, nil
	})
}

func (it *Item) rests(a Action) bool {
	return a.Kind == KindWait || a.Kind == KindPerson || it.Waiting[key(a.Gate, a.Part)]
}

func (f *folder) shared(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	it := f.item(e.Subject)
	if err != nil || it == nil {
		return err
	}
	if e.Operation == OpShareLeft {
		it.LeftSince = at
		return nil
	}
	return with(e, func(v sharing) { it.taken(v.Overdue) })
}

func (it *Item) taken(overdue bool) {
	it.LeftSince = time.Time{}
	it.Overdue = it.Overdue || overdue
}
