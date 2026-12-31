package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const overdue = 10 * time.Minute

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

type Stories struct {
	Max  int
	UpTo int `json:",omitempty"`
	Now  int
}

func (s Stories) String() string {
	text := engine.RunningMax + " " + engine.StoriesSaid(s.Max, s.UpTo)
	if s.Max == 0 {
		return text + ", takes nothing new"
	}
	if s.Now != 0 {
		text += fmt.Sprintf(", %d in force", s.Now)
	}
	return text
}

func (f *Factory) storiesOf(c Config, r engine.Running, h cloud.Host) (s Stories) {
	s.Max, s.UpTo = r.Stories(h.Machine, f.saidBy(h).stories)
	o, _ := offered(h)
	switch {
	case h.Gone || !h.Serves || h.TakesNone() || h.Cannot() != "" || s.Max == 0:
	case h.This:
		s.Now, _ = f.allows(c)
	case o.Load != nil:
		s.Now = o.Load.Number
	default:
		s.Now = o.Items
	}
	return s
}

type Strayed struct {
	engine.Past
	Event uint64
	Older int `json:",omitempty"`
}

func unsaid(list []engine.Stray) (last *Strayed) {
	for _, s := range list {
		if s.Said {
			continue
		}
		older := 0
		if last != nil {
			older = last.Older + 1
		}
		last = &Strayed{s.Past, s.Event, older}
	}
	return last
}

type Parallel struct {
	Runs   int
	Parked int
	Number int
	Limit  int
	Reach  int `json:",omitempty"`
	By     string
	Reason string
}

func (p Parallel) String() string {
	return engine.Pace{Number: p.Number, Limit: p.Limit, Reach: p.Reach, By: p.By, Reason: p.Reason}.Says(engine.Flow{Runs: p.Runs, Parked: p.Parked})
}

type Line struct {
	Item   string `json:",omitempty"`
	Title  string `json:",omitempty"`
	Queue  string `json:",omitempty"`
	Step   string `json:",omitempty"`
	Gate   string `json:",omitempty"`
	What   string
	Who    string     `json:",omitempty"`
	Do     string     `json:",omitempty"`
	Since  *time.Time `json:",omitempty"`
	Worker string     `json:",omitempty"`
	Host   string     `json:",omitempty"`
	Commit string     `json:",omitempty"`
	Trial  bool       `json:",omitempty"`
	Action *Action    `json:",omitempty"`
	Change *Judged    `json:",omitempty"`
	Unlike string     `json:",omitempty"`

	Question *engine.Call `json:",omitempty"`
}

type Action struct {
	ID    uint64
	Item  string
	Step  string
	Since time.Time
	engine.Call

	Unmarked bool   `json:",omitempty"`
	Mark     string `json:",omitempty"`
	Review   string `json:",omitempty"`

	Advice *engine.Advice `json:",omitempty"`

	Goes     []string `json:",omitempty"`
	Declined string   `json:",omitempty"`
}

func (a *Action) going(applied engine.Applied, state engine.State, it *engine.Item) {
	for _, m := range a.Moves {
		says, _ := engine.Goes(applied, state, it.ID, m.Answer, engine.Actor{})
		a.Goes = append(a.Goes, m.Answer+": "+says)
	}
	if len(a.Moves) != 0 {
		a.Declined = it.Declined
	} else if says, _ := engine.Goes(applied, state, it.ID, "", engine.Actor{}); says != "" {
		a.Goes = []string{"any answer: " + says}
	}
}

type Load struct {
	Group string
	Items int
	State string
}

