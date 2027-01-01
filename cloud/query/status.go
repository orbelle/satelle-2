package query

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Overdue = 10 * time.Minute

	OpAside    = "host.set-aside"
	OpNotTaken = "host.not-taken"
	OpSeen     = "host.seen"

	Unled = "is due, and no machine leads now"

	noCheck = "its satelle does not know the machine check: run satelle update on it"
)

type StatusLine struct {
	Item   string `json:",omitempty"`
	Title  string `json:",omitempty"`
	Queue  string `json:",omitempty"`
	Step   string `json:",omitempty"`
	Gate   string `json:",omitempty"`
	What   string
	Who    string        `json:",omitempty"`
	Do     string        `json:",omitempty"`
	Since  *time.Time    `json:",omitempty"`
	Worker string        `json:",omitempty"`
	Host   string        `json:",omitempty"`
	Commit string        `json:",omitempty"`
	Trial  bool          `json:",omitempty"`
	Action *StatusAction `json:",omitempty"`
	Change *Judged       `json:",omitempty"`
	Unlike string        `json:",omitempty"`

	Question *engine.Call `json:",omitempty"`
}

type Judged struct {
	Files  []Changed `json:",omitempty"`
	Cannot string    `json:",omitempty"`
}

type Changed struct {
	Path string
	Text string
}

