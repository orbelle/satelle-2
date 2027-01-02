package share

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

const OpSeen = query.OpSeen

type SetAside = query.SetAside

func ResultsOf(h cloud.Host, file string) []factory.Outcome {
	o := h.Offer.Said()
	if o.Aside == nil || o.Aside.File != file {
		return nil
	}
	return o.Aside.Results
}

func (f *Factory) Offering(ctx context.Context) (named []cloud.Aside, offer offers.Received, err error) {
	files, err := f.AsideFiles()
	if err != nil {
		return nil, offer, err
	}
	for _, file := range files {
		a, ready := f.Asides.Ready(file)
		if !ready {
			continue
		}
		known, err := f.Recorded(file)
		if err != nil {
			return nil, offer, err
		}
		if known {
			continue
		}
		if _, err := f.Store.After(a.Last); err != nil {
			return []cloud.Aside{{File: file, Events: a.Events}}, f.OfferWith(ctx, &factory.OfAside{File: file, Results: a.Results}), nil
		}
	}
	return nil, f.Offer(ctx), nil
}

func (f *Factory) offers() ([]*factory.Pended, error) {
	list, err := f.Pended()
	if err != nil {
		return nil, err
	}
	files, err := f.Unrecorded()
	for _, a := range files {
		for _, o := range a.Results {
			list = append(list, &factory.Pended{Outcome: o})
		}
	}
	return list, err
}

func (f *Factory) PrepareAsides(ctx context.Context) error {
	list, err := f.Unrecorded()
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.Ready {
			continue
		}
		for len(a.Unsent) != 0 && f.shares(ctx, a.Unsent[0]) == nil {
			a.Unsent = a.Unsent[1:]
		}
		if len(a.Unsent) == 0 || time.Since(a.Since) >= factory.Stubborn {
			f.Asides.Mu.Lock()
			a.Ready = true
			f.Asides.Mu.Unlock()
		}
	}
	return nil
}

func (f *Factory) shares(ctx context.Context, c engine.Carried) error {
	if _, err := f.Item(c.Item); err != nil {
		return nil
	}
	p, err := f.Place(ctx, c.Item)
	if err != nil {
		return err
	}
	if !p.HasCommits() {
		return f.SendFiles(ctx, p, c.Revision.ID)
	}
	return p.Publish(ctx, c.Revision.ID)
}

type Missed struct {
	query.NotTaken
	At uint64
}

func (f *Factory) SetAsides() (query.Asides, error) {
	_, err := f.Pended()
	f.Pending.Mu.Lock()
	defer f.Pending.Mu.Unlock()
	return query.Asides{List: slices.Clone(f.Pending.Sides.List), Missed: slices.Clone(f.Pending.Sides.Missed)}, err
}

func (f *Factory) Missed() (list []Missed, err error) {
	sides, err := f.SetAsides()
	for _, m := range sides.Missed {
		list = append(list, Missed{m.NotTaken, m.At})
	}
	return list, err
}

func (f *Factory) turn(a engine.Action) (turn uint64) {
	if a.Request != nil {
		return a.Request.Event()
	}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if it := state.Items[a.Item]; it != nil && (a.Gate == engine.ReviewGate || applied.LooksBy(it, a.Gate)) {
			turn = applied.Turn(it, a.Gate)
		}
	})
	return turn
}

func (f *Factory) Had(ctx context.Context, a engine.Action) (*engine.Report, engine.Action, bool) {
	if f.keepsFor(a) {
		return nil, engine.Action{}, true
	}
	list, err := f.Pended()
	if err != nil {
		return nil, engine.Action{}, true
	}
	turn := f.turn(a)
	for _, p := range list {
		if !p.Fits(a, turn) {
			continue
		}
		r, now := p.Result.Report, a.Revision
		if r.From = p.Event; a.Gate == "" && p.Result.After != nil {
			now = *p.Result.After
		}
		if now.ID != a.Revision.ID {
			got, waits := f.brought(ctx, p, now.ID)
			if waits {
				f.Waits.Store(a.Item, factory.Obstacle{Why: fmt.Sprintf("commit %.12s of %s is fetched", now.ID, cloud.Called(p.Host, f.Role.Known()))})
				return nil, engine.Action{}, true
			}
			if !got {
				continue
			}
		}
		r.Now, r.Left = &now, p.Left
		f.Waits.Store(a.Item, factory.Obstacle{})
		return &r, *p.Start, false
	}
	return nil, engine.Action{}, false
}