func troubled(views []engine.View, troubles []engine.Trouble) []engine.View {
	for i := range views {
		if views[i].Kind == engine.InActions {
			for _, t := range troubles {
				views[i].Entries = append(views[i].Entries, t.Entry())
			}
			engine.InTurn(views[i].Entries)
		}
	}
	return views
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
	var said offer
	var unbrought []Unbrought
	prime := true
	if joined != nil {
		unbrought = f.unbrought(joined.Hosts)
		for i, h := range joined.Hosts {
			switch {
			case !h.This:
			case lacks == nil && h.Cannot() != "":
				joined.Hosts[i].Offer = nil
			case lacks != nil && !strings.Contains(h.Cannot(), source):
				joined.Hosts[i].Offer = f.offer(ctx)
			}
		}
		f.role.know(joined.Hosts)
		f.role.expects(joined.Others)
		if f.role.many() {
			said, prime = waits(joined.Hosts)
		}
	}
	s := Status{Name: c.Name, Applied: source, Newer: f.newer(ctx, source), Serving: serving, Items: c.Machine.Most,
		Runs: []Line{}, Places: []Line{}, Waits: []Line{}, Person: []Line{}, Orchestrator: []Line{}, OnHold: []Line{}, Queues: []Line{}, Load: []Load{}, Agents: agents, Machine: load, Joined: joined, Unread: unread, Unbrought: unbrought}
	running := f.inForce(c)
	if f.takesNothing(running, cloud.Host{This: true}) {
		s.Items = 0
	}
	s.Unheard = slices.DeleteFunc(said.Kept, func(u Unheard) bool { return !u.Until.After(time.Now()) })
	if c.Pool != nil {
		s.Pool = f.poolNow()
	}
	if after := c.Session.GoneAfter; after != nil {
		heard, err := f.lastSession(f.role.known())
		if err != nil {
			return Status{}, err
		}
		s.Session = orchestrates(heard, *after, time.Now())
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
	if lacks == nil {
		s.Unpassed = f.unpassed(machines)
	}
	files, err := f.withoutFiles(ctx, machines, joined != nil && joined.Others, due)
	if err != nil {
		return Status{}, err
	}
	titles := map[string]string{}
	asides, listed := map[string]engine.Aside{}, map[string]bool{}
	lost, trials := map[string]engine.Item{}, map[string]Line{}
	hosts, here := f.machines(c, joined)
	there, gone := f.fleet(joined)
	serve := f.there(serving)
	var named []string
	saidThere := f.saidOf(machines)
	var parallel engine.Parallel
	if c.Parallel != nil {
		parallel = f.parallel(c)
	}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for _, id := range said.Missing {
			if it := state.Items[id]; it != nil && time.Since(it.Since) >= overdue {
				lost[id] = *it
			}
		}
		for _, id := range state.Order {
			it := state.Items[id]
			titles[id] = it.Title
			if !it.Ended {
				s.KeptFrom = append(s.KeptFrom, keptFrom(it, machines)...)
			}
			if !it.Ended && len(it.Attached) != 0 || slices.ContainsFunc(it.Wishes, func(w engine.Wish) bool { return w.State == engine.WishOpen }) {
				named = append(named, id)
			}
			if it.Trial != nil {
				trials[id] = Line{}
				if story := engine.UnderTrial(applied, state, id); story != nil {
					trials[id] = Line{Item: story.ID, Step: story.Step}
				}
			}
			if n := it.New(); n != 0 {
				last := it.Messages[len(it.Messages)-1]
				s.Messages = append(s.Messages, Line{Item: id, Step: it.Step, What: fmt.Sprintf("%d new, the last from %s by %s", n, last.From, last.Way), Since: &last.At})
			}
			if aside, ok := engine.SetAside(applied, state, id); ok {
				asides[id] = aside
			}
			if commit := applied.Sets[it.Version].Source; !it.Ended && commit != source {
				what := on(commit, it.Trial)
				if applied.Strays(it) {
					what += fmt.Sprintf(": the applied workflows have no step %s of %s to work at", it.Step, it.Workflow)
				}
				s.Others = append(s.Others, Line{Item: id, Step: it.Step, What: what, Commit: commit, Trial: it.Trial != nil})
			}
			if c := it.Call; c != nil && c.For != engine.ForReview {
				listed[id] = true
				a := Action{ID: c.ID, Item: id, Step: it.Step, Since: c.At, Call: c.Call, Unmarked: c.Unmarked(), Mark: c.Mark}
				a.going(applied, state, it)
				if a.Unmarked && c.Review.Verdict != "" {
					a.Review = fmt.Sprintf("%s: %s", c.Review.Verdict, c.Review.Reason)
				}
				if c.For == engine.ForPerson && it.Trial == nil {
					s.Actions = append(s.Actions, a)
				} else {
					line := Line{Item: id, Step: it.Step, Since: &a.Since, Action: &a,
						What: fmt.Sprintf("action %d was reviewed: %s: %s", c.ID, c.Review.Verdict, c.Review.Reason), Do: fmt.Sprintf("action pass|withdraw %d REASON", c.ID)}
					if c.Review.Verdict == "" {
						line.What = fmt.Sprintf("action %d waits for the orchestrator", c.ID)
					}
					switch {
					case it.Trial != nil && c.For == engine.ForPerson && !c.Own:
						line.Do = fmt.Sprintf("reply %d %s NOTE", c.ID, strings.Join(c.Answers(), "|"))
					case it.Trial != nil:
						line.Do = fmt.Sprintf("action withdraw %d REASON", c.ID)
					case c.Waits != 0:
						line.What, line.Do = fmt.Sprintf("action %d waits: %s", c.ID, c.NoRoom()), fmt.Sprintf("action withdraw %d REASON", c.ID)
					}
					s.Orchestrator = append(s.Orchestrator, line)
				}
			}
			for _, k := range slices.Sorted(maps.Keys(it.Open)) {
				s.open(applied, state, it, it.Open[k])
			}
		}
		slices.SortStableFunc(s.Actions, func(a, b Action) int { return min(1, len(b.Mark)) - min(1, len(a.Mark)) })
		s.Commit = applied.Sets[applied.Current].Commit
		s.Past = unsaid(state.Strays())
		s.Brought = applied.Brought[applied.Current]
		if rule := applied.Sets[applied.Current].Applies; rule != nil {
			s.Applies = rule.Workflow
		}
		s.Intake = applied.Intake(state, time.Now())
		s.Waiting = engine.WaitingStories(applied, state)
		s.Next = engine.WhatNext(applied, state, time.Now())
		s.Held = engine.Holding(applied, state, time.Now())
		s.Wishes = engine.UnansweredWishes(state)
		s.Asks = engine.Unread(state)
		away := slices.Concat(gone, joined.left(state))
		s.Views = engine.Views(applied, state, due, time.Now(), away)
		linked(s.Views, state)
		s.Troubles = query.Listed(applied, state, due, time.Now(), away)
		s.Views = troubled(s.Views, s.Troubles)
		if c.Parallel != nil {
			now, flow := parallel.Now(state.Pace), applied.Flow(state, time.Now())
			s.Parallel = &Parallel{flow.Runs, flow.Parked, now.Number, now.Limit, now.Reach, now.By, now.Reason}
		}
		s.loads(applied.Sets[applied.Current].Groups, state)
		s.Settings = unusual(running, saidThere)
		s.Schedules = f.onMachines(engine.Schedules(applied, state, time.Now(), there, gone), applied, state, hosts, serve)
		for _, e := range slices.Concat(engine.Failures(applied, state, away), engine.StuckTrials(applied, state, time.Now())) {
			s.Orchestrator = append(s.Orchestrator, Line{Item: e.ID, Step: e.Step, What: e.What, Since: &e.Since})
		}
	})
	for i, a := range s.Asks {
		if _, named := c.Factories[a.Factory]; !named && lacks == nil && unknown == nil {
			s.Asks[i].Reason = notNamed(a.Factory).Error()
		}
	}
	if s.Commit.Title == "" && s.Commit.Date.IsZero() {
		s.Commit = f.about(ctx, source)
	}
	for _, id := range named {
		it, err := f.item(id)
		if err != nil {
			return Status{}, err
		}
		if len(it.Attached) != 0 {
			s.Attached = append(s.Attached, Attachments{id, it.Attached})
		}
	}
	var alone []string
	answers := map[piece]string{}
	words := f.ownWords()
	for _, a := range due {
		rests := a.Kind == engine.KindWait && asides[a.Item].OnHold
		if a.Item != "" && lacks == nil && !rests {
			if _, err := f.place(ctx, a.Item); err != nil {
				s.fault(Line{Item: a.Item, Step: a.Step, What: err.Error()}, trials)
				continue
			}
		}
		if a.Kind == engine.KindWait && !rests && listed[a.Item] {
			continue
		}
		if _, waits := lost[a.Item]; waits && a.Works() {
			if !slices.Contains(alone, a.Item) {
				alone = append(alone, a.Item)
			}
			continue
		}
		if a.Works() && slices.ContainsFunc(files, func(l Line) bool { return l.Item == a.Item }) {
			continue
		}
		var room string
		var full bool
		switch {
		case lacks != nil && !f.role.many():
			room = lacks.Error()
		case !prime:
			room = "is due, and no machine is the orchestrator now"
		case s.Replaced != "" && (a.Works() || a.Kind == engine.KindCheck):
			room, answers[pieceOf(a)] = heldBack, heldBack
		case f.role.many():
			turn := said.Turns[gateAt(a)]
			room = cmp.Or(turn, said.Waits[a.Item], a.Reason)
			full = turn == "" && a.Works() && slices.Contains(said.Places, a.Item)
		default:
			room, full = f.obstacle(ctx, a)
			if a.Kind == engine.KindCheck {
				answers[pieceOf(a)] = cmp.Or(f.rests(running, cloud.Host{This: true}, a), f.lacksRole(a, cloud.Host{This: true}, true), f.checkHolds(), f.secretOrToolHolds(ctx, c, a), f.leavesTo(a, cloud.Host{This: true}))
			}
			if room == "" && serving && a.Works() && a.Gate == "" {
				if room, err = f.lapsed(a.Item); err != nil {
					return Status{}, err
				}
			}
		}
		if why := f.withoutRole(a, serving); why != "" && s.Replaced == "" && prime && (lacks == nil || f.role.many()) {
			why += f.resting(running, a)
			room, full = why, false
			if a.Kind == engine.KindCheck {
				answers[pieceOf(a)] = why
			}
		}
		if (a.Works() || a.Kind == engine.KindCheck) && s.Replaced == "" && prime && (serving || f.role.many()) {
			if why := f.unoffered(a, words, serving).why; why != "" {
				room, full = why, false
				if a.Kind == engine.KindCheck {
					answers[pieceOf(a)] = why
				}
			}
		}
		if full {
			s.place(Line{Item: a.Item, Step: a.Step, What: room})
			continue
		}
		if left, ok := f.Book.Left(a); ok && room != "" {
			room += fmt.Sprintf(", and %s is left of its agent_wait", left.Round(time.Second))
		}
		s.due(a, asides[a.Item], room)
	}
	if err := f.ofMissing(&s, alone, lost, trials); err != nil {
		return Status{}, err
	}
	s.needs(files, trials, true)
	if err := f.ofOutage(&s, titles); err != nil {
		return Status{}, err
	}
	exceptions, err := f.exceptions()
	if err != nil {
		return Status{}, err
	}
	s.Exceptions = notEnded(exceptions)
	if joined != nil {
		joined.Shorts = cloud.Shorts(hosts)
		delete(joined.Shorts, 0)
		joined.CanRun, joined.Stories, joined.Types = map[int64]CanRun{}, map[int64]Stories{}, map[int64]string{}
		joined.Tags, joined.Offers, joined.HeavyGates = map[int64][]string{}, map[int64][]string{}, map[int64]int{}
		for _, h := range joined.Hosts {
			if can, shown := f.showsRoles(h); shown {
				joined.CanRun[h.ID] = can
			}
			joined.Stories[h.ID] = f.storiesOf(c, running, h)
			joined.Types[h.ID] = f.typeAt(running, h)
			if most, _, _ := running.HeavyGates(f.machineOf(h)); most != 0 {
				joined.HeavyGates[h.ID] = most
			}
			if tags := f.tagsOn(running, h); len(tags) != 0 {
				joined.Tags[h.ID] = tags
			}
			o, _ := offered(h)
			serves := h.Serves && !h.Gone
			if h.This {
				o, serves = words, serving
			}
			if said := o.words(); serves && len(said) != 0 {
				joined.Offers[h.ID] = said
			}
		}
	} else {
		if can, shown := f.showsRoles(cloud.Host{This: true}); shown {
			s.CanRun = &can
		}
		of := f.storiesOf(c, running, cloud.Host{This: true, Machine: f.fullName(), Serves: serving && lacks == nil})
		s.Stories = &of
		s.Type, _ = running.Type(f.fullName(), f.begun.Type)
		s.Tags = running.Tags(f.fullName(), f.begun.Tags)
		s.HeavyGates, _, _ = running.HeavyGates(f.fullName())
		if serving {
			s.Offers = words.words()
		}
	}
	for _, lines := range [][]Line{s.Runs, s.Waits} {
		for i, l := range lines {
			if l.Worker == "" {
				continue
			}
			if f.worksAt(l.Worker) != 0 {
				lines[i].Host = f.recalled(f.whereOf(cmp.Or(l.Host, l.Worker)))
			}
			if l.Who != "" {
				lines[i].Who = f.whoAt(l.Who, cmp.Or(l.Host, l.Worker), hosts, here)
			}
		}
	}
	f.nameWho(s.Views, hosts, here)
	for i, l := range s.Waits {
		if why := cmp.Or(answers[piece{l.Item, l.Gate, 0}], said.Waits[l.Item]); l.Since != nil && why != "" {
			s.Waits[i].What += ", and nobody looks for it: " + why
		}
	}
	for _, lines := range [][]Line{s.Runs, s.Places, s.Waits, s.Person, s.Orchestrator, s.OnHold, s.Queues, s.Others, s.Messages, s.KeptFrom} {
		for i := range lines {
			lines[i].Title = titles[lines[i].Item]
		}
	}
	if joined != nil && joined.Removed {
		joined.Hosts = slices.DeleteFunc(slices.Clone(joined.Hosts), func(h cloud.Host) bool { return h.This })
	}
	return s, nil
}

