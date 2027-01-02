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
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type (
	Line    = query.StatusLine
	Action  = query.StatusAction
	Load    = query.Load
	Stories = query.Stories

	Parallel = query.Parallel
	Unpassed = query.Unpassed
	Strayed  = query.Strayed
)

type Status struct {
	Name         string
	Version      string
	Serves       string `json:",omitempty"`
	Applied      string
	Commit       engine.Commit
	Brought      engine.Brought `json:",omitzero"`
	Applies      string         `json:",omitempty"`
	Newer        string         `json:",omitempty"`
	Serving      bool
	Change       *Change `json:",omitempty"`
	Items        int
	Held         []engine.Held `json:",omitempty"`
	Runs         []Line
	Places       []Line
	Waits        []Line
	Actions      []Action         `json:",omitempty"`
	Troubles     []engine.Trouble `json:",omitempty"`
	Person       []Line
	Orchestrator []Line
	OnHold       []Line
	Queues       []Line
	Load         []Load
	Agents       []cloud.Agent
	Machine      *cloud.Load     `json:",omitempty"`
	Stories      *Stories        `json:",omitempty"`
	Type         string          `json:",omitempty"`
	HeavyGates   int             `json:",omitempty"`
	Tags         []string        `json:",omitempty"`
	CanRun       *CanRun         `json:",omitempty"`
	Offers       []string        `json:",omitempty"`
	Intake       *engine.Intake  `json:",omitempty"`
	Waiting      []engine.Waited `json:",omitempty"`
	Next         *engine.Next    `json:",omitempty"`
	Views        []engine.View   `json:",omitempty"`
	Joined       *Joined         `json:",omitempty"`
	Shared       *Shared         `json:",omitempty"`
	RunMemory    *RunMemory      `json:",omitempty"`
	Service      *Service        `json:",omitempty"`
	Unread       string          `json:",omitempty"`
	Replaced     string          `json:",omitempty"`
	Others       []Line          `json:",omitempty"`
	Lacks        []cloud.Lack    `json:",omitempty"`
	Parallel     *Parallel       `json:",omitempty"`
	Unpassed     []Unpassed      `json:",omitempty"`
	Settings     []Setting       `json:",omitempty"`
	Unheard      []Unheard       `json:",omitempty"`
	Unbrought    []Unbrought     `json:",omitempty"`
	Messages     []Line          `json:",omitempty"`
	Past         *Strayed        `json:",omitempty"`

	Wishes []engine.Unanswered `json:",omitempty"`

	Asks []engine.Asked `json:",omitempty"`

	Exceptions []engine.Exception `json:",omitempty"`

	KeptFrom []Line `json:",omitempty"`

	Attached []Attachments `json:",omitempty"`

	Schedules []engine.Scheduled `json:",omitempty"`

	Session *Orchestrates `json:",omitempty"`

	Pool *PoolStatus `json:",omitempty"`
}

func Serves(root string) string {
	f := &Factory{Root: root}
	if now, err := f.served(); err == nil && f.Serving() {
		return now.Version
	}
	return ""
}

type StateMaking struct {
	Serves string
	Next   string
	Done   uint64
	All    uint64
	Fault  string `json:",omitempty"`
}

func Preparing(root string, by *Opener) (*StateMaking, error) {
	f := &Factory{Root: root}
	now, err := f.served()
	if err != nil || !f.Serving() || !runsThis(now.Program) {
		return nil, nil
	}
	if shelf, err := openShelf(f.runtime(stateFile)); err == nil {
		defer shelf.close()
		if shelf.form == by.Form {
			return nil, nil
		}
	}
	p := now.Prepares
	if p == nil && (now.Change != nil || now.Version == by.Runs) {
		return nil, nil
	}
	if p == nil {
		store, err := openStore(f.runtime("ledger.db"), "ro")
		if err != nil {
			return nil, err
		}
		defer store.Close()
		p = &cloud.Preparing{}
		if p.All, err = store.last(); err != nil {
			return nil, err
		}
	}
	return &StateMaking{now.Version, by.Runs, p.Done, p.All, p.Fault}, nil
}

func runsThis(path string) bool {
	program, err := os.Executable()
	if err != nil {
		return false
	}
	own, missing := os.Stat(program)
	at, err := os.Stat(path)
	return errors.Join(missing, err) == nil && os.SameFile(own, at)
}

