package pages

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const partly = "Stories are still being read. These figures leave out those that are not read yet."

type kept struct {
	id      string
	name    string
	source  Source
	live    *store.Live
	broke   error
	unread  bool
	crewed  bool
	passing map[uint64]*engine.OpenCall
	head    uint64
	last    time.Time
	since   time.Time
	book    *engine.Book
	applied engine.Applied
	state   engine.State
	said    map[uint64]ledger.Event
	sides   map[string]*side
	spoken  map[string]bool
	tales   map[string]*engine.Tale
	acts    map[string]ledger.Event
	stays   []*engine.Tale
	status  status
	now     map[string][]line
	views   []folder
	next    folder
	placed  map[string]placed
	open    int
	opened  map[string]int
	awaits  int
	awaited map[string]int
	epics   []epic
	aimed   []epic
	hosts   []cloud.Host
	gone    []string
	due     []engine.Action
	waits   map[string]string
	led     bool
	figures map[int]map[string]*record

	shown    string
	asks     []string
	heard    []cloud.Act
	given    map[uint64]cloud.Act
	answered map[uint64]cloud.Act
	again    map[string]*engine.OpenCall
	backs    []cloud.Act

	troubles map[uint64]*trouble
	stops    []engine.Trouble
	cleared  []uint64

	told     []string
	broken   []string
	sessions *cloud.SessionList
	sent     []cloud.Act
}

type said struct {
	Kind                                                                                                        engine.Kind
	Gate, Command, Agent, Family, To, Verdict, Reason, Rule, Worker, Machine, Cause, Workflow, Version, Who, By string
	Part, Visit                                                                                                 int
	Full, Withdrawn, Again                                                                                      bool
	ForMessage                                                                                                  uint64
	Stood                                                                                                       *engine.Stood
	ID, Reply                                                                                                   uint64
	Call                                                                                                        *struct{}
	Answered                                                                                                    *struct{ ID uint64 }
}

func (s said) where() string { return cmp.Or(s.Machine, s.Worker) }

func newKept(id, name string) *kept {
	return &kept{id: id, name: name, passing: map[uint64]*engine.OpenCall{}, figures: map[int]map[string]*record{}, acts: map[string]ledger.Event{}, troubles: map[uint64]*trouble{},
		said: map[uint64]ledger.Event{}, sides: map[string]*side{}, spoken: map[string]bool{}, tales: map[string]*engine.Tale{}}
}

func (k *kept) closes() {
	if k.live != nil {
		k.live.Close()
		k.live = nil
	}
}

func (k *kept) Read(uint64) ([]ledger.Event, error) { return nil, nil }

func (k *kept) Append([]ledger.Event) error {
	return errors.New("the pages do not write to a ledger")
}

func (k *kept) peopled(a Access) {
	if k.cleared = a.Cleared; a.Members != nil {
		k.applied.Members, k.applied.Out, k.crewed = a.Members, a.Out, true
	}
}

func (k *kept) decides() error {
	due, err := k.book.Due()
	if err != nil {
		return err
	}
	k.lists(due)
	return k.broke
}

func (k *kept) lists(due []engine.Action) {
	k.due, k.asks = due, k.toAsk()
	k.given, k.again = k.waiting()
	k.backs = k.recallables()
	if k.answered = nil; k.led {
		k.answered = k.given
	}
	k.status = k.summary(due)
	views := engine.Views(k.applied, k.state, due, time.Now(), k.away())
	k.stops = query.ListedIn(views, k.state)
	k.now = map[string][]line{}
	for _, l := range slices.Concat(k.status.Runs, k.status.Person, k.status.Orchestrator, k.status.OnHold, k.status.Waits, k.status.waiting()) {
		if l.Item != "" {
			k.now[l.Item] = append(k.now[l.Item], l)
		}
	}
	k.sort(views)
}

