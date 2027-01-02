package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	byOverrun = "a limit that ran out"
	unworded  = "a limit ran out there, and it has not said yet how many items it takes now"
)

type crests struct {
	mu sync.Mutex
	of map[*hand]int
}

func (c *crests) begins(h *hand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.of == nil {
		c.of = map[*hand]int{}
	}
	c.of[h] = h.had
}

func (c *crests) rises(now int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for h, most := range c.of {
		c.of[h] = max(most, now)
	}
}

func (c *crests) most(h *hand) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(c.of[h], h.had)
}

func (c *crests) ends(h *hand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.of, h)
}

type overruns struct {
	mu     sync.Mutex
	read   uint64
	own    uint64
	others map[string]toldOver
	seen   map[uint64]bool
}

type toldOver struct {
	event uint64
	at    time.Time
}

func (f *Factory) crests() *crests {
	if p := f.pool(); p != nil {
		return &p.crests
	}
	return &f.gauge.crests
}

func (f *Factory) countsBeside(ctx context.Context, h *hand, a engine.Action) (ends func()) {
	if a.NoPlace || a.Kind == engine.KindCheck || f.mayClear(a) {
		return func() {}
	}
	all := f.crests()
	all.begins(h)
	if c, err := f.Config(ctx); err == nil {
		if f.pool() == nil {
			all.rises(len(placesIn(f.busyHere(c))))
		} else if err := f.speaks(c, false, time.Now()); err != nil {
			f.tell("the places of this machine are not kept: " + err.Error())
		}
	}
	return func() {
		if err := f.overran(context.WithoutCancel(ctx)); err != nil {
			f.tell("whether a limit ran out beside other work is not known: " + err.Error())
		}
		all.ends(h)
	}
}

type overAt struct {
	hand  *hand
	of    string
	limit engine.Duration
	at    time.Time
}

func workAt(a engine.Action) string {
	if a.Gate != "" {
		return fmt.Sprintf("gate %s at step %s", a.Gate, a.Step)
	}
	return "step " + a.Step
}

func (h *hand) atWork() bool {
	return slices.ContainsFunc([]*child{h.child, h.gate}, func(c *child) bool {
		if c == nil {
			return false
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.killed || !c.exited
	})
}

func (s *share) ranOver(is func(h *hand) (overAt, bool)) (all []overAt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hands {
		if h.action.NoPlace || h.action.Kind == engine.KindCheck {
			continue
		}
		if o, ran := is(h); ran {
			o.hand = h
			all = append(all, o)
		}
	}
	return all
}

func lateSession(h *hand) (overAt, bool) {
	c := h.child
	if c == nil {
		return overAt{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return overAt{of: "one session of " + workAt(h.action), limit: c.agent.Limit, at: c.deadline}, c.late
}

func (f *Factory) overran(ctx context.Context) error {
	o := &f.overruns
	o.mu.Lock()
	defer o.mu.Unlock()
	over := f.share.ranOver(lateSession)
	log, pulled := f.log(), f.stock.Load() != nil
	last, err := log.last()
	if err != nil {
		return err
	}
	var events []ledger.Event
	if last > o.read {
		if events, err = log.Read(o.read); err != nil {
			return err
		}
	}
	own := o.own
	for _, e := range events {
		if !strings.Contains(e.Evidence, `"Overrun"`) || o.seen[e.Sequence] {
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
			if _, away := f.away(who); away {
				if o.others == nil {
					o.others = map[string]toldOver{}
				}
				o.others[who] = toldOver{e.Sequence, time.Now()}
				continue
			}
			own = e.Sequence
			over = append(over, f.share.ranOver(func(h *hand) (overAt, bool) {
				a := h.action
				ran := a.Item == e.Subject && a.Visit == r.Visit && h.atWork() &&
					(e.Operation != engine.OpFinished || a.Gate == r.Gate && a.Part == r.Part && a.Attempt == r.Attempt)
				if e.Operation == engine.OpFinished {
					return overAt{of: workAt(a), limit: r.Overrun.Limit, at: at}, ran
				}
				return overAt{of: "step " + a.Step, limit: r.Overrun.Limit, at: at}, ran
			})...)
		}
	}
	var faults []error
	for _, one := range over {
		faults = append(faults, f.ranOver(ctx, one))
	}
	if err := errors.Join(faults...); err != nil {
		return err
	}
	if own != o.own {
		f.share.hurry.Store(true)
	}
	if pulled {
		for _, e := range events {
			if o.seen == nil {
				o.seen = map[uint64]bool{}
			}
			o.seen[e.Sequence] = true
		}
		last = o.read
	}
	o.read, o.own = last, own
	return nil
}

func (f *Factory) ranOver(ctx context.Context, o overAt) error {
	most := f.crests().most(o.hand)
	until, now := o.at.Add(time.Duration(o.limit)).Round(0), time.Now()
	if most < 2 || !now.Before(until) {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil || !c.Machine.Dynamic {
		return err
	}
	less := &cloud.Fewer{Most: most - 1, Until: until, For: []cloud.Overran{{Item: o.hand.action.Item, Of: o.of, Limit: o.limit.String()}}}
	if p := f.pool(); p != nil {
		if err := p.lowers(f.Root, *less, now); err != nil {
			return err
		}
	}
	return errors.Join(f.settle(c), f.becomesDynamic(c), f.takesFewer(c, less, now))
}

func (f *Factory) takesFewer(c Config, less *cloud.Fewer, now time.Time) error {
	if p := f.pool(); p != nil {
		less = p.fewerFor(f.Root, now)
	}
	g := &f.gauge
	g.mu.Lock()
	defer g.mu.Unlock()
	next := g.governor.fewer.With(less, now)
	if next.Same(g.governor.fewer) {
		return nil
	}
	g.governor.fewer = next
	if g.last == nil {
		return nil
	}
	l := g.bare
	b := g.governor.bounds(c, 0, now)
	if n := b.within(g.governor.number); n < g.governor.number {
		g.governor.lowered(n)
		l.Number, l.Most, l.Why = n, b.highest(n), "fewer items are taken"
	}
	return f.keepLoad(l)
}

func (f *Factory) awaitsWord(h cloud.Host, o offer) bool {
	f.overruns.mu.Lock()
	defer f.overruns.mu.Unlock()
	over, is := f.overruns.others[h.Worker()]
	return is && over.event > o.Overrun && time.Since(over.at) < silence
}

func (f *Factory) countedOverrun() uint64 {
	f.overruns.mu.Lock()
	defer f.overruns.mu.Unlock()
	return f.overruns.own
}