type StatusAction struct {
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

type Load struct {
	Group string
	Items int
	State string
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

type Strayed struct {
	engine.Past
	Event uint64
	Older int `json:",omitempty"`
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

type Unheard struct {
	Machine int64
	Since   time.Time
	Until   time.Time
}

type Attachments struct {
	Item     string
	Attached []engine.Attached
}

type Unpassed struct {
	Machine string
	State   string
	Why     string       `json:",omitempty"`
	Lacks   []cloud.Lack `json:",omitempty"`
}

type Setting struct {
	Key     string
	Machine string     `json:",omitempty"`
	Value   string     `json:",omitempty"`
	Usual   bool       `json:",omitempty"`
	From    string     `json:",omitempty"`
	By      string     `json:",omitempty"`
	At      *time.Time `json:",omitempty"`
	Reason  string     `json:",omitempty"`
	Note    string     `json:",omitempty"`
}

type PoolRole struct {
	Role    string
	Waiting int
	There   int
	Coming  int
	Wanted  int
	Fewest  int
	Most    int
}

type PoolFailure struct {
	Call string
	Why  string
	Next time.Time
}

type PoolDue struct {
	Machine string
	Reason  string
}

type PoolTurn struct {
	PoolDue
	Since  time.Time
	Holds  string `json:",omitempty"`
	Called bool   `json:",omitempty"`
	New    string `json:",omitempty"`
}

type PoolStatus struct {
	At      time.Time    `json:",omitzero"`
	Roles   []PoolRole   `json:",omitempty"`
	Used    string       `json:",omitempty"`
	Lost    []string     `json:",omitempty"`
	Call    string       `json:",omitempty"`
	Since   *time.Time   `json:",omitempty"`
	Why     string       `json:",omitempty"`
	Failure *PoolFailure `json:",omitempty"`

	Replaces *PoolTurn `json:",omitempty"`
	Due      []PoolDue `json:",omitempty"`
}

func NotEnded(all []engine.Exception) (left []engine.Exception) {
	return slices.DeleteFunc(slices.Clone(all), func(x engine.Exception) bool { return x.Ended != nil })
}

type Orchestrates struct {
	There     bool
	Heard     *time.Time `json:",omitempty"`
	GoneAfter engine.Duration
}

type Joined struct {
	Hosts   []cloud.Host       `json:",omitempty"`
	Shorts  map[int64]string   `json:",omitempty"`
	CanRun  map[int64]CanRun   `json:",omitempty"`
	Stories map[int64]Stories  `json:",omitempty"`
	Types   map[int64]string   `json:",omitempty"`
	Tags    map[int64][]string `json:",omitempty"`
	Offers  map[int64][]string `json:",omitempty"`

	HeavyGates map[int64]int `json:",omitempty"`
}

type Told struct {
	Items   int               `json:"items"`
	Waits   map[string]string `json:"waits"`
	Turns   map[string]string `json:"turns"`
	Places  []string          `json:"places"`
	Kept    []Unheard         `json:"kept"`
	Missing []string          `json:"missing"`
	Files   []string          `json:"files"`
	Pool    struct {
		Shows *PoolStatus `json:"shows"`
	} `json:"pool"`
}

func (t Told) Of(a engine.Action) (why string, full bool) {
	turn := t.Turns[GateAt(a)]
	return cmp.Or(turn, t.Waits[a.Item], a.Reason), turn == "" && a.Works() && slices.Contains(t.Places, a.Item)
}

func GateAt(a engine.Action) string { return a.Item + " " + a.Gate }

func ToldBy(h cloud.Host) (t Told) {
	json.Unmarshal(h.Offer, &t)
	if t.Pool.Shows != nil {
		t.Pool.Shows.At = h.Seen
	}
	return t
}

type Outcome struct {
	Item   string
	Step   string
	Gate   string `json:",omitempty"`
	Event  string
	Act    string         `json:",omitempty"`
	Asks   bool           `json:",omitempty"`
	For    uint64         `json:",omitempty"`
	Start  *engine.Action `json:",omitempty"`
	Result *engine.Result `json:",omitempty"`
	Why    string         `json:",omitempty"`
	Left   bool           `json:",omitempty"`
}

func (o Outcome) What() string {
	switch {
	case o.Act != "":
		return o.Act
	case o.Gate != "":
		return "the result of " + engine.WorkOf(o.Gate)
	}
	return "the result of the step"
}

type SetAside struct {
	Host   string
	File   string
	Events int
	Reason string

	Results []Outcome `json:",omitempty"`
}

type NotTaken struct {
	Item   string `json:",omitempty"`
	Step   string `json:",omitempty"`
	Gate   string `json:",omitempty"`
	Host   string
	Event  string
	Reason string
}

type SawIt struct{ Event uint64 }

type Pended struct {
	Outcome
	Host string
}

type Missed struct {
	NotTaken
	At uint64
}

type Asides struct {
	List   []Pended
	Missed []Missed
	Files  map[string]bool
	gone   map[string]bool
}

func (p *Asides) leaves(event string) {
	p.gone[event] = true
	p.List = slices.DeleteFunc(p.List, func(o Pended) bool { return o.Event == event })
}

func (p *Asides) Follow(e ledger.Event) error {
	if p.gone == nil {
		p.gone, p.Files = map[string]bool{}, map[string]bool{}
	}
	does := e.Operation
	if engine.EndsWork(e) {
		does = engine.OpFinished
	}
	switch does {
	case OpAside:
		var said SetAside
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			return err
		}
		p.Files[said.File] = true
		for _, o := range said.Results {
			if !p.gone[o.Event] && !slices.ContainsFunc(p.List, func(had Pended) bool { return had.Event == o.Event }) {
				p.List = append(p.List, Pended{o, said.Host})
			}
		}
	case engine.OpFinished:
		var r engine.Report
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			return err
		}
		if r.From != "" {
			p.leaves(r.From)
		}
	case OpNotTaken:
		var said NotTaken
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			return err
		}
		p.leaves(said.Event)
		p.Missed = append(p.Missed, Missed{said, e.Sequence})
	case OpSeen:
		var said SawIt
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			return err
		}
		p.Missed = slices.DeleteFunc(p.Missed, func(m Missed) bool { return m.At == said.Event })
	}
	return nil
}

type Status struct {
	Applied      string
	Commit       engine.Commit
	Brought      engine.Brought
	Applies      string
	Held         []engine.Held
	Runs         []StatusLine
	Places       []StatusLine
	Waits        []StatusLine
	Actions      []StatusAction
	Troubles     []engine.Trouble
	Person       []StatusLine
	Orchestrator []StatusLine
	OnHold       []StatusLine
	Queues       []StatusLine
	Load         []Load
	Intake       *engine.Intake
	Waiting      []engine.Waited
	Next         *engine.Next
	Views        []engine.View
	Others       []StatusLine
	Parallel     *Parallel
	Unpassed     []Unpassed
	Settings     []Setting
	Unheard      []Unheard
	Messages     []StatusLine
	Past         *Strayed
	Wishes       []engine.Unanswered
	Asks         []engine.Asked
	KeptFrom     []StatusLine
	Attached     []Attachments
	Schedules    []engine.Scheduled
	Progress     engine.Progress

	Titles map[string]string
	Named  []string

	asides map[string]engine.Aside
	listed map[string]bool
	lost   map[string]engine.Item
	trials map[string]StatusLine
	alone  []string
	files  []StatusLine
}

