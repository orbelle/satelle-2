package host

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const patient = time.Minute

func assume(p *engine.Parallel) string {
	p.History = cmp.Or(p.History, engine.Duration(7*24*time.Hour))
	p.Least = cmp.Or(p.Least, 5)
	p.Raise = cmp.Or(p.Raise, engine.Duration(6*time.Hour))
	p.Waiting = cmp.Or(p.Waiting, p.Limit)
	switch {
	case p.Least < 3:
		return fmt.Sprintf("parallel.least is %d, and fewer than 3 stories tell nothing", p.Least)
	case p.Waiting < 0:
		return fmt.Sprintf("parallel.waiting is %d, and the least is 1", p.Waiting)
	}
	return ""
}

func (f *Factory) meets(id, why string, full bool, at ...string) error {
	o := obstacle{why: why, full: full, at: at}
	if why != "" {
		o.since = time.Now()
		if last, ok := f.waits.Load(id); ok && last.(obstacle).why != "" && !last.(obstacle).since.IsZero() {
			o.since = last.(obstacle).since
		}
	}
	f.waits.Store(id, o)
	if why == "" || time.Since(o.since) < patient || !f.keeps(id) {
		return nil
	}
	return f.Book.Note(engine.OpLeft, id, engine.Action{Reason: veil(why)}, satelle)
}

func (f *Factory) leavesForTurn(a engine.Action, why string) error {
	due, err := f.Book.Due()
	if err != nil {
		return err
	}
	due = slices.DeleteFunc(due, func(o engine.Action) bool { return o.Item != a.Item })
	if !engine.OnlyWaits(due, func(o engine.Action) bool { return f.turnOf(o) != "" }) {
		return nil
	}
	if err := f.meets(a.Item, why, false); err != nil || !f.keeps(a.Item) {
		return err
	}
	return f.Book.Note(engine.OpLeft, a.Item, engine.Action{Reason: veil(why)}, satelle)
}

func (f *Factory) waitsForTurn(c Config) func(engine.Action) bool {
	if f.role.many() {
		return func(a engine.Action) bool { return f.turnOf(a) != "" }
	}
	full := f.turnAt(f.inForce(c), cloud.Host{This: true}, engine.Action{Heavy: true}) != ""
	return func(a engine.Action) bool { return a.Heavy && full }
}

func (f *Factory) placed() map[string]string {
	placed := map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			it := state.Items[id]
			if it.Place == "" || it.AtWork() {
				continue
			}
			placed[id] = it.Place
			if it.Place == worker {
				placed[id] = f.me()
			}
		}
	})
	return placed
}

func (f *Factory) keeps(id string) bool {
	c, err := f.Config(context.Background())
	if err != nil || c.Parallel == nil {
		return false
	}
	_, ok := f.placed()[id]
	return ok
}

func needsNoPlace(a engine.Action) bool { return a.NoPlace }

func placedOf(held map[string]map[string][]engine.Action) map[string]map[string][]engine.Action {
	busy := map[string]map[string][]engine.Action{}
	for who, items := range held {
		busy[who] = map[string][]engine.Action{}
		for id, open := range items {
			if open = slices.DeleteFunc(slices.Clone(open), needsNoPlace); len(open) != 0 {
				busy[who][id] = open
			}
		}
	}
	return busy
}

func apartFrom(busy map[string]map[string][]engine.Action) map[string]map[string][]engine.Action {
	apart := make(map[string]map[string][]engine.Action, len(busy))
	for who, items := range busy {
		apart[who] = maps.Clone(items)
	}
	return apart
}

func (f *Factory) busy(c Config) map[string]map[string][]engine.Action {
	_, busy := f.heldNow()
	if c.Parallel == nil {
		return busy
	}
	busy = apartFrom(busy)
	for id, who := range f.placed() {
		if busy[who] == nil {
			busy[who] = map[string][]engine.Action{}
		}
		busy[who][id] = nil
	}
	return busy
}

func (f *Factory) has(c Config) map[string]map[string][]engine.Action {
	has, held := apartFrom(f.busy(c)), f.held()
	add := func(who, id string) {
		if has[who] == nil {
			has[who] = map[string][]engine.Action{}
		}
		has[who][id] = has[who][id]
	}
	me := f.me()
	f.mu.Lock()
	for id, runs := range f.live {
		if runs > len(f.quick[id]) {
			add(me, id)
		}
	}
	f.mu.Unlock()
	for _, h := range f.role.known() {
		if o, _ := offered(h); !h.This && !h.Gone {
			for _, id := range o.Drains {
				if open := held[h.Worker()][id]; !slices.ContainsFunc(open, needsNoPlace) || len(has[h.Worker()][id]) != 0 {
					add(h.Worker(), id)
				}
			}
		}
	}
	return has
}

func (f *Factory) atWork(c Config) map[string]bool { return together(f.has(c)) }

func together(has map[string]map[string][]engine.Action) map[string]bool {
	working := map[string]bool{}
	for _, items := range has {
		for id := range items {
			working[id] = true
		}
	}
	return working
}

