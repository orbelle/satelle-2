package pages

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

type numbers struct {
	Last  time.Time
	Rows  []measure
	Waits int
	Needs int
	Clear []uint64
	Ends  []time.Time
	Word  string
}

func (k *kept) counts(now time.Time) numbers {
	n := numbers{Last: k.last, Needs: k.status.Needs()}
	needs := k.demands().entries
	n.Waits = k.persons(needs)
	for _, e := range needs {
		if t := e.trouble; t != nil && t.Kind == engine.KindLimit && !t.Passed() && k.turn(e) == engine.Operator {
			n.Clear = append(n.Clear, t.since)
		}
	}
	n.Rows = k.measures(n.Waits)
	n.Ends, n.Word = k.ended(now)
	return n
}

func (n numbers) of(cleared []uint64) numbers {
	for _, since := range n.Clear {
		if slices.Contains(cleared, since) {
			n.Waits--
		}
	}
	n.Rows = slices.Clone(n.Rows)
	for i := range n.Rows {
		if n.Rows[i].Label == needsPerson {
			n.Rows[i] = needing(n.Rows[i].Href, n.Waits)
		}
	}
	return n
}

func (h *Pages) numbers(ctx context.Context) (map[string]counted, error) {
	stamps, err := h.source.Stamps(ctx)
	if err != nil {
		return nil, err
	}
	of := map[string]counted{}
	for _, s := range stamps {
		if s.Filled && h.source.Access(ctx, s.Factory).May(engine.RightSee) {
			of[s.Factory] = h.countsNow(ctx, s)
		}
	}
	return of, ctx.Err()
}

func (h *Pages) countsNow(ctx context.Context, s store.Stamp) counted {
	c := counted{Serving: s.Serving, Made: true}
	k, err := h.opens(ctx, Factory{ID: s.Factory, Name: s.Factory}, false, "")
	if err != nil {
		c.Fault = !errors.Is(err, errReading)
		c.Made = c.Fault
		return c
	}
	defer k.closes()
	cleared, now := k.cleared, time.Now()
	k.cleared = nil
	n := k.counts(now)
	c.Turn, c.Fault, c.numbers = k.turns(n.Ends, now), k.broke != nil, n.of(cleared)
	if k.live.Behind() {
		c.Behind = k.live.Sequence + 1
	}
	return c
}

type counted struct {
	numbers
	Made, Fault bool
	Serving     int
	Behind      uint64
	Turn        time.Time
}
