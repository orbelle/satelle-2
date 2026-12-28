package pages

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type kept struct {
	mu      sync.Mutex
	id      string
	name    string
	head    uint64
	told    uint64
	last    time.Time
	at      time.Time
	fresh   []ledger.Event
	book    *engine.Book
	applied engine.Applied
	state   engine.State
	log     map[string][]noted
	reader  *reads
	facts   facts
	judges  map[string]map[string]judge
	acts    map[string]ledger.Event
	ways    map[string][]visit
	stays   map[string][]stay
	status  status
	known   offers
	now     map[string][]line
	views   []folder
	next    folder
	placed  map[string]placed
	menu    labels
	open    int
	opened  map[string]int
	epics   []epic
	hosts   []cloud.Host
	gone    []string
	due     []engine.Action
	waits   map[string]string
	led     bool
	sent    map[[32]byte]string
	idle    *time.Timer
	used    uint64
	users   int
	size    int64
	since   time.Time
	until   time.Time
	runs    map[string][]string
	figures map[int]map[string]*record
	carried map[string][]string
	trail   map[string]*engine.Trail
	proven  []check
	touched map[string]bool
	weights map[string]int64
	weight  int64

	asks     []string
	heard    []cloud.Act
	given    map[uint64]cloud.Act
	answered map[uint64]cloud.Act
	again    map[string]*engine.OpenCall
	backs    []cloud.Act

	troubles map[uint64]*trouble
	stops    []engine.Trouble
	cleared  []uint64

	clock *clock
	pace  *pace
}

type judge struct {
	kind           engine.Kind
	agent, command string
	Who            string
	At             time.Time
}

