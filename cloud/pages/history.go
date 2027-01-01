package pages

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var errNoHistory = cloud.Refuse(http.StatusServiceUnavailable, "The history of this item cannot be read now. Ask again in a moment.")

func (k *kept) misses(err error) {
	if err != nil {
		k.fails(errNoHistory)
	}
}

type side struct {
	*engine.Tale
	log []uint64
}

func (k *kept) side(id string) *side {
	k.tellsAll(id)
	return k.sides[id]
}

func (k *kept) tellsAll(ids ...string) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return k.sides[id] != nil })
	if len(ids) == 0 {
		return
	}
	k.worded(ids...)
	k.talesOf(ids...)
	for _, id := range ids {
		k.sides[id] = &side{Tale: k.tales[id]}
	}
}

func (k *kept) log(id string) []uint64 {
	s := k.side(id)
	if s.log == nil && !k.unread {
		log, err := k.live.Log(id, s.Took)
		k.misses(err)
		s.log = append([]uint64{}, log...)
	}
	return s.log
}

func (k *kept) tale(id string) *engine.Tale {
	k.talesOf(id)
	return k.tales[id]
}

func (k *kept) talesOf(ids ...string) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return k.tales[id] != nil })
	if len(ids) == 0 {
		return
	}
	if !k.unread {
		all, err := k.live.Tales(ids)
		k.misses(err)
		for _, one := range all {
			k.tales[one.ID] = one.Tale
		}
	}
	for _, id := range ids {
		if k.tales[id] == nil {
			k.tales[id] = &engine.Tale{}
		}
	}
}

func (k *kept) about(id string, sequence uint64) bool {
	e, there := k.hasSaid(sequence)
	return there && (e.Subject == id || slices.Contains(taken(e), id))
}

func (k *kept) events(id string, sequences ...uint64) (found []ledger.Event) {
	if k.unread {
		return nil
	}
	k.misses(k.asksFor(sequences))
	for _, sequence := range sequences {
		if k.about(id, sequence) {
			found = append(found, k.said[sequence])
		}
	}
	return found
}

func (k *kept) event(id string, sequence uint64) (e ledger.Event) {
	if found := k.events(id, sequence); len(found) != 0 {
		e = found[0]
	}
	return e
}

func (k *kept) actAt(id string, sequence uint64) string {
	if e := k.event(id, sequence); cloud.ActID(e.Session) {
		return e.Session
	}
	return ""
}

func (k *kept) passed(it *engine.Item, set *engine.Set) bool {
	flow, start := set.Workflows[it.Workflow], k.tale(it.ID).Start
	begins := flow.Steps[flow.Start]
	return start != nil && slices.ContainsFunc(start.Left, func(left engine.Departure) bool {
		k.fails(k.book.Needs(left.Version))
		k.sees()
		then := k.applied.Sets[left.Version]
		if then.Workflows[it.Workflow].Start != flow.Start || !reflect.DeepEqual(then.Workflows[it.Workflow].Steps[flow.Start], begins) {
			return false
		}
		to := flow.Steps[left.To]
		let := begins.Pass == "" && !to.End && !to.Park && left.All
		return (left.Passed || let) && !slices.ContainsFunc(slices.Concat(begins.Gates...), func(gate string) bool { return !reflect.DeepEqual(then.Gates[gate], set.Gates[gate]) })
	})
}

func (k *kept) replied(about string, action uint64) (r engine.Replied, at uint64) {
	q := k.exchanged(about, action)
	if q == nil {
		return r, 0
	}
	k.events(about, q.Asked, q.At)
	asked, answer := k.event(about, q.Asked), k.event(about, q.At)
	if asked.Sequence != q.Asked || answer.Sequence != q.At {
		return r, 0
	}
	var call engine.Call
	if said := answeredIn(asked); said != nil {
		call = said.Question
	} else {
		var result engine.Result
		if json.Unmarshal([]byte(asked.Evidence), &result) == nil && result.Call != nil {
			call = *result.Call
		}
	}
	if said := answeredIn(answer); said != nil {
		r = engine.Replied{ID: said.ID, Step: answer.Station, Answer: said.Answer, Note: said.Note, By: answer.Actor}
	} else if q.At != 0 {
		json.Unmarshal([]byte(answer.Evidence), &r)
		r.By = answer.Actor
	}
	r.Call = call
	return r, q.At
}
