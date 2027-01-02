package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	OpApplied   = staff.Applied
	OpCreated   = "engine.created"
	OpTried     = "engine.tried"
	OpEnded     = "engine.ended"
	OpDescribed = "engine.described"
	OpReworded  = "engine.reworded"
	OpRevised   = "engine.revised"
	OpStarted   = "engine.started"
	OpFinished  = "engine.finished"
	OpLapsed    = "engine.lapsed"
	OpSkipped   = "engine.skipped"
	OpStood     = "engine.stood"
	OpRequested = "engine.requested"
	OpDeclined  = "engine.declined"
	OpMoved     = "engine.moved"
	OpStayed    = "engine.stayed"
	OpAdopted   = "engine.adopted"
	OpLimited   = "engine.limited"
	OpWaited    = "engine.waited"
	OpResumed   = "engine.resumed"
	OpPaused    = "engine.paused"
	OpUnpaused  = "engine.unpaused"
	OpAsked     = "engine.asked"
	OpReplied   = "engine.replied"
	OpTakenBack = "engine.taken-back"
	OpReleased  = "engine.released"
	OpWithdrawn = "engine.withdrawn"
	OpTagged    = "engine.tagged"
)

type Verdict string

const (
	Passed  Verdict = "passed"
	Failed  Verdict = "failed"
	Cannot  Verdict = "cannot"
	Skipped Verdict = "skipped"
)

const (
	CausePass    = "pass"
	CauseFail    = "fail"
	CauseHold    = "hold"
	CauseStuck   = "stuck"
	CauseSkip    = "skip"
	CauseRequest = "request"
	CauseLook    = "look"
	CauseNone    = "none"
	CauseMessage = "message"
	CauseTurn    = "turn"
)

type Actor struct {
	Name  string
	Kind  string
	Roles []string `json:",omitempty"`
	Place string   `json:"-"`
	Act   string   `json:"-"`
	For   string   `json:"-"`
	Maker string   `json:"-"`
	Wish  uint64   `json:"-"`

	Session string `json:"-"`

	SignedIn string `json:"-"`

	StandsIn *StandsIn `json:"-"`
}

func (a Actor) is(name string) bool {
	return a.account() == name && (a.SignedIn == "" || a.Kind == ledger.KindPerson) || slices.Contains(a.Roles, name)
}

func (a Actor) account() string { return cmp.Or(a.SignedIn, a.Name) }

func signedIn(e ledger.Event) (name string) {
	if strings.Contains(e.Evidence, `"SignedIn"`) {
		with(e, func(v struct{ SignedIn string }) { name = v.SignedIn })
	}
	return name
}

type Revision struct {
	ID     string
	Base   string       `json:",omitempty"`
	Change string       `json:",omitempty"`
	Paths  []string     `json:",omitempty"`
	Files  []FileChange `json:",omitempty"`
}

type FileChange struct {
	From  string `json:",omitempty"`
	To    string `json:",omitempty"`
	Patch string
}

func (c FileChange) same(o FileChange) bool {
	return c.Patch == o.Patch && (c.From != o.From || c.To == o.To)
}

func (r Revision) bare() bool { return r.ID != "" && r.ID == r.Base }

func (r Revision) equal(o Revision) bool {
	return r.ID == o.ID && r.Base == o.Base && r.Change == o.Change && slices.Equal(r.Paths, o.Paths) && slices.Equal(r.Files, o.Files)
}

type Applied struct {
	Current string
	Sets    map[string]*Set
	Brought map[string]Brought
	Members []staff.Member
	Out     map[string]bool
	Maker   string
	Running Running
}

func (a Applied) set(version string) *Set {
	if set := a.Sets[version]; set != nil {
		return set
	}
	return &Set{}
}

func (a Applied) BeforePush(of Action, now Revision, category string, tags []string, repository string) (gates []Action) {
	set := a.set(of.Version)
	for _, name := range set.Workflows[of.Workflow].Steps[of.Step].BeforePush {
		g := set.Gates[name]
		due := Action{Kind: KindCommand, Item: of.Item, Workflow: of.Workflow, Version: of.Version, Source: of.Source, Step: of.Step, Visit: of.Visit,
			Attempt: of.Attempt, Revision: now, Carries: of.Carries, Gate: name, Command: g.Command, Secrets: g.Secrets}
		if rule := g.When.unmet(category, tags, repository, now.Paths); rule != "" {
			due.Kind, due.Rule = KindSkip, rule
		}
		gates = append(gates, due)
	}
	return gates
}

func (a Applied) Principles(of Action) (texts []string) {
	set := a.set(of.Version)
	names := set.Workflows[of.Workflow].Steps[of.Step].Principles
	if of.Gate != "" {
		names = set.Gates[of.Gate].Principles
	}
	for _, name := range names {
		texts = append(texts, set.Principles[name].Text)
	}
	return texts
}

func (a Applied) MayTag(of Action) []string {
	set := a.set(of.Version)
	if of.Gate != "" {
		return set.Gates[of.Gate].AddsTags
	}
	return set.Workflows[of.Workflow].Steps[of.Step].AddsTags
}

func (a Applied) named(it *Item, by func(*Set) string) string {
	name := by(a.set(a.Current))
	if name == "" && !it.Ended {
		name = by(a.set(it.Version))
	}
	return name
}

func (a Applied) fixes(it *Item, tag string) string {
	return a.named(it, func(s *Set) string { return s.fixes(tag) })
}

func (a Applied) brings(it *Item, tag string) string {
	return a.named(it, func(s *Set) string { return s.brings(tag) })
}

func (a *Applied) puts(v appliedEvent) {
	a.Current = v.Version
	a.add(v.Version, v.Set, v.Head)
	a.Brought[v.Version] = v.Brought
}

func (a Applied) add(version string, set *Set, head Commit) {
	if set != nil {
		set.Commit = head
	}
	a.Sets[version] = set
}

type State struct {
	Items    map[string]*Item
	Order    []string
	Live     []string
	Ends     []End
	Unheard  []string
	Limits   map[Account]Limit
	Probes   map[Account]Probe
	Finished map[string]int
	Pace     Pace
	Line     []string
	Ran      map[uint64][]Working
	Moved    map[Spot]time.Time

	Schedules map[string]*Timetable
	Troubles  []Trouble
	Removed   map[string]string
	Questions map[Posed]string
	Asks      []Asked

	Exceptions []Exception

	Orchestrating []Begun
	Orchestrated  time.Time
	Leading       []Leading

	Pool *OpenPoolCall
	Roll Roll

	strays   []Stray
	unseen   []EndedSettings
	landings map[string]*landings
}

type End struct {
	ID    string
	seq   uint64
	until time.Time
}

type Spot struct{ Queue, Workflow, Step string }

type Account struct {
	Agent   string
	Program string
	Model   string
}

type Limit struct {
	Account
	Until  time.Time
	Named  bool   `json:",omitempty"`
	Reason string `json:",omitempty"`
}