func (k *kept) questions(it *engine.Item) (all []uint64) {
	for _, call := range k.calls(it) {
		all = append(all, call.ID)
	}
	return all
}

func (k *kept) toAsk() (about []string) {
	for _, id := range k.state.Order {
		it := k.state.Items[id]
		if len(k.questions(it)) != 0 || it.Call != nil {
			about = append(about, id)
		}
		if n := len(it.Given); n != 0 && !it.Ended && it.Given[n-1].Over == "" {
			about = append(about, k.answer(it)...)
		}
	}
	return about
}

func (k *kept) waiting() (given map[uint64]cloud.Act, again map[string]*engine.OpenCall) {
	given, again = map[uint64]cloud.Act{}, map[string]*engine.OpenCall{}
	waits := func(id string) bool {
		a, found := actOf(k.heard, id)
		_, settled := k.acts[id]
		return found && !settled && !a.Waiting() && !a.Back
	}
	for _, a := range k.heard {
		it := k.item(a.About)
		if it == nil || !waits(a.ID) {
			continue
		}
		if a.What == cloud.ActTakeBack {
			g, found := givenAt(it, cmp.Or(a.For, k.acts[a.To].Sequence))
			if found && it.Trial == nil && g.Over == "" && !it.Ended && g.Asked().For == engine.ForPerson {
				again[it.ID] = g.Asked()
			}
			continue
		}
		if _, first := given[a.For]; !first && replies(a) && slices.Contains(k.questions(it), a.For) && !waits(cloud.BackOf(a.ID)) {
			given[a.For] = a
		}
	}
	return given, again
}

func (k *kept) recallables() []cloud.Act {
	backs := slices.DeleteFunc(slices.Clone(k.heard), func(a cloud.Act) bool { return !k.recallable(k.heard, a) })
	slices.SortStableFunc(backs, func(a, b cloud.Act) int { return b.Made.Compare(a.Made) })
	return backs
}

func (k *kept) heed(acts []cloud.Act) (changed bool) {
	k.heard = acts
	k.fails(k.hearsOf(acts))
	k.knows(acts)
	for _, a := range acts {
		k.item(a.About)
	}
	given, again := k.waiting()
	if maps.EqualFunc(given, k.given, func(a, b cloud.Act) bool { return a.ID == b.ID }) && maps.EqualFunc(again, k.again, func(a, b *engine.OpenCall) bool { return a.ID == b.ID }) &&
		slices.EqualFunc(k.recallables(), k.backs, func(a, b cloud.Act) bool { return a.ID == b.ID }) && (len(given) == 0 || k.led == (len(k.answered) != 0)) {
		return false
	}
	k.lists(k.due)
	return true
}

func (k *kept) replying(it *engine.Item) (says string, all bool) {
	for _, question := range k.questions(it) {
		a, answered := k.answered[question]
		if !answered {
			return "", false
		}
		if says == "" {
			says = "the answer of " + a.By + " waits for a machine"
		}
	}
	return says, says != ""
}

func reopened(c *engine.OpenCall) string {
	return fmt.Sprintf("action %d is open again: %s", c.ID, c.Title)
}

func (k *kept) onHold(it *engine.Item, says string) string {
	if hold := engine.OnHold(k.applied, k.state, it.ID); hold != "" {
		return hold + "; " + says
	}
	return says
}

func taken(e ledger.Event) []string {
	if takes := engine.TakenBy(e); takes != nil {
		return takes.Requests
	}
	return nil
}

func read(e ledger.Event) said {
	var s said
	json.Unmarshal([]byte(e.Evidence), &s)
	return s
}

func moment(e ledger.Event) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	return at
}

func (k *kept) breaches(it *engine.Item) []engine.Breach { return k.tale(it.ID).Breaches }

func (k *kept) workflow(it *engine.Item) engine.Workflow {
	return k.applied.Sets[it.Version].Workflows[it.Workflow]
}

