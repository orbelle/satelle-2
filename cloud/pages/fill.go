package pages

import (
	"context"
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const atOnce = 100

var errAgain = errors.New("the state is behind the rows that are filled from it")

func (h *Pages) livens(ctx context.Context, of Works, u store.Unfilled, rests bool) (more bool, err error) {
	pace := &pace{ctx: ctx, from: time.Now(), awake: !rests}
	if u.Filled && !u.Turned {
		if err := h.turnsOf(ctx, of, u.Factory); err != nil && !errors.Is(err, flat.ErrDamaged) {
			return false, err
		}
	}
	if u.Filled {
		defer pace.rest()
		return of.Mend(ctx, u.Factory)
	}
	f := &filling{done: map[string]string{}}
	err = of.Fill(ctx, u.Factory, h.form(), f.part, pace.rest)
	if errors.Is(err, flat.ErrDamaged) || errors.Is(err, errAgain) {
		return false, nil
	}
	return false, err
}

func (h *Pages) turnsOf(ctx context.Context, of Works, factory int64) error {
	o, err := of.StateOf(ctx, factory, h.form())
	if err != nil {
		return err
	}
	defer o.Close()
	from := o
	if !o.Made || o.Remake {
		if from, err = o.Former(); err != nil || from == nil {
			return err
		}
	}
	k := newKept("", "")
	if err := k.opens(from, from.Held); err != nil {
		return err
	}
	turns := k.turned()
	o.Close()
	return of.Turn(ctx, factory, turns)
}

func (k *kept) turned() *engine.Turns {
	t := &engine.Turns{Of: map[uint64]uint64{}, To: k.head}
	for _, open := range k.state.Troubles {
		if at := k.troubles[open.ID]; at != nil && at.since != open.ID {
			t.Of[open.ID] = at.since
		}
	}
	return t
}

type filling struct {
	named   uint64
	at      uint64
	changed time.Time
	layout  *flat.Layout
	open    []store.StateRow
	all     []store.StateVersion
	done    map[string]string
}

func (f *filling) part(o *store.State) (p store.FillPart, err error) {
	p.Sequence = o.Sequence
	if f.named < o.Sequence {
		to := min(f.named+batch, o.Sequence)
		events, err := o.Named(f.named, to, []string{engine.OpApplied, engine.OpTried})
		if err != nil {
			return p, err
		}
		for _, e := range events {
			set, err := engine.LiveSetIn(e)
			if err != nil {
				return p, err
			}
			if set.Version != "" {
				p.Sets = append(p.Sets, set)
			}
		}
		if f.named = to; to < o.Sequence {
			return p, nil
		}
	}
	left, err := f.left(o)
	if err != nil {
		return p, err
	}
	k := newKept("", "")
	if err := k.opens(o, func() ([]store.StateRow, error) { return f.open, nil }); err != nil {
		return p, err
	}
	if p.Last = len(left) <= atOnce; p.Last {
		if p.LiveHead, p.Schedules, err = k.book.LiveHead(); err != nil {
			return p, err
		}
		p.Turns = k.turned()
	}
	var some []string
	for _, v := range left[:min(atOnce, len(left))] {
		some, f.done[v.ID] = append(some, v.ID), v.Version
	}
	p.Items, p.Revisions, err = k.filled(o, some)
	return p, err
}

func (f *filling) left(o *store.State) (left []store.StateVersion, err error) {
	if o.Sequence < f.at {
		return nil, errAgain
	}
	if !o.Changed.Equal(f.changed) || o.Layout != f.layout {
		if f.open, err = o.Held(); err != nil {
			return nil, err
		}
		if f.all, err = o.Versions(); err != nil {
			return nil, err
		}
		f.at, f.changed, f.layout = o.Sequence, o.Changed, o.Layout
	}
	for _, v := range f.all {
		if f.done[v.ID] != v.Version {
			left = append(left, v)
		}
	}
	return left, nil
}

func (k *kept) filled(o *store.State, ids []string) ([]engine.LiveItem, []engine.LiveRevision, error) {
	var there []string
	for _, it := range k.items(ids...) {
		there = append(there, it.ID)
	}
	var sequences []uint64
	for _, id := range there {
		for _, n := range k.side(id).log {
			sequences = append(sequences, n.sequence)
		}
	}
	events, err := o.Revised(sequences)
	if err != nil {
		return nil, nil, err
	}
	about := map[string][]ledger.Event{}
	for _, e := range events {
		for _, id := range append(taken(e), e.Subject) {
			about[id] = append(about[id], e)
		}
	}
	items, revisions, err := k.book.Lives(there, about)
	if err != nil {
		return nil, nil, err
	}
	for i, it := range items {
		if runs := k.side(it.ID).runs; it.IsTask() && len(runs) != 0 {
			items[i].Homes, items[i].Lands = runs, true
		}
	}
	return items, revisions, k.broke
}
