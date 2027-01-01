package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

func Serves(root string) string {
	f := around(&factory.Factory{Root: root})
	if now, err := f.Served(); err == nil && f.Serving() {
		return now.Version
	}
	return ""
}

func (f *Factory) Status(ctx context.Context) (work.Status, error) {
	source, err := f.Source()
	if err != nil {
		return work.Status{}, err
	}
	joined, err := f.Joined()
	if err != nil {
		return work.Status{}, err
	}
	unread := ""
	var lacks, unknown error
	var c factory.Config
	if joined != nil {
		if lacks = f.Lacks(ctx); lacks == nil {
			unread = f.Unreadable(ctx, source)
		}
	}
	if lacks == nil {
		c, unknown = f.ConfigAt(ctx, source)
	}
	if unknown != nil && unread == "" {
		return work.Status{}, unknown
	}
	if lacks != nil || unknown != nil {
		c = factory.Config{Name: joined.Name}
	}
	due, err := f.Book.Due()
	if err != nil {
		return work.Status{}, err
	}
	if unknown != nil {
		due = nil
	}
	agents, err := f.AgentsNow(ctx)
	if err != nil {
		if unread == "" && lacks == nil {
			return work.Status{}, err
		}
		agents = []cloud.Agent{}
	}
	load := f.Loaded()
	if lacks != nil {
		load = nil
	}
	serving := f.Serving()
	if joined != nil && !serving {
		asked := time.Now()
		hosts, err := f.AskHosts(ctx, joined.Server, joined.Name)
		if err == nil {
			joined.Hosts = hosts
		}
		joined.Removed = client.Removed(err)
		if !factory.Unanswered(err) {
			joined.Away = nil
		} else if joined.Away == nil {
			joined.Away = &asked
		}
	}
	var said query.Told
	var unbrought []factory.Unbrought
	prime := true
	if joined != nil {
		unbrought = f.Unbrought(joined.Hosts)
		for i, h := range joined.Hosts {
			switch {
			case !h.This:
			case lacks == nil && h.Cannot() != "":
				joined.Hosts[i].Offer = nil
			case lacks != nil && !strings.Contains(h.Cannot(), source):
				joined.Hosts[i].Offer = f.Offer(ctx)
			}
		}
		f.Role.Know(joined.Hosts)
		f.Role.Expects(joined.Others)
		if f.Role.Many() {
			var at cloud.Host
			at, prime = cloud.PrimeOf(joined.Hosts)
			said = query.ToldBy(at)
		}
	}
	s := work.Status{Name: c.Name, Newer: f.Newer(ctx, source), Serving: serving, Items: c.Machine.Most, Agents: agents, Machine: load, Joined: joined, Unread: unread, Unbrought: unbrought}
	running := f.InForce(c)
	if f.TakesNothing(running, cloud.Host{This: true}) {
		s.Items = 0
	}
	if c.Pool != nil {
		s.Pool = f.PoolNow()
	}
	if after := c.Session.GoneAfter; after != nil {
		heard, err := f.LastSession(f.Role.Known())
		if err != nil {
			return work.Status{}, err
		}
		s.Session = query.Orchestrating(heard, *after, time.Now())
	}
	if now, err := f.Served(); serving && err == nil {
		s.Change, s.Serves = now.Change, now.Version
	}
	if lacks == nil && unknown == nil {
		s.Replaced = f.Replaced(ctx, c)
	}
	if serving {
		s.Lacks, s.Shared = cloud.WithoutParts(f.Lacking(), f.keptCheck()), f.Shared()
	}
	if memory := f.RunMemory(c); memory != (factory.RunMemory{}) {
		s.RunMemory = &memory
	}
	var machines []cloud.Host
	if joined != nil {
		machines = joined.Hosts
	}
	files := f.LacksFiles(ctx, machines, joined != nil && joined.Others, due)
	hosts, here := f.machines(c, joined)
	there, gone := f.Fleet(joined)
	words := f.OwnWords()
	most := 0
	if lacks == nil {
		most, _ = f.Allows(c)
	}
	of := query.StatusOf{Names: hosts, Here: here, Due: due, Told: said, Running: running, There: there, Files: files}
	if c.Parallel != nil {
		parallel := f.Parallel(c)
		of.Parallel = &parallel
	}
	sees := func(see func()) {
		f.Crew(serving, func(c query.Crew) {
			c.Own.Has, c.Own.Lacks, c.Own.Now, c.Own.Check = words.Has, words.Lacks, most, cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns})
			of.Crew, of.At, of.Away = c, time.Now(), slices.Concat(gone, joined.Left(c.State))
			see()
		})
	}
	var now *query.Status
	sees(func() { now = of.Begin() })
	turns := make([]query.Turn, len(due))
	for i, a := range due {
		if turns[i], err = f.standing(ctx, a, now, position{c, running, lacks, said, serving, prime, s.Replaced != ""}); err != nil {
			return work.Status{}, err
		}
	}
	var asides query.Asides
	var kept []factory.Line
	if joined != nil {
		if kept, err = f.waitsForServer(now.Titles); err != nil {
			return work.Status{}, err
		}
		if asides, err = f.SetAsides(); err != nil {
			return work.Status{}, err
		}
	}
	sees(func() {
		now.Turns(of, turns, asides, kept...)
		if joined != nil {
			at := of.Joined()
			joined.Shorts, joined.CanRun, joined.Stories, joined.Types, joined.Tags, joined.Offers, joined.HeavyGates = at.Shorts, at.CanRun, at.Stories, at.Types, at.Tags, at.Offers, at.HeavyGates
			return
		}
		if can, shown := of.ShowsRoles(cloud.Host{This: true}); shown {
			s.CanRun = &can
		}
		alone := of.StoriesAt(cloud.Host{This: true, Machine: f.FullName(), Serves: serving && lacks == nil})
		s.Stories = &alone
		s.Type, _ = running.Type(f.FullName(), f.Begun.Type)
		s.Tags = running.Tags(f.FullName(), f.Begun.Tags)
		s.HeavyGates, _, _ = running.HeavyGates(f.FullName())
		if serving {
			s.Offers = words.Words()
		}
	})
	s.Takes(now)
	exceptions, err := f.Exceptions()
	if err != nil {
		return work.Status{}, err
	}
	s.Exceptions = query.NotEnded(exceptions)
	if lacks != nil {
		s.Unpassed = nil
	}
	for i, a := range s.Asks {
		if _, named := c.Factories[a.Factory]; !named && lacks == nil && unknown == nil {
			s.Asks[i].Reason = notNamed(a.Factory).Error()
		}
	}
	if s.Commit.Title == "" && s.Commit.Date.IsZero() {
		s.Commit = f.About(ctx, source)
	}
	for _, id := range now.Named {
		it, err := f.Item(id)
		if err != nil {
			return work.Status{}, err
		}
		if len(it.Attached) != 0 {
			s.Attached = append(s.Attached, factory.Attachments{Item: id, Attached: it.Attached})
		}
	}
	if joined != nil && joined.Removed {
		joined.Hosts = slices.DeleteFunc(slices.Clone(joined.Hosts), func(h cloud.Host) bool { return h.This })
	}
	return s, nil
}

