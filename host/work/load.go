package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Recall(now time.Time) {
	s := &factory.Beginning{At: now}
	if last, err := f.Store.Last(); err == nil {
		f.Overruns.Mu.Lock()
		f.Overruns.Read = last
		f.Overruns.Mu.Unlock()
	}
	if data, err := os.ReadFile(f.Runtime(factory.LoadFile)); err != nil || json.Unmarshal(data, &s.Left) != nil {
		s.Left = cloud.Load{}
	}
	g := &f.Gauge
	g.Mu.Lock()
	defer g.Mu.Unlock()
	g.At, g.Busy, g.All, g.Governor, g.Last, g.Start = time.Time{}, 0, 0, factory.Governor{}, nil, s
	g.Held, g.Before, g.Strained = nil, nil, time.Time{}
	g.Throttled, g.Quota = nil, 0
	g.Short, g.Eased = nil, time.Time{}
	g.Back, g.Relaxed = nil, time.Time{}
}

func (f *Factory) Settle(c factory.Config) error {
	g := &f.Gauge
	g.Mu.Lock()
	settled := g.Start == nil
	g.Mu.Unlock()
	if settled {
		return nil
	}
	had := len(f.Has(c)[f.Me()])
	g.Mu.Lock()
	defer g.Mu.Unlock()
	s := g.Start
	if s == nil {
		return nil
	}
	g.Start = nil
	less := factory.Governor{Fewer: s.Left.Fewer.With(g.Governor.Fewer, s.At)}
	b := less.Bounds(c, had, s.At)
	now := factory.Resumed(s.Left, s.At, b)
	now.Fewer = less.Fewer
	g.Governor = now
	if s.At.Sub(s.Left.At) < factory.Remembered {
		g.Short, g.Back = s.Left.Short, s.Left.OutOfRoom()
	}
	return f.KeepLoad(cloud.Load{At: s.At, Number: now.Number, Most: b.Highest(now.Number), Why: now.Began, By: now.By, Dynamic: b.Dynamic, Short: g.Short, Held: g.Back})
}

func (f *Factory) Recount(ctx context.Context) error {
	c, err := f.Config(ctx)
	if err != nil {
		return nil
	}
	if err := f.Settle(c); err != nil {
		return err
	}
	g := &f.Gauge
	g.Mu.Lock()
	counted := g.Governor.Counted
	g.Mu.Unlock()
	if !counted {
		return nil
	}
	holds := len(f.Has(c)[f.Me()])
	g.Mu.Lock()
	defer g.Mu.Unlock()
	if !g.Governor.Counted {
		return nil
	}
	b := g.Governor.Bounds(c, holds, time.Now())
	g.Governor.Count(b)
	g.Governor.Counted = false
	l := g.Bare
	l.Number, l.Most, l.Why = g.Governor.Number, b.Highest(g.Governor.Number), g.Governor.Began
	return f.KeepLoad(l)
}

func (f *Factory) becomesDynamic(c factory.Config) error {
	g := &f.Gauge
	g.Mu.Lock()
	done := !c.Machine.Dynamic || g.Last == nil || g.Governor.Dynamic
	g.Mu.Unlock()
	if done {
		return nil
	}
	holds := len(PlacesIn(f.Has(c)[f.Me()]))
	g.Mu.Lock()
	defer g.Mu.Unlock()
	if g.Governor.Dynamic {
		return nil
	}
	l, b := g.Bare, g.Governor.Bounds(c, holds, time.Now())
	g.Governor.Turn(b, l.Number)
	g.Governor.Began = fmt.Sprintf("since %s is %d it goes on with at most one place more than it works on", engine.RunningMax, engine.Dynamic)
	l.Number, l.Most, l.Why, l.By, l.Dynamic = g.Governor.Number, b.Highest(g.Governor.Number), g.Governor.Began, "", true
	return f.KeepLoad(l)
}