func (f *Factory) Status(ctx context.Context) (Status, error) {
	source, err := f.source()
	if err != nil {
		return Status{}, err
	}
	joined, err := f.Joined()
	if err != nil {
		return Status{}, err
	}
	unread := ""
	var lacks, unknown error
	var c Config
	if joined != nil {
		if lacks = f.lacks(ctx); lacks == nil {
			unread = f.unreadable(ctx, source)
		}
	}
	if lacks == nil {
		c, unknown = f.configAt(ctx, source)
	}
	if unknown != nil && unread == "" {
		return Status{}, unknown
	}
	if lacks != nil || unknown != nil {
		c = Config{Name: joined.Name}
	}
	due, err := f.Book.Due()
	if err != nil {
		return Status{}, err
	}
	if unknown != nil {
		due = nil
	}
	agents, err := f.agentsNow(ctx)
	if err != nil {
		if unread == "" && lacks == nil {
			return Status{}, err
		}
		agents = []cloud.Agent{}
	}
	load := f.loaded()
	if lacks != nil {
		load = nil
	}
	serving := f.Serving()
	if joined != nil && !serving {
		asked := time.Now()
		hosts, err := f.askHosts(ctx, joined.Server, joined.Name)
		if err == nil {
			joined.Hosts = hosts
		}
		joined.Removed = client.Removed(err)
		if !unanswered(err) {
			joined.Away = nil
		} else if joined.Away == nil {
			joined.Away = &asked
		}
	}
	var said query.Told
	var unbrought []Unbrought
	prime := true
	if joined != nil {
		unbrought = f.unbrought(joined.Hosts)
		for i, h := range joined.Hosts {
			switch {
			case !h.This:
			case lacks == nil && h.Cannot() != "":
				joined.Hosts[i].Offer = offers.Received{}
			case lacks != nil && !strings.Contains(h.Cannot(), source):
				joined.Hosts[i].Offer = f.offer(ctx)
			}
		}
		f.role.know(joined.Hosts)
		f.role.expects(joined.Others)
		if f.role.many() {
			var at cloud.Host
			at, prime = cloud.PrimeOf(joined.Hosts)
			said = query.ToldBy(at)
		}
	}
	s := Status{Name: c.Name, Newer: f.newer(ctx, source), Serving: serving, Items: c.Machine.Most, Agents: agents, Machine: load, Joined: joined, Unread: unread, Unbrought: unbrought}
	running := f.inForce(c)
	if f.takesNothing(running, cloud.Host{This: true}) {
		s.Items = 0
	}
	if c.Pool != nil {
		s.Pool = f.poolNow()
	}
	if after := c.Session.GoneAfter; after != nil {
		heard, err := f.lastSession(f.role.known())
		if err != nil {
			return Status{}, err
		}
		s.Session = query.Orchestrating(heard, *after, time.Now())
	}
	if now, err := f.served(); serving && err == nil {
		s.Change, s.Serves = now.Change, now.Version
	}
	if lacks == nil && unknown == nil {
		s.Replaced = f.replaced(ctx, c)
	}
	if serving {
		s.Lacks, s.Shared = cloud.WithoutParts(f.lacking(), f.keptCheck()), f.shared()
	}
	if memory := f.runMemory(c); memory != (RunMemory{}) {
		s.RunMemory = &memory
	}
	var machines []cloud.Host
	if joined != nil {
		machines = joined.Hosts
	}
	files := f.lacksFiles(ctx, machines, joined != nil && joined.Others, due)
	hosts, here := f.machines(c, joined)
	there, gone := f.fleet(joined)
	words := f.ownWords()
	most := 0
	if lacks == nil {
		most, _ = f.allows(c)
	}
	of := query.StatusOf{Names: hosts, Here: here, Due: due, Told: said, Running: running, There: there, Files: files}
	if c.Parallel != nil {
		parallel := f.parallel(c)
		of.Parallel = &parallel
	}
	sees := func(see func()) {
		f.crew(serving, func(c query.Crew) {
			c.Own.Has, c.Own.Lacks, c.Own.Now, c.Own.Check = words.Has, words.Lacks, most, cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns})
			of.Crew, of.At, of.Away = c, time.Now(), slices.Concat(gone, joined.left(c.State))
			see()
		})
	}
	var now *query.Status
	sees(func() { now = of.Begin() })
	turns := make([]query.Turn, len(due))
	for i, a := range due {
		if turns[i], err = f.standing(ctx, a, now, position{c, running, lacks, said, serving, prime, s.Replaced != ""}); err != nil {
			return Status{}, err
		}
	}
	var asides query.Asides
	var kept []Line
	if joined != nil {
		if kept, err = f.waitsForServer(now.Titles); err != nil {
			return Status{}, err
		}
		if asides, err = f.setAsides(); err != nil {
			return Status{}, err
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
		alone := of.StoriesAt(cloud.Host{This: true, Machine: f.fullName(), Serves: serving && lacks == nil})
		s.Stories = &alone
		s.Type, _ = running.Type(f.fullName(), f.begun.Type)
		s.Tags = running.Tags(f.fullName(), f.begun.Tags)
		s.HeavyGates, _, _ = running.HeavyGates(f.fullName())
		if serving {
			s.Offers = wordsOf(words)
		}
	})
	s.takes(now)
	exceptions, err := f.exceptions()
	if err != nil {
		return Status{}, err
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
		s.Commit = f.about(ctx, source)
	}
	for _, id := range now.Named {
		it, err := f.item(id)
		if err != nil {
			return Status{}, err
		}
		if len(it.Attached) != 0 {
			s.Attached = append(s.Attached, Attachments{Item: id, Attached: it.Attached})
		}
	}
	if joined != nil && joined.Removed {
		joined.Hosts = slices.DeleteFunc(slices.Clone(joined.Hosts), func(h cloud.Host) bool { return h.This })
	}
	return s, nil
}