func (k *kept) mark(it *engine.Item) string {
	source := k.applied.Sets[it.Version].Source
	switch {
	case it.Trial != nil:
		return fmt.Sprintf("trial of %.12s", it.Trial.Commit)
	case !it.Ended && source != k.applied.Sets[k.applied.Current].Source:
		return fmt.Sprintf("on commit %.12s", source)
	}
	return ""
}

type status struct {
	Applied      string
	Commit       engine.Commit
	Held         []engine.Held
	Runs         []line
	Waits        []line
	Person       []line
	Orchestrator []line
	OnHold       []line
	Queues       []line
	Early        []line
	Queued       map[string]string
	Intake       string
	Next         *engine.Next
	Wishes       []engine.Unanswered
}

func (s status) Needs() int {
	n := len(s.Person)
	for _, h := range s.Held {
		if h.Asks {
			n++
		}
	}
	return n
}

func (s status) waiting() (lines []line) {
	for _, h := range s.Held {
		lines = append(lines, lineOf(h))
	}
	return lines
}

func lineOf(h engine.Held) line {
	return line{Item: h.ID, Title: h.Title, Step: h.Step, What: h.Awaits}
}

func (s *status) list(of string, l line) {
	switch of {
	case engine.ForOrchestrator:
		s.Orchestrator = append(s.Orchestrator, l)
	case engine.ForHold:
		s.OnHold = append(s.OnHold, l)
	default:
		s.Person = append(s.Person, l)
	}
}

type line struct {
	Item    string
	Title   string
	Queue   string
	Step    string
	Gate    string
	Part    int
	What    string
	Why     string
	Since   time.Time
	Worker  string
	Where   string
	Who     string
	Agent   string
	Command string
	Outside bool
	Due     bool
	Left    string
	Carries []engine.Carried
	Ask     uint64
	Aside   bool
	NoPlace bool
	due     engine.Action
}

func (l line) Says() string {
	if l.Due {
		return "waits for a machine: " + l.What
	}
	return l.What
}

func (k *kept) sheet() page {
	return page{kept: k, Base: Address(k.id), Status: k.status, Hosts: k.hosts, applied: k.applied, state: k.state, settled: k.acts, acts: k.heard, now: time.Now()}
}

func (k *kept) meet(hosts []cloud.Host) {
	was := k.away()
	k.met(hosts)
	if !slices.Equal(k.away(), was) {
		k.lists(k.due)
	}
}

func (k *kept) met(hosts []cloud.Host) {
	prime, led := cloud.PrimeOf(hosts)
	k.hosts, k.gone, k.waits, k.led = hosts, query.GoneOf(hosts), prime.Waits(), led
}

func (k *kept) away() []string { return slices.Concat(k.gone, query.LeftOf(k.hosts, k.state)) }

func (k *kept) instead(id string) string {
	if len(k.hosts) != 0 && !k.led {
		return "is due, and no machine leads now"
	}
	return k.waits[id]
}

func (k *kept) says(l line) string {
	said, waits := l.What, k.waits[l.Item]
	switch {
	case l.Worker != "" && l.Command != "":
		return l.Command
	case l.Worker != "" && l.Gate != "":
		return engine.WorkOf(l.Gate)
	case l.Worker != "":
		return "step " + l.Step
	case l.Outside && waits != "":
		return said + ", and nobody looks for it: " + waits
	case !l.Due || l.due.Kind == engine.KindPerson:
		return said
	}
	return cmp.Or(k.instead(l.Item), said) + l.Left
}

func (k *kept) waitsFor(l line) string {
	if !l.Due {
		return k.says(l)
	}
	return l.due.Comes(k.instead(l.Item), l.Left)
}

func (k *kept) tells(l line) string {
	if l.Worker != "" {
		return strings.TrimSuffix(l.What+": "+l.Command, ": ")
	}
	return strings.TrimSuffix(k.says(l)+": "+l.Why, ": ")
}

