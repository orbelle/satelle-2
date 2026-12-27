package host

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const unsentLong = time.Minute

type Live struct {
	Name     string
	Page     string
	Server   string
	Serving  bool
	Serves   string
	Machines []Taken
	Views    []engine.View
	Next     engine.View
	Inbox    *engine.View
	Wishes   *engine.View
	Latest   []Event
	Process  Process
	Hosts    []cloud.Host

	Away    time.Time
	Unsent  uint64
	Waits   time.Time
	Agents  []AgentAt
	Lacks   []LackAt
	Differs []RunsAt

	Schedules []engine.Scheduled

	Questions map[string][]engine.Call

	Does  map[uint64]Did
	Quiet time.Duration
}

type Taken struct {
	Machine string
	Items   int
	Places  int
	Of      string
	Does    string
}

type Event struct {
	ledger.Event
	Item bool
	Who  string
}

type Process struct {
	Commit  string
	Date    time.Time
	Link    string
	Newer   string
	Applies string
}

type AgentAt struct{ Agent, Machine, State string }

type LackAt struct{ Machine, What string }

type RunsAt struct{ Machine, Version string }

type LiveView struct {
	root    string
	exports string
	f       *Factory

	git byGit

	mu    sync.Mutex
	heard *heard
}

type byGit struct {
	applied, head string
	newer, link   string
	date          time.Time
}

type heard struct {
	server, name string
	hosts        []cloud.Host
	away         time.Time
}

func OpenLive(root, exports string) *LiveView { return &LiveView{root: root, exports: exports} }

func (v *LiveView) Close() error {
	if v.f == nil {
		return nil
	}
	err := v.f.Close()
	v.f = nil
	return err
}

func (v *LiveView) Read(ctx context.Context, latest int) (Live, error) {
	if v.f != nil && v.follows() {
		if l, err := v.f.liveNow(ctx, v.last(), latest); err == nil {
			return v.placed(ctx, l), nil
		}
	}
	if err := v.Close(); err != nil {
		return Live{}, err
	}
	f, err := Look(v.root, v.exports)
	if err != nil {
		return Live{}, err
	}
	l, err := f.liveNow(ctx, v.last(), latest)
	if err != nil {
		f.Close()
		return Live{}, err
	}
	v.f = f
	return v.placed(ctx, l), nil
}

func (v *LiveView) placed(ctx context.Context, l Live) Live {
	p := &l.Process
	if head := v.f.tree().commit(ctx, "HEAD"); v.git.applied != p.Commit || v.git.head != head {
		v.git = byGit{applied: p.Commit, head: head, newer: v.f.newer(ctx, p.Commit), link: webOf(v.f.address(ctx), p.Commit)}
		if p.Date.IsZero() {
			v.git.date = v.f.about(ctx, p.Commit).Date
		}
	}
	p.Newer, p.Link = v.git.newer, v.git.link
	if p.Date.IsZero() {
		p.Date = v.git.date
	}
	return l
}

func (v *LiveView) follows() bool {
	sequence, hash := v.f.Book.Head()
	if sequence == 0 {
		return false
	}
	e, err := v.f.store.one(sequence - 1)
	return err == nil && e.Hash == hash
}

func (v *LiveView) last() *heard {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.heard
}

