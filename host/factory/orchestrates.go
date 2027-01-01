package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	SessionFile = "session-heard.json"
	leastGone   = time.Minute
)

func (f *Factory) SessionHeard() (at time.Time, err error) {
	path := f.Runtime(SessionFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return at, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &at)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("%s cannot be read: remove it: %w", path, err)
	}
	return at, nil
}

func (f *Factory) Presence() (engine.Presence, error) {
	p := engine.Presence{There: true, Listed: query.Listed}
	after := engine.Duration(0)
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil && set.StandIn != nil {
			after = set.StandIn.GoneAfter
		}
	})
	heard, err := f.SessionHeard()
	j, unread := f.Membership()
	if err := errors.Join(err, unread); err != nil {
		return p, err
	}
	p.There = after == 0 || query.Orchestrating(heard, after, time.Now()).There
	if j != nil {
		if !f.Serving() {
			if hosts, err := f.AskHosts(context.Background(), j.Server, j.Name); err == nil {
				j.Hosts = hosts
			}
		}
		now := &Joined{Hosts: j.Hosts}
		_, p.Gone = f.Fleet(now)
		f.Book.View(func(_ engine.Applied, state engine.State) { p.Gone = append(p.Gone, now.Left(state)...) })
	} else {
		j = &Membership{}
	}
	due, err := f.Book.Due()
	if err != nil {
		return p, err
	}
	for _, l := range f.withoutFiles(context.Background(), j.Hosts, j.Others, due) {
		p.Lacks = append(p.Lacks, engine.Matter{What: l.Item, Item: l.Item, Title: l.What, Since: *l.Since})
	}
	return p, nil
}

func (f *Factory) standsIn(item, session string) (by engine.Actor, stands bool) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		by.Name, stands = applied.StandsIn(state, item, session)
	})
	if !stands {
		return by, false
	}
	p, _ := f.Presence()
	by.Kind, by.Roles = ledger.KindAgent, []string{engine.Orchestrator}
	by.StandsIn = &engine.StandsIn{Item: item, Session: session, Presence: p}
	return by, true
}
