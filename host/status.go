package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Status struct {
	Name    string
	Version string
	Serves  string `json:",omitempty"`
	Applied string
	Commit  engine.Commit
	Newer   string `json:",omitempty"`
	Serving bool
	Change  *Change `json:",omitempty"`
	Items   int
	Held    []engine.Held `json:",omitempty"`
	Runs    []Line
	Places  []Line
	Waits   []Line
	Person  []Line
	Queues  []Line
	Load    []Load
	Agents  []cloud.Agent
	Machine *cloud.Load    `json:",omitempty"`
	Intake  *engine.Intake `json:",omitempty"`
	Joined  *Joined        `json:",omitempty"`
	Service *Service       `json:",omitempty"`
	Unread  string         `json:",omitempty"`
	Others  []Line         `json:",omitempty"`
	Lacks   []cloud.Lack   `json:",omitempty"`
}

type Line struct {
	Item   string `json:",omitempty"`
	Title  string `json:",omitempty"`
	Queue  string `json:",omitempty"`
	Step   string `json:",omitempty"`
	What   string
	Do     string     `json:",omitempty"`
	Since  *time.Time `json:",omitempty"`
	Worker string     `json:",omitempty"`
	Host   string     `json:",omitempty"`
	Commit string     `json:",omitempty"`
	Trial  bool       `json:",omitempty"`
}

type Load struct {
	Group string
	Items int
	State string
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
		if hosts, err := f.askHosts(ctx, joined.Server, joined.Name); err == nil {
			joined.Hosts = hosts
		}
	}
	var said offer
	prime := true
	if joined != nil {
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
		if f.role.many() {
			said, prime = waits(joined.Hosts)
		}
	}
	s := Status{Name: c.Name, Applied: source, Newer: f.newer(ctx, source), Serving: serving, Items: c.Machine.Items,
		Runs: []Line{}, Places: []Line{}, Waits: []Line{}, Person: []Line{}, Queues: []Line{}, Load: []Load{}, Agents: agents, Machine: load, Joined: joined, Unread: unread}
	if now, err := f.served(); serving && err == nil {
		s.Change, s.Serves = now.Change, now.Version
	}
	if serving {
		s.Lacks = f.lacking()
	}
	titles := map[string]string{}
	parked := map[string]bool{}
	stays := map[string]bool{}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for _, id := range state.Order {
			it := state.Items[id]
			titles[id] = it.Title
			if commit := applied.Sets[it.Version].Source; !it.Ended && commit != source {
				s.Others = append(s.Others, Line{Item: id, Step: it.Step, What: on(commit, it.Trial), Commit: commit, Trial: it.Trial != nil})
			}
			parked[id] = applied.Sets[it.Version].Workflows[it.Workflow].Steps[it.Step].Park
			stays[id] = it.Stay != ""
			for _, k := range slices.Sorted(maps.Keys(it.Open)) {
				s.open(it, it.Open[k])
			}
		}
		s.Commit = applied.Sets[applied.Current].Commit
		s.Intake = applied.Intake(state, time.Now())
		s.Held = engine.Holding(applied, state, time.Now())
		s.loads(applied.Sets[applied.Current].Groups, state)
	})
	if s.Commit.Title == "" && s.Commit.Date.IsZero() {
		s.Commit = f.about(ctx, source)
	}
	for _, a := range due {
		if a.Item != "" && lacks == nil {
			if _, err := f.place(ctx, a.Item); err != nil {
				s.Person = append(s.Person, Line{Item: a.Item, Step: a.Step, What: err.Error()})
				continue
			}
		}
		var room string
		var full bool
		switch {
		case lacks != nil && !f.role.many():
			room = lacks.Error()
		case !prime:
			room = "is due, and no host is prime now"
		case f.role.many():
			room = cmp.Or(said.Waits[a.Item], a.Reason)
			full = a.Works() && slices.Contains(said.Places, a.Item)
		default:
			room, full = f.obstacle(ctx, a)
		}
		if full {
			s.place(Line{Item: a.Item, Step: a.Step, What: room})
			continue
		}
		s.due(a, parked[a.Item], stays[a.Item], room)
	}
	for _, lines := range [][]Line{s.Runs, s.Waits} {
		for i, l := range lines {
			id, away := f.away(l.Worker)
			if !away {
				id = f.role.this()
			}
			if id != 0 && l.Worker != "" {
				lines[i].Host = f.role.name(id)
			}
		}
	}
	for i, l := range s.Waits {
		if l.Since != nil && said.Waits[l.Item] != "" {
			s.Waits[i].What += ", and nobody looks for it: " + said.Waits[l.Item]
		}
	}
	for _, lines := range [][]Line{s.Runs, s.Places, s.Waits, s.Person, s.Queues, s.Others} {
		for i := range lines {
			lines[i].Title = titles[lines[i].Item]
		}
	}
	return s, nil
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
	if a.Kind == engine.KindAgent || a.Kind == engine.KindCold {
		who, err := f.author(ctx, a)
		var waits engine.Waits
		if errors.As(err, &waits) {
			return waits.Error(), false
		}
		a.Agent = who.Agent
	}
	return f.room(ctx, a)
}

func (s *Status) open(it *engine.Item, open engine.Attempt) {
	what := "the work of the step"
	if open.Gate != "" {
		what = "gate " + open.Gate
	}
	line := Line{Item: it.ID, Step: it.Step, What: what, Since: &open.Started, Worker: open.Worker}
	if open.Kind == engine.KindPerson {
		line.What += " asks " + open.Person
		answer := open.Gate
		if answer == "" {
			answer = it.Step
		}
		line.Do = fmt.Sprintf("answer %s %s yes|no REASON", it.ID, answer)
		s.Person = append(s.Person, line)
		return
	}
	if open.Worker == "" {
		line.What += " waits for an answer from outside"
		s.Waits = append(s.Waits, line)
		return
	}
	s.Runs = append(s.Runs, line)
}

func (s *Status) due(a engine.Action, parked, stays bool, room string) {
	line := Line{Item: a.Item, Step: a.Step, What: a.Reason}
	switch a.Kind {
	case engine.KindOffer:
		s.Person = append(s.Person, Line{Queue: a.Queue, What: a.Reason, Do: "start " + a.Queue})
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
		case parked || stays:
			line.Do = "move " + a.Item + " STEP"
			s.Person = append(s.Person, line)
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

func (s *Status) place(line Line) {
	if !slices.ContainsFunc(s.Places, func(l Line) bool { return l.Item == line.Item }) {
		s.Places = append(s.Places, line)
	}
}

func (s *Status) shown(id string) bool {
	return slices.ContainsFunc(slices.Concat(s.Runs, s.Person), func(l Line) bool { return l.Item == id })
}

func (s *Status) loads(groups []engine.Group, state engine.State) {
	for _, g := range groups {
		l := Load{Group: g.Name, State: "normal"}
		for _, it := range state.Items {
			if !it.Ended && slices.Contains(g.Steps, it.Step) {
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

func (f *Factory) Log(id string) ([]ledger.Event, error) {
	events, err := f.store.Read(0)
	if id == "" || err != nil {
		return events, err
	}
	return slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Subject != id }), nil
}
