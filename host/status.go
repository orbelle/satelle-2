package host

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/placing"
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
	Progress     engine.Progress
	Views        []engine.View `json:",omitempty"`
	Joined       *Joined       `json:",omitempty"`
	Shared       *Shared       `json:",omitempty"`
	RunMemory    *RunMemory    `json:",omitempty"`
	Service      *Service      `json:",omitempty"`
	Unread       string        `json:",omitempty"`
	Replaced     string        `json:",omitempty"`
	Others       []Line        `json:",omitempty"`
	Lacks        []cloud.Lack  `json:",omitempty"`
	Parallel     *Parallel     `json:",omitempty"`
	Unpassed     []Unpassed    `json:",omitempty"`
	Settings     []Setting     `json:",omitempty"`
	Unheard      []Unheard     `json:",omitempty"`
	Unbrought    []Unbrought   `json:",omitempty"`
	Messages     []Line        `json:",omitempty"`
	Past         *Strayed      `json:",omitempty"`

	EndedSettings []engine.EndedSettings `json:",omitempty"`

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
	var served servedStatus
	var due []engine.Action
	if f.pull != nil {
		served, err = f.pullStatus()
	} else {
		due, err = f.Book.Due()
	}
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
	of := query.StatusOf{Names: hosts, Here: here, Due: due, Told: said, Running: running, There: there, Files: files, Rules: s.Replaced == "" && prime && (lacks == nil || f.role.many())}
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
	if f.pull != nil {
		now, s.Attached = &served.Status, served.Attached
	} else {
		sees(func() { now = of.Begin() })
	}
	at := position{c, lacks, said, serving, prime, s.Replaced != "", nil}
	if serving {
		at.reasons = f.keptReasons()
	}
	turns := make([]query.Turn, len(due))
	for i, a := range due {
		if turns[i], err = f.standing(ctx, a, now, at); err != nil {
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
		if f.pull != nil {
			now.Waits = append(now.Waits, kept...)
		} else {
			now.Turns(of, turns, asides, kept...)
		}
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
	if kept, err := f.keptExceptions(); f.pull != nil && err == nil && len(kept) == 0 {
		s.Exceptions = served.Exceptions
	}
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
	s.EndedSettings = of.EndedSettings
	s.Past, s.Wishes, s.Asks, s.KeptFrom, s.Schedules = of.Past, of.Wishes, of.Asks, of.KeptFrom, of.Schedules
	s.Progress = of.Progress
}

type position struct {
	config   Config
	lacks    error
	said     query.Told
	serving  bool
	prime    bool
	replaced bool
	reasons  []reason
}

func (f *Factory) waitsAlone(ctx context.Context, a engine.Action, at position) (why string, full bool) {
	if i := slices.IndexFunc(at.reasons, func(r reason) bool { return r.isOf(a) }); i >= 0 {
		return at.reasons[i].Why, at.reasons[i].Full
	}
	d, _ := placing.Decide(f.fromFiles(ctx, at.config, at.lacks, at.serving, a))
	return d.Why, len(d.Full) != 0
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
	many, placed := f.role.many(), a.Works() || a.Kind == engine.KindCheck
	switch {
	case !at.prime:
		t.Why = query.Unled
	case many:
		t.Why, t.Full = at.said.Of(a)
		if !placed {
			break
		}
		if why := placing.Of(f.workFor(ctx, at.config, at.lacks, a), placing.Replaced).Why; why != "" {
			t.Why, t.Full, t.Looks = why, false, why
		}
	case placed:
		why, full := f.waitsAlone(ctx, a, at)
		if t.Why, t.Full = why, full && a.Works(); a.Kind == engine.KindCheck {
			t.Looks = why
		}
		if t.Why == "" && at.serving && a.Works() && a.Gate == "" {
			if t.Why, err = f.lapsed(a.Item); err != nil {
				return t, err
			}
		}
	}
	if placed {
		t.Bare = f.withoutCommits(a)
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

func (f *Factory) EachItem(see func(engine.Item) error) error {
	var order []string
	f.Book.View(func(_ engine.Applied, state engine.State) { order = slices.Clone(state.Order) })
	for _, id := range order {
		var it engine.Item
		f.Book.View(func(_ engine.Applied, state engine.State) { it = *state.Items[id] })
		if err := see(it); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) EachEvent(see func(ledger.Event) error) error {
	if f.pull != nil {
		if err := f.pullLedger(); err != nil {
			return err
		}
	}
	return f.store.through(see, "SELECT event FROM events ORDER BY sequence")
}

func (f *Factory) Log(id string) ([]ledger.Event, error) {
	if id == "" {
		if f.pull != nil {
			if err := f.pullLedger(); err != nil {
				return nil, err
			}
		}
		return f.store.Read(0)
	}
	each, err := f.EachOf(id)
	if err != nil {
		return nil, err
	}
	var of []ledger.Event
	err = each(func(e ledger.Event) error {
		of = append(of, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return of, nil
}

func (f *Factory) EachOf(id string) (each func(see func(ledger.Event) error) error, err error) {
	if f.pull != nil {
		if err := f.pullLog(id); err != nil {
			return nil, err
		}
	}
	if f.reads == nil {
		if err := f.Book.Follow(); err != nil {
			return nil, err
		}
	}
	last, err := f.store.last()
	if err != nil {
		return nil, err
	}
	born, _, err := f.Book.Born(id)
	if err != nil {
		return nil, err
	}
	var made []ledger.Event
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
			made = append(made, e)
		}
	}
	slices.SortFunc(made, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return func(see func(ledger.Event) error) error {
		left := made
		upTo := func(sequence uint64) error {
			for ; len(left) != 0 && left[0].Sequence < sequence; left = left[1:] {
				if err := see(left[0]); err != nil {
					return err
				}
			}
			return nil
		}
		err := f.store.through(func(e ledger.Event) error {
			if err := upTo(e.Sequence); err != nil {
				return err
			}
			return see(e)
		}, "SELECT event FROM events WHERE json_extract(event, '$.Subject') = ? AND sequence <= ? ORDER BY sequence", id, int64(last))
		if err != nil {
			return err
		}
		return upTo(math.MaxUint64)
	}, nil
}