type Item struct {
	ID       string
	Workflow string
	Version  string
	Category string
	Tags     []string
	Revision Revision
	Process  bool
	Led      string

	Title      string
	Text       string
	Repository string
	Branch     *Chosen
	Worded     uint64
	Tagged     uint64
	Raised     Raised
	Added      []string
	Origin     Origin
	Code       *Handed
	Draft      *CodeDraft
	Coded      bool
	Messages   []Message
	Wishes     []Wish
	Entries    []Written
	Attached   []Attached
	Alerts     *Alerts
	Talk       Talked
	From       []string
	Stories    []string

	Step      string
	Prior     string
	Visit     int
	EnteredBy uint64
	Entered   time.Time
	Settled   time.Time
	Began     time.Time
	First     time.Time
	Since     time.Time
	Requested time.Time
	Last      Action
	Past      bool
	Again     bool
	Nearer    time.Time
	Quiet     time.Time
	PutOff    []PutOff
	Been      []string
	Fresh     Fresh
	Look      *Looked
	Leads     string
	Declined  string

	Tries    map[string]int
	Failures map[string]int
	Open     map[string]Attempt
	Results  map[string]Outcome
	Unread   []string
	Spoiled  map[string]Spoiled
	Yes      map[string]Yes
	Criteria map[string]Judged
	Work     *Outcome
	Queued   *Outcome
	Request  *Action
	Sessions []string
	Took     []string
	Families []string
	Authors  []Author
	Waiting  map[string]bool
	Waited   time.Time
	Spent    map[string]time.Duration
	Asked    map[string]time.Duration
	Idle     time.Duration
	Tallied  time.Time
	Away     time.Time
	Rests    bool
	Yielded  time.Time `json:",omitzero"`
	Unbegun  bool      `json:",omitempty"`
	InTime   bool      `json:",omitempty"`
	Clock    string    `json:",omitempty"`
	Told     time.Time `json:",omitzero"`
	Turned   time.Time `json:",omitzero"`

	LeftSince time.Time
	Overdue   bool

	Stayed  bool
	Counted bool
	Stay    string
	Queue   string
	Task    string
	Ended   bool
	Carries []Carried
	Paused  *Pause
	Call    *OpenCall
	Replied *Replied
	Refused *Replied
	Given   []GivenAnswer
	Closed  []ClosedQuestion
	Rested  time.Duration
	Trial   *Trial
	Run     *Run

	Refusals   int
	PassedOver int
	Above      *Above
	Lacks      []Lacking

	Saved  Saved
	Place  string
	bound  bool
	worked time.Duration
	crowd  time.Duration

	revisions []Revision
	place     int
	end       End
}

type Saved struct {
	Host   string
	Worker string
}

type Fresh struct {
	At       time.Time
	Seq      uint64
	Finished int
}

type Looked struct {
	At      time.Time
	Verdict Verdict
	Answer  string
	Reason  string
	Because []string
	Commit  string
}

type Pause struct {
	At     time.Time
	By     string
	Reason string
	After  string
	Until  time.Time

	Leaving bool
}

type Raised struct {
	By   string
	Kind string
	Host string
	At   time.Time
	Item string `json:",omitempty"`
	For  string `json:",omitempty"`

	SignedIn string `json:",omitempty"`
}

type Origin struct {
	Source string `json:",omitempty"`
	Name   string `json:",omitempty"`
	Link   string `json:",omitempty"`
}

func (o Origin) With(later Origin) Origin {
	if later.Source != "" || later.Name != "" {
		o.Source, o.Name = later.Source, later.Name
	}
	o.Link = cmp.Or(later.Link, o.Link)
	return o
}

func (o Origin) Same(other Origin) bool {
	link := strings.TrimSpace(o.Link)
	return link != "" && link == strings.TrimSpace(other.Link) && strings.TrimSpace(o.Source) == strings.TrimSpace(other.Source)
}

type Author struct {
	Session string
	Family  string
	Agent   string
	Model   string
	Effort  string
	For     string
	Reason  string
	Code    string
	Shows   string
	Machine string
	Overdue bool
	Tells   bool `json:",omitempty"`

	MachineTags []string `json:",omitempty"`
}

type Attempt struct {
	Action
	Started time.Time
	Began   time.Time     `json:",omitzero"`
	Rest    time.Duration `json:",omitempty"`
	Asked   bool
	Call    *OpenCall
	place   string
}

type Spoiled struct {
	Revision  string
	Event     uint64
	At        time.Time
	Attempt   int
	Worker    string `json:",omitempty"`
	Machine   string `json:",omitempty"`
	Reason    string `json:",omitempty"`
	Overran   bool   `json:",omitempty"`
	Unstarted bool   `json:",omitempty"`
}

func (s Spoiled) where() string { return cmp.Or(s.Machine, s.Worker) }

type Outcome struct {
	Verdict  Verdict
	Reason   string
	Rule     string
	Version  string
	Revision Revision
	Seq      uint64
	Backlog  *Backlog `json:",omitempty"`
	Answer   string   `json:",omitempty"`
	Again    bool     `json:",omitempty"`
	Missed   bool     `json:",omitempty"`
	Stood    *Stood   `json:",omitempty"`
}

type Stood struct {
	Event    uint64
	Revision string
	By       string
	At       time.Time
}

func (s Stood) answer() string {
	return fmt.Sprintf("answer %d of %s, revision %s, %s", s.Event, s.By, s.Revision, s.At.UTC().Format(time.RFC3339))
}

func (o Outcome) Says() string {
	said := o.Reason + o.Rule
	if o.Stood != nil {
		said = strings.TrimPrefix(said+"; stands from "+o.Stood.answer(), "; ")
	}
	return said
}

type Yes struct {
	Outcome
	Event uint64
	By    string
	At    time.Time
	Over  bool
}

type Chosen struct {
	Name    string
	Reason  string `json:",omitempty"`
	Default bool   `json:",omitempty"`
	Refused bool   `json:",omitempty"`
}

type Carried struct {
	Item     string
	Revision Revision
}

type Back struct {
	Item   string
	Reason string
}

type Along struct {
	Item    string
	Reason  string
	Refused string `json:",omitempty"`
}

type appliedEvent struct {
	Version string
	Set     *Set
	Head    Commit  `json:",omitzero"`
	Brought Brought `json:",omitzero"`
}

const (
	AsFirst  = "first"
	AsRepair = "repair"
)

const NoneApplies = "no workflow is named that applies commits of the factory"

type Brought struct {
	Item     string `json:",omitempty"`
	Revision string `json:",omitempty"`
	As       string `json:",omitempty"`
	Reason   string `json:",omitempty"`
	Cannot   string `json:",omitempty"`
}

func (b Brought) String() string {
	switch {
	case b.As == AsFirst:
		return "brought by no story, but in person as the first: " + b.Reason
	case b.As == AsRepair:
		return fmt.Sprintf("brought by no story, but in person as a repair: %s (%s)", b.Reason, b.Cannot)
	case b.Item != "":
		return "brought by " + b.Item
	}
	return "brought by no story"
}

type Created struct {
	Workflow   string      `json:",omitempty"`
	Version    string      `json:",omitempty"`
	Queue      string      `json:",omitempty"`
	Category   string      `json:",omitempty"`
	Reason     string      `json:",omitempty"`
	Tags       []string    `json:",omitempty"`
	Revision   Revision    `json:",omitzero"`
	Carries    []Carried   `json:",omitempty"`
	Title      string      `json:",omitempty"`
	Text       string      `json:",omitempty"`
	Repository string      `json:",omitempty"`
	Withdrawn  bool        `json:",omitempty"`
	Schedule   string      `json:",omitempty"`
	On         string      `json:",omitempty"`
	Origin     Origin      `json:",omitzero"`
	From       string      `json:",omitempty"`
	For        string      `json:",omitempty"`
	Alert      *FirstAlert `json:",omitempty"`
	Code       *Code       `json:",omitempty"`
	Process    bool        `json:",omitempty"`
	Takes      *Takes      `json:",omitempty"`
	Woken      *Woken      `json:",omitempty"`

	Attachments []ledger.Attachment `json:",omitempty"`
}