func (f *Factory) worksAt(worker string) int64 {
	if id, away := f.away(worker); away {
		return id
	}
	return f.role.this()
}

func (f *Factory) whoAt(who, worker string, hosts []cloud.Host, here string) string {
	if f.worksAt(worker) != 0 {
		here = cloud.Short(f.recalled(f.whereOf(worker)), hosts)
	}
	return who + "@" + here
}

func (f *Factory) named(worker string) string {
	name := f.role.name(f.worksAt(worker))
	if h, _ := cloud.Recorded(name); h.Machine == "" {
		return ""
	}
	return name
}

func (f *Factory) whereOf(worker string) string { return cmp.Or(f.named(worker), worker) }

func (f *Factory) nameWho(views []engine.View, hosts []cloud.Host, here string) {
	for _, v := range views {
		for _, e := range v.Entries {
			for i, w := range e.Runs {
				e.Runs[i].Who = f.whoAt(w.Who, w.Worker, hosts, here)
			}
		}
	}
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
	said, _ := json.Marshal(offer{Short: c.Machines[name]})
	hosts = append(slices.Clip(hosts), cloud.Host{Machine: name, Offer: said})
	return hosts, cloud.Shorts(hosts)[0]
}

func (f *Factory) ofMissing(s *Status, ids []string, items map[string]engine.Item, trials map[string]Line) error {
	if len(ids) == 0 {
		return nil
	}
	hosts, err := f.whoSaved(ids)
	if err != nil {
		return err
	}
	var lines []Line
	for _, id := range ids {
		it := items[id]
		lines = append(lines, Line{Item: id, Step: it.Step, Since: &it.Since,
			What: fmt.Sprintf("waits for commit %.12s, which is not at the git remote: %s did the work and has to run and reach the remote", it.Revision.ID, f.nameOf(hosts[id]))})
	}
	s.needs(lines, trials, false)
	return nil
}

