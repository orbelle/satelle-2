package share

import (
	"context"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/work"
)

func (f *Factory) Room(ctx context.Context, a engine.Action) (why string, full bool) {
	c, err := f.Config(ctx)
	if err != nil {
		return err.Error(), false
	}
	busy, needsPlace := f.BusyHere(c), !a.NoPlace && !f.MayClear(a)
	why, full = f.Crowded(ctx, a, busy, f.Held()[f.Me()], work.Here, f.Number(c))
	if full && !needsPlace {
		why, full = "", false
	}
	if why == "" && a.NoPlace {
		why = f.RunsQuick(ctx, a)
	}
	place := work.PlaceFor(a, busy[a.Item])
	if work.PlacesIn(busy)[place] || why != "" && !full {
		if why == "" && needsPlace {
			why = f.Placeless(c, place)
			return why, why != ""
		}
		return why, false
	}
	if p, err := f.Place(ctx, a.Item); err == nil {
		if err := f.HasWork(ctx, p, a.Revision.ID); err != nil {
			return err.Error(), false
		}
	}
	if !full && needsPlace {
		why = f.Placeless(c, place)
	}
	return why, why != ""
}

func (f *Factory) Crowded(ctx context.Context, a engine.Action, busy, held map[string][]engine.Action, who string, items int) (why string, full bool) {
	if why := f.filled(a, held, who); why != "" {
		return why, false
	}
	agents, err := f.AgentsFor(ctx, a)
	if err != nil {
		return err.Error(), false
	}
	if why := work.WaitsItsTurn(a, held, agents); why != "" {
		return why, false
	}
	if a.Agent != "" {
		most, open := agents[a.Agent].AtOnce, work.Sessions(held, a.Agent)
		if who == work.Here {
			open += f.Talks.With(a.Agent)
		}
		if most != 0 && open >= most {
			return fmt.Sprintf("agent %s has %d of %d sessions open", a.Agent, open, most), false
		}
	}
	if a.NoPlace {
		return "", false
	}
	places := work.PlacesIn(busy)
	if !places[work.PlaceFor(a, busy[a.Item])] && len(places) >= items {
		if len(places) != len(busy) {
			return fmt.Sprintf("%s uses %d of %d places", who, len(places), items), true
		}
		return fmt.Sprintf("%s works on %d of %d items", who, len(busy), items), true
	}
	return "", false
}

func (f *Factory) filled(a engine.Action, held map[string][]engine.Action, who string) (why string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		for _, g := range applied.Sets[applied.Current].Groups {
			if g.AtOnce == 0 || !slices.Contains(g.Steps, a.Step) {
				continue
			}
			others := 0
			for id, open := range held {
				if id != a.Item && slices.ContainsFunc(open, func(o engine.Action) bool { return slices.Contains(g.Steps, o.Step) }) {
					others++
				}
			}
			if others >= g.AtOnce {
				why = fmt.Sprintf("group %s has %d of %d items on %s", g.Name, others, g.AtOnce, who)
				return
			}
		}
	})
	return why
}