type Takes struct {
	Requests []string
	Reason   string `json:",omitempty"`
}

type tagged struct {
	Added   []string `json:",omitempty"`
	Removed []string `json:",omitempty"`
	Gate    string   `json:",omitempty"`
	Agent   string   `json:",omitempty"`
	Reason  string
}

type Tagging struct {
	Tag    string
	Reason string
}

type Wording struct {
	Title string
	Text  string `json:",omitempty"`
}

type Report struct {
	Verdict Verdict
	Reason  string   `json:",omitempty"`
	Session string   `json:",omitempty"`
	Family  string   `json:",omitempty"`
	Model   string   `json:",omitempty"`
	Effort  string   `json:",omitempty"`
	Ran     string   `json:",omitempty"`
	Back    []Back   `json:",omitempty"`
	Along   []Along  `json:",omitempty"`
	Limit   *Limit   `json:",omitempty"`
	Refused []string `json:",omitempty"`
	Answer  string   `json:",omitempty"`
	Because []string `json:",omitempty"`
	Branch  *Chosen  `json:",omitempty"`
	Call    *Call    `json:",omitempty"`
	Wording *Wording `json:",omitempty"`
	Stories *Given   `json:",omitempty"`
	Draft   *Drafted `json:",omitempty"`

	Tags []Tagging `json:",omitempty"`

	BeforePush []Prejudged `json:",omitempty"`

	Criteria []Criterion `json:",omitempty"`
	Asked    bool        `json:",omitempty"`
	Unread   bool        `json:",omitempty"`

	Overran   bool `json:",omitempty"`
	Unstarted bool `json:",omitempty"`

	Barred bool `json:"-"`

	Lacks  string `json:",omitempty"`
	Missed string `json:",omitempty"`

	Now  *Revision `json:"-"`
	Lost string    `json:"-"`
	Left bool      `json:"-"`
	From string    `json:",omitempty"`
}

type Prejudged struct {
	Gate    string
	Commit  string
	Verdict Verdict
	Reason  string `json:",omitempty"`
	Rule    string `json:",omitempty"`
}

func (p Prejudged) String() string {
	return strings.TrimSuffix(fmt.Sprintf("%s %s: %s", p.Gate, p.Verdict, cmp.Or(p.Reason, p.Rule)), ": ")
}

type Result struct {
	Item     string `json:"-"`
	Gate     string `json:",omitempty"`
	Part     int    `json:",omitempty"`
	Visit    int
	Attempt  int
	Revision string
	After    *Revision `json:",omitempty"`
	First    bool      `json:",omitempty"`
	Worded   uint64    `json:",omitempty"`
	ByRole   string    `json:",omitempty"`
	Again    bool      `json:",omitempty"`
	Overrun  *Overrun  `json:",omitempty"`
	Report

	Attachments []ledger.Attachment `json:",omitempty"`
}

func key(gate string, part int) string {
	if gate == "" {
		return ""
	}
	return gate + "#" + strconv.Itoa(part)
}

func (r Result) spot() string { return key(r.Gate, r.Part) + " " + r.Revision }

func Fold(events []ledger.Event) (Applied, State, error) {
	return Replay(events, func(ledger.Event, State) error { return nil })
}

func AppliedAt(e ledger.Event) (Applied, error) {
	a := newFolder().applied
	return a, with(e, a.puts)
}

func Replay(events []ledger.Event, each func(ledger.Event, State) error) (Applied, State, error) {
	f := newFolder()
	for _, e := range events {
		if err := f.follow(e); err != nil {
			return Applied{}, State{}, err
		}
		if err := each(e, f.state); err != nil {
			return Applied{}, State{}, err
		}
	}
	return f.applied, f.state, nil
}

type made struct {
	subject  string
	sequence uint64
}

type folder struct {
	applied Applied
	state   State
	head    ledger.Event
	acts    map[string]made
	placed  map[string]*Item
	called  map[string]*Item
	at      time.Time
	shelf   Shelf
	small   map[string]bool
	shades  map[string]bool
	stock   Stock
	absent  map[string]bool
	had     map[string]bool
	live    *live
	places  int
	fault   error
}

func newFolder() *folder {
	return &folder{applied: Applied{Sets: map[string]*Set{}, Brought: map[string]Brought{}, Out: map[string]bool{}}, acts: map[string]made{}, placed: map[string]*Item{}, called: map[string]*Item{},
		state: State{Items: map[string]*Item{}, Limits: map[Account]Limit{}, Probes: map[Account]Probe{}, Finished: map[string]int{}, Ran: map[uint64][]Working{}, Moved: map[Spot]time.Time{}, Schedules: map[string]*Timetable{}, landings: map[string]*landings{}}}
}

func (s State) orders(it *Item) int {
	first := slices.Index(s.Line, it.ID) + 1
	for _, c := range it.Carries {
		if at := slices.Index(s.Line, c.Item) + 1; at != 0 && (first == 0 || at < first) {
			first = at
		}
	}
	return first
}

func (s State) InOrder(id string) bool {
	it := s.Items[id]
	return it != nil && s.orders(it) != 0
}

func earlier(a, b int) int {
	switch {
	case a == b:
		return 0
	case a == 0:
		return 1
	case b == 0:
		return -1
	}
	return cmp.Compare(a, b)
}

func (s *State) ended(it *Item, seq uint64) {
	s.Live = s.with(s.Live, it, false)
	if i := slices.Index(s.Line, it.ID); i >= 0 {
		if s.Line = slices.Concat(s.Line[:i], s.Line[i+1:]); len(s.Line) == 0 {
			s.Line = nil
		}
	}
	it.LeftSince = time.Time{}
	last := End{it.ID, seq, it.Entered}
	if n := len(s.Ends); n != 0 && s.Ends[n-1].until.After(last.until) {
		last.until = s.Ends[n-1].until
	}
	s.Ends = append(s.Ends, last)
	it.end = last
}

func (s State) with(list []string, it *Item, in bool) []string {
	i, is := slices.BinarySearchFunc(list, it.place, func(id string, place int) int { return cmp.Compare(s.Items[id].place, place) })
	switch {
	case in && !is:
		return slices.Concat(list[:i], []string{it.ID}, list[i:])
	case !in && is:
		return slices.Concat(list[:i], list[i+1:])
	}
	return list
}

func (s State) joined(list, more []string) []string {
	if len(more) == 0 {
		return list
	}
	all := slices.Concat(list, more)
	slices.SortFunc(all, func(a, b string) int { return cmp.Compare(s.Items[a].place, s.Items[b].place) })
	return all
}

func (e End) since(at time.Time) bool { return !e.until.Before(at) }

func (s State) back(goesOn func(End) bool, want func(*Item) bool) (found []*Item) {
	for _, e := range slices.Backward(s.Ends) {
		if !goesOn(e) {
			break
		}
		if it := s.Items[e.ID]; it.Ended && it.end.seq == e.seq && want(it) {
			found = append(found, it)
		}
	}
	slices.SortFunc(found, func(a, b *Item) int { return cmp.Compare(a.place, b.place) })
	return found
}

func (s State) ends(seq uint64, open Attempt) {
	if ran := s.Ran[open.seq]; len(ran) != 0 {
		s.Ran[seq] = append(s.Ran[seq], ran...)
	}
}

func follows(head, e ledger.Event) error {
	if e.Sequence != head.Sequence+1 || e.Prev != head.Hash || !ledger.ValidKind(e.ActorKind) || e.Hash != ledger.HashOf(e) {
		return fmt.Errorf("event %d does not follow event %d: the chain is broken", e.Sequence, head.Sequence)
	}
	return nil
}