func (s *Status) fault(l Line, trials map[string]Line) {
	story, tried := trials[l.Item]
	if !tried {
		s.Person = append(s.Person, l)
		return
	}
	s.Orchestrator = append(s.Orchestrator, l)
	if story.Item != "" {
		story.What, story.Since = engine.CannotGoOn(l.Item, l.Step, l.What), l.Since
		s.Orchestrator = append(s.Orchestrator, story)
	}
}

func (s *Status) needs(lines []Line, trials map[string]Line, orchestrates bool) {
	for _, l := range lines {
		if _, tried := trials[l.Item]; orchestrates && !tried {
			s.Orchestrator = append(s.Orchestrator, l)
		} else {
			s.fault(l, trials)
		}
	}
	moved := map[string][]engine.Entry{}
	for i := range s.Views {
		v := &s.Views[i]
		if v.Kind == engine.InActions {
			continue
		}
		v.Entries = slices.DeleteFunc(v.Entries, func(e engine.Entry) bool {
			l := slices.IndexFunc(lines, func(l Line) bool { return l.Item == e.ID })
			if l < 0 {
				return false
			}
			e.Runs, e.Since = nil, *lines[l].Since
			to := engine.InActions
			e.Stands = engine.Operator
			if _, tried := trials[e.ID]; tried || orchestrates {
				to, e.Stands, e.Asks = engine.InStopped, engine.Orchestrator, engine.Orchestrator
			}
			moved[to] = append(moved[to], e)
			return v.Kind != engine.InRunning
		})
	}
	for i := range s.Views {
		s.Views[i].Entries = append(s.Views[i].Entries, moved[s.Views[i].Kind]...)
	}
}