func (f *Factory) keepsFor(a engine.Action) bool {
	files, err := f.AsideFiles()
	turn := f.turn(a)
	for _, file := range files {
		kept, unread := f.Asides.Get(file, f.ReadAside)
		if unread != nil || !slices.ContainsFunc(kept.Results, func(o factory.Outcome) bool { return (&factory.Pended{Outcome: o}).Fits(a, turn) }) {
			continue
		}
		if known, unread := f.Recorded(file); unread != nil || !known {
			f.Waits.Store(a.Item, factory.Obstacle{Why: "the result that was set aside here is not in the ledger yet"})
			return true
		}
	}
	return err != nil
}

func (f *Factory) brought(ctx context.Context, p *factory.Pended, commit string) (got, waits bool) {
	f.Pending.Mu.Lock()
	defer f.Pending.Mu.Unlock()
	if p.Got || p.Fault != "" {
		return p.Got, false
	}
	if p.Fetching || time.Now().Before(p.Next) {
		return false, true
	}
	if p.Since.IsZero() {
		p.Since = time.Now()
	}
	p.Fetching = true
	f.Share.All.Go(func() {
		err := f.fetches(ctx, p.Item, commit)
		f.Pending.Mu.Lock()
		defer f.Pending.Mu.Unlock()
		p.Fetching, p.Got, p.Next = false, err == nil, time.Now().Add(factory.Again)
		if err != nil && time.Since(p.Since) >= factory.Stubborn {
			p.Fault = factory.Veil(fmt.Sprintf("commit %.12s cannot be fetched: %v", commit, err))
		}
	})
	return false, true
}

func (f *Factory) fetches(ctx context.Context, id, commit string) error {
	ctx, cancel := context.WithTimeout(ctx, factory.Stubborn)
	defer cancel()
	p, err := f.Place(ctx, id)
	if err != nil {
		return err
	}
	if p.HasCommits() {
		err = p.Repository.Fetch(ctx, id, commit)
	} else if remote, unknown := f.FilesRemote(ctx); unknown != nil || remote == "" {
		err = cmp.Or(unknown, errors.New("the files of an item with no repository stay on their machine"))
	} else {
		err = f.syncFiles(ctx, p, commit)
	}
	if err != nil {
		return err
	}
	f.Pushes(id, commit)
	return nil
}

func (f *Factory) SettleAsides() error {
	before, err := f.Pended()
	if err != nil || len(before) == 0 {
		return err
	}
	faults := map[string]string{}
	f.Pending.Mu.Lock()
	for _, p := range before {
		faults[p.Event] = p.Fault
	}
	f.Pending.Mu.Unlock()
	why, there := map[string]string{}, map[string]bool{}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		earlier := map[string]bool{}
		for _, p := range before {
			it := state.Items[p.Item]
			there[p.Item] = it != nil
			turn, looks := uint64(0), false
			if it != nil {
				turn, looks = applied.Turn(it, p.Gate), applied.LooksBy(it, p.Gate)
			}
			why[p.Event] = p.WhyLeft(it, turn, looks, faults[p.Event], earlier[p.Item])
			earlier[p.Item] = earlier[p.Item] || why[p.Event] == ""
		}
	})
	now, err := f.Pended()
	if err != nil {
		return err
	}
	for _, p := range now {
		if why[p.Event] == "" {
			continue
		}
		about := p.Item
		if !there[about] {
			about = ""
		}
		reason := fmt.Sprintf("%s was set aside on %s and is not taken: %s", p.What(), cloud.Short(p.Host, f.Role.Known()), why[p.Event])
		if err := f.Book.Note(factory.OpNotTaken, about, work.NotTaken{Item: p.Item, Step: p.Step, Gate: p.Gate, Host: p.Host, Event: p.Event, Reason: reason}, factory.Satelle); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) Saw(event uint64, by engine.Actor) error {
	list, err := f.Missed()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(m Missed) bool { return m.At == event }) {
		return f.Book.SawPast(event, by)
	}
	if by.Kind != ledger.KindPerson {
		return fmt.Errorf("only a person says that they saw it, and %s is none", by.Name)
	}
	return f.Book.Act(engine.RightChange, OpSeen, "", query.SawIt{Event: event}, by)
}