func (s *Status) takes(of *query.Status) {
	s.Applied, s.Commit, s.Brought, s.Applies, s.Held = of.Applied, of.Commit, of.Brought, of.Applies, of.Held
	s.Runs, s.Places, s.Waits, s.Actions, s.Troubles = of.Runs, of.Places, of.Waits, of.Actions, of.Troubles
	s.Person, s.Orchestrator, s.OnHold, s.Queues, s.Load = of.Person, of.Orchestrator, of.OnHold, of.Queues, of.Load
	s.Intake, s.Waiting, s.Next, s.Views, s.Others = of.Intake, of.Waiting, of.Next, of.Views, of.Others
	s.Parallel, s.Unpassed, s.Settings, s.Unheard, s.Messages = of.Parallel, of.Unpassed, of.Settings, of.Unheard, of.Messages
	s.Past, s.Wishes, s.Asks, s.KeptFrom, s.Schedules = of.Past, of.Wishes, of.Asks, of.KeptFrom, of.Schedules
}

type position struct {
	config   Config
	running  engine.Running
	lacks    error
	said     query.Told
	serving  bool
	prime    bool
	replaced bool
}

func (f *Factory) standing(ctx context.Context, a engine.Action, s *query.Status, at position) (t query.Turn, err error) {
	if a.Item != "" && at.lacks == nil && !s.Rests(a) {
		if _, err := f.place(ctx, a.Item); err != nil {
			t.Fault = err.Error()
			return t, nil
		}
	}
	if s.Told(a) {
		return t, nil
	}
	many := f.role.many()
	switch {
	case at.lacks != nil && !many:
		t.Why = at.lacks.Error()
	case !at.prime:
		t.Why = query.Unled
	case at.replaced && (a.Works() || a.Kind == engine.KindCheck):
		t.Why, t.Looks = heldBack, heldBack
	case many:
		t.Why, t.Full = at.said.Of(a)
	default:
		this := cloud.Host{This: true}
		t.Why, t.Full = f.obstacle(ctx, a)
		if a.Kind == engine.KindCheck {
			t.Looks = cmp.Or(f.rests(at.running, this, a), f.lacksRole(a, this, true), f.checkHolds(), f.needHolds(ctx, at.config, a), f.leavesTo(a, this), f.shortHere(a))
		}
		if t.Why == "" && at.serving && a.Works() && a.Gate == "" {
			if t.Why, err = f.lapsed(a.Item); err != nil {
				return t, err
			}
		}
	}
	t.Rules = !at.replaced && at.prime && (at.lacks == nil || many)
	t.Words = !at.replaced && at.prime && (at.serving || many)
	if a.Works() || a.Kind == engine.KindCheck {
		t.Stays = f.staysOnPrime(a)
	}
	t.Left, t.Waits = f.Book.Left(a)
	return t, nil
}

func (f *Factory) crew(serving bool, see func(query.Crew)) {
	hosts := f.role.known()
	stopped, turn := f.hiring.stops()
	c := query.Crew{Hosts: hosts, Many: f.role.many(), Serving: serving, Own: query.Own{Machine: f.fullName(), Worker: f.me(), Host: hostname(), Type: f.begun.Type, Tags: f.begun.Tags, Stories: f.begun.MaxStories, CanRun: f.begun.CanRun}, Stopped: stopped, Turn: turn}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		c.Applied, c.State = applied, state
		see(c)
	})
}

func (f *Factory) worksAt(worker string) int64 {
	if id, away := f.away(worker); away {
		return id
	}
	return f.role.this()
}

