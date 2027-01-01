package work

import (
	"context"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) loadAt(h cloud.Host) (l cloud.Load) {
	last := f.Loaded
	if !h.This {
		last = func() *cloud.Load {
			o, _ := factory.Offered(h)
			return o.Load
		}
	}
	if now := last(); now != nil {
		l = *now
	}
	return l
}

func (f *Factory) ShortAt(h cloud.Host) *cloud.Shortage { return f.loadAt(h).Short }

func (f *Factory) OutOfSpace(h cloud.Host) bool {
	l := f.loadAt(h)
	return l.Short != nil || len(l.OutOfRoom()) != 0
}

func (f *Factory) MayClear(a engine.Action) bool {
	of := f.MachineOfTask(a.Item)
	return of != "" && f.OutOfSpace(f.HostOf(of, f.Role.Known()))
}

func (f *Factory) whoIs(h cloud.Host) string {
	if h.This {
		return f.Me()
	}
	return h.Worker()
}

func saidBack(held []cloud.Shortage) string {
	if len(held) == 0 {
		return ""
	}
	return "it is held back: " + cloud.Load{Held: held}.HeldBy()
}

func IsAgents(a engine.Action) bool { return a.Kind == engine.KindAgent || a.Kind == engine.KindCold }

func (f *Factory) HeldFor(h cloud.Host, a engine.Action) string {
	l := f.loadAt(h)
	held, room := l.Held, l.OutOfRoom()
	if len(held) == 0 || a.Kind == engine.KindCheck || len(room) != 0 && f.MachineOfTask(a.Item) == f.whoIs(h) {
		return ""
	}
	if a.NoPlace {
		if len(room) == 0 || !IsAgents(a) || !f.runsBeside(h, a) {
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

func (f *Factory) heldHere(a engine.Action) string { return f.HeldFor(cloud.Host{This: true}, a) }

func (f *Factory) placedAt(h cloud.Host, id string) map[string][]engine.Action {
	c, err := f.Config(context.Background())
	if err != nil {
		return nil
	}
	if h.This {
		return f.BusyHere(c)
	}
	items := f.Has(c)[h.Worker()]
	if _, ok := f.Busy(c)[h.Worker()][id]; !ok {
		delete(items, id)
	}
	return items
}

func (f *Factory) besidesAt(h cloud.Host) (others factory.Besides) {
	if !h.This {
		if o, _ := factory.Offered(h); o.Others != nil {
			others = *o.Others
		}
		return others
	}
	if p := f.Pool(); p != nil {
		return p.Besides(f.Root, time.Now())
	}
	if f.Holder() != factory.ByService {
		return others
	}
	s, _ := factory.ReadSharing()
	for root, items := range s.Held {
		if root != f.Root {
			others.Places += len(items)
		}
	}
	others.Runs = slices.ContainsFunc(s.Runs, func(root string) bool { return root != f.Root })
	return others
}

func (f *Factory) runsHere() bool {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return len(f.Live) != 0
}

func (f *Factory) runsBeside(h cloud.Host, a engine.Action) bool {
	for _, open := range f.Held()[f.whoIs(h)] {
		if slices.ContainsFunc(open, func(o engine.Action) bool { return o.Kind != engine.KindCheck && !factory.SameWork(o, a) }) {
			return true
		}
	}
	return h.This && f.runsHere() || f.besidesAt(h).Runs
}

func (f *Factory) StartsAlone(a engine.Action) bool {
	room := f.loadAt(cloud.Host{This: true}).OutOfRoom()
	return a.NoPlace && IsAgents(a) && len(room) != 0 && !f.MayClear(a)
}

func (f *Factory) keepSeats(c factory.Config) {
	busy := f.BusyHere(c)
	f.Mu.Lock()
	defer f.Mu.Unlock()
	was := f.seats
	f.seats = map[string]bool{}
	for id := range busy {
		if was == nil || was[id] || f.Live[id] > len(f.Quick[id]) {
			f.seats[id] = true
		}
	}
}

func (f *Factory) getsSeat(a engine.Action) (why string, got bool) {
	held := f.loadAt(cloud.Host{This: true}).Held
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.seats == nil {
		return "", len(held) == 0
	}
	if len(held) != 0 && len(f.seats) != 0 && !f.seats[a.Item] {
		return saidBack(held), false
	}
	f.seats[a.Item] = true
	return "", true
}

func (f *Factory) ShortFor(h cloud.Host, a engine.Action) string {
	short := f.ShortAt(h)
	if short == nil || f.MachineOfTask(a.Item) == f.whoIs(h) || h.This && f.StaysOnPrime(a) {
		return ""
	}
	return "it is " + short.String()
}

func (f *Factory) ShortHere(a engine.Action) string { return f.ShortFor(cloud.Host{This: true}, a) }
