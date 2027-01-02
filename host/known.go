package host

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
	"github.com/orbelle/satelle/v2/host/placing"
)

func saysOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (f *Factory) known(ctx context.Context, c Config, unread error, a engine.Action) (placing.Work, func() []placing.Machine) {
	w := f.workFor(ctx, c, unread, a)
	return w, func() []placing.Machine {
		if w.Several {
			return f.several(ctx, c, w, w.Hosts, false)
		}
		o := f.able.offer(nil)
		o.Check = f.checkNow()
		return []placing.Machine{f.single(ctx, c, w, o, true)}
	}
}

func (f *Factory) workFor(ctx context.Context, c Config, unread error, a engine.Action) placing.Work {
	target, err := f.target(a.Item)
	w := placing.Work{Action: a, Repository: target, Applies: f.applies(a), ByRole: f.byRole(a), Several: f.role.many(), Hosts: f.role.known(), Workers: []string{f.me()}}
	if w.Several {
		w.Unread, w.Workers = saysOf(err), nil
		for _, h := range w.Hosts {
			w.Workers = append(w.Workers, h.Worker())
		}
	}
	w.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Lacks:
			k.Why = saysOf(f.lacks(ctx))
		case placing.Overran:
			k.Why = saysOf(f.overran(ctx))
		case placing.Drains:
			if i := slices.IndexFunc(w.Hosts, func(h cloud.Host) bool { return f.drainsOn(h, a.Item) }); i >= 0 {
				k.Why = fmt.Sprintf("%s still works on %s", cloud.Short(w.Hosts[i].Worker(), w.Hosts), a.Item)
			}
		case placing.Replaced:
			if unread == nil && f.replaced(ctx, c) != "" {
				k.Why = heldBack
			}
		case placing.Words:
			k.Why = f.unoffered(a, f.able.offer(nil), true).Why
		case placing.Limit:
			return f.atLimit(ctx, a)
		case placing.Settings:
			k.Why = saysOf(unread)
		case placing.UnknownRun:
			k.Why = f.unknownRun(a.Item)
		case placing.Pace:
			k.Why = f.paced(c, a)
		case placing.Files:
			k.Why = f.filesWait(ctx, a)
		}
		return k
	}
	return w
}

func (f *Factory) atLimit(ctx context.Context, a engine.Action) placing.Answer {
	if !isAgents(a) {
		return placing.Answer{}
	}
	who, err := f.author(ctx, a)
	var waits engine.Waits
	if errors.As(err, &waits) {
		return placing.Answer{Why: waits.Error()}
	}
	return placing.Answer{Agent: who.Agent}
}

func (f *Factory) several(ctx context.Context, c Config, w placing.Work, hosts []cloud.Host, byOffer bool) (machines []placing.Machine) {
	a, r, busy, has := w.Action, f.inForce(c), f.busy(c), f.has(c)
	for _, h := range hosts {
		who := f.workerAt(h)
		held := maps.Clone(has[who])
		if _, ok := busy[who][a.Item]; !ok {
			delete(held, a.Item)
		}
		o, said := f.offerOf(h)
		m := f.machineFor(ctx, c, w, h, o, said, held)
		if byOffer {
			m.Knows = f.roomByOffer(ctx, m, held)
		}
		m.Name = cloud.Short(who, hosts)
		m.Server, m.Used, m.Further = f.typeAt(r, h) == engine.Server, len(placesIn(held)), placeFor(a, held[a.Item]) != a.Item
		_, m.Has = held[a.Item]
		if s := a.Second; s != nil {
			m.First = firstAt(s, h)
			m.Ended = m.First && f.hasEnded(h, s)
		}
		machines = append(machines, m)
	}
	return machines
}