func (f *Factory) named(worker string) (name string) {
	f.crew(false, func(c query.Crew) { name = c.Named(worker) })
	return name
}

func (f *Factory) machines(c Config, joined *Joined) (hosts []cloud.Host, here string) {
	if joined != nil {
		hosts = joined.Hosts
	}
	if id := f.role.this(); id != 0 {
		return hosts, cloud.Shorts(hosts)[id]
	}
	name, _ := os.Hostname()
	if slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Machine == name }) {
		return hosts, name
	}
	said, _ := offers.Write(offer{Short: c.Machines[name]})
	hosts = append(slices.Clip(hosts), cloud.Host{Machine: name, Offer: said})
	return hosts, cloud.Shorts(hosts)[0]
}

func (f *Factory) waitsForServer(titles map[string]string) (lines []Line, err error) {
	kept, err := f.keptStories()
	for _, k := range kept {
		if k.Act != cloud.ActChange {
			titles[k.ID] = k.Story.Title
		}
		lines = append(lines, Line{Item: k.ID, What: k.what() + " waits for the server, and is carried out when this machine leads again", Since: &k.At})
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
	if why := f.rests(f.inForce(c), cloud.Host{This: true}, a); why != "" {
		return why, false
	}
	if a.Kind == engine.KindAgent || a.Kind == engine.KindCold {
		who, err := f.author(ctx, a)
		var waits engine.Waits
		if errors.As(err, &waits) {
			return waits.Error(), false
		}
		a.Agent = who.Agent
	}
	if why := f.checkHolds(); why != "" {
		return why, false
	}
	if why := f.keptAway(a, f.here()); why != "" {
		return nobody + why, false
	}
	held := cmp.Or(f.lacksRole(a, cloud.Host{This: true}, true), f.needHolds(ctx, c, a), f.leavesTo(a, cloud.Host{This: true}))
	if held == "" {
		if why := f.turnAt(f.inForce(c), cloud.Host{This: true}, a); why != "" {
			return why, false
		}
	}
	if why := cmp.Or(f.keptBack(cloud.Host{This: true}, a), f.paced(c, a)); why != "" {
		return why, true
	}
	if held != "" {
		return held, false
	}
	name, why, _ := f.doneAlone(ctx, a)
	if why != "" {
		return why, false
	}
	a.Agent = name
	return f.room(ctx, a)
}

func (f *Factory) needHolds(ctx context.Context, c Config, a engine.Action) string {
	if !f.Serving() {
		return ""
	}
	o := offer{Lacks: map[string]string{}}
	for _, l := range f.lacking() {
		o.Lacks[l.What] = l.Why
	}
	why, _ := f.withoutNeed(ctx, c, a, o)
	return why
}

func (f *Factory) checkHolds() string {
	if !f.Serving() {
		return ""
	}
	why, is, _ := withheld(cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns}))
	if is == wanting {
		why = nobody + why
	}
	return why
}

func (f *Factory) lapsed(id string) (why string, err error) {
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

func (f *Factory) newer(ctx context.Context, applied string) string {
	t := f.tree()
	head := t.commit(ctx, "HEAD")
	if changed, err := t.differs(ctx, applied, head); err != nil || !changed {
		return ""
	}
	if ahead, err := t.line(ctx, "rev-list", "-1", applied+".."+head, "--", folder); err != nil || ahead == "" {
		return ""
	}
	return head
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
	failed := f.store.each(func(e ledger.Event) bool {
		err = see(e)
		return err == nil
	}, "SELECT event FROM events ORDER BY sequence")
	return cmp.Or(err, failed)
}

func (f *Factory) Log(id string) ([]ledger.Event, error) {
	if id == "" {
		return f.store.Read(0)
	}
	of, err := f.store.about(id)
	if err == nil && f.reads == nil {
		err = f.Book.Follow()
	}
	if err != nil {
		return nil, err
	}
	born, _, err := f.Book.Born(id)
	if err != nil {
		return nil, err
	}
	for _, story := range born.Stories {
		e, err := f.store.born(story)
		if err != nil {
			return nil, err
		}
		if takes := engine.TakenBy(e); takes != nil && slices.Contains(takes.Requests, id) {
			alone, err := json.Marshal(engine.Created{Reason: takes.Reason, Takes: &engine.Takes{Requests: []string{id}, Reason: takes.Reason}})
			if err != nil {
				return nil, err
			}
			e.Evidence = string(alone)
			of = append(of, e)
		}
	}
	slices.SortFunc(of, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return of, nil
}
