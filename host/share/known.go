package share

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/host/work"
)

func SaysOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (f *Factory) known(ctx context.Context, c factory.Config, unread error, a engine.Action) (placing.Work, func() []placing.Machine) {
	w := f.WorkFor(ctx, c, unread, a)
	return w, func() []placing.Machine {
		if w.Several {
			return f.Several(ctx, c, w, w.Hosts, false)
		}
		o := f.Able.Offer(nil)
		o.Check = f.CheckNow()
		return []placing.Machine{f.Single(ctx, c, w, o, true)}
	}
}

func (f *Factory) WorkFor(ctx context.Context, c factory.Config, unread error, a engine.Action) placing.Work {
	target, err := f.Target(a.Item)
	w := placing.Work{Action: a, Repository: target, Applies: f.Applies(a), Several: f.Role.Many(), Hosts: f.Role.Known(), Workers: []string{f.Me()}}
	if w.Several {
		w.Unread, w.Workers = SaysOf(err), nil
		for _, h := range w.Hosts {
			w.Workers = append(w.Workers, h.Worker())
		}
	}
	w.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Lacks:
			k.Why = SaysOf(f.Lacks(ctx))
		case placing.Overran:
			k.Why = SaysOf(f.Overran(ctx))
		case placing.Drains:
			if i := slices.IndexFunc(w.Hosts, func(h cloud.Host) bool { return f.drainsOn(h, a.Item) }); i >= 0 {
				k.Why = fmt.Sprintf("%s still works on %s", cloud.Short(w.Hosts[i].Worker(), w.Hosts), a.Item)
			}
		case placing.Replaced:
			if unread == nil && f.Replaced(ctx, c) != "" {
				k.Why = HeldBack
			}
		case placing.Words:
			k.Why = f.Unoffered(a, f.Able.Offer(nil), true).Why
		case placing.Limit:
			return f.atLimit(ctx, a)
		case placing.Settings:
			k.Why = SaysOf(unread)
		case placing.UnknownRun:
			k.Why = f.unknownRun(a.Item)
		case placing.Pace:
			k.Why = f.Paced(c, a)
		case placing.Files:
			k.Why = f.filesWait(ctx, a)
		}
		return k
	}
	return w
}

func (f *Factory) atLimit(ctx context.Context, a engine.Action) placing.Answer {
	if !work.IsAgents(a) {
		return placing.Answer{}
	}
	who, err := f.Author(ctx, a)
	var waits engine.Waits
	if errors.As(err, &waits) {
		return placing.Answer{Why: waits.Error()}
	}
	return placing.Answer{Agent: who.Agent}
}

func (f *Factory) Several(ctx context.Context, c factory.Config, w placing.Work, hosts []cloud.Host, byOffer bool) (machines []placing.Machine) {
	a, r, busy, has := w.Action, f.InForce(c), f.Busy(c), f.Has(c)
	for _, h := range hosts {
		who := f.WorkerAt(h)
		held := maps.Clone(has[who])
		if _, ok := busy[who][a.Item]; !ok {
			delete(held, a.Item)
		}
		o, said := f.OfferOf(h)
		m := f.MachineFor(ctx, c, w, h, o, said, held)
		if byOffer {
			m.Knows = f.roomByOffer(ctx, m, held)
		}
		m.Name = cloud.Short(who, hosts)
		m.Server, m.Used, m.Further = f.typeAt(r, h) == engine.Server, len(work.PlacesIn(held)), work.PlaceFor(a, held[a.Item]) != a.Item
		_, m.Has = held[a.Item]
		if s := a.Second; s != nil {
			m.First = firstAt(s, h)
			m.Ended = m.First && f.hasEnded(h, s)
		}
		machines = append(machines, m)
	}
	return machines
}

