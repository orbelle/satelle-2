package host

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/placing"
)

func (f *Factory) loadAt(h cloud.Host) (l cloud.Load) {
	last := f.loaded
	if !h.This {
		last = func() *cloud.Load {
			o, _ := offered(h)
			return o.Load
		}
	}
	if now := last(); now != nil {
		l = *now
	}
	return l
}

func (f *Factory) shortAt(h cloud.Host) *cloud.Shortage { return f.loadAt(h).Short }

func (f *Factory) outOfSpace(h cloud.Host) bool {
	l := f.loadAt(h)
	return l.Short != nil || len(l.OutOfRoom()) != 0
}

func (f *Factory) mayClear(a engine.Action) bool {
	of := f.machineOfTask(a.Item)
	return of != "" && f.outOfSpace(f.hostOf(of, f.role.known()))
}

func (f *Factory) whoIs(h cloud.Host) string {
	if h.This {
		return f.me()
	}
	return h.Worker()
}

func saidBack(held []cloud.Shortage) string {
	if len(held) == 0 {
		return ""
	}
	return "it is held back: " + cloud.Load{Held: held}.HeldBy()
}

func isAgents(a engine.Action) bool { return a.Kind == engine.KindAgent || a.Kind == engine.KindCold }

func (f *Factory) heldFor(h cloud.Host, a engine.Action) string {
	l := f.loadAt(h)
	held, room := l.Held, l.OutOfRoom()
	if len(held) == 0 || a.Kind == engine.KindCheck || len(room) != 0 && f.machineOfTask(a.Item) == f.whoIs(h) {
		return ""
	}
	if a.NoPlace {
		if len(room) == 0 || !isAgents(a) || !f.runsBeside(h, a) {
			return ""
		}
		return saidBack(room)
	}
	items := f.placedAt(h, a.Item)
	if _, has := items[a.Item]; has || len(items) == 0 && f.besidesAt(h).Places == 0 {
		return ""
	}
	return saidBack(held)
}

func (f *Factory) heldHere(a engine.Action) string { return f.heldFor(cloud.Host{This: true}, a) }

func (f *Factory) placedAt(h cloud.Host, id string) map[string][]engine.Action {
	c, err := f.Config(context.Background())
	if err != nil {
		return nil
	}
	if h.This {
		return f.busyHere(c)
	}
	items := f.has(c)[h.Worker()]
	if _, ok := f.busy(c)[h.Worker()][id]; !ok {
		delete(items, id)
	}
	return items
}

func (f *Factory) besidesAt(h cloud.Host) (others besides) {
	if !h.This {
		if o, _ := offered(h); o.Others != nil {
			others = *o.Others
		}
		return others
	}
	if p := f.pool(); p != nil {
		return p.besides(f.Root, time.Now())
	}
	if f.holder() != byService {
		return others
	}
	s, _ := readSharing()
	for root, items := range s.Held {
		if root != f.Root {
			others.Places += len(items)
		}
	}
	others.Runs = slices.ContainsFunc(s.Runs, func(root string) bool { return root != f.Root })
	return others
}

func (f *Factory) runsHere() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.live) != 0
}

func (f *Factory) runsBeside(h cloud.Host, a engine.Action) bool {
	for _, open := range f.held()[f.whoIs(h)] {
		if slices.ContainsFunc(open, func(o engine.Action) bool { return o.Kind != engine.KindCheck && !sameWork(o, a) }) {
			return true
		}
	}
	return h.This && f.runsHere() || f.besidesAt(h).Runs
}

func (f *Factory) startsAlone(a engine.Action) bool {
	room := f.loadAt(cloud.Host{This: true}).OutOfRoom()
	return a.NoPlace && isAgents(a) && len(room) != 0 && !f.mayClear(a)
}

func (f *Factory) keepSeats(c Config) {
	busy := f.busyHere(c)
	f.mu.Lock()
	defer f.mu.Unlock()
	was := f.seats
	f.seats = map[string]bool{}
	for id := range busy {
		if was == nil || was[id] || f.live[id] > len(f.quick[id]) {
			f.seats[id] = true
		}
	}
}

func (f *Factory) getsSeat(a engine.Action) (why string, got bool) {
	held := f.loadAt(cloud.Host{This: true}).Held
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seats == nil {
		return "", len(held) == 0
	}
	if len(held) != 0 && len(f.seats) != 0 && !f.seats[a.Item] {
		return saidBack(held), false
	}
	f.seats[a.Item] = true
	return "", true
}

func (f *Factory) shortFor(h cloud.Host, a engine.Action) string {
	short := f.shortAt(h)
	if short == nil || f.machineOfTask(a.Item) == f.whoIs(h) || h.This && f.staysOnPrime(a) {
		return ""
	}
	return "it is " + short.String()
}

func (f *Factory) shortHere(a engine.Action) string { return f.shortFor(cloud.Host{This: true}, a) }

func (f *Factory) keptBack(h cloud.Host, a engine.Action) string {
	return cmp.Or(f.shortFor(h, a), f.heldFor(h, a))
}

func (f *Factory) shortages(c Config, a engine.Action) (whys string) {
	if !f.role.many() {
		if why := f.keptBack(cloud.Host{This: true}, a); why != "" {
			return "; " + why
		}
		return ""
	}
	ctx := context.Background()
	hosts, w := f.role.known(), f.workFor(ctx, c, nil, a)
	for _, h := range hosts {
		m := f.machineFor(ctx, c, w, h, offer{}, false, nil)
		if h.Gone || placing.Says(w, m, placing.PrimeOnly, placing.Rests, placing.Role, placing.Bound).Why != "" {
			continue
		}
		if why := f.keptBack(h, a); why != "" {
			whys += "; " + cloud.Short(h.Worker(), hosts) + ": " + why
		}
	}
	return whys
}

func (f *Factory) withoutShort(full []string) []string {
	hosts := f.role.known()
	return slices.DeleteFunc(slices.Clone(full), func(who string) bool { return f.outOfSpace(f.hostOf(who, hosts)) })
}
