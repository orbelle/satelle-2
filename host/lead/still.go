package lead

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
)

func (f *Factory) hostsNow() []cloud.Host {
	if hosts := f.Role.Known(); len(hosts) != 0 {
		return hosts
	}
	return []cloud.Host{{This: true, Machine: factory.Hostname()}}
}

func ledAs(h cloud.Host) string {
	if h.ID == 0 {
		return h.Machine
	}
	return h.Name()
}

func (f *Factory) NoteStandstill(ctx context.Context, now time.Time, beside func(func())) error {
	s := &f.Still
	if _, may := f.Role.May(); !may {
		s.Rests()
		return nil
	}
	over := s.Look(beside, func() {
		ctx, cancel := context.WithTimeout(ctx, factory.Answering)
		defer cancel()
		if open := f.openWork(ctx); ctx.Err() == nil {
			s.Finds(open)
		}
	})
	select {
	case <-over:
	case <-time.After(factory.Looking):
	case <-ctx.Done():
		return nil
	}
	due, err := f.Book.Due()
	if err != nil {
		return err
	}
	hosts := f.hostsNow()
	c := s.Settings()
	first, items, free := f.readyIn(c, due, hosts)
	var last time.Time
	if len(items) != 0 {
		if last, err = f.Store.LastStart(); err != nil {
			return err
		}
	}
	var open *engine.Trouble
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if i := slices.IndexFunc(state.Troubles, func(t engine.Trouble) bool { return t.Key == query.TroubleStandstill }); i >= 0 {
			t := state.Troubles[i]
			open = &t
		}
	})
	term, may := f.Role.May()
	if !may {
		s.Rests()
		return nil
	}
	since, led := s.Sees(now, term, ledAs(factory.ThisOf(hosts)), len(items) != 0, last, open)
	after := c.Machine.StandstillFor()
	if since.IsZero() || now.Sub(since) < after {
		if open == nil {
			return nil
		}
		return f.saysStill()
	}
	says := func() error {
		return f.saysStill(f.standsStill(first, items, free, since, led, hosts, s.IsAlone()))
	}
	if err := says(); err != nil || s.Served(now) < after {
		return err
	}
	alone, err := f.passesLead(ctx, c, now, since, len(items), led)
	if err == nil && s.StaysAlone(alone) {
		err = says()
	}
	return err
}

func (f *Factory) saysStill(found ...engine.Trouble) error {
	return f.Book.Troubled(found, func(of engine.Trouble) bool { return of.Key != query.TroubleStandstill }, factory.Satelle)
}

func (f *Factory) standsStill(first engine.Action, items []string, free []int64, since time.Time, led []string, hosts []cloud.Host, alone bool) engine.Trouble {
	names := func(ids []int64) string {
		var all []string
		for _, id := range ids {
			all = append(all, cloud.NameOf(hosts, id))
		}
		return strings.Join(all, ", ")
	}
	lead := names([]int64{factory.ThisOf(hosts).ID})
	title := "nothing starts: " + lead + " leads"
	if alone {
		title += ", and no other machine is left to lead"
	}
	why := "it gives no reason"
	if o, ok := f.Waits.Load(first.Item); ok && o.(factory.Obstacle).Why != "" {
		why = o.(factory.Obstacle).Why
	}
	var were []string
	for _, name := range led {
		if h, known := cloud.Recorded(name); known {
			name = cloud.NameOf(hosts, h.ID)
		}
		were = append(were, name)
	}
	return engine.Trouble{Key: query.TroubleStandstill, Kind: engine.KindBlocker, For: engine.ForOrchestrator, Since: since, Items: items, Machines: led,
		Title: factory.Veil(title), Follows: "Work that is ready waits, though places are free",
		Reason: factory.Veil(fmt.Sprintf("nothing was started since %s, and ready are %s, with a free place at %s; %s leads and says of %s: %s; the lead was in this time at %s",
			since.UTC().Format("2006-01-02 15:04:05 UTC"), itemsIn(len(items)), names(free), lead, first.Item, why, strings.Join(were, ", ")))}
}

func itemsIn(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

func (f *Factory) passesLead(ctx context.Context, c factory.Config, now, since time.Time, ready int, led []string) (alone bool, err error) {
	j, err := f.Membership()
	if err != nil {
		return false, err
	}
	if j == nil {
		return true, nil
	}
	hosts, err := f.AskHosts(ctx, j.Server, j.Name)
	if err != nil {
		return false, err
	}
	r := f.InForce(c)
	if h, _ := HostIn(hosts, f.Still.PassedTo()); h.ID != 0 && f.MayTakeLead(r, h, led) {
		return false, nil
	}
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return f.MayTakeLead(r, h, led) })
	if i < 0 {
		return true, nil
	}
	why := fmt.Sprintf("nothing was started since %s, though work is ready and places are free: %s", since.UTC().Format("2006-01-02 15:04:05 UTC"), itemsIn(ready))
	if _, err := f.moveRole(ctx, j, hosts, hosts[i].ID, factory.Satelle, why); err != nil {
		return false, err
	}
	f.Still.Passed(now, hosts[i].ID)
	return false, nil
}

