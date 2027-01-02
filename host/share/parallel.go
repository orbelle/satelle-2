package share

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const Patient = time.Minute

func (f *Factory) Meets(id, why string, full bool, at ...string) error {
	o := factory.Obstacle{Why: why, Full: full, At: at}
	if why != "" {
		o.Since = time.Now()
		if last, ok := f.Waits.Load(id); ok && last.(factory.Obstacle).Why != "" && !last.(factory.Obstacle).Since.IsZero() {
			o.Since = last.(factory.Obstacle).Since
		}
	}
	f.Waits.Store(id, o)
	if why == "" || time.Since(o.Since) < Patient || !f.Keeps(id) {
		return nil
	}
	return f.Book.Note(engine.OpLeft, id, engine.Action{Reason: factory.Veil(why)}, factory.Satelle)
}

func (f *Factory) LeavesForTurn(a engine.Action, why string) error {
	due, err := f.Book.Due()
	if err != nil {
		return err
	}
	due = slices.DeleteFunc(due, func(o engine.Action) bool { return o.Item != a.Item })
	if !engine.OnlyWaits(due, func(o engine.Action) bool { return f.TurnOf(o) != "" }) {
		return nil
	}
	if err := f.Meets(a.Item, why, false); err != nil || !f.Keeps(a.Item) {
		return err
	}
	return f.Book.Note(engine.OpLeft, a.Item, engine.Action{Reason: factory.Veil(why)}, factory.Satelle)
}

func (f *Factory) waitsForTurn(c factory.Config) func(engine.Action) bool {
	if f.Role.Many() {
		return func(a engine.Action) bool { return f.TurnOf(a) != "" }
	}
	full := f.TurnAt(f.InForce(c), cloud.Host{This: true}, engine.Action{Heavy: true}) != ""
	return func(a engine.Action) bool { return a.Heavy && full }
}

func (f *Factory) Keeps(id string) bool {
	c, err := f.Config(context.Background())
	if err != nil || c.Parallel == nil {
		return false
	}
	_, ok := f.Placed()[id]
	return ok
}

func (f *Factory) atWork(c factory.Config) map[string]bool { return together(f.Has(c)) }

func together(has map[string]map[string][]engine.Action) map[string]bool {
	working := map[string]bool{}
	for _, items := range has {
		for id := range items {
			working[id] = true
		}
	}
	return working
}

func (f *Factory) Paced(c factory.Config, a engine.Action) string {
	why, _ := f.PacedBy(c, a)
	if why == "" {
		return ""
	}
	r := f.InForce(c)
	if c.Parallel.Limit == 0 {
		stays := f.StaysOnPrime(a)
		f.Crew(false, func(c query.Crew) { why += c.Resting(r, a, stays) })
	}
	return why + f.shortages(c, a)
}

func (f *Factory) Parallel(c factory.Config) engine.Parallel {
	p := *c.Parallel
	if p.Limit != 0 {
		return p
	}
	r := f.InForce(c)
	var has map[string]map[string][]engine.Action
	adds := func(most, number int, who string) int {
		if most != 0 {
			return most
		}
		if has == nil {
			has = f.Has(c)
		}
		return max(number, len(has[who]))
	}
	for _, h := range f.Role.Known() {
		o, ok := f.OfferOf(h)
		if !ok || !h.Serves || h.Gone || h.TakesNone() || h.Cannot() != "" {
			continue
		}
		switch {
		case h.This:
			p.Limit += adds(c.Machine.Most, f.Number(c), f.Me())
		case f.TakesNothing(r, h):
			p.Limit += adds(0, 0, h.Worker())
		case o.Load != nil:
			p.Limit += adds(r.Most(h.Machine, h.MaxStories()), o.Load.Number, h.Worker())
		default:
			p.Limit += adds(r.Most(h.Machine, h.MaxStories()), o.Items, h.Worker())
		}
	}
	if p.Limit == 0 {
		p.Limit = adds(c.Machine.Most, f.Number(c), f.Me())
	}
	p.Reach, p.Waiting = p.Limit, cmp.Or(p.Waiting, p.Limit)
	return p
}

func (f *Factory) PacedBy(c factory.Config, a engine.Action) (why string, short bool) {
	if c.Parallel == nil || a.NoPlace || f.MayClear(a) {
		return "", false
	}
	if of := f.MachineOfTask(a.Item); of != "" && c.Parallel.Limit == 0 && f.TakesNothing(f.InForce(c), f.HostOf(of, f.Role.Known())) {
		return "", false
	}
	for _, items := range f.Busy(c) {
		if _, ok := items[a.Item]; ok {
			return "", false
		}
	}
	working := f.atWork(c)
	delete(working, a.Item)
	p, turn := f.Parallel(c), f.waitsForTurn(c)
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

func (f *Factory) capacity(c factory.Config) (number int, why string) {
	has := f.Has(c)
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
	if !f.Role.Many() {
		takes, most := f.Allows(c)
		adds("this machine", f.Me(), takes, most, f.Loaded())
		return number, whys[0]
	}
	hosts, r := f.Role.Known(), f.InForce(c)
	for _, h := range hosts {
		name, who := cloud.Short(h.Worker(), hosts), h.Worker()
		if h.This && !h.TakesNone() {
			takes, most := f.Allows(c)
			adds(name, who, takes, most, f.Loaded())
			continue
		}
		o, ok := factory.Offered(h)
		if !ok || !h.Serves || h.TakesNone() || h.Cannot() != "" || f.TakesNothing(r, h) {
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

func (f *Factory) NotePace(ctx context.Context) error {
	if f.Lacks(ctx) != nil {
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
		p = f.Parallel(c)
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
	return f.Book.Note(engine.OpParallel, "", pace, factory.Satelle)
}
