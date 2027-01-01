package work

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Placed() map[string]string {
	placed := map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			it := state.Items[id]
			if it.Place == "" || it.AtWork() {
				continue
			}
			placed[id] = it.Place
			if it.Place == factory.Worker {
				placed[id] = f.Me()
			}
		}
	})
	return placed
}

func needsNoPlace(a engine.Action) bool { return a.NoPlace }

func (f *Factory) Busy(c factory.Config) map[string]map[string][]engine.Action {
	busy := f.Held()
	for _, items := range busy {
		for id, open := range items {
			if items[id] = slices.DeleteFunc(open, needsNoPlace); len(items[id]) == 0 {
				delete(items, id)
			}
		}
	}
	if c.Parallel == nil {
		return busy
	}
	for id, who := range f.Placed() {
		if busy[who] == nil {
			busy[who] = map[string][]engine.Action{}
		}
		busy[who][id] = nil
	}
	return busy
}

func (f *Factory) Has(c factory.Config) map[string]map[string][]engine.Action {
	has, held := f.Busy(c), f.Held()
	add := func(who, id string) {
		if has[who] == nil {
			has[who] = map[string][]engine.Action{}
		}
		has[who][id] = has[who][id]
	}
	me := f.Me()
	f.Mu.Lock()
	for id, runs := range f.Live {
		if runs > len(f.Quick[id]) {
			add(me, id)
		}
	}
	f.Mu.Unlock()
	for _, h := range f.Role.Known() {
		if o, _ := factory.Offered(h); !h.This && !h.Gone {
			for _, id := range o.Drains {
				if open := held[h.Worker()][id]; !slices.ContainsFunc(open, needsNoPlace) || len(has[h.Worker()][id]) != 0 {
					add(h.Worker(), id)
				}
			}
		}
	}
	return has
}
