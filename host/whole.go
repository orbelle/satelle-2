package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (f *Factory) readsWhole(ctx context.Context, s client.SignIn, j *joined) error {
	f.syncing.Lock()
	defer f.syncing.Unlock()
	for {
		whole, err := f.store.whole()
		if err != nil {
			return err
		}
		if whole {
			return f.becomesWhole(j)
		}
		newest, err := f.store.newest(1)
		if err != nil {
			return err
		}
		last, hash := ledger.Head(newest)
		more, err := s.Events(ctx, j.Name, last)
		if err != nil {
			return err
		}
		if len(more) != 0 {
			if err := f.appendsPage(j, last, hash, more); err != nil && !errors.Is(err, engine.ErrMoved) {
				return err
			}
			continue
		}
		head, err := s.Head(ctx, j.Name)
		if err != nil {
			return err
		}
		if head.Sequence > last {
			continue
		}
		if head.Sequence != last || head.Hash != hash {
			return fmt.Errorf("the %d events that were read here are not the ledger of %s, and they are left as they are", last, j.Name)
		}
		return f.becomesWhole(j)
	}
}

func (f *Factory) appendsPage(j *joined, last uint64, hash string, page []ledger.Event) error {
	if err := ledger.Continue(last, hash, page); err != nil {
		return err
	}
	to, _ := ledger.Head(page)
	if err := f.amend(j, func(now *joined) { now.Sent = max(now.Sent, to) }); err != nil {
		return err
	}
	return f.store.appendsPart(page)
}

func (f *Factory) becomesWhole(j *joined) error {
	last, err := f.store.last()
	if err != nil {
		return err
	}
	if err := f.Book.Replace(func() error {
		f.told = told{}
		f.saidAt.Store(nil)
		f.pending.forget()
		f.restarts.Add(1)
		return nil
	}); err != nil {
		return err
	}
	if err := errors.Join(f.store.isWhole(), f.amend(j, func(now *joined) { now.Sent = last })); err != nil {
		return err
	}
	f.stock.Store(nil)
	f.looksAtStart()
	return nil
}

func (f *Factory) wholeBeside(j *joined) error {
	if f.stock.Load() == nil {
		return nil
	}
	f.syncing.Lock()
	defer f.syncing.Unlock()
	whole, err := f.store.whole()
	if !whole || err != nil {
		return err
	}
	return f.becomesWhole(j)
}

func (f *Factory) keepsUp(ctx context.Context, s client.SignIn, j *joined, n cloud.Naming, halt func() bool) error {
	st := f.stock.Load()
	if st == nil {
		return f.follow(ctx, s, j, n.Head, false, halt)
	}
	leases, me := f.share.held(), f.role.this()
	for _, l := range n.Leases {
		if l.Host == me && !slices.Contains(leases, l.Event) {
			leases = append(leases, l.Event)
		}
	}
	err := f.refreshes(ctx, st, s, n.Head, leases)
	if !st.old.Load() && !lacksQuestions(ctx, s, j.Name, err) {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	return f.readsWhole(limited, s, j)
}

func (f *Factory) pulls(ctx context.Context, st *stock, l cloud.Lease) {
	s := &f.share
	ctx, cancel := context.WithCancel(ctx)
	t := &task{lease: l, cancel: cancel}
	s.tasks[l.ID] = t
	s.all.Go(func() {
		defer cancel()
		err := f.pullsFor(ctx, st, l)
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() != nil || s.handed {
			return
		}
		if err == nil {
			delete(s.tasks, l.ID)
		} else {
			p := lost("%v", err)
			p.Unfit = true
			text, _ := json.Marshal(p)
			t.result = string(text)
		}
		s.hurry.Store(true)
	})
}

func (f *Factory) pullsFor(ctx context.Context, st *stock, l cloud.Lease) error {
	for began := time.Now(); ; wait(ctx, again) {
		at, err := client.SignedIn(st.kept.Server)
		if err == nil {
			err = f.forLease(ctx, st, at, l)
		}
		if err == nil {
			return nil
		}
		if lacksQuestions(ctx, at, st.kept.Name, err) {
			st.old.Store(true)
			return nil
		}
		if !unanswered(answered(ctx, err)) || ctx.Err() != nil || time.Since(began) >= stubborn {
			return err
		}
	}
}