func (f *Factory) machineFor(ctx context.Context, c Config, w placing.Work, h cloud.Host, o offer, said bool, held map[string][]engine.Action) placing.Machine {
	who := f.workerAt(h)
	m := placing.Machine{Host: h, Offer: o, Said: said, Worker: who}
	m.Needs = func(a engine.Action) placing.Needed {
		return placing.Needed{Said: f.needsAt(ctx, h, o, a, w.Repository)}
	}
	m.Missing = func() []string {
		if _, is, parts := placing.Withheld(o.Check); is == wanting {
			return parts
		}
		return append(slices.DeleteFunc(missingIn(o, f.needsAt(ctx, h, o, w.Action, w.Repository)), isWord), f.missingCommands(ctx, o, w.Action)...)
	}
	m.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Rests:
			k.Why = f.rests(f.inForce(c), h, a)
		case placing.Role:
			k.Why = f.lacksRole(a, h, h.This)
		case placing.KeptAway:
			k.Why = f.keptAway(a, h)
		case placing.Duty:
			k.Why = f.barred(h, a)
		case placing.Bound:
			k.Why = f.bound(a.Item, who)
		case placing.NoRepository:
			if h.This && !f.role.started {
				return k
			}
			remote, err := f.filesRemote(ctx)
			switch {
			case err != nil && !h.This:
				k.Why = err.Error()
			case err != nil || remote != "":
			case h.This:
				k.Why = "the files of an item with no repository would be lost with this machine"
			default:
				k.Why = "the factory has no git remote that brings the files of an item with no repository to it"
			}
		case placing.WithoutAgents:
			k.Why = f.withoutAgents(a, h)
		case placing.Agent:
			k.Agent, k.Why, k.Is = f.doneBy(ctx, o, a)
		case placing.Leaves:
			k.Why = f.leavesTo(a, h)
		case placing.PassedOver:
			k.Why = f.passedOver(a, who)
		case placing.Turn:
			k.Why = f.turnAt(f.inForce(c), h, a)
		case placing.Unsent:
			if k.Why = f.unsent(a, w.Repository); k.Why != "" && f.onItsWay(a) {
				k.Is = sending
			}
		case placing.KeptBack:
			k.Why = f.keptBack(h, a)
		case placing.Room:
			if a.Kind == ofTalk {
				k.Why = f.talksAtOnce(ctx, who, a)
			} else if h.This {
				k.Why, k.Is = crowdedOr(f.room(ctx, a))
			} else {
				k.Why, k.Is = f.freeAt(ctx, h, o, a, held)
			}
		}
		return k
	}
	return m
}

func (f *Factory) single(ctx context.Context, c Config, w placing.Work, o offer, said bool) placing.Machine {
	m := f.machineFor(ctx, c, w, cloud.Host{This: true}, o, said, nil)
	knows, needed := m.Knows, func(a engine.Action) []string {
		return slices.Concat(f.repositoryNeeds(o, a, w.Repository), f.secretsFor(c, a), f.equipmentFor(ctx, c, a))
	}
	m.Needs = func(a engine.Action) placing.Needed {
		_, err := f.target(a.Item)
		return placing.Needed{Unread: saysOf(err), There: needed(a), Said: slices.Concat(f.wordsNeeded(a), f.able.ofTools(f.secretsFor(c, a)), f.equipmentFor(ctx, c, a))}
	}
	m.Missing = func() []string {
		if _, is, parts := placing.Withheld(o.Check); is == wanting {
			return parts
		}
		a, missing := w.Action, missingIn(o, needed(w.Action))
		if agents, err := f.aloneOffer(ctx); err == nil && a.Agent != "" {
			missing = slices.Concat(missing, missingIn(agents, []string{f.needOf(ctx, a.Item, a.Agent)}), f.missingCommands(ctx, agents, a))
		}
		return missing
	}
	m.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Role:
			if k = knows(r, a); k.Why != "" {
				bare := f.withoutCommits(a)
				f.crew(false, func(c query.Crew) { k.Why = cmp.Or(c.WithoutRole(a, bare), k.Why) })
			}
			return k
		case placing.KeptAway:
			k.Why = f.keptAway(a, f.here())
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

func (f *Factory) fromFiles(ctx context.Context, c Config, lacks error, serving bool, a engine.Action) (placing.Work, func() []placing.Machine) {
	w, o := f.workFor(ctx, c, nil, a), offer{Lacks: map[string]string{}}
	ofWork := w.Knows
	w.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Lacks:
			k.Why = saysOf(lacks)
			return k
		case placing.Words:
			if serving {
				k.Why = f.unoffered(a, f.ownWords(), true).Why
			}
			return k
		case placing.Overran, placing.Files:
			return k
		}
		return ofWork(r, a)
	}
	if serving {
		o.Check = cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns})
		for _, l := range f.lacking() {
			o.Lacks[l.What] = l.Why
		}
		for _, p := range o.Check.Parts {
			if p.Reads {
				o.Has = append(o.Has, p.Name+toRead)
			}
		}
	}
	m := f.single(ctx, c, w, o, serving)
	knows, needs := m.Knows, m.Needs
	m.Needs = func(a engine.Action) (n placing.Needed) {
		if serving {
			n = needs(a)
			n.Said = nil
		}
		return n
	}
	m.Knows = func(r placing.Rule, a engine.Action) placing.Answer {
		if r == placing.PassedOver {
			return placing.Answer{}
		}
		return knows(r, a)
	}
	return w, func() []placing.Machine { return []placing.Machine{m} }
}

func (f *Factory) roomByOffer(ctx context.Context, m placing.Machine, held map[string][]engine.Action) func(placing.Rule, engine.Action) placing.Answer {
	knows := m.Knows
	return func(r placing.Rule, a engine.Action) (k placing.Answer) {
		if r != placing.Room {
			return knows(r, a)
		}
		k.Why, k.Is = f.freeAt(ctx, m.Host, m.Offer, a, held)
		return k
	}
}
