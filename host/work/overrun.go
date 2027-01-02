package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const ByOverrun = "a limit that ran out"

const Unworded = "a limit ran out there, and it has not said yet how many items it takes now"

func (f *Factory) Crests() *factory.Crests {
	if p := f.Pool(); p != nil {
		return &p.Crests
	}
	return &f.Gauge.Crests
}

func (f *Factory) CountsBeside(ctx context.Context, h *factory.Hand, a engine.Action) (ends func()) {
	if a.NoPlace || a.Kind == engine.KindCheck || f.MayClear(a) {
		return func() {}
	}
	all := f.Crests()
	all.Begins(h)
	if c, err := f.Config(ctx); err == nil {
		if f.Pool() == nil {
			all.Rises(len(PlacesIn(f.BusyHere(c))))
		} else if err := f.Speaks(c, false, time.Now()); err != nil {
			f.Say("the places of this machine are not kept: " + err.Error())
		}
	}
	return func() {
		if err := f.Overran(context.WithoutCancel(ctx)); err != nil {
			f.Say("whether a limit ran out beside other work is not known: " + err.Error())
		}
		all.Ends(h)
	}
}

func WorkAt(a engine.Action) string {
	if a.Gate != "" {
		return fmt.Sprintf("gate %s at step %s", a.Gate, a.Step)
	}
	return "step " + a.Step
}

func lateSession(h *factory.Hand) (factory.OverAt, bool) {
	c := h.Child
	if c == nil {
		return factory.OverAt{}, false
	}
	c.Mu.Lock()
	defer c.Mu.Unlock()
	return factory.OverAt{Of: "one session of " + WorkAt(h.Action), Limit: c.Agent.Limit, At: c.Deadline}, c.Late
}

func (f *Factory) Overran(ctx context.Context) error {
	o := &f.Overruns
	o.Mu.Lock()
	defer o.Mu.Unlock()
	over := f.Share.RanOver(lateSession)
	last, err := f.Store.Last()
	if err != nil {
		return err
	}
	var events []ledger.Event
	if last > o.Read {
		if events, err = f.Store.Read(o.Read); err != nil {
			return err
		}
	}
	own := o.Own
	for _, e := range events {
		if !strings.Contains(e.Evidence, `"Overrun"`) {
			continue
		}
		var r struct {
			Visit, Part, Attempt int
			Gate                 string
			Overrun              *engine.Overrun
		}
		if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Overrun == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			return err
		}
		for _, who := range r.Overrun.At {
			if _, away := f.Away(who); away {
				if o.Others == nil {
					o.Others = map[string]factory.ToldOver{}
				}
				o.Others[who] = factory.ToldOver{Event: e.Sequence, At: time.Now()}
				continue
			}
			own = e.Sequence
			over = append(over, f.Share.RanOver(func(h *factory.Hand) (factory.OverAt, bool) {
				a := h.Action
				ran := a.Item == e.Subject && a.Visit == r.Visit && h.AtWork() &&
					(e.Operation != engine.OpFinished || a.Gate == r.Gate && a.Part == r.Part && a.Attempt == r.Attempt)
				if e.Operation == engine.OpFinished {
					return factory.OverAt{Of: WorkAt(a), Limit: r.Overrun.Limit, At: at}, ran
				}
				return factory.OverAt{Of: "step " + a.Step, Limit: r.Overrun.Limit, At: at}, ran
			})...)
		}
	}
	var faults []error
	for _, one := range over {
		faults = append(faults, f.RanOver(ctx, one))
	}
	if err := errors.Join(faults...); err != nil {
		return err
	}
	if own != o.Own {
		f.Share.Hurry.Store(true)
	}
	o.Read, o.Own = last, own
	return nil
}

func (f *Factory) RanOver(ctx context.Context, o factory.OverAt) error {
	most := f.Crests().Most(o.Hand)
	until, now := o.At.Add(time.Duration(o.Limit)).Round(0), time.Now()
	if most < 2 || !now.Before(until) {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil || !c.Machine.Dynamic {
		return err
	}
	less := &cloud.Fewer{Most: most - 1, Until: until, For: []cloud.Overran{{Item: o.Hand.Action.Item, Of: o.Of, Limit: o.Limit.String()}}}
	if p := f.Pool(); p != nil {
		if err := p.Lowers(f.Root, *less, now); err != nil {
			return err
		}
	}
	return errors.Join(f.Settle(c), f.becomesDynamic(c), f.takesFewer(c, less, now))
}

func (f *Factory) takesFewer(c factory.Config, less *cloud.Fewer, now time.Time) error {
	if p := f.Pool(); p != nil {
		less = p.FewerFor(f.Root, now)
	}
	g := &f.Gauge
	g.Mu.Lock()
	defer g.Mu.Unlock()
	next := g.Governor.Fewer.With(less, now)
	if next.Same(g.Governor.Fewer) {
		return nil
	}
	g.Governor.Fewer = next
	if g.Last == nil {
		return nil
	}
	l := g.Bare
	b := g.Governor.Bounds(c, 0, now)
	if n := b.Within(g.Governor.Number); n < g.Governor.Number {
		g.Governor.Lowered(n)
		l.Number, l.Most, l.Why = n, b.Highest(n), "fewer items are taken"
	}
	return f.KeepLoad(l)
}

func (f *Factory) AwaitsWord(h cloud.Host, o factory.Offer) bool {
	f.Overruns.Mu.Lock()
	defer f.Overruns.Mu.Unlock()
	over, is := f.Overruns.Others[h.Worker()]
	return is && over.Event > o.Overrun && time.Since(over.At) < factory.Silence
}
