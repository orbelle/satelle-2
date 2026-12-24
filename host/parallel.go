package host

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const patient = time.Minute

func assume(p *engine.Parallel) string {
	p.History = cmp.Or(p.History, engine.Duration(7*24*time.Hour))
	p.Least = cmp.Or(p.Least, 5)
	p.Raise = cmp.Or(p.Raise, engine.Duration(6*time.Hour))
	p.Waiting = cmp.Or(p.Waiting, p.Limit)
	switch {
	case p.Limit < 1:
		return "parallel.limit is missing: how many stories the factory works on at once at most, at least 1"
	case p.Least < 3:
		return fmt.Sprintf("parallel.least is %d, and fewer than 3 stories tell nothing", p.Least)
	case p.Waiting < 1:
		return fmt.Sprintf("parallel.waiting is %d, and the least is 1", p.Waiting)
	}
	return ""
}

func (f *Factory) meets(id, why string, full bool) error {
	o := obstacle{why: why, full: full}
	if why != "" {
		o.since = time.Now()
		if last, ok := f.waits.Load(id); ok && last.(obstacle).why != "" && !last.(obstacle).since.IsZero() {
			o.since = last.(obstacle).since
		}
	}
	f.waits.Store(id, o)
	if why == "" || time.Since(o.since) < patient || !f.keeps(id) {
		return nil
	}
	return f.Book.Note(engine.OpLeft, id, engine.Action{Reason: veil(why)}, satelle)
}

func (f *Factory) placed() map[string]string {
	placed := map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for id, it := range state.Items {
			if it.Place == "" || it.AtWork() {
				continue
			}
			placed[id] = it.Place
			if it.Place == worker {
				placed[id] = f.me()
			}
		}
	})
	return placed
}

func (f *Factory) keeps(id string) bool {
	c, err := f.Config(context.Background())
	if err != nil || c.Parallel == nil {
		return false
	}
	_, ok := f.placed()[id]
	return ok
}

func (f *Factory) busy(c Config) map[string]map[string][]engine.Action {
	busy := f.held()
	if c.Parallel == nil {
		return busy
	}
	for id, who := range f.placed() {
		if busy[who] == nil {
			busy[who] = map[string][]engine.Action{}
		}
		busy[who][id] = nil
	}
	return busy
}

func (f *Factory) atWork(c Config) map[string]bool {
	working := map[string]bool{}
	for _, items := range f.busy(c) {
		for id := range items {
			working[id] = true
		}
	}
	f.mu.Lock()
	for id := range f.live {
		working[id] = true
	}
	f.mu.Unlock()
	for _, h := range f.role.known() {
		if o, _ := offered(h); !h.This && !h.Gone {
			for _, id := range o.Drains {
				working[id] = true
			}
		}
	}
	return working
}

func (f *Factory) paced(c Config, a engine.Action) string {
	why, _ := f.pacedBy(c, a)
	return why
}

func (f *Factory) pacedBy(c Config, a engine.Action) (why string, load bool) {
	if c.Parallel == nil {
		return "", false
	}
	for _, items := range f.busy(c) {
		if _, ok := items[a.Item]; ok {
			return "", false
		}
	}
	working := f.atWork(c)
	delete(working, a.Item)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		pace := c.Parallel.Now(state.Pace)
		most := pace.Number
		if len(working) >= most {
			why = fmt.Sprintf("the factory works on %d of %d items", len(working), most)
			load = pace.By == engine.ByLoad
			return
		}
		it := state.Items[a.Item]
		now := time.Now()
		if it == nil || !applied.New(it) || applied.Urgent(state, now, a.Item) {
			return
		}
		waiting := applied.Flow(state, now).Waiting
		if fewer := max(1, most-max(0, waiting-c.Parallel.Waiting)); len(working) >= fewer {
			why = fmt.Sprintf("the factory works on %d items, and starts a new one below %d while %d begun ones wait", len(working), fewer, waiting)
		}
	})
	return why, load
}

func (f *Factory) capacity(c Config) (number int, why string) {
	says := func(who string, takes, most int, l *cloud.Load) string {
		said := fmt.Sprintf("%s takes %d of at most %d", who, takes, most)
		if l != nil {
			said += ", " + l.Why
		}
		return said
	}
	if !f.role.many() {
		return f.number(c), says("this machine", f.number(c), c.Machine.Items, f.loaded())
	}
	var whys []string
	hosts := f.role.known()
	for _, h := range hosts {
		if h.TakesNone() {
			continue
		}
		takes, most, l := f.number(c), c.Machine.Items, f.loaded()
		if !h.This {
			o, ok := offered(h)
			if !ok || !h.Serves || h.Cannot() != "" {
				continue
			}
			takes, most, l = o.Items, o.Items, o.Load
			if l != nil {
				most = max(takes, l.Most)
			}
		}
		number += takes
		whys = append(whys, says(cloud.NameOf(hosts, h.ID), takes, most, l))
	}
	return number, strings.Join(whys, "; ")
}

func (f *Factory) notePace(ctx context.Context) error {
	if f.lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	var pace engine.Pace
	var changed bool
	load, why := f.capacity(c)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if c.Parallel == nil {
			pace, changed = engine.Pace{Reason: "parallel is not set any more"}, state.Pace.Limit != 0
			return
		}
		pace, changed = applied.Pace(state, time.Now(), *c.Parallel, load, why)
	})
	if !changed {
		return nil
	}
	return f.Book.Note(engine.OpParallel, "", pace, satelle)
}