func (f *Factory) whoSaved(ids []string) (map[string]string, error) {
	hosts := map[string]string{}
	for _, id := range ids {
		it, err := f.item(id)
		if err != nil {
			return nil, err
		}
		hosts[id] = it.Saved.Host
		if _, numbered := cloud.Recorded(it.Saved.Worker); numbered {
			hosts[id] = it.Saved.Worker
		}
	}
	return hosts, nil
}

func (f *Factory) ofOutage(s *Status, titles map[string]string) error {
	if s.Joined == nil {
		return nil
	}
	kept, err := f.keptStories()
	if err != nil {
		return err
	}
	for _, k := range kept {
		if k.Act != cloud.ActChange {
			titles[k.ID] = k.Story.Title
		}
		s.Waits = append(s.Waits, Line{Item: k.ID, What: k.what() + " waits for the server, and is carried out when this machine is the orchestrator again", Since: &k.At})
	}
	missed, err := f.missed()
	if err != nil {
		return err
	}
	for _, m := range missed {
		s.Person = append(s.Person, Line{Item: m.Item, Step: m.Step, What: m.Reason, Do: fmt.Sprintf("seen %d", m.at)})
	}
	waits, err := f.pended()
	if err != nil {
		return err
	}
	for _, p := range waits {
		s.Waits = append(s.Waits, Line{Item: p.Item, Step: p.Step, What: fmt.Sprintf("%s was set aside on %s, and waits to be taken", p.what(), f.nameOf(p.host))})
	}
	return nil
}