func (f *Factory) MachineFor(ctx context.Context, c factory.Config, w placing.Work, h cloud.Host, o factory.Offer, said bool, held map[string][]engine.Action) placing.Machine {
	who := f.WorkerAt(h)
	m := placing.Machine{Host: h, Offer: o, Said: said, Worker: who}
	m.Needs = func(a engine.Action) placing.Needed {
		return placing.Needed{Said: f.needsAt(ctx, h, a, w.Repository)}
	}
	m.Missing = func() []string {
		if _, is, parts := placing.Withheld(o.Check); is == Wanting {
			return parts
		}
		return append(slices.DeleteFunc(factory.MissingIn(o, f.needsAt(ctx, h, w.Action, w.Repository)), IsWord), f.MissingCommands(ctx, o, w.Action)...)
	}
	m.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Rests:
			k.Why = f.Rests(f.InForce(c), h, a)
		case placing.Role:
			k.Why = f.LacksRole(a, h, h.This)
		case placing.KeptAway:
			k.Why = f.KeptAway(a, h)
		case placing.Duty:
			k.Why = f.Barred(h, a)
		case placing.Bound:
			k.Why = f.bound(a.Item, who)
		case placing.NoRepository:
			if f.Role.Started {
				if remote, err := f.FilesRemote(ctx); err == nil && remote == "" {
					k.Why = "the files of an item with no repository would be lost with this machine"
				}
			}
		case placing.WithoutAgents:
			k.Why = f.withoutAgents(a, h)
		case placing.Agent:
			k.Agent, k.Why, k.Is = f.doneBy(ctx, o, a)
		case placing.Leaves:
			k.Why = f.LeavesTo(a, h)
		case placing.PassedOver:
			k.Why = f.PassedOver(a, who)
		case placing.Turn:
			k.Why = f.TurnAt(f.InForce(c), h, a)
		case placing.Unsent:
			if k.Why = f.unsent(a, w.Repository); k.Why != "" && f.onItsWay(a) {
				k.Is = sending
			}
		case placing.KeptBack:
			k.Why = f.KeptBack(h, a)
		case placing.Room:
			if h.This {
				k.Why, k.Is = crowdedOr(f.Room(ctx, a))
			} else {
				k.Why, k.Is = f.FreeAt(ctx, h, o, a, held)
			}
		}
		return k
	}
	return m
}

func (f *Factory) Single(ctx context.Context, c factory.Config, w placing.Work, o factory.Offer, said bool) placing.Machine {
	m := f.MachineFor(ctx, c, w, cloud.Host{This: true}, o, said, nil)
	knows, needed := m.Knows, func(a engine.Action) []string {
		return slices.Concat(factory.RepositoryParts(w.Repository), f.SecretsFor(c, a), f.EquipmentFor(ctx, c, a))
	}
	m.Needs = func(a engine.Action) placing.Needed {
		_, err := f.Target(a.Item)
		return placing.Needed{Unread: SaysOf(err), There: needed(a), Said: slices.Concat(f.wordsNeeded(a), f.Able.OfTools(f.SecretsFor(c, a)), f.EquipmentFor(ctx, c, a))}
	}
	m.Missing = func() []string {
		if _, is, parts := placing.Withheld(o.Check); is == Wanting {
			return parts
		}
		a, missing := w.Action, factory.MissingIn(o, needed(w.Action))
		if agents, err := f.aloneOffer(ctx); err == nil && a.Agent != "" {
			missing = slices.Concat(missing, factory.MissingIn(agents, []string{f.NeedOf(ctx, a.Item, a.Agent)}), f.MissingCommands(ctx, agents, a))
		}
		return missing
	}
	m.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Role:
			if k = knows(r, a); k.Why != "" {
				f.Crew(false, func(c query.Crew) { k.Why = cmp.Or(c.WithoutRole(a, false), k.Why) })
			}
			return k
		case placing.KeptAway:
			k.Why = f.KeptAway(a, f.Here())
			return k
		case placing.Duty:
			return k
		case placing.Agent:
			agents, err := f.aloneOffer(ctx)
			if err != nil {
				return placing.Answer{Why: err.Error()}
			}
			k.Agent, k.Why, k.Is = f.doneBy(ctx, agents, a)
			return k
		}
		return knows(r, a)
	}
	return m
}

func (f *Factory) roomByOffer(ctx context.Context, m placing.Machine, held map[string][]engine.Action) func(placing.Rule, engine.Action) placing.Answer {
	knows := m.Knows
	return func(r placing.Rule, a engine.Action) (k placing.Answer) {
		if r != placing.Room {
			return knows(r, a)
		}
		k.Why, k.Is = f.FreeAt(ctx, m.Host, m.Offer, a, held)
		return k
	}
}