func (f *Factory) MayTakeLead(r engine.Running, h cloud.Host, led []string) bool {
	return !h.This && !slices.Contains(led, h.Name()) && h.Leads() && !h.HandedBack && h.Serves && !h.Gone && !h.LastResort() && !h.Making() &&
		h.Cannot() == "" && f.ShortAt(h) == nil && !f.TakesNothing(r, h)
}

func (f *Factory) readyIn(c factory.Config, due []engine.Action, hosts []cloud.Host) (first engine.Action, items []string, free []int64) {
	known := f.Still.Found()
	for _, a := range due {
		if !a.Works() {
			continue
		}
		o, ok := known[share.PieceOf(a)]
		if !ok || o.Of != share.NowOf(a) {
			o.At = f.openByOffer(c, a, hosts)
		}
		if len(o.At) == 0 {
			continue
		}
		if first.Item == "" {
			first = a
		}
		items, free = append(items, a.Item), append(free, o.At...)
	}
	slices.Sort(items)
	slices.Sort(free)
	return first, slices.Compact(items), slices.Compact(free)
}

func (f *Factory) openByOffer(c factory.Config, a engine.Action, hosts []cloud.Host) (at []int64) {
	if why, short := f.PacedBy(c, a); why != "" && !short {
		return nil
	}
	r, has := f.InForce(c), f.Has(c)
	for _, h := range hosts {
		o, ok := factory.Offered(h)
		if h.This && !ok {
			o.Items = 1
		}
		if (h.This || h.Serves) && f.Rests(r, h, a) == "" && f.LacksRole(a, h, h.This) == "" && o.Full == "" && len(work.PlacesIn(has[f.WorkerAt(h)])) < o.Items {
			at = append(at, h.ID)
		}
	}
	return at
}

func (f *Factory) openWork(ctx context.Context) map[factory.Piece]factory.Seating {
	c, err := f.Config(ctx)
	if err == nil {
		f.Still.Reads(c)
	} else {
		c = f.Still.Settings()
	}
	open := map[factory.Piece]factory.Seating{}
	due, unread := f.Book.Due()
	before := f.Still.Found()
	if unread != nil {
		return before
	}
	gone := err == nil && f.Replaced(ctx, c) != ""
	own, hosts := f.Able.Offer(nil), f.hostsNow()
	for _, a := range due {
		if !a.Works() {
			continue
		}
		p, was := share.PieceOf(a), before[share.PieceOf(a)]
		if gone {
			open[p] = factory.Seating{Of: share.NowOf(a)}
		} else if at, known := f.openFor(ctx, c, a, own, hosts); err == nil && known {
			open[p] = factory.Seating{Of: share.NowOf(a), At: at}
		} else if was.Of == share.NowOf(a) {
			open[p] = was
		}
	}
	return open
}

func (f *Factory) openFor(ctx context.Context, c factory.Config, a engine.Action, own factory.Offer, hosts []cloud.Host) (at []int64, known bool) {
	if why, short := f.PacedBy(c, a); why != "" && !short || f.Unoffered(a, own, true).Why != "" {
		return nil, true
	}
	target, err := f.Target(a.Item)
	if err == nil {
		_, err = f.AgentsFor(ctx, a)
	}
	if err != nil {
		return nil, false
	}
	if a.Kind == engine.KindAgent || a.Kind == engine.KindCold {
		who, err := f.Author(ctx, a)
		if err != nil {
			return nil, errors.As(err, new(engine.Waits))
		}
		a.Agent = cmp.Or(who.Agent, a.Agent)
	}
	r, busy, has := f.InForce(c), f.Busy(c), f.Has(c)
	first := f.KeepsSecond(ctx, hosts, r, a, target)
	for _, h := range hosts {
		who := f.WorkerAt(h)
		if first != "" && h.Worker() != first || cmp.Or(f.Rests(r, h, a), f.LacksRole(a, h, h.This), f.LeavesTo(a, h)) != "" {
			continue
		}
		held := maps.Clone(has[who])
		if _, ok := busy[who][a.Item]; !ok {
			delete(held, a.Item)
		}
		o, ok := f.OfferOf(h)
		does := a
		var why string
		if does.Agent, why, _ = f.Suits(ctx, h, o, ok, a, target); why != "" || cmp.Or(f.TurnAt(r, h, a), f.KeptBack(h, a)) != "" {
			continue
		}
		if why, _ := f.FreeAt(ctx, h, o, does, held); why == "" {
			at = append(at, h.ID)
		}
	}
	return at, true
}