type load struct {
	Group string
	Items int
	Busy  int
	Over  int
	Full  int
	State string
	Most  int
	Mean  float64
}

func (l load) Average() string {
	return strconv.FormatFloat(math.Round(l.Mean*10)/10, 'f', -1, 64)
}

func (l load) Filled() string { return l.share(float64(l.Items)) }

func (l load) Mark() string { return l.share(l.Mean) }

func (l load) share(items float64) string {
	return fmt.Sprintf("%.2f%%", 100*items/float64(max(l.Most, 1)))
}

func (k *kept) summary(due []engine.Action) status {
	s := status{Queued: map[string]string{}, Held: engine.Holding(k.applied, k.state, time.Now()), Next: engine.WhatNext(k.applied, k.state, time.Now()), Wishes: engine.UnansweredWishes(k.state)}
	if i := k.applied.Intake(k.state, time.Now()); i != nil {
		s.Intake = sentence(*i)
	}
	shown, held := map[string]bool{}, map[string]bool{}
	for i, h := range s.Held {
		held[h.ID] = true
		if says, all := k.replying(k.state.Items[h.ID]); all {
			s.Held[i].Awaits, s.Held[i].Asks = says, false
		}
		if call := k.again[h.ID]; call != nil {
			s.Held[i].Awaits, s.Held[i].Asks = reopened(call), true
		}
	}
	for _, id := range k.state.Order {
		it := k.state.Items[id]
		for _, key := range slices.Sorted(maps.Keys(it.Open)) {
			if _, answered := k.answered[it.Open[key].Event()]; answered {
				shown[id] = true
				continue
			}
			shown[id] = s.open(it, it.Open[key]) || shown[id]
		}
		l := line{Item: id, Title: it.Title, Step: it.Step}
		if call := k.again[id]; call != nil && !held[id] {
			l.What, l.Since, l.Aside = k.onHold(it, reopened(call)), call.At, true
			s.Person = append(s.Person, l)
		}
		if says, all := k.replying(it); all && !held[id] && !busy(it) {
			if l.What = k.onHold(it, says); it.Paused != nil {
				l.Since, l.Aside = it.Paused.At, true
				s.OnHold = append(s.OnHold, l)
			} else {
				s.Waits = append(s.Waits, l)
			}
		}
	}
	for _, a := range due {
		if a.Item == "" {
			l := line{Queue: a.Queue, What: a.Reason, Carries: a.Carries, due: a}
			s.Queues = append(s.Queues, l)
			switch a.Kind {
			case engine.KindOffer:
				s.list(a.Person, l)
			case engine.KindEarly:
				s.Early = append(s.Early, l)
			}
			continue
		}
		if a.Queue != "" {
			s.Queued[a.Item] = a.Queue
		}
		it := k.state.Items[a.Item]
		aside, set := engine.SetAside(k.applied, k.state, a.Item)
		_, answered := k.replying(it)
		l := line{Item: a.Item, Title: it.Title, Step: a.Step, Gate: a.Gate, Part: a.Part, What: a.Reason, Due: a.Kind != engine.KindWait, due: a}
		if left, ok := k.book.Left(a); ok {
			l.Left = fmt.Sprintf(", and %s is left of its agent_wait", left.Round(time.Second))
		}
		switch {
		case a.Kind == engine.KindCheck, k.again[a.Item] != nil, a.Kind == engine.KindWait && (held[a.Item] || answered):
		case a.Kind == engine.KindWait && set:
			l.Aside, l.Since = true, aside.Since
			if question := k.station(it); question != nil {
				l.Ask = question.ID
			}
			if it.AsksOnHold() {
				l.What, l.Since, aside.For = k.onHold(it, fmt.Sprintf("action %d is open: %s", it.Call.ID, it.Call.Title)), it.Call.At, it.Call.For
			}
			s.list(aside.For, l)
			shown[a.Item] = true
		case a.Kind != engine.KindWait || a.Attempt == 0 && !shown[a.Item]:
			s.Waits = append(s.Waits, l)
		}
	}
	for _, e := range slices.Concat(engine.Failures(k.applied, k.state, k.away()), engine.StuckTrials(k.applied, k.state, time.Now())) {
		s.Orchestrator = append(s.Orchestrator, line{Item: e.ID, Title: e.Title, Step: e.Step, What: e.What, Since: e.Since})
	}
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		s.Applied, s.Commit = cmp.Or(set.Source, k.applied.Current), set.Commit
	}
	return s
}