func (f *folder) follow(e ledger.Event) error {
	if err := follows(f.head, e); err != nil {
		return err
	}
	return f.worksIn(e)
}

func (f *folder) worksIn(e ledger.Event) error {
	if strings.HasPrefix(e.Operation, "engine.") {
		was, worker := "", ""
		asks := e.Operation == OpApplied
		if it := f.item(e.Subject); it != nil {
			was, worker = it.Revision.ID, it.Open[""].Where()
			asks = asks || it.Call != nil
		}
		err := f.fold(e)
		if it := f.item(e.Subject); it != nil && it.Call != nil {
			f.called[it.ID], asks = it, true
		} else {
			delete(f.called, e.Subject)
		}
		if f.live == nil || asks {
			f.opens(f.at)
		}
		if it := f.item(e.Subject); err == nil && it != nil {
			if it.Revision.ID != was {
				it.Saved = Saved{Host: e.Host}
				if EndsWork(e) || e.Operation == OpLimited {
					it.Saved.Worker = worker
				}
			}
			if _, ok := f.applied.set(it.Version).Workflows[it.Workflow].Steps[it.Step]; !ok {
				err = fmt.Errorf("the ledger does not hold step %s of %s that it is at", it.Step, it.Workflow)
			} else {
				if f.live == nil {
					f.meets(it.refers()...)
				}
				f.goesAt(it, e.Operation)
				f.lands(it, e.Operation)
				if !slices.Contains([]string{OpTagged, OpDescribed, OpRevised, OpWaited, OpResumed, OpLimited}, e.Operation) {
					it.Settled = f.at
				}
				if it.led(e); it.Ended {
					it.Took = nil
				}
			}
		}
		if err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "member.") {
		if err := f.member(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if strings.HasPrefix(e.Operation, "message.") {
		if err := f.messages(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if e.Operation == OpNoteGiven {
		if err := f.noteGiven(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "finding.") {
		if err := f.findings(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if e.Operation == OpContributorAdded || e.Operation == OpContributorRemoved {
		if err := f.contributor(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if e.Operation == OpMachineChanged {
		if err := f.machineChanged(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "alert.") {
		if err := f.alerts(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "question.") {
		if err := f.asks(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "exception.") {
		if err := f.excepts(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "branch.") {
		if err := f.strayed(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if strings.HasPrefix(e.Operation, "trouble.") {
		if err := f.troubled(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "talk.") {
		if err := f.talks(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "schedule.") {
		if err := f.scheduled(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "limit.") {
		if err := f.limits(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if strings.HasPrefix(e.Operation, "share.") {
		if err := f.shared(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if strings.HasPrefix(e.Operation, "pool.") {
		if err := f.pools(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if e.Operation == OpRemoved {
		if err := f.removed(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if e.Operation == OpRunningTaken || e.Operation == OpRunningSet || e.Operation == OpRunningSeen {
		if err := f.running(e); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if e.Operation == OpParallel {
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err == nil {
			err = with(e, func(v Pace) { f.state.Pace = v.after(f.state.Pace, at) })
		}
		if err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if e.Operation == OpOrdered {
		if err := with(e, func(v ordered) {
			if f.live == nil {
				f.meets(v.Items...)
			}
			f.state.Line = v.Items
		}); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
	}
	if err := f.attaches(e); err != nil {
		return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
	}
	if err := f.orchestrates(e); err != nil {
		return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
	}
	if err := f.taken(e); err != nil {
		return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
	}
	if e.Operation == OpLeft {
		if err := f.left(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
	}
	if it := f.state.Items[e.Subject]; it != nil && !f.small[it.ID] {
		f.state.Unheard = f.state.with(f.state.Unheard, it, it.unheard())
		f.unnames(it)
	}
	if e.Session != "" {
		f.acts[e.Session] = made{e.Subject, e.Sequence}
	}
	if e.Operation == OpApplied && f.live != nil && f.live.all {
		if err := f.recent(); err != nil {
			return err
		}
		f.state.Ends = nil
		f.state.endsAgain()
	}
	f.head = e
	return f.fault
}

func with[T any](e ledger.Event, do func(T)) error {
	var v T
	if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
		return err
	}
	do(v)
	return nil
}

func (f *folder) fold(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	f.elapses(at)
	switch e.Operation {
	case OpApplied:
		return with(e, func(v appliedEvent) {
			f.stands(v.Set, at)
			f.applied.puts(v)
		})
	case OpCreated:
		return with(e, func(v Created) { f.created(e, at, v) })
	case OpTried:
		return with(e, func(v triedEvent) {
			f.applied.add(v.Version, v.Set, v.Head)
			commit := f.applied.set(v.Version).Source
			if v.Raiser.Item == "" {
				f.widens()
			}
			story := f.state.under(commit)
			f.created(e, at, v.Created)
			f.item(e.Subject).Trial = &Trial{Commit: commit, Story: cmp.Or(v.Raiser.Item, story), Step: v.Raiser.Step, By: e.Actor, Ends: v.Ends, Secrets: v.Secrets}
		})
	}
	it := f.item(e.Subject)
	if it == nil {
		return fmt.Errorf("there is no item %s", e.Subject)
	}
	if err := it.clocked(e, at); err != nil {
		return err
	}
	it.standsStill(at)
	if it.Rests {
		f.passesBy(it, at)
	}
	if err := it.begunFor(e, at); err != nil {
		return err
	}
	switch e.Operation {
	case OpDescribed:
		return with(e, func(v Created) {
			it.Category, it.Tags, it.Worded = v.Category, v.Tags, e.Sequence
			it.Stay, it.Declined, it.Leads = "", "", ""
		})
	case OpReworded:
		return with(e, func(v Created) {
			it.Title, it.Text, it.Category, it.Tags = v.Title, v.Text, v.Category, v.Tags
			it.Results, it.Worded, it.Declined = map[string]Outcome{}, e.Sequence, ""
			it.yesIsOver()
			it.Leads = ""
			it.Origin = it.Origin.With(v.Origin)
			if v.Withdrawn {
				it.unsays()
				it.Request = nil
			}
			if v.Workflow == "" {
				it.changed(e.Sequence, at)
				return
			}
			late := f.applied.late(it, at)
			if v.Repository != it.Repository {
				it.Revision, it.Branch, it.revisions, it.Draft = Revision{}, nil, nil, nil
				it.Yes = nil
				it.Fresh = f.fresh(v.Repository, e.Sequence, at)
			}
			it.Workflow, it.Version, it.Repository = v.Workflow, v.Version, v.Repository
			it.Prior, it.Last, it.Past, it.Failures, it.Above = "", Action{}, false, map[string]int{}, nil
			it.dropsPermission()
			it.settlesAnswer(it.ID+" was sent to "+e.Station, at)
			it.enter(e.Station, e.Sequence, at)
			f.nears(it, at, late)
		})
	case OpTagged:
		return with(e, func(v tagged) {
			it.Tags = append(slices.DeleteFunc(slices.Clone(it.Tags), func(tag string) bool { return slices.Contains(v.Removed, tag) }), v.Added...)
			it.Tagged = e.Sequence
		})
	case OpHanded:
		return with(e, func(v handedIn) { it.handed(v.Code, cmp.Or(v.For, e.Actor), at, e.Sequence) })
	case OpReceived:
		return with(e, func(v received) { f.received(it, e.Sequence, at, v) })
	case OpRevised:
		return with(e, func(v Revision) { it.revise(v, e.Sequence, at) })
	case OpFinished:
		return with(e, func(v Result) {
			if v.Again && v.spoiled() {
				f.spoiled(it, e.Sequence, at, v)
				return
			}
			if v.Again {
				f.unread(it, e.Sequence, v)
				return
			}
			if v.Gate == ReviewGate && it.Call != nil && it.Call.For == ForReview {
				k := key(v.Gate, v.Part)
				f.state.ends(e.Sequence, it.Open[k])
				delete(it.Open, k)
				delete(it.Spoiled, k)
				f.reviewed(it, e, at, v)
				return
			}
			f.finished(it, e, at, v)
		})
	case OpLimited:
		return with(e, func(v Result) { f.limited(it, e.Sequence, at, v) })
	case OpAsked:
		var v Result
		if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil || v.Call == nil {
			return cmp.Or(err, errors.New("it holds no action"))
		}
		f.asked(it, e, at, v)
		return nil
	case OpReplied, OpReleased, OpWithdrawn:
		if e.Operation == OpReleased {
			advised := false
			if err := with(e, func(v ruling) { advised = it.advised(e.Actor, v) }); err != nil || advised {
				return err
			}
		}
		if it.Call == nil {
			return fmt.Errorf("%s has no open action", it.ID)
		}
		switch e.Operation {
		case OpReleased:
			return with(e, func(v ruling) {
				if open := it.lineUp(e.Sequence, at); v.Only != "" {
					open.Mark = v.Only
				}
			})
		case OpWithdrawn:
			return with(e, func(v ruling) { it.refused(e, at, v.Reason) })
		}
		return with(e, func(v reply) { it.replied(e, at, v) })
	case OpTakenBack:
		var v takenBack
		if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
			return err
		}
		return it.takenBack(e, at, v.Reply)
	}
	if !slices.Contains([]string{OpStarted, OpLapsed, OpSkipped, OpStood, OpRequested, OpDeclined, OpMoved, OpStayed, OpAdopted, OpWaited, OpResumed, OpPaused, OpUnpaused, OpEnded}, e.Operation) {
		return errors.New("this version does not know the operation")
	}
	return with(e, func(v Action) {
		v.seq, v.Item = e.Sequence, e.Subject
		k := key(v.Gate, v.Part)
		flow := f.applied.set(it.Version).Workflows[it.Workflow]
		counted := at
		if e.Operation == OpResumed && v.From != nil {
			counted = *v.From
		}
		it.tally(counted, flow.asks(it))
		switch e.Operation {
		case OpWaited:
			if v.Gate != ReviewGate && flow.asks(it) != (it.Request != nil || flow.looksBy(v.Gate)) {
				it.resume(at)
			}
			if len(it.Waiting) == 0 {
				it.Waiting, it.Waited = map[string]bool{}, at
			}
			it.Waiting[k] = true
		case OpResumed:
			if v.From != nil {
				it.away(*v.From, at)
			} else {
				it.resume(at)
			}
		case OpStarted:
			if it.Waiting[k] && len(it.Waiting) == 1 {
				it.resume(at)
			}
			delete(it.Waiting, k)
			if flow.begins(it, v) {
				it.bound = true
				if it.First.IsZero() {
					it.First = at
				}
			}
			if v.Works() {
				it.settlesAnswer(WorkOf(v.Gate)+" began", at)
			}
			if v.Gate == "" {
				it.usesPermission()
			}
			it.Tries[k] = v.Attempt
			it.Open[k] = Attempt{Action: v, Started: at, Call: it.opensQuestion(v, at), place: it.Place}
			if v.Worker != "" {
				f.state.Ran[v.seq] = []Working{{v.Who(), v.Where(), at, v.seq, v.NoPlace}}
				it.taken(v.Overdue)
			}
			beside := v.Look != nil || v.Gate == ReviewGate
			if !v.NoPlace {
				it.Place = cmp.Or(v.Worker, it.Place)
				if v.Worker != "" && !beside {
					it.Yielded = time.Time{}
				}
			}
			if beside {
				it.Place = ""
			} else {
				it.PassedOver = 0
			}
			for _, id := range v.Passes {
				if other := f.item(id); other != nil {
					other.PassedOver++
				}
			}
			if v.Gate == "" && v.Kind == KindAgent {
				it.Authors = append(it.Authors, Author{Session: v.Session, Family: v.Family})
			}
			if it.InTime = false; it.Request == nil && !beside && (it.Began.IsZero() || it.Unbegun && !v.Tells) {
				it.Began, it.Unbegun = at, v.Tells
			}
		case OpLapsed:
			for _, of := range slices.Sorted(maps.Keys(it.Open)) {
				if open := it.Open[of]; open.Worker == v.Worker && (v.Attempt == 0 || of == k) {
					if v.Lacks != "" {
						it.lacks(open, v.Lacks, e.Host, at, v.seq)
					}
					f.state.ends(v.seq, open)
					delete(it.Open, of)
				}
			}
		case OpSkipped:
			it.judged(at)
			it.Results[k] = Outcome{Verdict: Skipped, Rule: v.Rule, Revision: it.Revision, Version: it.Version, Seq: v.seq}
		case OpStood:
			it.judged(at)
			yes := it.Yes[k]
			it.Results[k] = Outcome{Verdict: Passed, Reason: yes.Reason, Revision: it.Revision, Version: it.Version, Seq: yes.Seq, Stood: v.Stood}
		case OpRequested:
			it.resume(at)
			it.hears(e, at, v)
			it.Request, it.Requested, it.Declined, it.Call = &v, at, "", nil
			if it.Paused != nil {
				p := *it.Paused
				p.Leaving = true
				it.Paused = &p
			}
			maps.DeleteFunc(it.Asked, func(of string, _ time.Duration) bool { return flow.Look == nil || of != key(flow.Look.Gate, 0) })
		case OpDeclined:
			it.resume(at)
			it.hears(e, at, v)
			it.Request, it.Declined = nil, v.Reason
		case OpMoved:
			it.hears(e, at, v)
			f.moved(it, at, v)
		case OpStayed:
			it.Stay, it.Stayed = v.Reason, true
			if v.Cause == CauseFail && !it.Counted {
				it.Failures[it.Step]++
				it.Counted = true
			}
		case OpEnded:
			switch {
			case it.Trial != nil && v.Cause == CauseOver:
				f.leave(it, at)
				it.Paused = nil
				it.enter(it.Step, v.seq, at)
				it.ends(Cannot, v.Reason)
			case it.Trial != nil:
				it.ends(Passed, v.Reason)
			case it.Run != nil:
				it.Call = nil
				f.ran(it, at, v.Cause, v.Reason)
				f.letGo(it, "", "", at)
			case it.Queue != "":
				it.Paused = nil
				it.enter(it.Step, v.seq, at)
				f.letGo(it, "", "", at)
			default:
				return
			}
			it.Ended, it.Entered = true, at
			f.state.ended(it, v.seq)
			it.settlesAnswer(it.ID+" ended", at)
		case OpAdopted:
			f.leave(it, at)
			if v.To != v.Step {
				it.settlesAnswer(it.ID+" was adopted at "+v.To, at)
			}
			it.dropsWork()
			it.Version = v.Onto
			delete(it.Failures, v.Step)
			delete(it.Failures, v.To)
			delete(it.Failures, it.Prior)
			it.Prior = ""
			for _, had := range []**Replied{&it.Replied, &it.Refused} {
				if r := *had; r != nil && r.Step == v.Step {
					*had = r.at(v.To)
				}
			}
			since, over := it.Since, it.PassedOver
			it.enter(v.To, v.seq, at)
			if v.By == "" {
				it.Since, it.PassedOver = since, over
			}
			f.passes(it)
			f.isAt(it)
		case OpPaused:
			f.leave(it, at)
			it.resume(at)
			it.Open = map[string]Attempt{}
			it.Paused = &Pause{At: at, By: e.Actor, Reason: v.Reason, After: v.After, Until: v.Until}
		case OpUnpaused:
			it.unpause(at)
		}
	})
}

func raisedBy(e ledger.Event, at time.Time, v Created) Raised {
	return Raised{By: e.Actor, Kind: e.ActorKind, Host: e.Host, At: at, Item: v.From, For: v.For, SignedIn: signedIn(e)}
}

func RaisedBy(e ledger.Event) (r Raised, err error) {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return r, err
	}
	err = with(e, func(v Created) { r = raisedBy(e, at, v) })
	return r, err
}

func (f *folder) created(e ledger.Event, at time.Time, v Created) {
	it := &Item{ID: e.Subject, Workflow: v.Workflow, Version: v.Version, Category: v.Category, Tags: v.Tags,
		Revision: v.Revision, Queue: v.Queue, Carries: v.Carries, Title: v.Title, Text: v.Text, Repository: v.Repository, Worded: e.Sequence,
		Raised: raisedBy(e, at, v), Origin: v.Origin, Process: v.Process,
		Tries: map[string]int{}, Results: map[string]Outcome{}, Failures: map[string]int{}}
	if v.Code != nil {
		it.handed(*v.Code, cmp.Or(v.For, e.Actor), at, e.Sequence)
	}
	if v.Schedule != "" {
		it.Run = f.runs(v, it.ID, e.Sequence, at)
	}
	it.alerted(v, at)
	f.posed(it)
	it.keeps(v.Revision)
	it.Fresh = f.fresh(it.Repository, e.Sequence, at)
	it.enter(e.Station, e.Sequence, at)
	f.nears(it, at, false)
	f.state.Items[it.ID] = it
	it.place = f.places
	f.places++
	f.state.Order = append(f.state.Order, it.ID)
	f.state.Live = append(f.state.Live, it.ID)
	if from := f.item(v.From); from != nil {
		it.joins(from)
		if e.ActorKind == ledger.KindSatelle {
			f.closeDrafts(from)
		}
		f.drafts(it, from)
	}
	if v.Takes != nil {
		f.takes(it, e, at, *v.Takes)
	}
	var homes, branches []string
	homeless := false
	if v.Queue != "" && len(v.Carries) != 0 {
		f.state.Moved[Spot{Queue: v.Queue}] = at
	}
	for _, c := range v.Carries {
		if story := f.item(c.Item); story != nil {
			story.carriedBy(it, at)
			homes = include(homes, story.Repository)
			homeless = homeless || story.Repository == ""
			branch := ""
			if story.Branch != nil {
				branch = story.Branch.Name
			}
			if !slices.Contains(branches, branch) {
				branches = append(branches, branch)
			}
		}
	}
	if len(homes) == 1 && !homeless {
		it.Repository = homes[0]
		if len(branches) == 1 && branches[0] != "" {
			it.Branch = &Chosen{Name: branches[0], Reason: "the stories that it carries are on it"}
		}
	}
}

func (f *folder) takes(it *Item, e ledger.Event, at time.Time, v Takes) {
	for _, id := range v.Requests {
		if request := f.item(id); request != nil {
			it.joins(request)
			f.moved(request, at, Action{Step: request.Step, To: f.applied.set(request.Version).Requests.Taken, Onto: request.Version, Cause: CauseRequest,
				By: e.Actor, Reason: strings.TrimSuffix(it.ID+" takes it up: "+v.Reason, ": "), seq: e.Sequence})
		}
	}
}

func (it *Item) led(e ledger.Event) {
	switch e.Operation {
	case OpCreated, OpTried, OpDescribed, OpReworded:
	case OpRequested, OpMoved, OpAdopted:
		if e.ActorKind == ledger.KindSatelle {
			return
		}
	default:
		return
	}
	it.Led = ""
	if e.ActorKind == ledger.KindPerson {
		it.Led = cmp.Or(signedIn(e), e.Actor)
	}
}

func (it *Item) carriedBy(task *Item, at time.Time) {
	it.Task, it.Queued = task.ID, nil
	it.settlesAnswer(task.ID+" took it along", at)
}

func (it *Item) carried() Carried {
	return Carried{it.ID, Revision{ID: it.Revision.ID, Change: it.Revision.Change}}
}

func (f *folder) fresh(repository string, seq uint64, at time.Time) Fresh {
	return Fresh{At: at, Seq: seq, Finished: f.state.Finished[repository]}
}

func (it *Item) enter(step string, seq uint64, at time.Time) {
	it.Step = step
	it.Visit++
	it.EnteredBy = seq
	it.Entered = at
	it.Since = at
	it.Began = time.Time{}
	it.Unbegun, it.InTime, it.Turned = false, false, time.Time{}
	it.Open = map[string]Attempt{}
	it.Spoiled = nil
	it.Waiting = nil
	it.Spent = nil
	it.Asked = nil
	it.Idle = 0
	it.Work = nil
	it.Queued = nil
	it.Request = nil
	it.Call = nil
	it.Declined = ""
	it.Stay = ""
	it.Leads = ""
	it.Stayed = false
	it.Counted = false
	it.Place = ""
	it.Yielded = time.Time{}
	it.Rested = 0
	it.Refusals = 0
	it.PassedOver = 0
}

func (it *Item) judged(at time.Time) {
	if it.Request == nil {
		it.Since = at
	}
}

func (it *Item) Finished() bool {
	return it.Ended && !it.IsTask() && it.Trial == nil && (it.Last.Cause == CausePass || it.Last.Cause == CauseSkip)
}

func (it *Item) Begun() bool { return it.bound }

func (it *Item) IsTask() bool { return it.Queue != "" || it.Run != nil }

func (it *Item) Said() uint64 { return max(it.Worded, it.Tagged) }

func (it *Item) waited() time.Time {
	if it.Request != nil {
		return it.Requested
	}
	return it.Since
}

func (it *Item) resume(at time.Time) {
	if len(it.Waiting) != 0 && !it.Began.IsZero() {
		from := cmp.Or(it.Turned, it.Waited)
		if it.Began.After(from) {
			from = it.Began
		}
		it.Began = it.Began.Add(at.Sub(from))
	}
	if len(it.Waiting) != 0 {
		it.yieldsFrom(at)
	}
	it.Waiting = nil
	if it.Paused == nil {
		it.Turned = time.Time{}
	}
}

func (it *Item) unpause(at time.Time) {
	if it.Paused == nil {
		return
	}
	from := it.Paused.At
	if it.Entered.After(from) {
		from = it.Entered
	}
	away := max(0, at.Sub(from))
	worked := away
	if !it.Turned.IsZero() {
		worked = at.Sub(it.Turned)
	}
	for since, away := range map[*time.Time]time.Duration{&it.Began: worked, &it.Since: away} {
		if since.IsZero() {
			continue
		}
		if *since = since.Add(away); since.After(at) {
			*since = at
		}
	}
	it.yieldsFrom(at)
	it.Rested += away
	it.Paused = nil
	if len(it.Waiting) == 0 {
		it.Turned = time.Time{}
	}
}

func (it *Item) tally(at time.Time, asked bool) {
	d := max(0, at.Sub(it.Tallied))
	if len(it.Waiting) != 0 {
		spent := &it.Asked
		if !asked {
			spent = &it.Spent
			it.Idle += d
		}
		if *spent == nil {
			*spent = map[string]time.Duration{}
		}
		for k := range it.Waiting {
			(*spent)[k] += d
		}
	}
	if at.After(it.Tallied) {
		it.Tallied = at
	}
}

func (it *Item) away(from, at time.Time) {
	if it.Away.After(from) {
		from = it.Away
	}
	moved := func(t time.Time) time.Time {
		since := from
		if t.After(since) {
			since = t
		}
		if t.IsZero() || !at.After(since) {
			return t
		}
		return t.Add(at.Sub(since))
	}
	if it.Paused == nil {
		it.Entered, it.Since = moved(it.Entered), moved(it.Since)
		if len(it.Waiting) == 0 && !it.yields() {
			it.Began = moved(it.Began)
		}
	}
	for k, open := range it.Open {
		if open.Started = moved(open.Started); open.Tells {
			if since := later(from, open.Began); at.After(since) {
				open.Rest += at.Sub(since)
			}
			open.Began = moved(open.Began)
		}
		it.Open[k] = open
	}
	it.Away, it.Tallied = at, at
}

func (it *Item) Has(a Action, since uint64, asks bool) bool {
	k := key(a.Gate, a.Part)
	if asks && it.Open[k].Asked {
		return true
	}
	if a.Gate == "" {
		return it.Work != nil || it.Call != nil
	}
	if a.Gate == ReviewGate {
		return it.Call == nil || it.Call.For != ForReview
	}
	r, ok := it.Results[k]
	return ok && r.Seq > max(since, it.EnteredBy) && r.Revision.ID == a.Revision.ID
}

func (it *Item) held(worker string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), func(a Attempt) bool { return worker != "" && a.Worker == worker })
}

func (it *Item) changed(seq uint64, at time.Time) {
	if !it.Stayed {
		return
	}
	it.tally(at, true)
	work, asked, call, refusals := it.Work, it.Asked, it.Call, it.Refusals
	it.enter(it.Step, seq, at)
	it.Asked, it.Call, it.Refusals = asked, call, refusals
	if work != nil && work.Verdict == Passed {
		it.Work = work
	}
}

func (it *Item) revise(r Revision, seq uint64, at time.Time) {
	was := it.Revision.ID
	it.Revision = r
	it.keeps(r)
	if r.ID == was {
		return
	}
	it.closesQuestions(was)
	if !r.bare() {
		for _, a := range it.Authors {
			it.Sessions = include(it.Sessions, a.Session)
			it.Families = include(it.Families, a.Family)
		}
		it.Authors = nil
	}
	maps.DeleteFunc(it.Open, func(k string, _ Attempt) bool { return k != "" })
	it.Since = at
	it.changed(seq, at)
}

func include(list []string, name string) []string {
	if name == "" || slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}

func (it *Item) yesIsOver() {
	for k, yes := range it.Yes {
		yes.Over = true
		it.Yes[k] = yes
	}
}

func (it *Item) answered(k string, g Gate, now Outcome, e ledger.Event, at time.Time) {
	yes, had := it.Yes[k]
	switch {
	case now.Verdict == Passed:
		if it.Yes == nil {
			it.Yes = map[string]Yes{}
		}
		it.Yes[k] = Yes{Outcome: now, Event: e.Sequence, By: e.Actor, At: at}
	case now.Verdict == Failed && had && g.alike(yes.Revision, now.Revision):
		yes.Over = true
		it.Yes[k] = yes
	}
}

func (f *folder) finished(it *Item, e ledger.Event, at time.Time, v Result) {
	seq := e.Sequence
	k := key(v.Gate, v.Part)
	open := it.Open[k]
	f.state.ends(seq, open)
	it.settlesAnswer(WorkOf(v.Gate)+" had its result", at)
	if it.InTime = open.Tells && !open.Asked; it.InTime && it.Unbegun && it.ofStay(open) {
		it.Began, it.Unbegun = at, false
	}
	if v.Gate == "" {
		it.Sessions = include(it.Sessions, v.Session)
	}
	if v.From != "" && !open.Asked && !open.NoPlace {
		it.Place = open.place
	}
	if open.Kind == KindAsk && v.Verdict == Passed && !open.Asked {
		open.Asked, open.Worker = true, ""
		it.Open[k] = open
		return
	}
	delete(it.Open, k)
	delete(it.Spoiled, k)
	it.rules(v, at)
	if flow := f.applied.set(it.Version).Workflows[it.Workflow]; open.Look != nil || flow.looksBy(v.Gate) {
		if open.Look == nil {
			open.seq = seq
		}
		it.resume(at)
		delete(it.Asked, k)
		f.looked(it, open, at, v.Report)
		return
	}
	it.judged(at)
	if v.Gate != "" {
		it.Results[k] = Outcome{Verdict: v.Verdict, Reason: v.Reason, Revision: it.Revision, Version: it.Version, Seq: open.seq, Backlog: open.Backlog, Answer: v.Answer}
		if open.Kind == KindPerson {
			g := f.applied.set(it.Version).Gates[v.Gate]
			it.answered(k, g, it.Results[k], e, at)
			if g.Orchestrator && open.Call != nil && v.Verdict != Cannot {
				it.Closed = append(slices.Clone(it.Closed), ClosedQuestion{ID: open.Call.ID, Gate: v.Gate, Was: it.Revision.ID, By: e.Actor, Role: v.ByRole, Answer: answerOf(v.Verdict)})
			}
		}
		return
	}
	if v.After != nil {
		if v.After.ID != it.Revision.ID && !v.After.bare() {
			it.Families = include(it.Families, v.Family)
		}
		it.revise(*v.After, seq, at)
		it.Authors = nil
	}
	it.takes(v, at)
	it.Work = &Outcome{Verdict: v.Verdict, Reason: v.Reason, Revision: it.Revision, Version: it.Version, Seq: open.seq, Missed: v.Missed != ""}
	if v.Verdict == Passed && slices.Contains(open.Words, v.Answer) {
		it.Work.Answer = v.Answer
	}
	if b := v.Branch; b != nil {
		it.Work.Again = b.Refused
		if v.Verdict == Passed {
			it.Branch = b
			if b.Default {
				it.Branch = nil
			}
		}
	}
	if w := v.Wording; w != nil {
		it.Title, it.Text, it.Worded = w.Title, w.Text, seq
	}
	for _, b := range v.Back {
		f.release(it, b.Item, Failed, b.Reason, at)
	}
	for _, a := range v.Along {
		if story := f.item(a.Item); story != nil && a.Refused == "" {
			it.Carries = append(slices.Clone(it.Carries), story.carried())
			story.carriedBy(it, at)
			f.state.Moved[Spot{Queue: f.step(story).Queue}] = at
		}
	}
	if v.Stories != nil {
		for _, id := range v.Stories.Open {
			if story := f.item(id); story != nil {
				story.joins(it)
			}
		}
	}
}

func (f *folder) looked(it *Item, open Attempt, at time.Time, r Report) {
	it.Look = &Looked{At: at, Verdict: r.Verdict, Reason: r.Reason, Commit: open.Code}
	it.Fresh = f.fresh(it.Repository, open.seq, at)
	it.Leads = ""
	if r.Verdict == Cannot {
		return
	}
	it.Look.Answer, it.Look.Because = r.Answer, r.Because
	if to := open.Look.To[r.Answer]; to != f.applied.set(it.Version).Workflows[it.Workflow].Place() {
		it.Leads = to
	}
}

func (f *folder) unread(it *Item, seq uint64, v Result) {
	k := key(v.Gate, v.Part)
	f.state.ends(seq, it.Open[k])
	delete(it.Open, k)
	it.Unread = include(it.Unread, v.spot())
}

func (r Report) spoiled() bool { return r.Overran || r.Unstarted }

func (it *Item) spoiledAt(k string) *Spoiled {
	if s, ok := it.Spoiled[k]; ok && s.Revision == it.Revision.ID {
		return &s
	}
	return nil
}

func (it *Item) waitsForSecond() bool {
	for k := range it.Spoiled {
		if it.Revision.ID != "" && it.spoiledAt(k) != nil {
			return true
		}
	}
	return false
}

func (f *folder) spoiled(it *Item, seq uint64, at time.Time, v Result) {
	k := key(v.Gate, v.Part)
	open := it.Open[k]
	f.state.ends(seq, open)
	delete(it.Open, k)
	if open.Session != "" {
		it.Authors = slices.DeleteFunc(it.Authors, func(a Author) bool { return a.Session == open.Session })
	}
	if v.After != nil {
		it.revise(*v.After, seq, at)
	}
	if it.Spoiled == nil {
		it.Spoiled = map[string]Spoiled{}
	}
	it.Spoiled[k] = Spoiled{Revision: it.Revision.ID, Event: open.seq, At: at, Attempt: open.Attempt, Worker: open.Worker, Machine: open.Machine,
		Reason: v.Reason, Overran: v.Overran, Unstarted: v.Unstarted}
}

func (f *folder) limited(it *Item, seq uint64, at time.Time, v Result) {
	limit := *v.Limit
	limit.Reason = v.Reason
	old := f.state.Limits[limit.Account]
	if !old.Named || !at.Before(old.Until) || limit.Named && limit.Until.After(old.Until) {
		f.state.Limits[limit.Account] = limit
	}
	f.probed(limit.Account, func(p *Probe) { p.Said, p.SaidAt = seq, at })
	k := key(v.Gate, v.Part)
	open, ok := it.Open[k]
	if !ok || v.Visit != it.Visit || v.Attempt != open.Attempt {
		return
	}
	f.state.ends(seq, open)
	delete(it.Open, k)
	if v.After == nil {
		return
	}
	it.takes(v, at)
	same := v.After.ID == it.Revision.ID
	if same || v.After.bare() {
		it.Authors = slices.DeleteFunc(it.Authors, func(a Author) bool { return a.Session == open.Session })
	} else {
		it.Sessions = include(it.Sessions, v.Session)
	}
	if !same {
		it.revise(*v.After, seq, at)
	}
}

func (f *folder) release(task *Item, id string, v Verdict, reason string, at time.Time) {
	i := slices.IndexFunc(task.Carries, func(c Carried) bool { return c.Item == id })
	story := f.item(id)
	if i < 0 || story == nil {
		return
	}
	if v != "" {
		story.Queued = &Outcome{Verdict: v, Reason: reason, Revision: task.Carries[i].Revision}
	}
	story.Task, story.Since = "", at
	task.Carries = slices.Delete(slices.Clone(task.Carries), i, i+1)
}

func (f *folder) letGo(task *Item, v Verdict, reason string, at time.Time) {
	for _, c := range slices.Clone(task.Carries) {
		f.release(task, c.Item, v, reason, at)
	}
}

func (f *folder) leave(it *Item, at time.Time) {
	if task := f.item(it.Task); task != nil {
		f.release(task, it.ID, "", "", at)
	}
}

func (f *folder) isAt(it *Item) (first bool) {
	at := it.Workflow + " " + it.Step
	if f.step(it).Park || slices.Contains(it.Been, at) {
		return false
	}
	it.Been = append(slices.Clone(it.Been), at)
	return true
}

func (f *folder) nears(it *Item, at time.Time, late bool) {
	switch {
	case f.isAt(it):
		it.Nearer, it.Quiet, it.PutOff = at, at, nil
	case late:
		it.Quiet = at
	}
}

func (f *folder) step(it *Item) Step {
	return f.applied.set(it.Version).Workflows[it.Workflow].Steps[it.Step]
}

func (f *folder) passes(it *Item) {
	flow := f.applied.set(it.Version).Workflows[it.Workflow]
	if s := flow.Steps[it.Step]; !s.End && !s.Park && it.Step != flow.Place() {
		it.Past = !flow.Before(it.Step)
	}
	if flow.Before(it.Step) {
		it.Above = nil
	}
}

func (it *Item) above(was Step, cause string, at time.Time) *Above {
	var groups [][]string
	since := it.EnteredBy
	switch {
	case cause == CausePass:
		groups = was.Gates
	case cause == CauseRequest && it.Request != nil:
		groups, since = it.Request.Gates, it.Request.seq
	}
	if len(groups) == 0 {
		return nil
	}
	r := it.Results[key(groups[len(groups)-1][0], 0)]
	if r.Backlog == nil || r.Verdict != Passed || r.Answer != RoomAbove || r.Seq <= since {
		return nil
	}
	return &Above{At: at, Reason: r.Reason}
}

func (f *folder) moved(it *Item, at time.Time, v Action) {
	f.leave(it, at)
	was, late := f.step(it), f.applied.late(it, at)
	switch v.Cause {
	case CauseFail, CauseHold:
		it.Failures[v.Step]++
	case CausePass:
		delete(it.Failures, v.Step)
		it.Coded = it.Coded || was.codes()
	}
	if was.Park && len(v.Evidence) == 0 {
		v.Evidence = it.Last.Evidence
	}
	above := it.above(was, v.Cause, at)
	it.takesAlong(was, v)
	it.settlesAnswer(it.ID+" moved to "+v.To, at)
	it.Version, it.Last = v.Onto, v
	it.enter(v.To, v.seq, at)
	it.Again = was.End && v.To == f.applied.set(it.Version).Workflows[it.Workflow].Place()
	if was.End {
		it.Been = nil
		it.Past, it.bound, it.First, it.Failures, it.Above = false, false, time.Time{}, map[string]int{}, nil
		if it.Trial != nil {
			it.ends("", "")
		}
		it.Fresh = f.fresh(it.Repository, v.seq, at)
	}
	f.nears(it, at, late)
	if above != nil {
		it.Above = above
	}
	f.passes(it)
	now := f.step(it)
	if now.Park && !was.Park {
		it.Prior = v.Step
	}
	if was.Park && !now.Park {
		delete(it.Failures, it.Prior)
		delete(it.Failures, v.To)
		it.Prior = ""
	}
	if it.Ended = now.End; !it.Ended {
		f.state.Live = f.state.with(f.state.Live, it, true)
		return
	}
	f.state.ended(it, v.seq)
	if it.Finished() {
		f.state.Finished[it.Repository]++
	}
	if it.Trial != nil {
		result := Cannot
		if v.Cause == CauseFail || v.Cause == CauseHold {
			result = Failed
		}
		it.ends(result, v.Reason)
	}
	verdict := map[string]Verdict{"pass": Passed, "fail": Failed}[now.Carried]
	if it.Run != nil {
		cause := CausePass
		if verdict == Failed {
			cause = CauseFail
		}
		f.ran(it, at, cause, v.Reason)
	}
	f.letGo(it, verdict, fmt.Sprintf("%s ended at %s", it.ID, v.To), at)
}
