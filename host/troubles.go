package host

import (
	"context"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type troubles struct {
	term uint64
	led  time.Time
	last time.Time
}

func (f *Factory) noteTroubles(ctx context.Context, hosts []cloud.Host) error {
	now, t := time.Now(), &f.troubles
	if term, _ := f.role.may(); t.led.IsZero() || term != t.term {
		if !t.led.IsZero() {
			f.tried.Clear()
		}
		*t = troubles{term: term, led: now}
	}
	if !f.able.hasLooked() || now.Sub(t.last) < looking {
		return nil
	}
	t.last = now
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	if hosts, err = f.withThis(ctx, hosts); err != nil {
		return err
	}
	due, err := f.Book.Due()
	if err != nil {
		return err
	}
	find := query.Finder{Hosts: hosts, At: now}
	if c.Pool != nil {
		find.Pool = c.Pool.Secret
	}
	var found []engine.Trouble
	words := f.wordsDue(due)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		find.Applied, find.State = applied, state
		find.Full, find.Progress = engine.WhatNext(applied, state, now).Full, engine.ProgressOf(applied, state, now)
		found = find.Troubles(state.Troubles, f.nowhere(state.Troubles, due, words), due)
	})
	late, sure := f.hiring.trouble()
	found = append(found, late...)
	for i := range found {
		for _, text := range []*string{&found[i].Title, &found[i].Follows, &found[i].Reason} {
			*text = veil(*text)
		}
	}
	return f.Book.Troubled(found, func(of engine.Trouble) bool {
		_, kept := query.OfPool(of)
		return find.Stays(of) || of.Key == query.TroubleStandstill || (kept || of.Key == query.TroublePool) && !sure || of.Key == query.TroubleRoom && c.Machine.RoomAfter != nil && now.Sub(t.led) < time.Duration(*c.Machine.RoomAfter)
	}, satelle)
}

func (f *Factory) withThis(ctx context.Context, hosts []cloud.Host) ([]cloud.Host, error) {
	agents, err := f.agentsNow(ctx)
	hosts = slices.Clone(hosts)
	for i := range hosts {
		if h := &hosts[i]; h.This {
			h.Serves, h.Prime, h.Gone, h.Agents, h.Offer = true, true, false, agents, f.offer(ctx)
		}
	}
	return hosts, err
}

func (f *Factory) nowhere(open []engine.Trouble, due []engine.Action, words []query.WordsWait) map[string]query.Nowhere {
	all := map[string]query.Nowhere{}
	add := func(item, why string, missing ...string) {
		n := all[item]
		if len(n.Needs) == 0 {
			n.Why = why
		}
		n.Needs = append(n.Needs, missing...)
		all[item] = n
	}
	for i, a := range due {
		if a.Item == "" || !a.Works() && a.Kind != engine.KindCheck {
			continue
		}
		if wordsMissing(words[i], open, a.Item, add) {
			continue
		}
		if t, ok := f.tried.Load(pieceOf(a)); ok && t.(tried).of == nowOf(a) {
			if t := t.(tried); t.nowhere {
				add(a.Item, veil(t.why), t.missing...)
			}
			continue
		}
		for _, t := range open {
			need, lacks := query.LackOf(t)
			switch {
			case !slices.Contains(t.Items, a.Item), isWord(need):
			case lacks:
				add(a.Item, t.Reason, need)
			case query.IsOfStep(t):
				add(a.Item, t.Reason)
			}
		}
	}
	return all
}