func lineIn(it *engine.Item, open engine.Attempt) line {
	return line{Item: it.ID, Title: it.Title, Step: it.Step, Gate: open.Gate, Part: open.Part, What: engine.WorkOf(open.Gate), Since: open.Started, Worker: open.Worker, Where: open.Where(), Agent: open.Agent, Command: open.Command, NoPlace: open.NoPlace}
}

func personal(it *engine.Item, open engine.Attempt) line {
	l := lineIn(it, open)
	l.What, l.Why = it.Passing(open)
	l.Ask = open.Event()
	return l
}

func (s *status) open(it *engine.Item, open engine.Attempt) (shown bool) {
	l := lineIn(it, open)
	switch {
	case open.Kind == engine.KindPerson:
		if it.Trial != nil {
			s.Orchestrator = append(s.Orchestrator, personal(it, open))
			return true
		}
		s.Person = append(s.Person, personal(it, open))
	case open.Worker == "":
		l.What, l.Outside = l.What+" waits for an answer from outside", true
		s.Waits = append(s.Waits, l)
		return false
	default:
		l.Who = open.Who()
		s.Runs = append(s.Runs, l)
	}
	return true
}

func (p page) Load() []load {
	all, now := p.kept.loads(), time.Now()
	for i, g := range p.kept.rules().Groups {
		most, mean := p.kept.lastDay(g, now)
		all[i].Most, all[i].Mean = max(most, all[i].Items), mean
	}
	return all
}

func (p page) Partly() string {
	if p.kept.live.Partly {
		return partly
	}
	return ""
}

func (k *kept) loads() (all []load) {
	for _, g := range k.rules().Groups {
		all = append(all, k.load(g))
	}
	return all
}

func (k *kept) load(g engine.Group) load {
	l := load{Group: g.Name, Busy: g.Busy, Over: g.Over, Full: cmp.Or(g.Over, g.Busy)}
	for _, it := range k.state.Items {
		if !it.Ended && it.Paused == nil && slices.Contains(g.Steps, it.Step) {
			l.Items++
		}
	}
	l.State = l.level(l.Items)
	return l
}

func (k *kept) standing(now time.Time) []*engine.Tale {
	if k.stays == nil {
		all, err := k.live.Stood(now.Add(-day))
		k.fails(err)
		k.stays = []*engine.Tale{}
		for _, one := range all {
			k.stays = append(k.stays, one.Tale)
		}
	}
	return k.stays
}

func (k *kept) lastDay(g engine.Group, now time.Time) (most int, mean float64) {
	type turn struct {
		at time.Time
		by int
	}
	var turns []turn
	var held time.Duration
	for _, tale := range k.standing(now) {
		all := tale.Stays
		for i, s := range all {
			if !slices.Contains(g.Steps, s.Step) {
				continue
			}
			from, to := s.At, now
			if i+1 < len(all) && all[i+1].At.Before(now) {
				to = all[i+1].At
			}
			if start := now.Add(-day); from.Before(start) {
				from = start
			}
			if to.After(from) {
				held += to.Sub(from)
				turns = append(turns, turn{from, 1}, turn{to, -1})
			}
		}
	}
	slices.SortFunc(turns, func(a, b turn) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.by, b.by)) })
	items := 0
	for _, t := range turns {
		items += t.by
		most = max(most, items)
	}
	return most, float64(held) / float64(day)
}