type StatusOf struct {
	Crew
	Names    []cloud.Host
	Here     string
	Due      []engine.Action
	At       time.Time
	Told     Told
	Running  engine.Running
	Parallel *engine.Parallel
	There    []string
	Away     []string
	Files    []string
}

type Turn struct {
	Fault string
	Why   string
	Full  bool
	Looks string
	Stays bool
	Rules bool
	Words bool
	Left  time.Duration
	Waits bool
}

func (o StatusOf) Begin() *Status {
	applied, state := o.Applied, o.State
	set := applied.Sets[applied.Current]
	s := &Status{Applied: set.Source, Runs: []StatusLine{}, Places: []StatusLine{}, Waits: []StatusLine{}, Person: []StatusLine{}, Orchestrator: []StatusLine{}, OnHold: []StatusLine{}, Queues: []StatusLine{}, Load: []Load{},
		Titles: map[string]string{}, asides: map[string]engine.Aside{}, listed: map[string]bool{}, lost: map[string]engine.Item{}, trials: map[string]StatusLine{}}
	s.Unheard = slices.DeleteFunc(slices.Clone(o.Told.Kept), func(u Unheard) bool { return !u.Until.After(o.At) })
	s.files = o.WithoutFiles(o.Files)
	for _, id := range o.Told.Missing {
		if it := state.Items[id]; it != nil && o.At.Sub(it.Since) >= Overdue {
			s.lost[id] = *it
		}
	}
	for _, id := range state.Order {
		s.sees(o, state.Items[id])
	}
	slices.SortStableFunc(s.Actions, func(a, b StatusAction) int { return min(1, len(b.Mark)) - min(1, len(a.Mark)) })
	s.Commit = set.Commit
	s.Past = unsaid(state.Strays())
	s.Brought = applied.Brought[applied.Current]
	if set.Applies != nil {
		s.Applies = set.Applies.Workflow
	}
	s.Intake = applied.Intake(state, o.At)
	s.Waiting = engine.WaitingStories(applied, state)
	s.Next = engine.WhatNext(applied, state, o.At)
	s.Progress = engine.ProgressOf(applied, state, o.At)
	s.Held = engine.Holding(applied, state, o.At)
	s.Wishes = engine.UnansweredWishes(state)
	s.Asks = engine.Unread(state)
	s.Views = engine.Views(applied, state, o.Due, o.At, o.Away)
	linked(s.Views, state)
	s.Troubles = Listed(applied, state, o.Due, o.At, o.Away)
	s.Views = Troubled(s.Views, s.Troubles)
	if o.Parallel != nil {
		now, flow := o.Parallel.Now(state.Pace), applied.Flow(state, o.At)
		s.Parallel = &Parallel{flow.Runs, flow.Parked, now.Number, now.Limit, now.Reach, now.By, now.Reason}
	}
	s.loads(set.Groups, state)
	s.Unpassed = o.unpassed()
	s.Settings = o.unusual()
	_, gone := Fleet(o.Hosts)
	s.Schedules = o.schedules(o.At, o.Names, o.There, gone)
	for _, e := range slices.Concat(engine.Failures(applied, state, o.Away), engine.StuckTrials(applied, state, o.At)) {
		s.Orchestrator = append(s.Orchestrator, StatusLine{Item: e.ID, Step: e.Step, What: e.What, Since: &e.Since})
	}
	return s
}