func on(commit string, trial *engine.Trial) string {
	if trial != nil {
		return fmt.Sprintf("trial of commit %.12s", commit)
	}
	return fmt.Sprintf("on commit %.12s", commit)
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
	held := cmp.Or(f.lacksRole(a, cloud.Host{This: true}, true), f.secretOrToolHolds(ctx, c, a), f.leavesTo(a, cloud.Host{This: true}))
	if held == "" {
		if why := f.turnAt(f.inForce(c), cloud.Host{This: true}, a); why != "" {
			return why, false
		}
	}
	if why := f.paced(c, a); why != "" {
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

func (f *Factory) secretOrToolHolds(ctx context.Context, c Config, a engine.Action) string {
	if !f.Serving() {
		return ""
	}
	o := offer{Lacks: map[string]string{}}
	for _, l := range f.lacking() {
		o.Lacks[l.What] = l.Why
	}
	why, _ := f.withoutSecretOrTool(ctx, c, a, o)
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

func wordless(applied engine.Applied, state engine.State, id string, open engine.Attempt) *engine.Call {
	if open.Kind != engine.KindPerson || open.Call != nil {
		return nil
	}
	return &engine.Wordless(applied, state, time.Now(), id, open).Call
}

func (s *Status) open(applied engine.Applied, state engine.State, it *engine.Item, open engine.Attempt) {
	if c := open.Call; c != nil && it.Trial == nil {
		s.Actions = append(s.Actions, Action{ID: c.ID, Item: it.ID, Step: it.Step, Since: c.At, Call: c.Call, Unmarked: c.Unmarked(), Mark: c.Mark, Advice: c.Advice})
		return
	}
	line := Line{Item: it.ID, Step: it.Step, Gate: open.Gate, What: engine.WorkOf(open.Gate), Since: &open.Started, Worker: open.Worker, Host: open.Machine}
	if open.Kind == engine.KindPerson {
		line.What += " asks " + open.Person
		line.Unlike = open.Unlike
		line.Question = wordless(applied, state, it.ID, open)
		answer := open.Gate
		if answer == "" {
			answer = it.Step
		}
		line.Do = fmt.Sprintf("answer %s %s yes|no REASON", it.ID, answer)
		if it.Trial != nil {
			s.Orchestrator = append(s.Orchestrator, line)
			return
		}
		s.Person = append(s.Person, line)
		return
	}
	if open.Worker == "" {
		line.What += " waits for an answer from outside"
		s.Waits = append(s.Waits, line)
		return
	}
	line.Who = open.Who()
	s.Runs = append(s.Runs, line)
}

func (s *Status) due(a engine.Action, aside engine.Aside, room string) {
	line := Line{Item: a.Item, Step: a.Step, What: a.Reason}
	switch a.Kind {
	case engine.KindOffer:
		s.list(a.Person, Line{Queue: a.Queue, What: a.Reason, Do: "start " + a.Queue})
	case engine.KindEarly:
		s.Queues = append(s.Queues, Line{Queue: a.Queue, What: a.Reason, Do: "start " + a.Queue})
	case engine.KindTask:
		s.Queues = append(s.Queues, Line{Queue: a.Queue, What: a.Reason})
	case engine.KindCheck:
	case engine.KindWait:
		switch {
		case a.Item == "":
			s.Queues = append(s.Queues, Line{Queue: a.Queue, What: a.Reason})
		case slices.ContainsFunc(s.Held, func(h engine.Held) bool { return h.ID == a.Item }):
		case aside.For != "":
			line.Do = "move " + a.Item + " STEP"
			if aside.OnHold {
				line.Do = "unhold " + a.Item
			}
			if !aside.Since.IsZero() {
				line.Since = &aside.Since
			}
			s.list(aside.For, line)
		case a.Attempt == 0 && !s.shown(a.Item):
			s.Waits = append(s.Waits, line)
		}
	default:
		if room != "" && a.Kind != engine.KindPerson {
			line.What = room
		} else if !s.Serving {
			line.What = "is due, and serve is not running"
		}
		s.Waits = append(s.Waits, line)
	}
}

func (s *Status) list(of string, line Line) {
	switch of {
	case engine.ForOrchestrator:
		s.Orchestrator = append(s.Orchestrator, line)
	case engine.ForHold:
		s.OnHold = append(s.OnHold, line)
	default:
		s.Person = append(s.Person, line)
	}
}

func (s *Status) place(line Line) {
	if !slices.ContainsFunc(s.Places, func(l Line) bool { return l.Item == line.Item && l.What == line.What }) {
		s.Places = append(s.Places, line)
	}
}

func (s *Status) shown(id string) bool {
	return slices.ContainsFunc(slices.Concat(s.Runs, s.Person), func(l Line) bool { return l.Item == id }) ||
		slices.ContainsFunc(s.Actions, func(a Action) bool { return a.Item == id })
}

func (s *Status) loads(groups []engine.Group, state engine.State) {
	for _, g := range groups {
		l := Load{Group: g.Name, State: "normal"}
		for _, it := range state.Items {
			if !it.Ended && it.Paused == nil && slices.Contains(g.Steps, it.Step) {
				l.Items++
			}
		}
		if g.Busy != 0 && l.Items >= g.Busy {
			l.State = "busy"
		}
		if g.Over != 0 && l.Items >= g.Over {
			l.State = "over"
		}
		s.Load = append(s.Load, l)
	}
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
