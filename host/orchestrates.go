package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	sessionFile = "session-heard.json"
	leastGone   = time.Minute
)

type Orchestrates struct {
	There     bool
	Heard     *time.Time `json:",omitempty"`
	GoneAfter engine.Duration
}

func orchestrates(heard time.Time, after engine.Duration, now time.Time) *Orchestrates {
	o := &Orchestrates{GoneAfter: after}
	if !heard.IsZero() {
		o.Heard, o.There = &heard, !now.After(heard.Add(time.Duration(after)))
	}
	return o
}

func (f *Factory) sessionHeard() (at time.Time, err error) {
	path := f.runtime(sessionFile)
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

func (f *Factory) hearSession(at time.Time) error {
	lock, err := os.OpenFile(f.runtime("session-heard.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	last, err := f.sessionHeard()
	if err != nil || !at.After(last) {
		return err
	}
	data, err := json.Marshal(at.UTC())
	if err != nil {
		return err
	}
	return writeSynced(f.runtime(sessionFile), data)
}

func (f *Factory) lastSession(hosts []cloud.Host) (time.Time, error) {
	last, err := f.sessionHeard()
	for _, h := range hosts {
		if o, _ := offered(h); o.Session != nil && o.Session.After(last) {
			last = *o.Session
		}
	}
	return last, err
}

func (f *Factory) presence() (engine.Presence, error) {
	p := engine.Presence{There: true, Listed: query.Listed}
	after := engine.Duration(0)
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil && set.StandIn != nil {
			after = set.StandIn.GoneAfter
		}
	})
	heard, err := f.sessionHeard()
	j, unread := f.joined()
	if err := errors.Join(err, unread); err != nil {
		return p, err
	}
	p.There = after == 0 || orchestrates(heard, after, time.Now()).There
	if j != nil {
		if !f.Serving() {
			if hosts, err := f.askHosts(context.Background(), j.Server, j.Name); err == nil {
				j.Hosts = hosts
			}
		}
		now := &Joined{Hosts: j.Hosts}
		_, p.Gone = f.fleet(now)
		f.Book.View(func(_ engine.Applied, state engine.State) { p.Gone = append(p.Gone, now.left(state)...) })
	} else {
		j = &joined{}
	}
	due, err := f.Book.Due()
	if err != nil {
		return p, err
	}
	lines, err := f.withoutFiles(context.Background(), j.Hosts, j.Others, due)
	for _, l := range lines {
		p.Lacks = append(p.Lacks, engine.Matter{What: l.Item, Item: l.Item, Title: l.What, Since: *l.Since})
	}
	return p, err
}

func (f *Factory) standsIn(item, session string) (by engine.Actor, stands bool) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		by.Name, stands = applied.StandsIn(state, item, session)
	})
	if !stands {
		return by, false
	}
	p, _ := f.presence()
	by.Kind, by.Roles = ledger.KindAgent, []string{engine.Orchestrator}
	by.StandsIn = &engine.StandsIn{Item: item, Session: session, Presence: p}
	return by, true
}

func (f *Factory) BeginOn(what string, by engine.Actor) error {
	p, err := f.presence()
	if err != nil {
		return err
	}
	return f.Book.BeginOn(what, by, p.Lacks...)
}

func (f *Factory) Leave(what string, by engine.Actor) error { return f.Book.Leave(what, by) }

func (f *Factory) Offers(by engine.Actor) ([]engine.Offered, error) {
	p, err := f.presence()
	if err != nil {
		return nil, err
	}
	return f.Book.Offers(by, p)
}

func (f *Factory) hearOthers(hosts []cloud.Host) error {
	last, err := f.lastSession(hosts)
	if err != nil || last.IsZero() {
		return err
	}
	return f.hearSession(last)
}

func keepsSessions(ctx context.Context, root string) bool {
	f, _, applied, err := withoutState(root)
	if err != nil {
		return false
	}
	defer f.Close()
	if c, err := f.filesOf(ctx, applied.Sets[applied.Current].Source); err != nil || c.Session.GoneAfter == nil {
		return false
	}
	inside, _, _, err := f.inside()
	return err == nil && inside == ""
}

func HearSession(ctx context.Context, dir string, serves bool) (done func(), err error) {
	nothing := func() {}
	if agentAround() == "" {
		return nothing, nil
	}
	root, err := Find(dir)
	if err != nil {
		return nothing, nil
	}
	f := &Factory{Root: root}
	if now, err := f.served(); serves && err == nil && now.Process == os.Getpid() {
		return nothing, nil
	}
	if !exists(f.runtime("ledger.db")) || !keepsSessions(ctx, root) {
		return nothing, nil
	}
	if err := f.hearSession(time.Now()); err != nil || serves {
		return nothing, err
	}
	over, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-over:
				f.hearSession(time.Now())
				return
			case <-time.After(again):
				f.hearSession(time.Now())
			}
		}
	}()
	return func() { close(over); <-ended }, nil
}