type position struct {
	config   factory.Config
	running  engine.Running
	lacks    error
	said     query.Told
	serving  bool
	prime    bool
	replaced bool
}

func (f *Factory) standing(ctx context.Context, a engine.Action, s *query.Status, at position) (t query.Turn, err error) {
	if a.Item != "" && at.lacks == nil && !s.Rests(a) {
		if _, err := f.Place(ctx, a.Item); err != nil {
			t.Fault = err.Error()
			return t, nil
		}
	}
	if s.Told(a) {
		return t, nil
	}
	many := f.Role.Many()
	switch {
	case at.lacks != nil && !many:
		t.Why = at.lacks.Error()
	case !at.prime:
		t.Why = query.Unled
	case at.replaced && (a.Works() || a.Kind == engine.KindCheck):
		t.Why, t.Looks = share.HeldBack, share.HeldBack
	case many:
		t.Why, t.Full = at.said.Of(a)
	default:
		this := cloud.Host{This: true}
		t.Why, t.Full = f.obstacle(ctx, a)
		if a.Kind == engine.KindCheck {
			t.Looks = cmp.Or(f.Rests(at.running, this, a), f.LacksRole(a, this, true), f.checkHolds(), f.needHolds(ctx, at.config, a), f.LeavesTo(a, this), f.ShortHere(a))
		}
		if t.Why == "" && at.serving && a.Works() && a.Gate == "" {
			if t.Why, err = f.Lapsed(a.Item); err != nil {
				return t, err
			}
		}
	}
	t.Rules = !at.replaced && at.prime && (at.lacks == nil || many)
	t.Words = !at.replaced && at.prime && (at.serving || many)
	if a.Works() || a.Kind == engine.KindCheck {
		t.Stays = f.StaysOnPrime(a)
	}
	t.Left, t.Waits = f.Book.Left(a)
	return t, nil
}