func (v *LiveView) Ask(ctx context.Context) {
	f := &Factory{Root: v.root}
	j, err := f.joined()
	var now *heard
	if err == nil && j != nil && !f.Serving() {
		asked := time.Now()
		hosts, err := f.askHosts(ctx, j.Server, j.Name)
		now = &heard{server: j.Server, name: j.Name, hosts: hosts}
		if unanswered(err) {
			now.away = asked
			if was := v.last(); was != nil && !was.away.IsZero() {
				now.away = was.away
			}
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.heard = now
}

func (f *Factory) liveNow(ctx context.Context, h *heard, latest int) (Live, error) {
	source, err := f.source()
	if err != nil {
		return Live{}, err
	}
	joined, err := f.Joined()
	if err != nil {
		return Live{}, err
	}
	due, err := f.Book.Due()
	if err != nil {
		return Live{}, err
	}
	c, err := f.configAt(ctx, source)
	if err != nil {
		if joined == nil {
			return Live{}, err
		}
		c = Config{Name: joined.Name}
	}
	agents, err := f.agentsNow(ctx)
	if err != nil && joined == nil {
		return Live{}, err
	}
	events, err := f.store.newest(latest)
	if err != nil {
		return Live{}, err
	}
	l := Live{Name: c.Name, Serving: f.Serving(), Questions: map[string][]engine.Call{}, Does: map[uint64]Did{}, Quiet: c.Machine.quietAfter()}
	if now, err := f.served(); l.Serving && err == nil {
		l.Serves = now.Version
	}
	if joined != nil {
		if err := f.server(&l, joined, h); err != nil {
			return Live{}, err
		}
	}
	left := f.leftOf(due)
	hosts, here := f.machines(c, joined)
	shorts, ended := cloud.Shorts(hosts), map[string]bool{}
	there, gone := f.fleet(joined)
	ran := make([][]engine.Working, len(events))
	f.Book.View(func(applied engine.Applied, state engine.State) {
		away := slices.Concat(gone, joined.left(state))
		l.Views = unstopped(engine.Views(applied, state, due, time.Now(), away), state)
		l.Next = nextOf(applied, state, due, l.Views, l.Hosts, left)
		l.Views = troubled(l.Views, query.Listed(applied, state, due, time.Now(), away))
		for _, id := range state.Order {
			open := state.Items[id].Open
			for _, key := range slices.Sorted(maps.Keys(open)) {
				if q := wordless(applied, state, id, open[key]); q != nil {
					l.Questions[id] = append(l.Questions[id], *q)
				}
			}
		}
		l.Inbox = engine.NewRequests(applied, state)
		l.Wishes = wished(applied, state)
		l.Schedules = ofThis(engine.Schedules(applied, state, time.Now(), there, nil), f.me())
		set := applied.Sets[applied.Current]
		l.Process.Commit, l.Process.Date = set.Source, set.Commit.Date
		if set.Applies != nil {
			l.Process.Applies = set.Applies.Workflow
		}
		for i, e := range events {
			l.Latest = append(l.Latest, Event{Event: e, Item: state.Items[e.Subject] != nil})
			ran[i] = slices.Clone(state.Ran[e.Sequence])
		}
		for id, r := range state.Remotes {
			ended[id] = !r.Ended.IsZero()
		}
	})
	f.nameWho(l.Views, hosts, here)
	for i := range l.Latest {
		l.Latest[i].Who = f.whoDid(l.Latest[i].Event, ran[i], hosts, here)
	}
	this := f.role.this()
	if !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == this }) {
		hosts, shorts[this] = append(slices.Clip(hosts), cloud.Host{ID: this}), here
	}
	for _, h := range hosts {
		if ended[h.Remote()] {
			continue
		}
		at := Taken{Machine: shorts[h.ID], Places: h.Places(), Of: h.Principal}
		if joined != nil && h.ID != 0 {
			at.Does = h.Duty()
		}
		lacks := h.Lacks()
		if h.ID == this {
			h.Agents, lacks = agents, nil
			if _, most := f.allows(c); !h.TakesNone() {
				at.Places = cmp.Or(most, at.Places)
			}
			if l.Serving {
				lacks = f.lacking()
			}
		}
		l.Machines = append(l.Machines, f.takes(at, h, l.Views))
		f.sees(l, h, h.ID == this)
		l.faults(h, at.Machine, lacks)
	}
	if !l.Serving && l.Away.IsZero() {
		l.elsewhere()
	}
	return l, nil
}

func unstopped(views []engine.View, state engine.State) []engine.View {
	at := func(kind string) int {
		return slices.IndexFunc(views, func(v engine.View) bool { return v.Kind == kind })
	}
	stopped := at(engine.InStopped)
	for _, e := range views[stopped].Entries {
		into := &views[at(engine.InActions)]
		if it := state.Items[e.ID]; it != nil && it.Trial != nil {
			into = &views[at(engine.InWaiting)]
		}
		into.Entries = append(into.Entries, e)
	}
	return slices.Delete(views, stopped, stopped+1)
}

func (f *Factory) leftOf(due []engine.Action) []string {
	all := make([]string, len(due))
	for i, a := range due {
		if left, ok := f.Book.Left(a); ok {
			all[i] = fmt.Sprintf(", and %s is left of its agent_wait", left.Round(time.Second))
		}
	}
	return all
}