func (s *Status) sees(o StatusOf, it *engine.Item) {
	applied, state, id := o.Applied, o.State, it.ID
	s.Titles[id] = it.Title
	if !it.Ended {
		s.KeptFrom = append(s.KeptFrom, o.keptFrom(it)...)
	}
	if !it.Ended && len(it.Attached) != 0 || slices.ContainsFunc(it.Wishes, func(w engine.Wish) bool { return w.State == engine.WishOpen }) {
		s.Named = append(s.Named, id)
	}
	if it.Trial != nil {
		s.trials[id] = StatusLine{}
		if story := engine.UnderTrial(applied, state, id); story != nil {
			s.trials[id] = StatusLine{Item: story.ID, Step: story.Step}
		}
	}
	if n := it.New(); n != 0 {
		last := it.Messages[len(it.Messages)-1]
		s.Messages = append(s.Messages, StatusLine{Item: id, Step: it.Step, What: fmt.Sprintf("%d new, the last from %s by %s", n, last.From, last.Way), Since: &last.At})
	}
	if aside, ok := engine.SetAside(applied, state, id); ok {
		s.asides[id] = aside
	}
	if commit := applied.Sets[it.Version].Source; !it.Ended && commit != s.Applied {
		what := on(commit, it.Trial)
		if applied.Strays(it) {
			what += fmt.Sprintf(": the applied workflows have no step %s of %s to work at", it.Step, it.Workflow)
		}
		s.Others = append(s.Others, StatusLine{Item: id, Step: it.Step, What: what, Commit: commit, Trial: it.Trial != nil})
	}
	if c := it.Call; c != nil && c.For != engine.ForReview {
		s.listed[id] = true
		s.called(applied, state, it)
	}
	for _, k := range slices.Sorted(maps.Keys(it.Open)) {
		s.open(o, it, it.Open[k])
	}
}

