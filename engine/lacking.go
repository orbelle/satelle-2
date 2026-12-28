package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const OpMachineChanged = "story.machine-changed"

type Lacking struct {
	Step    string
	Gate    string `json:",omitempty"`
	Worker  string
	Machine string
	Why     string
	At      time.Time
	Event   uint64
}

type machineChanged struct {
	Host   string
	Reason string
	Events []uint64
}

func (it *Item) lacks(open Attempt, why, host string, at time.Time, event uint64) {
	now := Lacking{it.Step, open.Gate, open.Worker, cmp.Or(open.Machine, host), why, at, event}
	it.Lacks = append(slices.DeleteFunc(slices.Clone(it.Lacks), func(l Lacking) bool {
		return l.Step == now.Step && l.Gate == now.Gate && l.Worker == now.Worker && l.Machine == now.Machine
	}), now)
}

func (b *Book) MachineChanged(id, machine, reason string, is func(Lacking) bool, by Actor) error {
	return b.on(id, by, RightChange, func(v view) (entry, error) {
		if strings.TrimSpace(reason) == "" {
			return entry{}, refuse("say what has changed at %s", machine)
		}
		var events []uint64
		for _, l := range v.it.Lacks {
			if is(l) {
				events = append(events, l.Event)
			}
		}
		if len(events) == 0 {
			return entry{}, refuse("no step and no gate of %s is kept from %s", id, machine)
		}
		return entry{OpMachineChanged, id, v.it.Step, machineChanged{machine, reason, events}}, nil
	})
}

func (f *folder) machineChanged(e ledger.Event) error {
	it := f.item(e.Subject)
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	return with(e, func(v machineChanged) {
		it.Lacks = slices.DeleteFunc(slices.Clone(it.Lacks), func(l Lacking) bool { return slices.Contains(v.Events, l.Event) })
	})
}
