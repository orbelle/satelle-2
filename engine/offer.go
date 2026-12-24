package engine

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const Orchestrator = staff.Orchestrator

type Way struct {
	To string
	At []string
}

func (a Applied) Person(name string) (Actor, bool) {
	crew := a.staff()
	return Actor{Name: name, Kind: ledger.KindPerson, Roles: append(crew.RolesOf(name), Orchestrator)}, crew.Named(name)
}

func (a Applied) PersonOf(name, maker string) (Actor, bool) {
	by, named := a.madeBy(maker).Person(name)
	by.Maker = maker
	return by, named
}

func Client(name, person string) Actor {
	return Actor{Name: name, Kind: ledger.KindAgent, Roles: []string{Orchestrator}, For: person}
}

func Routes(applied Applied, state State, id string, by Actor) (ways []Way) {
	it := state.Items[id]
	if it == nil || applied.MayLead(by, it) != nil {
		return nil
	}
	v := deciding(applied, state, time.Time{}).view(it)
	may := func(to, at string) bool {
		_, err := v.take(to, at, "", by)
		return err == nil
	}
	for _, r := range v.flow.Routes {
		w := Way{To: r.To}
		if r.To == Prior {
			w.To = it.Prior
		}
		if w.To == "" || slices.ContainsFunc(ways, func(o Way) bool { return o.To == w.To }) {
			continue
		}
		if !may(w.To, "") {
			steps := applied.set(v.onto()).Workflows[it.Workflow].Steps
			for _, at := range slices.Sorted(maps.Keys(steps)) {
				if may(w.To, at) {
					w.At = append(w.At, at)
				}
			}
			if len(w.At) == 0 {
				continue
			}
		}
		ways = append(ways, w)
	}
	return ways
}

func Rewordable(applied Applied, state State, id string, by Actor) error {
	v, err := deciding(applied, state, time.Time{}).open(id)
	if err != nil {
		return err
	}
	return cmp.Or(v.rewordable(), applied.MayLead(by, v.it))
}

func Pausable(applied Applied, state State, id string, by Actor) error {
	v, err := deciding(applied, state, time.Time{}).open(id)
	if err != nil {
		return err
	}
	return cmp.Or(v.pausable(by), applied.MayLead(by, v.it))
}

func Unpausable(applied Applied, state State, id string, by Actor) error {
	v, err := deciding(applied, state, time.Time{}).open(id)
	if err != nil {
		return err
	}
	return cmp.Or(v.unpausable(by), applied.MayLead(by, v.it))
}

func Asks(applied Applied, it *Item, by Actor) (open []Attempt) {
	if applied.MayLead(by, it) != nil {
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(it.Open)) {
		if a := it.Open[k]; a.asks(by) {
			open = append(open, a)
		}
	}
	return open
}

func (a Attempt) asks(by Actor) bool {
	return a.Kind == KindPerson && by.Kind == ledger.KindPerson && by.is(a.Person)
}

func MayStart(applied Applied, a Action, by Actor) bool {
	return (a.Kind == KindOffer || a.Kind == KindEarly) && applied.starts(a, by, a.Kind != KindOffer) == nil
}

func (a Applied) starts(due Action, by Actor, demand bool) error {
	allowed := by.is(due.Person)
	if due.Person == ledger.KindPerson {
		allowed = by.Kind == ledger.KindPerson
	}
	if due.Kind == KindOffer && !allowed {
		return refuse("queue %s is started by %s, and %s is not one", due.Queue, due.Person, by.Name)
	}
	may := a.set(due.Version).Queues[due.Queue].By
	if demand && len(may) != 0 && !slices.ContainsFunc(may, by.is) {
		return refuse("queue %s is started on demand by %s, and %s is not one", due.Queue, strings.Join(may, " or "), by.Name)
	}
	return nil
}