func nextOf(applied engine.Applied, state engine.State, due []engine.Action, views []engine.View, hosts []cloud.Host, left []string) engine.View {
	next := engine.View{Kind: engine.InNext, Label: "Next"}
	prime, led := cloud.PrimeOf(hosts)
	waits := prime.Waits()
	told := map[string]bool{}
	for _, w := range engine.UnansweredWishes(state) {
		told[w.Item] = true
	}
	var idle []string
	for _, v := range views {
		if engine.MayCome(v.Kind) {
			for _, e := range v.Entries {
				if !told[e.ID] {
					idle = append(idle, e.ID)
				}
			}
		}
	}
	for _, id := range engine.Coming(applied, state, due, time.Now(), idle) {
		it, instead := state.Items[id], waits[id]
		if len(hosts) != 0 && !led {
			instead = "is due, and no machine is prime now"
		}
		e := engine.Entry{ID: id, Title: it.Title, Step: it.Step, Fault: engine.Faulted(applied, state, id)}
		var says []string
		aside, set := engine.SetAside(applied, state, id)
		if set {
			e.Since = aside.Since
		}
		for _, key := range slices.Sorted(maps.Keys(it.Open)) {
			open := it.Open[key]
			said := engine.WorkOf(open.Gate) + " waits for an answer from outside"
			if why := waits[id]; why != "" {
				said += ", and nobody looks for it: " + why
			}
			says = append(says, said)
			if e.Since.IsZero() || open.Started.Before(e.Since) {
				e.Since = open.Started
			}
		}
		for i, a := range due {
			switch {
			case a.Item != id || a.Kind == engine.KindCheck:
			case a.Kind == engine.KindWait && set:
				says = slices.Insert(says, 0, a.Reason)
			case a.Kind != engine.KindWait:
				says = append(says, a.Comes(instead, left[i]))
			case a.Attempt == 0:
				says = append(says, a.Reason)
			}
		}
		if e.What = strings.Join(says, "; "); it.Task != "" {
			e.What, _ = engine.Ahead(applied, state, time.Now(), id)
		}
		if e.Since.IsZero() {
			e.Since = it.Since
		}
		next.Entries = append(next.Entries, e)
	}
	return next
}

func wished(applied engine.Applied, state engine.State) *engine.View {
	all := engine.UnansweredWishes(state)
	if len(all) == 0 {
		return nil
	}
	v := &engine.View{Kind: engine.InWishes, Label: "Messages"}
	for _, w := range all {
		v.Entries = append(v.Entries, engine.Entry{ID: w.Item, Step: w.Step, Asks: engine.As(w.From, w.Role), Since: w.At, Title: fmt.Sprintf("%d: %s", w.ID, w.Text), Fault: engine.Faulted(applied, state, w.Item)})
	}
	return v
}

func (f *Factory) whoDid(e ledger.Event, ran []engine.Working, hosts []cloud.Host, here string) string {
	if len(ran) == 0 && e.ActorKind != ledger.KindSatelle {
		return e.Actor
	}
	var who []string
	for _, w := range ran {
		if name := f.whoAt(w.Who, w.Worker, hosts, here); !slices.Contains(who, name) {
			who = append(who, name)
		}
	}
	return strings.Join(who, ", ")
}

func (f *Factory) server(l *Live, joined *Joined, h *heard) error {
	l.Page, l.Server = joined.Page, joined.Server
	if joined.Away != nil {
		l.Away = *joined.Away
	}
	if h != nil && !l.Serving && h.server == joined.Server && h.name == joined.Name {
		if h.hosts != nil {
			joined.Hosts = h.hosts
		}
		if l.Away.IsZero() || h.away.IsZero() {
			l.Away = h.away
		}
	}
	l.Hosts = joined.Hosts
	f.role.know(l.Hosts)
	if joined.Unsent == 0 {
		return nil
	}
	first, err := f.store.one(joined.sent)
	if err != nil {
		return err
	}
	if since, err := time.Parse(time.RFC3339Nano, first.At); err == nil && time.Since(since) > unsentLong {
		l.Unsent, l.Waits = joined.Unsent, since
	}
	return nil
}

func (l *Live) elsewhere() {
	for _, h := range l.Hosts {
		if h.This || h.Gone || !h.Serves {
			continue
		}
		l.Serving = true
		if p := h.Runs(); p != nil && (h.Prime || l.Serves == "") {
			l.Serves = p.String()
		}
	}
}

func (f *Factory) takes(at Taken, h cloud.Host, views []engine.View) Taken {
	for _, v := range views {
		for _, e := range v.Entries {
			if !h.Gone && slices.ContainsFunc(e.Runs, func(w engine.Working) bool { return !w.NoPlace && f.worksAt(w.Worker) == h.ID }) {
				at.Items++
			}
		}
	}
	return at
}

func (l *Live) faults(h cloud.Host, machine string, lacks []cloud.Lack) {
	if h.Gone {
		return
	}
	for _, a := range h.Agents {
		if a.State != cloud.Working && a.State != cloud.Unchecked {
			l.Agents = append(l.Agents, AgentAt{a.Name, machine, a.State})
		}
	}
	for _, lack := range lacks {
		l.Lacks = append(l.Lacks, LackAt{machine, lack.What})
	}
	if at := h.Compared(l.Hosts); at.Differs {
		l.Differs = append(l.Differs, RunsAt{machine, at.Program})
	}
}
