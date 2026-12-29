package pages

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const atOnce = 100

func (h *Pages) livens(ctx context.Context, of Works, u store.Unfilled, rests bool) (more bool, err error) {
	if u.Filled {
		return of.Mend(ctx, u.Factory)
	}
	o, err := of.StateOf(ctx, u.Factory, h.form())
	if err != nil {
		return false, err
	}
	defer o.Close()
	if !o.Made || o.Remake {
		if o, err = o.Former(); err != nil || o == nil {
			return false, err
		}
	}
	pace := &pace{ctx: ctx, from: time.Now(), awake: !rests}
	f := &filling{o: o, open: sync.OnceValues(o.Held)}
	head, err := f.head()
	if err == nil {
		err = of.Fill(ctx, u.Factory, head, func(put func(engine.LiveChange) error) error {
			ids, err := o.Ranked()
			if err != nil {
				return err
			}
			for some := range slices.Chunk(ids, atOnce) {
				c, err := f.rows(some)
				if err != nil {
					return err
				}
				if err := put(c); err != nil {
					return err
				}
				pace.rest()
			}
			return nil
		})
	}
	if errors.Is(err, flat.ErrDamaged) {
		return false, nil
	}
	return false, err
}

type filling struct {
	o    *store.State
	open opened
}

func (f *filling) kept() (*kept, error) {
	k := newKept("", "")
	return k, k.opens(f.o, f.open)
}

func (f *filling) head() (c engine.LiveChange, err error) {
	k, err := f.kept()
	if err != nil {
		return c, err
	}
	if c.LiveHead, c.Schedules, err = k.book.LiveHead(); err != nil {
		return c, err
	}
	err = f.o.Named([]string{engine.OpApplied, engine.OpTried}, func(e ledger.Event) error {
		set, err := engine.LiveSetIn(e)
		if err == nil && set.Version != "" {
			c.Sets = append(c.Sets, set)
		}
		return err
	})
	return c, err
}

func (f *filling) rows(ids []string) (c engine.LiveChange, err error) {
	k, err := f.kept()
	if err != nil {
		return c, err
	}
	k.items(ids...)
	var sequences []uint64
	for _, id := range ids {
		for _, n := range k.side(id).log {
			sequences = append(sequences, n.sequence)
		}
	}
	events, err := f.o.Picked(sequences)
	if err != nil {
		return c, err
	}
	about := map[string][]ledger.Event{}
	for _, e := range events {
		for _, id := range append(taken(e), e.Subject) {
			about[id] = append(about[id], e)
		}
	}
	if c.Items, c.Revisions, err = k.book.Lives(ids, about); err != nil {
		return c, err
	}
	for i, it := range c.Items {
		if runs := k.side(it.ID).runs; it.IsTask() && len(runs) != 0 {
			c.Items[i].Homes, c.Items[i].Lands = runs, true
		}
	}
	return c, k.broke
}