func (s *Status) called(applied engine.Applied, state engine.State, it *engine.Item) {
	c := it.Call
	a := StatusAction{ID: c.ID, Item: it.ID, Step: it.Step, Since: c.At, Call: c.Call, Unmarked: c.Unmarked(), Mark: c.Mark}
	a.going(applied, state, it)
	if a.Unmarked && c.Review.Verdict != "" {
		a.Review = fmt.Sprintf("%s: %s", c.Review.Verdict, c.Review.Reason)
	}
	if c.For == engine.ForPerson && it.Trial == nil {
		s.Actions = append(s.Actions, a)
		return
	}
	line := StatusLine{Item: it.ID, Step: it.Step, Since: &a.Since, Action: &a,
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

func (a *StatusAction) going(applied engine.Applied, state engine.State, it *engine.Item) {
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

func on(commit string, trial *engine.Trial) string {
	if trial != nil {
		return fmt.Sprintf("trial of commit %.12s", commit)
	}
	return fmt.Sprintf("on commit %.12s", commit)
}

func Wordless(applied engine.Applied, state engine.State, now time.Time, id string, open engine.Attempt) *engine.Call {
	if open.Kind != engine.KindPerson || open.Call != nil {
		return nil
	}
	return &engine.Wordless(applied, state, now, id, open).Call
}

func (s *Status) open(o StatusOf, it *engine.Item, open engine.Attempt) {
	if c := open.Call; c != nil && it.Trial == nil {
		s.Actions = append(s.Actions, StatusAction{ID: c.ID, Item: it.ID, Step: it.Step, Since: c.At, Call: c.Call, Unmarked: c.Unmarked(), Mark: c.Mark, Advice: c.Advice})
		return
	}
	line := StatusLine{Item: it.ID, Step: it.Step, Gate: open.Gate, What: engine.WorkOf(open.Gate), Since: &open.Started, Worker: open.Worker, Host: open.Machine}
	if open.Kind == engine.KindPerson {
		line.What += " asks " + open.Person
		line.Unlike = open.Unlike
		line.Question = Wordless(o.Applied, o.State, o.At, it.ID, open)
		line.Do = fmt.Sprintf("answer %s %s yes|no REASON", it.ID, cmp.Or(open.Gate, it.Step))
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

func linked(views []engine.View, state engine.State) {
	for _, v := range views {
		for i, e := range v.Entries {
			if it := state.Items[e.ID]; it != nil {
				v.Entries[i].Origin, v.Entries[i].From, v.Entries[i].Stories = it.Source(cloud.Means), it.From, state.Linked(it.Stories)
			}
		}
	}
}

func Troubled(views []engine.View, troubles []engine.Trouble) []engine.View {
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

func (c Crew) keptFrom(it *engine.Item) (lines []StatusLine) {
	for _, l := range it.Lacks {
		since, name := l.At, LackedAt(l, c.Hosts, c.Own.Host)
		said := name
		if strings.ContainsAny(name, " ()") {
			said = "'" + name + "'"
		}
		lines = append(lines, StatusLine{Item: it.ID, Step: l.Step, Gate: l.Gate, What: l.Why, Host: name, Since: &since, Do: "machine changed " + said + " " + it.ID + " REASON"})
	}
	return lines
}

func SavedOn(it *engine.Item) string {
	if _, numbered := cloud.Recorded(it.Saved.Worker); numbered {
		return it.Saved.Worker
	}
	return it.Saved.Host
}

func (c Crew) shortOf(worker string) string { return cloud.Short(c.State.Named(worker), c.Hosts) }

func (c Crew) WithoutFiles(ids []string) (lines []StatusLine) {
	for _, id := range ids {
		if it := c.State.Items[id]; it != nil {
			lines = append(lines, StatusLine{Item: id, Step: it.Step, Since: &it.Since,
				What: fmt.Sprintf("waits for its files at revision %.12s, which the lead does not hold: %s did the last work on them", it.Revision.ID, c.shortOf(SavedOn(it)))})
		}
	}
	return lines
}

func OverdueWork(state engine.State, due []engine.Action, now time.Time) (ids []string) {
	for _, a := range due {
		if a.Works() && !slices.Contains(ids, a.Item) && now.Sub(state.Items[a.Item].Since) >= Overdue {
			ids = append(ids, a.Item)
		}
	}
	return ids
}

func unpassedOn(name string, c *cloud.Check) (u Unpassed, is bool) {
	switch {
	case c == nil:
		return Unpassed{Machine: name, State: cloud.CheckRuns, Why: noCheck}, true
	case c.State == cloud.CheckPassed || c.State == cloud.CheckAgain:
		return u, false
	}
	u = Unpassed{Machine: name, State: c.State}
	for _, p := range c.Lacks() {
		u.Lacks = append(u.Lacks, cloud.Lack{What: p.Name, Why: p.Why})
	}
	if len(u.Lacks) == 0 {
		u.Why = c.Says()
	}
	return u, true
}

func (c Crew) unpassed() (all []Unpassed) {
	add := func(name string, c *cloud.Check) {
		if u, is := unpassedOn(name, c); is {
			all = append(all, u)
		}
	}
	if len(c.Hosts) == 0 && c.Serving {
		add(c.Own.Machine, c.Own.Check)
	}
	for _, h := range c.Hosts {
		switch {
		case h.TakesNone():
		case h.This && c.Serving:
			add(cloud.NameOf(c.Hosts, h.ID), c.Own.Check)
		case !h.This && h.Serves && !h.Gone && h.Cannot() == "":
			add(cloud.NameOf(c.Hosts, h.ID), h.Check())
		}
	}
	return all
}

func SettingOf(v engine.RunningValue) Setting {
	s := Setting{Key: v.Key, Machine: v.Machine, Value: v.Read(), By: v.By, Reason: v.Reason}
	if v.Key == engine.RunningType && v.Value == engine.Dedicated {
		s.Note = engine.NowServer
	}
	if !v.At.IsZero() {
		s.At = &v.At
	}
	return s
}

func (o StatusOf) unusual() (all []Setting) {
	says := map[string]int{o.Own.Machine: o.Own.Stories}
	for _, h := range o.Hosts {
		if h.Machine != "" && !h.This {
			says[h.Machine] = h.MaxStories()
		}
	}
	r := o.Running
	for _, v := range r.All() {
		without := r.Usual(v.Key, v.Machine)
		if v.Key == engine.RunningMax && v.Machine != "" {
			most, _ := r.UsualStories(v.Machine, says[v.Machine])
			without = strconv.Itoa(most)
		}
		if of, set := r.Own(v.Key, ""); set && v.Machine != "" {
			without = of.Read()
		}
		s := SettingOf(v)
		if _, err := engine.RunningNamed(v.Key); err == nil && (s.Value != without || s.Note != "") && r.Counts(v, v.Machine) {
			all = append(all, s)
		}
	}
	return all
}

func Orchestrating(heard time.Time, after engine.Duration, now time.Time) *Orchestrates {
	o := &Orchestrates{GoneAfter: after}
	if !heard.IsZero() {
		o.Heard, o.There = &heard, !now.After(heard.Add(time.Duration(after)))
	}
	return o
}

func (s *Status) Rests(a engine.Action) bool {
	return a.Kind == engine.KindWait && s.asides[a.Item].OnHold
}

func (s *Status) listedAlready(a engine.Action) bool {
	return a.Kind == engine.KindWait && !s.Rests(a) && s.listed[a.Item]
}

func (s *Status) isLost(a engine.Action) bool {
	_, waits := s.lost[a.Item]
	return waits && a.Works()
}

func (s *Status) Told(a engine.Action) bool {
	return s.listedAlready(a) || s.isLost(a) || a.Works() && slices.ContainsFunc(s.files, func(l StatusLine) bool { return l.Item == a.Item })
}

type piece struct{ item, gate string }

func (s *Status) Turns(o StatusOf, turns []Turn, asides Asides, more ...StatusLine) {
	answers := map[piece]string{}
	for i, a := range o.Due {
		t := turns[i]
		if t.Fault != "" {
			s.fault(StatusLine{Item: a.Item, Step: a.Step, What: t.Fault})
			continue
		}
		if s.Told(a) {
			if s.isLost(a) && !slices.Contains(s.alone, a.Item) {
				s.alone = append(s.alone, a.Item)
			}
			continue
		}
		why, full := t.Why, t.Full
		says := func(now string) {
			why, full = now, false
			if a.Kind == engine.KindCheck {
				t.Looks = now
			}
		}
		if t.Rules {
			if role := o.withoutRole(a, t.Stays); role != "" {
				says(role + o.Resting(o.Running, a, t.Stays))
			}
		}
		if t.Words && (a.Works() || a.Kind == engine.KindCheck) {
			if words := o.Unoffered(a, t.Stays).Why; words != "" {
				says(words)
			}
		}
		if t.Looks != "" && a.Part == 0 {
			answers[piece{a.Item, a.Gate}] = t.Looks
		}
		if full {
			s.place(StatusLine{Item: a.Item, Step: a.Step, What: why})
			continue
		}
		if t.Waits && why != "" {
			why += fmt.Sprintf(", and %s is left of its agent_wait", t.Left.Round(time.Second))
		}
		s.due(o, a, why)
	}
	s.missing(o)
	s.needs(s.files, true)
	s.Waits = append(s.Waits, more...)
	for _, m := range asides.Missed {
		s.Person = append(s.Person, StatusLine{Item: m.Item, Step: m.Step, What: m.Reason, Do: fmt.Sprintf("seen %d", m.At)})
	}
	for _, p := range asides.List {
		s.Waits = append(s.Waits, StatusLine{Item: p.Item, Step: p.Step, What: fmt.Sprintf("%s was set aside on %s, and waits to be taken", p.What(), o.shortOf(p.Host))})
	}
	for _, lines := range [][]StatusLine{s.Runs, s.Waits} {
		for i, l := range lines {
			if l.Worker == "" {
				continue
			}
			if o.worksAt(l.Worker) != 0 {
				lines[i].Host = o.WhereOf(cmp.Or(l.Host, l.Worker))
			}
			if l.Who != "" {
				lines[i].Who = o.WhoAt(l.Who, cmp.Or(l.Host, l.Worker), o.Names, o.Here)
			}
		}
	}
	o.NameWho(s.Views, o.Names, o.Here)
	for i, l := range s.Waits {
		if why := cmp.Or(answers[piece{l.Item, l.Gate}], o.Told.Waits[l.Item]); l.Since != nil && why != "" {
			s.Waits[i].What += ", and nobody looks for it: " + why
		}
	}
	for _, lines := range [][]StatusLine{s.Runs, s.Places, s.Waits, s.Person, s.Orchestrator, s.OnHold, s.Queues, s.Others, s.Messages, s.KeptFrom} {
		for i := range lines {
			lines[i].Title = s.Titles[lines[i].Item]
		}
	}
}

func (s *Status) due(o StatusOf, a engine.Action, room string) {
	line, aside := StatusLine{Item: a.Item, Step: a.Step, What: a.Reason}, s.asides[a.Item]
	switch a.Kind {
	case engine.KindOffer:
		s.list(a.Person, StatusLine{Queue: a.Queue, What: a.Reason, Do: "start " + a.Queue})
	case engine.KindEarly:
		s.Queues = append(s.Queues, StatusLine{Queue: a.Queue, What: a.Reason, Do: "start " + a.Queue})
	case engine.KindTask:
		s.Queues = append(s.Queues, StatusLine{Queue: a.Queue, What: a.Reason})
	case engine.KindCheck:
	case engine.KindWait:
		switch {
		case a.Item == "":
			s.Queues = append(s.Queues, StatusLine{Queue: a.Queue, What: a.Reason})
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
		} else if !o.Serving {
			line.What = "is due, and serve is not running"
		}
		s.Waits = append(s.Waits, line)
	}
}

func (s *Status) list(of string, line StatusLine) {
	switch of {
	case engine.ForOrchestrator:
		s.Orchestrator = append(s.Orchestrator, line)
	case engine.ForHold:
		s.OnHold = append(s.OnHold, line)
	default:
		s.Person = append(s.Person, line)
	}
}

func (s *Status) place(line StatusLine) {
	if !slices.ContainsFunc(s.Places, func(l StatusLine) bool { return l.Item == line.Item && l.What == line.What }) {
		s.Places = append(s.Places, line)
	}
}

func (s *Status) shown(id string) bool {
	return slices.ContainsFunc(slices.Concat(s.Runs, s.Person), func(l StatusLine) bool { return l.Item == id }) ||
		slices.ContainsFunc(s.Actions, func(a StatusAction) bool { return a.Item == id })
}

func (s *Status) missing(o StatusOf) {
	var lines []StatusLine
	for _, id := range s.alone {
		it := s.lost[id]
		lines = append(lines, StatusLine{Item: id, Step: it.Step, Since: &it.Since,
			What: fmt.Sprintf("waits for commit %.12s, which is not at the git remote: %s did the work and has to run and reach the remote", it.Revision.ID, o.shortOf(SavedOn(&it)))})
	}
	s.needs(lines, false)
}

func (s *Status) fault(l StatusLine) {
	story, tried := s.trials[l.Item]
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

func (s *Status) needs(lines []StatusLine, orchestrates bool) {
	for _, l := range lines {
		if _, tried := s.trials[l.Item]; orchestrates && !tried {
			s.Orchestrator = append(s.Orchestrator, l)
		} else {
			s.fault(l)
		}
	}
	moved := map[string][]engine.Entry{}
	for i := range s.Views {
		v := &s.Views[i]
		if v.Kind == engine.InActions {
			continue
		}
		v.Entries = slices.DeleteFunc(v.Entries, func(e engine.Entry) bool {
			l := slices.IndexFunc(lines, func(l StatusLine) bool { return l.Item == e.ID })
			if l < 0 {
				return false
			}
			e.Runs, e.Since = nil, *lines[l].Since
			to := engine.InActions
			e.Stands = engine.Operator
			if _, tried := s.trials[e.ID]; tried || orchestrates {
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

func (o StatusOf) StoriesAt(h cloud.Host) (s Stories) {
	said, t := h.MaxStories(), ToldBy(h)
	if h.This {
		said = o.Own.Stories
	}
	s.Max, s.UpTo = o.Running.Stories(h.Machine, said)
	load := h.Load()
	switch {
	case h.Gone || !h.Serves || h.TakesNone() || h.Cannot() != "" || s.Max == 0:
	case h.This:
		s.Now = o.Own.Now
	case load != nil:
		s.Now = load.Number
	default:
		s.Now = t.Items
	}
	return s
}

func (o StatusOf) Joined() *Joined {
	j := &Joined{Hosts: o.Hosts, Shorts: cloud.Shorts(o.Names), CanRun: map[int64]CanRun{}, Stories: map[int64]Stories{}, Types: map[int64]string{}, Tags: map[int64][]string{}, Offers: map[int64][]string{}, HeavyGates: map[int64]int{}}
	delete(j.Shorts, 0)
	for _, h := range o.Hosts {
		if can, shown := o.ShowsRoles(h); shown {
			j.CanRun[h.ID] = can
		}
		said, tags, serves := h.Type(), h.Tags(), h.Serves && !h.Gone
		if h.This {
			said, tags, serves = o.Own.Type, o.Own.Tags, o.Serving
		}
		j.Stories[h.ID] = o.StoriesAt(h)
		j.Types[h.ID], _ = o.Running.Type(o.machineOf(h), said)
		if most, _, _ := o.Running.HeavyGates(o.machineOf(h)); most != 0 {
			j.HeavyGates[h.ID] = most
		}
		if tags = o.Running.Tags(o.machineOf(h), tags); len(tags) != 0 {
			j.Tags[h.ID] = tags
		}
		if words := WordsIn(o.equipment(h).Has); serves && len(words) != 0 {
			j.Offers[h.ID] = words
		}
	}
	return j
}

func (o StatusOf) Says(asides Asides, left func(engine.Action) (time.Duration, bool)) Values {
	asked := o.Hosts
	o.Hosts = slices.Clone(asked)
	for i := range o.Hosts {
		o.Hosts[i].This = false
	}
	prime, led := cloud.PrimeOf(o.Hosts)
	o.Many, o.Serving, o.Names, o.Told, o.Running = true, led, o.Hosts, ToldBy(prime), o.Applied.Runs()
	var gone []string
	o.There, gone = Fleet(o.Hosts)
	o.Away = slices.Concat(gone, LeftOf(o.Hosts, o.State))
	if led {
		o.Files = slices.DeleteFunc(OverdueWork(o.State, o.Due, o.At), func(id string) bool { return !slices.Contains(o.Told.Files, id) })
	}
	pace := o.State.Pace
	if most, _ := strconv.Atoi(o.Running.Value(engine.RunningLimit, "")); most != 0 {
		o.Parallel = &engine.Parallel{Limit: most}
	} else if pace.Limit != 0 {
		o.Parallel = &engine.Parallel{Limit: pace.Limit, Reach: pace.Reach}
	}
	s := o.Begin()
	turns := make([]Turn, len(o.Due))
	for i, a := range o.Due {
		t := Turn{Why: Unled, Stays: o.staysOnPrime(a), Rules: led, Words: led}
		if led {
			t.Why, t.Full = o.Told.Of(a)
		}
		t.Left, t.Waits = left(a)
		turns[i] = t
	}
	s.Turns(o, turns, asides)
	for _, id := range s.Named {
		if it := o.State.Items[id]; len(it.Attached) != 0 {
			s.Attached = append(s.Attached, Attachments{id, it.Attached})
		}
	}
	joined := o.Joined()
	joined.Hosts = asked
	return Values{"applied": s.Applied, "commit": s.Commit, "brought": broughtBy(s.Brought), "applies": s.Applies, "held": s.Held, "runs": s.Runs, "places": s.Places, "waits": s.Waits,
		"actions": s.Actions, "troubles": s.Troubles, "person": s.Person, "orchestrator": s.Orchestrator, "on_hold": s.OnHold, "queues": s.Queues, "load": s.Load, "intake": s.Intake,
		"waiting": s.Waiting, "next": s.Next, "progress": s.Progress, "views": s.Views, "joined": joined, "others": s.Others, "parallel": s.Parallel, "unpassed": s.Unpassed, "settings": s.Settings,
		"unheard": s.Unheard, "messages": s.Messages, "past": s.Past, "wishes": s.Wishes, "asks": s.Asks, "kept_from": s.KeptFrom, "attached": s.Attached, "schedules": s.Schedules,
		"session": o.session(), "exceptions": NotEnded(o.State.Exceptions), "pool": o.Told.Pool.Shows}
}

func (o StatusOf) session() any {
	var heard time.Time
	for _, h := range o.Hosts {
		if at := h.SessionHeard(); at.After(heard) {
			heard = at
		}
	}
	if set := o.Applied.Sets[o.Applied.Current]; set.StandIn != nil && set.StandIn.GoneAfter != 0 {
		return Orchestrating(heard, set.StandIn.GoneAfter, o.At)
	}
	if heard.IsZero() {
		return nil
	}
	return struct{ Heard time.Time }{heard}
}