func (f *Factory) machines(c factory.Config, joined *factory.Joined) (hosts []cloud.Host, here string) {
	if joined != nil {
		hosts = joined.Hosts
	}
	if id := f.Role.This(); id != 0 {
		return hosts, cloud.Shorts(hosts)[id]
	}
	name, _ := os.Hostname()
	if slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Machine == name }) {
		return hosts, name
	}
	said, _ := json.Marshal(factory.Offer{Short: c.Machines[name]})
	hosts = append(slices.Clip(hosts), cloud.Host{Machine: name, Offer: said})
	return hosts, cloud.Shorts(hosts)[0]
}

func (f *Factory) waitsForServer(titles map[string]string) (lines []factory.Line, err error) {
	kept, err := f.KeptStories()
	for _, k := range kept {
		if k.Act != cloud.ActChange {
			titles[k.ID] = k.Story.Title
		}
		lines = append(lines, factory.Line{Item: k.ID, What: k.What() + " waits for the server, and is carried out when this machine leads again", Since: &k.At})
	}
	return lines, err
}

func (f *Factory) obstacle(ctx context.Context, a engine.Action) (why string, full bool) {
	if !a.Works() {
		return "", false
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err.Error(), false
	}
	if why := f.Rests(f.InForce(c), cloud.Host{This: true}, a); why != "" {
		return why, false
	}
	if a.Kind == engine.KindAgent || a.Kind == engine.KindCold {
		who, err := f.Author(ctx, a)
		var waits engine.Waits
		if errors.As(err, &waits) {
			return waits.Error(), false
		}
		a.Agent = who.Agent
	}
	if why := f.checkHolds(); why != "" {
		return why, false
	}
	if why := f.KeptAway(a, f.Here()); why != "" {
		return factory.Nobody + why, false
	}
	held := cmp.Or(f.LacksRole(a, cloud.Host{This: true}, true), f.needHolds(ctx, c, a), f.LeavesTo(a, cloud.Host{This: true}))
	if held == "" {
		if why := f.TurnAt(f.InForce(c), cloud.Host{This: true}, a); why != "" {
			return why, false
		}
	}
	if why := cmp.Or(f.KeptBack(cloud.Host{This: true}, a), f.Paced(c, a)); why != "" {
		return why, true
	}
	if held != "" {
		return held, false
	}
	name, why, _ := f.DoneAlone(ctx, a)
	if why != "" {
		return why, false
	}
	a.Agent = name
	return f.Room(ctx, a)
}

func (f *Factory) needHolds(ctx context.Context, c factory.Config, a engine.Action) string {
	if !f.Serving() {
		return ""
	}
	o := factory.Offer{Lacks: map[string]string{}}
	for _, l := range f.Lacking() {
		o.Lacks[l.What] = l.Why
	}
	why, _ := f.WithoutNeed(ctx, c, a, o)
	return why
}

func (f *Factory) checkHolds() string {
	if !f.Serving() {
		return ""
	}
	why, is, _ := share.Withheld(cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns}))
	if is == share.Wanting {
		why = factory.Nobody + why
	}
	return why
}

func (f *Factory) Lapsed(id string) (why string, err error) {
	events, err := f.Log(id)
	for _, e := range events {
		switch e.Operation {
		case engine.OpMoved, engine.OpAdopted, engine.OpReworded:
			why = ""
		case engine.OpStarted, engine.OpFinished, engine.OpLapsed:
			var a struct{ Gate, Reason string }
			if err := json.Unmarshal([]byte(e.Evidence), &a); err != nil {
				return "", err
			}
			if a.Gate == "" {
				why = ""
				if e.Operation == engine.OpLapsed {
					why = a.Reason
				}
			}
		}
	}
	return why, err
}

func (f *Factory) CommitOf(it engine.Item) (commit string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { commit = applied.Sets[it.Version].Source })
	return commit
}

func (f *Factory) Awaits(id string) (awaits string) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		awaits = engine.Awaits(applied, state, time.Now(), id)
	})
	return awaits
}

func (f *Factory) Items() []engine.Item {
	items := []engine.Item{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Order {
			items = append(items, *state.Items[id])
		}
	})
	return items
}

func (f *Factory) EachEvent(see func(ledger.Event) error) (err error) {
	failed := f.Store.Each(func(e ledger.Event) bool {
		err = see(e)
		return err == nil
	}, "SELECT event FROM events ORDER BY sequence")
	return cmp.Or(err, failed)
}