func (f *Factory) KeepLoad(l cloud.Load) error {
	f.Gauge.Bare = l
	if l.Fewer = f.Gauge.Governor.Fewer; l.Fewer != nil && l.Dynamic {
		if l.Why += "; " + l.Fewer.String(); l.Number == l.Fewer.Most {
			l.By = ByOverrun
		}
	}
	f.Gauge.Last = &l
	text, err := json.Marshal(l)
	if err != nil {
		return err
	}
	part := f.Runtime("load.part")
	if err := factory.WriteFile(part, string(text)); err != nil {
		return err
	}
	return os.Rename(part, f.Runtime(factory.LoadFile))
}

func (f *Factory) Measure(ctx context.Context, now time.Time) error {
	source, err := f.Source()
	if err != nil {
		return err
	}
	if j, err := f.Membership(); j != nil && err == nil && f.LacksAt(ctx, source) != nil {
		return nil
	}
	c, err := f.ConfigAt(ctx, source)
	if err != nil {
		return err
	}
	err = f.gauges(c, now)
	if f.Role.Many() {
		number, _ := f.Allows(c)
		f.Able.May(number)
	}
	return err
}

func (f *Factory) gauges(c factory.Config, now time.Time) error {
	if err := errors.Join(f.Settle(c), f.becomesDynamic(c), f.Overran(context.Background()), f.takesFewer(c, nil, now)); err != nil {
		return err
	}
	if !c.Machine.Dynamic {
		c.Machine.Limits.Load = 0
	}
	held := map[factory.Occupied]bool{}
	for place := range PlacesIn(f.Has(c)[f.Me()]) {
		held[factory.Occupied{Root: f.Root, Place: place}] = true
	}
	b := factory.Bounds{Most: c.Machine.Most, Dynamic: c.Machine.Dynamic, Holds: len(held), Begun: len(held)}
	g, p, own := &f.Gauge, f.Pool(), &c.Machine.Limits
	read := g.Read
	if p != nil {
		shared, quota := p.Read(now)
		read = func() []cloud.Measure {
			g.Quota = quota
			return shared
		}
		b.Crowded, b.Shared = p.Crowded(now)
		var load *factory.Limits
		b.Begun, b.Settled, load = p.Stands(f.Root)
		own = cmp.Or(load, own)
	}
	g.Mu.Lock()
	defer g.Mu.Unlock()
	if !g.At.IsZero() && now.Sub(g.At) < factory.Measuring {
		return nil
	}
	first := g.At.IsZero()
	g.At = now
	measures := read()
	if slices.ContainsFunc(measures, func(m cloud.Measure) bool { return !factory.Restrains(m) && c.Machine.Limits.Past(m) != "" }) {
		g.Strained = now
	}
	g.Notes(held)
	was := g.Short
	if b.Short = g.Shortage(now, measures, c.Machine.Limits, *own); (was == nil) != (b.Short == nil) {
		f.Share.Hurry.Store(true)
	}
	kept := g.Back
	if b.Back = g.KeepsBack(now, measures, c.Machine.Limits); !slices.EqualFunc(kept, b.Back, func(a, b cloud.Shortage) bool { return a.Measure == b.Measure }) {
		f.Share.Hurry.Store(true)
	}
	if first && b.Short == nil && len(b.Back) == 0 {
		return nil
	}
	if b.Idle = own.Idle(measures); p == nil {
		b.Settled = g.Settled(held)
	}
	return f.KeepLoad(c.Machine.Limits.Explained(g.Governor.Next(now, c.Machine.Limits, b, measures), g.Quota))
}

func (f *Factory) Number(c factory.Config) int {
	f.Settle(c)
	f.becomesDynamic(c)
	f.takesFewer(c, nil, time.Now())
	b := factory.Bounds{Most: c.Machine.Most}
	if l := f.Loaded(); l != nil {
		return b.Within(l.Number)
	}
	if c.Machine.Dynamic {
		return b.Within(max(1, len(f.Has(c)[f.Me()])))
	}
	return b.Most
}