func (f *Factory) paced(c Config, a engine.Action) string {
	why, _ := f.pacedBy(c, a)
	if why == "" {
		return ""
	}
	r := f.inForce(c)
	if c.Parallel.Limit == 0 {
		stays := f.staysOnPrime(a)
		f.crew(false, func(c query.Crew) { why += c.Resting(r, a, stays) })
	}
	return why + f.shortages(c, a)
}

func (f *Factory) parallel(c Config) engine.Parallel {
	p := *c.Parallel
	if p.Limit != 0 {
		return p
	}
	r := f.inForce(c)
	var has map[string]map[string][]engine.Action
	adds := func(most, number int, who string) int {
		if most != 0 {
			return most
		}
		if has == nil {
			has = f.has(c)
		}
		return max(number, len(has[who]))
	}
	for _, h := range f.role.known() {
		o, ok := f.offerOf(h)
		if !ok || !h.Serves || h.Gone || h.TakesNone() || h.Cannot() != "" {
			continue
		}
		switch {
		case h.This:
			p.Limit += adds(c.Machine.Most, f.number(c), f.me())
		case f.takesNothing(r, h):
			p.Limit += adds(0, 0, h.Worker())
		case o.Load != nil:
			p.Limit += adds(r.Most(h.Machine, h.MaxStories()), o.Load.Number, h.Worker())
		default:
			p.Limit += adds(r.Most(h.Machine, h.MaxStories()), o.Items, h.Worker())
		}
	}
	if p.Limit == 0 {
		p.Limit = adds(c.Machine.Most, f.number(c), f.me())
	}
	p.Reach, p.Waiting = p.Limit, cmp.Or(p.Waiting, p.Limit)
	return p
}

func (f *Factory) pacedBy(c Config, a engine.Action) (why string, short bool) {
	if c.Parallel == nil || a.NoPlace || f.mayClear(a) {
		return "", false
	}
	if of := f.machineOfTask(a.Item); of != "" && c.Parallel.Limit == 0 && f.takesNothing(f.inForce(c), f.hostOf(of, f.role.known())) {
		return "", false
	}
	for _, items := range f.busy(c) {
		if _, ok := items[a.Item]; ok {
			return "", false
		}
	}
	working := f.atWork(c)
	delete(working, a.Item)
	p, turn := f.parallel(c), f.waitsForTurn(c)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		pace := p.Now(state.Pace)
		most := pace.Number
		if len(working) >= most {
			why = fmt.Sprintf("the factory works on %d of %d items", len(working), most)
			short = pace.Short()
			return
		}
		it := state.Items[a.Item]
		now := time.Now()
		if it == nil || !applied.New(it) || state.InOrder(a.Item) || applied.Urgent(state, now, a.Item) {
			return
		}
		waiting := applied.FlowWithout(state, now, turn).Waiting
		if fewer := max(1, most-max(0, waiting-p.Waiting)); len(working) >= fewer {
			why = fmt.Sprintf("the factory works on %d items, and starts a new one below %d while %d begun ones wait", len(working), fewer, waiting)
		}
	})
	return why, short
}

func (f *Factory) capacity(c Config) (number int, why string) {
	has := f.has(c)
	number = len(together(has))
	var whys []string
	adds := func(name, who string, takes, most int, l *cloud.Load) {
		works := len(has[who])
		number += max(0, takes-works)
		said := fmt.Sprintf("%s takes %d of at most %d", name, takes, most)
		if works > takes {
			said += fmt.Sprintf(" and works on %d", works)
		}
		if l != nil {
			said += ", " + l.Why
		}
		whys = append(whys, said)
	}
	if !f.role.many() {
		takes, most := f.allows(c)
		adds("this machine", f.me(), takes, most, f.loaded())
		return number, whys[0]
	}
	hosts, r := f.role.known(), f.inForce(c)
	for _, h := range hosts {
		name, who := cloud.Short(h.Worker(), hosts), h.Worker()
		if h.This && !h.TakesNone() {
			takes, most := f.allows(c)
			adds(name, who, takes, most, f.loaded())
			continue
		}
		o, ok := offered(h)
		if !ok || !h.Serves || h.TakesNone() || h.Cannot() != "" || f.takesNothing(r, h) {
			if works := len(has[who]); works != 0 {
				whys = append(whys, fmt.Sprintf("%s takes nothing new and works on %d", name, works))
			}
			continue
		}
		most := o.Items
		if o.Load != nil {
			most = max(most, o.Load.Most)
		}
		adds(name, who, o.Items, most, o.Load)
	}
	return number, strings.Join(whys, "; ")
}

func (f *Factory) notePace(ctx context.Context) error {
	if f.lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	var pace engine.Pace
	var changed bool
	var p engine.Parallel
	if c.Parallel != nil {
		p = f.parallel(c)
	}
	load, why := f.capacity(c)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if c.Parallel == nil {
			pace, changed = engine.Pace{Reason: "parallel is not set any more"}, state.Pace.Limit != 0
			return
		}
		pace, changed = applied.Pace(state, time.Now(), p, load, why)
	})
	if !changed {
		return nil
	}
	return f.Book.Note(engine.OpParallel, "", pace, satelle)
}
