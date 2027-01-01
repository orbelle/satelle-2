package work

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) PushWaitOf(ctx context.Context, a engine.Action) time.Duration {
	c, err := f.Config(ctx)
	if err != nil {
		c, _ = f.ConfigAt(ctx, a.Source)
	}
	return c.Machine.PushWaits()
}

func (f *Factory) PlaceHere(ctx context.Context, a engine.Action) (factory.Place, error) {
	p, err := f.Place(ctx, a.Item)
	if err == nil || f.Lacks(ctx) == nil {
		return p, err
	}
	c, err := f.ConfigAt(ctx, a.Source)
	if err != nil {
		return p, err
	}
	return f.PlaceBy(a.Item, c)
}

func (f *Factory) StaysOn(a engine.Action, commit string, until time.Time, cause error) string {
	name := f.FullName()
	if id := f.Role.This(); id != 0 {
		name = cloud.NameOf(f.Role.Known(), id)
	}
	return factory.Veil(fmt.Sprintf("commit %s of %s stays on %s, which could not bring it over until %s: %v", commit, a.Item, name, until.Format(time.RFC3339), cause))
}

func (f *Factory) AwaitsApplied(ctx context.Context, a engine.Action, commit string) (why string) {
	if f.Lacks(ctx) == nil {
		return ""
	}
	until := factory.HandOf(ctx).WaitsLong().Add(f.PushWaitOf(ctx, a))
	defer f.Share.DropsUnbrought(a.Event())
	for gap := factory.Again; ; gap = min(2*gap, factory.Pause) {
		source, err := f.Source()
		if err == nil {
			err = f.HoldCommit(ctx, source)
		}
		if err == nil || ctx.Err() != nil {
			return ""
		}
		left := time.Until(until)
		if left <= 0 {
			return f.StaysOn(a, commit, until, err)
		}
		f.Share.KeepsUnbrought(factory.Unbrought{Event: a.Event(), Item: a.Item, Step: a.Step, Commit: commit, For: factory.Veil(err.Error()), Until: until})
		factory.Wait(ctx, min(gap, left))
	}
}

func (f *Factory) EndsWithoutApplied(ctx context.Context, a engine.Action) (why string) {
	if f.Lacks(ctx) == nil {
		return ""
	}
	p, err := f.PlaceHere(ctx, a)
	commit := ""
	if err == nil {
		commit, _ = p.Stands(ctx)
	}
	return f.AwaitsApplied(ctx, a, cmp.Or(commit, a.Revision.ID))
}

func (f *Factory) Unbrought(hosts []cloud.Host) (all []factory.Unbrought) {
	open := f.Book.Begun(func(engine.Action) bool { return true })
	for _, h := range hosts {
		o, _ := factory.Offered(h)
		for _, u := range o.Unbrought {
			if u.Until.After(time.Now()) && slices.ContainsFunc(open, func(a engine.Action) bool { return a.Item == u.Item && a.Event() == u.Event }) {
				u.Machine = h.ID
				all = append(all, u)
			}
		}
	}
	return all
}
