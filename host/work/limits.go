package work

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) knows(head cloud.Head) bool { return f.Store.Holds(head.Sequence, head.Hash) }

func (f *Factory) Probe(name string, a factory.Agent) (account engine.Account, limit engine.Limit, p engine.Probe) {
	account = engine.Account{Agent: name, Program: a.Program, Model: a.Model}
	f.Book.View(func(_ engine.Applied, state engine.State) { limit, p = state.Limits[account], state.Probes[account] })
	return account, limit, p
}

func (f *Factory) probes(name string, a factory.Agent, now time.Time) bool {
	_, limit, p := f.Probe(name, a)
	if p.Asked == 0 || p.ID != f.Role.This() || !now.Before(limit.Until) {
		return false
	}
	if _, leads := f.Role.May(); !leads && !f.Role.Current() {
		return false
	}
	kept, err := f.Results()
	n := kept[name]
	return err == nil && !(a.Is(n.Agent) && n.Head.Sequence >= p.Asked && f.knows(n.Head))
}

func (f *Factory) limitedElsewhere(name string, a factory.Agent, now time.Time) bool {
	var p *engine.Probe
	last, _ := f.Book.Head()
	holds := func(head cloud.Head) bool { return head.Sequence > last || f.knows(head) }
	return slices.ContainsFunc(f.Role.Known(), func(h cloud.Host) bool {
		if h.This || h.Gone {
			return false
		}
		o, _ := factory.Offered(h)
		n := factory.HeardOf(o, name)
		if !a.Is(n.Agent) || n.State != cloud.AtLimit || !n.Named || !now.Before(n.Until) {
			return false
		}
		if p == nil {
			_, _, found := f.Probe(name, a)
			p = &found
		}
		return !n.Ended(*p, holds)
	})
}

type Hearing struct {
	Host  cloud.Host
	Offer factory.Offer
}

func (f *Factory) NoteLimits(ctx context.Context, hosts []cloud.Host, now time.Time) error {
	if f.Lacks(ctx) != nil {
		return nil
	}
	source, err := f.Source()
	if err != nil {
		return err
	}
	agents, err := f.AgentsAt(ctx, source)
	if err != nil {
		return err
	}
	var all []Hearing
	for _, h := range hosts {
		if h.Gone && !h.This {
			continue
		}
		o, _ := f.OfferOf(h)
		if h.This {
			kept, err := f.Results()
			if err != nil {
				return err
			}
			o.Heard, o.Absent = slices.Collect(maps.Values(kept)), f.AbsentOf(agents)
		}
		all = append(all, Hearing{h, o})
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if err := f.NoteLimit(name, agents[name], all, now); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) NoteLimit(name string, a factory.Agent, all []Hearing, now time.Time) error {
	account, limit, p := f.Probe(name, a)
	stands := now.Before(limit.Until)
	on := func(at Hearing) engine.AtMachine {
		return engine.AtMachine{Account: account, ID: at.Host.ID, Host: recordedAs(at.Host)}
	}
	said := func(at Hearing) error {
		n := factory.HeardOf(at.Offer, name)
		return f.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: on(at), Until: n.Until, Named: n.Named, Reason: n.Reason}, factory.Satelle)
	}
	from := p.SaidAt
	if p.AskedAt.After(from) {
		from = p.AskedAt
	}
	if !stands {
		from = time.Time{}
	}
	var latest *Hearing
	for i, at := range all {
		n := factory.HeardOf(at.Offer, name)
		if !a.Is(n.Agent) {
			continue
		}
		if stands && p.Said != 0 && n.Answered && n.Head.Sequence >= p.Said && f.knows(n.Head) {
			return f.Book.Note(engine.OpLimitEnded, "", on(at), factory.Satelle)
		}
		if n.State != cloud.AtLimit || !now.Before(n.Until) || n.Ended(p, f.knows) || !stands && !n.Named {
			continue
		}
		spot := factory.Spot{ID: at.Host.ID, Agent: name}
		if !stands && f.Told.Of[spot].State != cloud.AtLimit {
			continue
		}
		if told := f.Told.At[spot]; !stands && told.After(from) {
			from = told
		}
		if latest == nil || n.Until.After(factory.HeardOf(latest.Offer, name).Until) {
			latest = &all[i]
		}
	}
	if stands && latest != nil && factory.HeardOf(latest.Offer, name).Until.After(limit.Until) {
		return said(*latest)
	}
	if stands && !limit.Named || !stands && latest == nil || now.Sub(from) < a.AgainAfter() {
		return nil
	}
	asker, found := askerOf(name, a, p.ID, all)
	if !found {
		return nil
	}
	if !stands {
		if err := said(*latest); err != nil {
			return err
		}
	}
	return f.Book.Note(engine.OpLimitAsked, "", on(asker), factory.Satelle)
}

func askerOf(name string, a factory.Agent, last int64, all []Hearing) (asker Hearing, found bool) {
	order := func(at Hearing) int {
		rank := 0
		if !a.Is(factory.HeardOf(at.Offer, name).Agent) {
			rank = 2
		}
		if at.Host.ID <= last {
			rank++
		}
		return rank
	}
	may := slices.DeleteFunc(slices.Clone(all), func(at Hearing) bool {
		h, need := at.Host, factory.AgentOf(name)
		return !h.This && !h.Serves || h.Cannot() != "" || h.TakesNone() || !slices.Contains(at.Offer.Has, need) || at.Offer.Lacks[need] != "" || slices.Contains(at.Offer.Absent, name)
	})
	if len(may) == 0 {
		return Hearing{}, false
	}
	return slices.MinFunc(may, func(x, y Hearing) int {
		return cmp.Or(cmp.Compare(order(x), order(y)), cmp.Compare(x.Host.ID, y.Host.ID))
	}), true
}
