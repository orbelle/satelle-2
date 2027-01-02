package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

type Shared struct {
	Number int
	Most   int
	Here   int
	Others int
	Why    string
	Fault  string `json:",omitempty"`
}

func (s Shared) String() string {
	text := fmt.Sprintf("places: this machine has %d of at most %d, this factory holds %d and others hold %d: %s", s.Number, s.Most, s.Here, s.Others, s.Why)
	if s.Fault != "" {
		text += "; " + s.Fault
	}
	return text
}

func (f *Factory) Allows(c factory.Config) (number, most int) {
	if f.Self().TakesNone() {
		return 0, 0
	}
	number = f.Number(c)
	return number, cmp.Or(c.Machine.Most, number)
}

func (f *Factory) withoutFewer(number int) int {
	f.Gauge.Mu.Lock()
	defer f.Gauge.Mu.Unlock()
	if less := f.Gauge.Governor.Fewer; less != nil && number != 0 {
		return max(number, less.Was)
	}
	return number
}

func (f *Factory) Speaks(c factory.Config, unread bool, now time.Time) error {
	p := f.Pool()
	if p == nil {
		return nil
	}
	load := f.loadAt(cloud.Host{This: true})
	w := factory.AtHand{Unread: unread, Ends: f.RunsEnd(), Short: load.Short != nil, Hold: saidBack(load.Held), Runs: f.runsHere()}
	if !unread {
		w.Own, w.Most = f.Allows(c)
		if w.Less = c.Machine.Dynamic; w.Less {
			w.Full = f.withoutFewer(w.Own)
		}
	}
	return p.Says(f.Root, func() factory.AtHand {
		w.Busy = slices.Collect(maps.Keys(PlacesIn(f.BusyHere(c))))
		return w
	}, now)
}

func (f *Factory) RunsEnd() map[string]time.Time {
	if !f.Pool().Shares() {
		return nil
	}
	ends := map[string]time.Time{}
	for _, open := range f.Held()[f.Me()] {
		open = slices.DeleteFunc(open, needsNoPlace)
		for _, a := range open {
			place, end := PlaceFor(a, open), f.runEnds(a)
			if was, more := ends[place]; !more || !was.IsZero() && (end.IsZero() || end.After(was)) {
				ends[place] = end
			}
		}
	}
	return ends
}

func (f *Factory) runEnds(a engine.Action) time.Time {
	end := f.Book.RunsUntil(a)
	own, started := f.Share.Deadline(a)
	if !started && a.Agent != "" {
		if agents, err := f.AgentsFor(context.Background(), a); err == nil && agents[a.Agent].Limit != 0 {
			own = time.Now().Add(time.Duration(agents[a.Agent].Limit) + time.Minute).Truncate(time.Minute)
		}
	}
	if end.IsZero() || !own.IsZero() && own.Before(end) {
		end = own
	}
	return end
}

func (f *Factory) PassesOn(a engine.Action) bool {
	p := f.Pool()
	if p == nil || a.NoPlace || a.Kind == engine.KindCheck || f.Share.Over() {
		return false
	}
	open := f.Held()[f.Me()][a.Item]
	return p.PassesOn(f.Root, PlaceFor(a, open), time.Now(), func() bool {
		return slices.ContainsFunc(f.Held()[f.Me()][a.Item], func(o engine.Action) bool { return !o.NoPlace && !factory.SameWork(o, a) }) || f.runsPlaced(a.Item)
	})
}

func (f *Factory) runsPlaced(id string) bool {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return f.Live[id] > len(f.Quick[id])
}

func (f *Factory) Placeless(c factory.Config, place string) string {
	if p := f.Pool(); p != nil {
		now := time.Now()
		if err := f.Speaks(c, false, now); err != nil {
			f.Say("the places of this machine are not kept: " + err.Error())
		}
		return p.May(f.Root, place, now)
	}
	if f.Holder() != factory.ByService {
		return ""
	}
	s, _ := factory.ReadSharing()
	return s.Waits[f.Root][place]
}

func (f *Factory) GetsPlace(ctx context.Context, a engine.Action) (why string, got bool) {
	begin := func() (bool, error) { return ctx.Err() == nil, nil }
	for p := f.Pool(); ctx.Err() == nil; factory.Wait(ctx, factory.Every) {
		if why := f.ShortHere(a); why != "" {
			return why, false
		}
		switch place := PlaceFor(a, f.Held()[f.Me()][a.Item]); {
		case a.NoPlace:
			if why = f.heldHere(a); why == "" {
				got = f.RunsQuick(ctx, a) == ""
			}
			if got && p != nil && f.StartsAlone(a) {
				got, _ = p.Alone(f.Root, time.Now(), begin)
			}
		case f.MayClear(a):
			got = true
		case p == nil:
			why, got = f.getsSeat(a)
		default:
			if why = p.HeldFrom(f.Root, place, saidBack(f.loadAt(cloud.Host{This: true}).Held)); why == "" {
				got, _ = p.Begins(f.Root, place, time.Now(), begin)
			}
		}
		if got || why != "" {
			return why, got
		}
	}
	return "", false
}

func (f *Factory) KeepPlaces(ctx context.Context, now time.Time) error {
	p := f.Pool()
	c, unread := f.Config(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if p == nil {
		if unread == nil {
			f.keepSeats(c)
		}
		return nil
	}
	err := errors.Join(f.Speaks(c, unread != nil, now), p.Measure(now))
	if _, may := f.Role.May(); may || unread != nil || !f.Role.Many() || f.Ends.Load() {
		f.called = false
		return err
	}
	busy := f.BusyHere(c)
	said, _ := Waits(f.Role.Known())
	i := slices.IndexFunc(said.Places, func(id string) bool {
		_, ok := busy[id]
		return !ok && (said.PlacesAt == nil || slices.Contains(said.PlacesAt[id], f.Me()))
	})
	number, _ := f.Allows(c)
	called := i >= 0 && len(PlacesIn(busy)) < number && p.May(f.Root, said.Places[i], now) == ""
	if called && !f.called {
		f.Share.Hurry.Store(true)
	}
	f.called = called
	return err
}

func (f *Factory) Shared() *Shared {
	if f.Holder() != factory.ByService {
		return nil
	}
	s, err := factory.ReadSharing()
	if err != nil || s.Load.Number == 0 {
		return nil
	}
	now := &Shared{Number: s.Load.Number, Most: s.Load.Most, Why: s.Load.Why, Fault: s.Fault}
	for root, items := range s.Held {
		if root == f.Root {
			now.Here = len(items)
		} else {
			now.Others += len(items)
		}
	}
	return now
}