type check struct {
	item, step, gate, text string
	at                     time.Time
	found                  []engine.Criterion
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

type visit struct {
	Step    string
	At      time.Time
	Skipped bool
	Hand    bool
}

type stay struct {
	step string
	at   time.Time
}

func newKept(id, name string, clock *clock) *kept {
	k := &kept{id: id, name: name, clock: clock, pace: &pace{}, runs: map[string][]string{}, figures: map[int]map[string]*record{}, carried: map[string][]string{}, trail: map[string]*engine.Trail{}, touched: map[string]bool{}, weights: map[string]int64{}, facts: newFacts(), log: map[string][]noted{}, judges: map[string]map[string]judge{}, acts: map[string]ledger.Event{}, ways: map[string][]visit{}, stays: map[string][]stay{}, troubles: map[uint64]*trouble{}}
	k.book, _ = engine.Open(k, "", time.Now)
	return k
}

func (k *kept) Read(after uint64) ([]ledger.Event, error) {
	i := slices.IndexFunc(k.fresh, func(e ledger.Event) bool { return e.Sequence > after })
	if i < 0 {
		return nil, nil
	}
	return k.fresh[i:], nil
}

func (k *kept) Append([]ledger.Event) error {
	return errors.New("the pages do not write to a ledger")
}

func (k *kept) refresh(ctx context.Context, source Source, grow func(int64)) error {
	k.fresh = nil
	if k.pace.ctx != ctx {
		k.pace = &pace{ctx: ctx, clock: k.clock, from: time.Now()}
	}
	defer k.weighs(grow)
	defer func() {
		a := source.Access(ctx, k.id)
		if k.cleared = a.Cleared; a.Members != nil {
			k.applied.Members, k.applied.Out = a.Members, a.Out
		}
	}()
	err := source.Events(ctx, k.id, k.head, func(e ledger.Event) error {
		k.pace.read++
		k.pace.rest()
		if k.fresh = append(k.fresh, e); len(k.fresh) < batch {
			return nil
		}
		return k.follow()
	})
	if err := cmp.Or(err, k.follow()); err != nil {
		return err
	}
	at := time.Now().Truncate(time.Minute)
	if k.head == k.told && at.Equal(k.at) {
		return nil
	}
	due, err := k.book.Due()
	if err != nil {
		return err
	}
	k.pace.rest()
	k.at, k.told = at, k.head
	k.lists(due)
	return nil
}

func (k *kept) lists(due []engine.Action) {
	k.due, k.asks = due, k.toAsk()
	k.pace.rest()
	k.given, k.again = k.waiting()
	k.backs = k.recallables()
	if k.answered = nil; k.led {
		k.answered = k.given
	}
	k.status = k.summary(due)
	k.pace.rest()
	k.stops = k.stopped(due)
	k.known = k.offers()
	k.pace.rest()
	k.now = map[string][]line{}
	for _, l := range slices.Concat(k.status.Runs, k.status.Person, k.status.Orchestrator, k.status.OnHold, k.status.Waits, k.status.waiting()) {
		if l.Item != "" {
			k.now[l.Item] = append(k.now[l.Item], l)
		}
	}
	k.sort(due)
	k.pace.rest()
	k.sent = map[[32]byte]string{}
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
		it := k.state.Items[a.About]
		if it == nil || !waits(a.ID) {
			continue
		}
		if a.What == cloud.ActTakeBack {
			g, found := givenAt(it, cmp.Or(a.For, k.acts[a.To].Sequence))
			if found && it.Trial == nil && g.Over == "" && !it.Ended && it.Paused == nil && g.Asked().For == engine.ForPerson {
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

func (k *kept) follow() error {
	batch := k.fresh
	defer func() { k.fresh = nil }()
	for i, e := range batch {
		k.pace.rest()
		k.fresh = batch[i : i+1]
		if err := k.take(e); err != nil {
			return err
		}
		k.head, k.last = e.Sequence, moment(e)
		k.weight += perEvent
		if e.Operation == engine.OpApplied || e.Operation == engine.OpTried {
			k.weight += int64(len(e.Evidence)) * 5 / 4
		}
	}
	return nil
}

func (k *kept) take(e ledger.Event) error {
	var was engine.Item
	if it := k.state.Items[e.Subject]; it != nil {
		was = *it
	}
	if err := k.book.Follow(); err != nil {
		return err
	}
	k.book.View(func(applied engine.Applied, state engine.State) { k.applied, k.state = applied, state })
	k.dates(e)
	k.troubled(e)
	k.settles(e)
	it := k.state.Items[e.Subject]
	if it == nil {
		return nil
	}
	s := read(e)
	k.ran(was, it)
	k.visits(e, s, was, it)
	k.stands(e, it)
	k.ruled(e, was)
	k.belongsTo(e, it.ID)
	k.trails(e, it, k.judged(e, s))
	k.facts.follow(e, s, it)
	k.leaves(e, s, it)
	for _, id := range taken(e) {
		k.visits(e, s, engine.Item{}, k.state.Items[id])
		k.stands(e, k.state.Items[id])
		k.belongsTo(e, id)
	}
	return nil
}

func (k *kept) belongsTo(e ledger.Event, id string) {
	k.log[id] = append(k.log[id], noted{e.Sequence, moment(e)})
	k.touched[id] = true
}

func (k *kept) settles(e ledger.Event) {
	if !cloud.ActID(e.Session) {
		return
	}
	k.facts.acts[e.Sequence] = e.Session
	act := ledger.Event{Sequence: e.Sequence, Operation: e.Operation, Subject: e.Subject}
	if e.Operation == cloud.OpRefused {
		act.Evidence = e.Evidence
	}
	k.acts[e.Session] = act
}

func taken(e ledger.Event) []string {
	if takes := engine.TakenBy(e); takes != nil {
		return takes.Requests
	}
	return nil
}

func (k *kept) ruled(e ledger.Event, was engine.Item) {
	if e.Operation != engine.OpFinished {
		return
	}
	var r engine.Result
	if json.Unmarshal([]byte(e.Evidence), &r) == nil && len(r.Criteria) != 0 {
		k.proven = append(k.proven, check{was.ID, e.Station, r.Gate, was.Text, moment(e), r.Criteria})
		for _, one := range r.Criteria {
			k.weight += int64(len(one.Name) + len(one.Shown))
		}
	}
}

func (k *kept) visits(e ledger.Event, s said, was engine.Item, it *engine.Item) {
	way := k.ways[it.ID]
	if len(way) != 0 && it.Visit == was.Visit {
		return
	}
	if len(way) != 0 && e.Operation == engine.OpMoved && s.Cause == engine.CauseSkip {
		way[len(way)-1].Skipped = true
	}
	k.ways[it.ID] = append(way, visit{Step: it.Step, At: moment(e), Hand: byHand(e.Operation, s)})
}

func (k *kept) stands(e ledger.Event, it *engine.Item) {
	step, all := it.Step, k.stays[it.ID]
	if it.Ended || it.Paused != nil {
		step = ""
	}
	if len(all) == 0 || all[len(all)-1].step != step {
		k.stays[it.ID] = append(all, stay{step, moment(e)})
	}
}

func byHand(operation string, s said) bool {
	switch operation {
	case engine.OpMoved:
		return s.Cause == engine.CauseRequest
	case engine.OpAdopted:
		return s.By != ""
	}
	return operation == engine.OpReworded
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

func (k *kept) judged(e ledger.Event, s said) (named bool) {
	if !slices.Contains([]string{engine.OpStarted, engine.OpFinished, engine.OpSkipped, engine.OpStood}, e.Operation) || s.Gate == "" || s.Again {
		return false
	}
	if k.judges[e.Subject] == nil {
		k.judges[e.Subject] = map[string]judge{}
	}
	key := fmt.Sprintf("%s#%d", s.Gate, s.Part)
	j := k.judges[e.Subject][key]
	switch e.Operation {
	case engine.OpStarted:
		j.kind, j.agent, j.command = s.Kind, s.Agent, s.Command
	case engine.OpSkipped:
		j.Who, j.At = e.Actor, moment(e)
	case engine.OpStood:
		j.Who, j.At = s.Stood.By, s.Stood.At
	case engine.OpFinished:
		j.Who, j.At = e.Actor, moment(e)
		named = k.applied.Answers(e, k.applied.Sets[k.state.Items[e.Subject].Version].Gates[s.Gate])
		if j.kind != engine.KindPerson {
			j.Who = cmp.Or(j.agent, j.command, e.Actor)
		}
		if s.Family != "" {
			j.Who += " (" + s.Family + ")"
		}
	}
	k.judges[e.Subject][key] = j
	return named
}

func (k *kept) breaches(it *engine.Item) []engine.Breach { return k.trail[it.ID].Breaches() }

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
	Load         []load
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
	prime, led := cloud.PrimeOf(hosts)
	was := k.away()
	k.hosts, k.gone, k.waits, k.led = hosts, query.GoneOf(hosts), prime.Waits(), led
	if !slices.Equal(k.away(), was) {
		k.lists(k.due)
	}
}

func (k *kept) away() []string { return slices.Concat(k.gone, query.LeftOf(k.hosts, k.state)) }

func (k *kept) instead(id string) string {
	if len(k.hosts) != 0 && !k.led {
		return "is due, and no machine is the orchestrator now"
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
			l.What, l.Since, l.Aside = reopened(call), call.At, true
			s.Person = append(s.Person, l)
		}
		if says, all := k.replying(it); all && !held[id] && !busy(it) {
			l.What = says
			s.Waits = append(s.Waits, l)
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
		now := time.Now()
		for _, g := range set.Groups {
			s.Load = append(s.Load, k.load(g, now))
		}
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

func (k *kept) load(g engine.Group, now time.Time) load {
	l := load{Group: g.Name, Busy: g.Busy, Over: g.Over, Full: cmp.Or(g.Over, g.Busy)}
	for _, it := range k.state.Items {
		if !it.Ended && it.Paused == nil && slices.Contains(g.Steps, it.Step) {
			l.Items++
		}
	}
	l.State = l.level(l.Items)
	l.Most, l.Mean = k.lastDay(g, now)
	l.Most = max(l.Most, l.Items)
	return l
}

func (k *kept) lastDay(g engine.Group, now time.Time) (most int, mean float64) {
	type turn struct {
		at time.Time
		by int
	}
	var turns []turn
	var held time.Duration
	for _, all := range k.stays {
		for i, s := range all {
			if !slices.Contains(g.Steps, s.step) {
				continue
			}
			from, to := s.at, now
			if i+1 < len(all) && all[i+1].at.Before(now) {
				to = all[i+1].at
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
