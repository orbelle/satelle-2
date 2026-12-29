package pages

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const atOnce = 100

var errAgain = errors.New("the state is behind the rows that are filled from it")

func (h *Pages) livens(ctx context.Context, of Works, u store.Unfilled, rests bool) (more bool, err error) {
	if u.Filled {
		return of.Mend(ctx, u.Factory)
	}
	f, pace := &filling{}, &pace{ctx: ctx, from: time.Now(), awake: !rests}
	err = of.Fill(ctx, u.Factory, h.form(), f.part, pace.rest)
	if errors.Is(err, flat.ErrDamaged) || errors.Is(err, errAgain) {
		return false, nil
	}
	return false, err
}

type filling struct {
	began  bool
	at     uint64
	named  uint64
	layout *flat.Layout
	open   []store.StateRow
	held   map[string][sha256.Size]byte
	left   []string
}

func (f *filling) part(o *store.State) (p store.FillPart, err error) {
	if err := f.moves(o); err != nil {
		return p, err
	}
	p.Sequence = o.Sequence
	if f.named < o.Sequence {
		to := min(f.named+far, o.Sequence)
		if err := o.Named(f.named, to, []string{engine.OpApplied, engine.OpTried}, func(e ledger.Event) error {
			set, err := engine.LiveSetIn(e)
			if err == nil && set.Version != "" {
				p.Sets = append(p.Sets, set)
			}
			return err
		}); err != nil {
			return p, err
		}
		if f.named = to; to < o.Sequence {
			return p, nil
		}
	}
	k := newKept("", "")
	if err := k.opens(o, func() ([]store.StateRow, error) { return f.open, nil }); err != nil {
		return p, err
	}
	if p.Last = len(f.left) <= atOnce; p.Last {
		if p.LiveHead, p.Schedules, err = k.book.LiveHead(); err != nil {
			return p, err
		}
	}
	some := f.left[:min(atOnce, len(f.left))]
	f.left = f.left[len(some):]
	p.Items, p.Revisions, err = k.filled(o, some)
	return p, err
}

func (f *filling) moves(o *store.State) (err error) {
	if f.began && o.Sequence == f.at && o.Layout == f.layout {
		return nil
	}
	if o.Sequence < f.at {
		return errAgain
	}
	if f.open, err = o.Held(); err != nil {
		return err
	}
	held, changed := map[string][sha256.Size]byte{}, []string(nil)
	for _, r := range f.open {
		held[r.ID] = sha256.Sum256(slices.Concat(r.Data, r.Side))
		if f.held[r.ID] != held[r.ID] {
			changed = append(changed, r.ID)
		}
	}
	for id := range f.held {
		if _, still := held[id]; !still {
			changed = append(changed, id)
		}
	}
	if !f.began {
		f.left, err = o.Ranked()
	} else {
		err = o.After(f.at, func(e ledger.Event) error {
			changed = append(append(changed, e.Subject), taken(e)...)
			return nil
		})
		slices.Sort(changed)
		changed = slices.Compact(changed)
		f.left = append(changed, slices.DeleteFunc(f.left, func(id string) bool {
			_, moved := slices.BinarySearch(changed, id)
			return moved
		})...)
	}
	f.began, f.at, f.layout, f.held = true, o.Sequence, o.Layout, held
	return err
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
