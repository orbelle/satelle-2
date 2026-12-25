package query

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type kind string

const (
	text    kind = "text"
	number  kind = "a number"
	truth   kind = "true or false"
	instant kind = "a time"
	texts   kind = "a list of texts"
	nested  kind = "a list or an object"
)

type Facts struct {
	Event   uint64
	Hash    string
	At      time.Time
	Applied engine.Applied
	State   engine.State
	Hosts   []cloud.Host
	Due     func() ([]engine.Action, error)
	Item    func(id string) (engine.Item, bool, error)
	Reads   func(item string) error
	Worker  func(name string) string
	Events  func(span Span, each func(ledger.Event) bool) error
	Fresh   []ledger.Event
}

type Span struct {
	Item     string
	From, To uint64
	Newest   bool
}

type part struct {
	name   string
	says   string
	short  string
	rest   bool
	stream bool
	fields []column
	each   func(f *Facts, look looking) error
}

type looking struct {
	ask   ask
	whole bool
	see   func(of any) bool
	turns func(at time.Time)
}

type column struct {
	name string
	kind kind
	says string
	get  func(of any) any
}

type row struct {
	part *part
	of   any
}

func (r row) value(field int) any { return r.part.fields[field].get(r.of) }

func field[T any](k kind, declared string, get func(T) any) column {
	name, says, _ := strings.Cut(declared, ": ")
	return column{name, k, says, func(of any) any { return get(of.(T)) }}
}

func (p *part) names() (names []string) {
	for _, f := range p.fields {
		names = append(names, f.name)
	}
	return names
}

func Names() (names []string) {
	for i := range parts {
		names = append(names, parts[i].name)
	}
	return names
}

type PartList struct {
	Version int        `json:"version"`
	Parts   []PartSaid `json:"parts"`
}

type PartSaid struct {
	Name   string      `json:"name"`
	Says   string      `json:"says"`
	Fields []FieldSaid `json:"fields"`
	Short  string      `json:"-"`
}

type FieldSaid struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Says string `json:"says"`
}

func Parts() ([]byte, error) { return encoded(PartsOf(Names()...)) }

func PartsOf(names ...string) PartList {
	list := PartList{Version: Version}
	for _, p := range parts {
		if !slices.Contains(names, p.name) {
			continue
		}
		said := PartSaid{Name: p.name, Says: p.says, Short: p.short}
		for _, f := range p.fields {
			said.Fields = append(said.Fields, FieldSaid{f.name, string(f.kind), f.says})
		}
		list.Parts = append(list.Parts, said)
	}
	return list
}

func compare(a, b any) int {
	switch a := a.(type) {
	case string:
		return strings.Compare(a, b.(string))
	case int64:
		return cmp.Compare(a, b.(int64))
	case time.Time:
		return a.Compare(b.(time.Time))
	case bool:
		switch {
		case a == b.(bool):
			return 0
		case a:
			return 1
		}
		return -1
	}
	return 0
}

var parts = []part{
	{name: "stories", says: "every story, a trial of one too", short: "id title step since reason", each: eachStory, fields: []column{
		field(text, "id: its ID", func(s story) any { return s.ID }),
		field(text, "title: its title", func(s story) any { return s.Title }),
		field(text, "workflow: the workflow it goes through", func(s story) any { return s.Workflow }),
		field(text, "step: the step it is at", func(s story) any { return s.Step }),
		field(truth, "parked: whether it stands still at a step where nothing works on it until somebody acts", func(s story) any { return s.parked() }),
		field(truth, "ended: whether it has ended", func(s story) any { return s.Ended }),
		field(truth, "on_hold: whether somebody put it on hold", func(s story) any { return !s.Ended && s.Paused != nil }),
		field(text, "category: its category", func(s story) any { return s.Category }),
		field(texts, "tags: its tags", func(s story) any { return s.Tags }),
		field(text, "repository: the repository it changes", func(s story) any { return s.Repository }),
		field(text, "branch: the branch it goes to", func(s story) any { return branchOf(s.Item) }),
		field(instant, "since: when it came to its step", func(s story) any { return s.Entered }),
		field(instant, "raised: when it was raised", func(s story) any { return s.Raised.At }),
		field(text, "raised_by: who raised it", func(s story) any { return s.Raised.By }),
		field(text, "reason: why it stands where it stands", func(s story) any { return reasonOf(s.Item) }),
		field(text, "source: what it came from", func(s story) any { return s.Source(cloud.Means).Source }),
		field(text, "source_name: who or what it came from there", func(s story) any { return s.Source(cloud.Means).Name }),
		field(text, "source_link: the page it came from", func(s story) any { return s.Source(cloud.Means).Link }),
		field(texts, "from: the requests it was made from", func(s story) any { return s.From }),
		field(texts, "stories: the stories that were made from it", func(s story) any { return s.Stories }),
		field(text, "release: the open release that carries it", func(s story) any {
			if s.Ended {
				return ""
			}
			return s.Task
		}),
		field(text, "trial: the commit whose process it tries, for a trial", func(s story) any { return trialOf(s.Item) }),
		field(truth, "process: whether it changes the process of the factory", func(s story) any { return s.Process }),
	}},
	{name: "actions", says: "what waits for the word of the operator or the orchestrator", short: "id item title kind for since", each: eachAction, fields: []column{
		field(number, "id: its number, to answer it", func(a action) any { return int64(a.ID) }),
		field(text, "item: the item it is about", func(a action) any { return a.it.ID }),
		field(text, "title: what is asked", func(a action) any { return a.Title }),
		field(text, "step: the step it came from", func(a action) any { return a.Step }),
		field(instant, "since: when it was opened", func(a action) any { return a.At }),
		field(text, "kind: do, decide or allow", func(a action) any { return a.Kind }),
		field(text, "for: person for the operator, or orchestrator", func(a action) any { return a.of() }),
		field(text, "gate: the gate that asks", func(a action) any { return a.Gate }),
		field(text, "by: who asks", func(a action) any { return a.By }),
		field(text, "reason: why it is asked", func(a action) any { return a.Reason }),
		field(text, "mark: why nobody but the operator can answer", func(a action) any { return a.Mark }),
		field(text, "proposed: what the asker says that only the operator has", func(a action) any { return a.Only }),
		field(nested, "options: what to choose from: title, follows and recommended", func(a action) any { return optionsOf(a.Options) }),
		field(texts, "steps: what to do, one after the other", func(a action) any { return a.Steps }),
		field(texts, "links: the pages to do it at", func(a action) any { return a.Links }),
		field(text, "command: what to copy and run, or what will be run", func(a action) any { return a.Command }),
		field(text, "act: what is to be allowed", func(a action) any { return a.Act }),
		field(text, "target: what that is applied to", func(a action) any { return a.Target }),
		field(text, "refused: what happens after a no", func(a action) any { return a.Refused }),
		field(text, "value: the name of the value to give back", func(a action) any { return a.Value }),
		field(text, "review: what the review of it said", func(a action) any { return a.Review.Reason }),
		field(nested, "advice: what the orchestrator advises: by, answer and reason", func(a action) any { return adviceOf(a.Advice) }),
		field(truth, "waits_for_room: whether its answer waits for room", func(a action) any { return a.Waits != 0 }),
		field(text, "trial: the commit whose process is tried, for a trial", func(a action) any { return trialOf(a.it) }),
	}},
	{name: "messages", says: "what was written to the orchestrator, and with people outside", short: "id item from at text state", each: eachMessage, fields: []column{
		field(number, "id: its number, to answer it", func(m message) any { return int64(m.ID) }),
		field(text, "item: the item it is about", func(m message) any { return m.it.ID }),
		field(text, "title: the title of that item", func(m message) any { return m.it.Title }),
		field(text, "step: the step of that item", func(m message) any { return m.it.Step }),
		field(text, "way: the way it came or goes, none for one to the orchestrator", func(m message) any { return m.Way }),
		field(text, "direction: in or out", func(m message) any { return m.Direction }),
		field(text, "from: who wrote it", func(m message) any { return m.From }),
		field(text, "role: as what they wrote it to the orchestrator", func(m message) any { return m.wish.Role }),
		field(text, "to: whom it is for", func(m message) any { return m.To }),
		field(instant, "at: when it was written", func(m message) any { return m.At }),
		field(text, "text: its words", func(m message) any { return m.Text }),
		field(text, "state: to the orchestrator: open, answered or declined; from outside: new until it is answered or the item moves on, then none; to the outside: "+
			strings.Join([]string{engine.MessageWaits, engine.MessageSent, engine.MessageDelayed, engine.MessageDelivered, engine.MessageBounced, engine.MessageSpam, engine.MessageFailed}, ", "),
			func(m message) any { return m.State }),
		field(text, "reason: why it is in that state", func(m message) any { return m.Reason }),
		field(text, "answer: what the orchestrator answered", func(m message) any { return m.answer }),
		field(text, "answered_by: who answered or declined it", func(m message) any { return m.wish.By }),
		field(instant, "answered: when that was", func(m message) any { return m.wish.Answered }),
		field(text, "affects: whom a decline affects", func(m message) any { return m.wish.Affects }),
	}},
	{name: "releases", says: "every task that took stories from a queue", short: "id title queue step since ended", each: eachRelease, fields: []column{
		field(text, "id: its ID", func(s story) any { return s.ID }),
		field(text, "title: its title", func(s story) any { return s.Title }),
		field(text, "queue: the queue", func(s story) any { return s.Queue }),
		field(text, "step: the step it is at, or ended at", func(s story) any { return s.Step }),
		field(instant, "since: when it came to that step", func(s story) any { return s.Entered }),
		field(instant, "raised: when it began", func(s story) any { return s.Raised.At }),
		field(truth, "ended: whether it has ended", func(s story) any { return s.Ended }),
		field(text, "cause: what brought it to its step, such as pass or fail", func(s story) any { return s.Last.Cause }),
		field(text, "reason: why it stands where it stands", func(s story) any { return reasonOf(s.Item) }),
		field(text, "repository: the repository", func(s story) any { return s.Repository }),
		field(text, "branch: the branch", func(s story) any { return branchOf(s.Item) }),
		field(texts, "carries: the stories in it now, none once it has ended", func(s story) any {
			var ids []string
			for _, c := range s.Carries {
				ids = append(ids, c.Item)
			}
			return ids
		}),
	}},
	{name: "runs", says: "the work that is under way", short: "id item step gate agent machine since", each: eachRun, fields: []column{
		field(number, "id: the event it began with", func(r run) any { return int64(r.Event()) }),
		field(text, "item: the item", func(r run) any { return r.it.ID }),
		field(text, "title: the title of the item", func(r run) any { return r.it.Title }),
		field(text, "step: the step", func(r run) any { return r.it.Step }),
		field(text, "gate: the gate, or none for the work of the step", func(r run) any { return r.Gate }),
		field(text, "agent: the agent that works", func(r run) any { return r.Agent }),
		field(text, "machine: the machine it runs on", func(r run) any { return r.f.Worker(r.Worker) }),
		field(instant, "since: when it began", func(r run) any { return r.Started }),
		field(number, "attempt: which try it is", func(r run) any { return int64(r.Attempt.Attempt) }),
	}},
	{name: "machines", says: "the machines of the factory, as the server last told them", short: "id name prime serves gone cannot", rest: true, each: eachMachine, fields: []column{
		field(number, "id: its number", func(m Machine) any { return m.ID }),
		field(text, "name: its name", func(m Machine) any { return m.Called }),
		field(text, "short: its short name", func(m Machine) any { return m.Short }),
		field(truth, "prime: whether it leads the factory now", func(m Machine) any { return m.Prime }),
		field(truth, "this: whether it is the one that answers", func(m Machine) any { return m.This }),
		field(truth, "serves: whether its serve runs", func(m Machine) any { return m.Serves }),
		field(truth, "gone: whether it has stopped answering", func(m Machine) any { return m.Gone }),
		field(text, "does: what it is there for", func(m Machine) any { return m.Duty() }),
		field(text, "principal: who it is signed in as", func(m Machine) any { return m.Principal }),
		field(text, "program: the program it runs", func(m Machine) any {
			if p := m.Runs(); p != nil {
				return p.String()
			}
			return ""
		}),
		field(text, "cannot: why it cannot work", func(m Machine) any { return m.Cannot() }),
		field(texts, "lacks: what it has not got", func(m Machine) any {
			var all []string
			for _, l := range m.Lacks() {
				all = append(all, l.What)
			}
			return all
		}),
		field(nested, "agents: its agents: name, program, model, state, reason and until", func(m Machine) any { return agentsOf(m.Agents) }),
	}},
	{name: "issues", says: "what holds the factory back, as the page of issues has it", short: "id name trouble level for since", rest: true, each: eachIssue, fields: []column{
		field(text, "id: its key on the page", func(i Issue) any { return i.Key }),
		field(text, "name: the machine, agent, step, queue or item", func(i Issue) any { return i.Name }),
		field(text, "trouble: what is wrong with it", func(i Issue) any { return i.Trouble }),
		field(text, "level: harmless, slows or stops", func(i Issue) any { return []string{"harmless", "slows", "stops"}[i.Level] }),
		field(text, "for: who can mend it: person, orchestrator or nobody", func(i Issue) any { return i.For }),
		field(text, "follows: what follows from it", func(i Issue) any { return i.Follows }),
		field(text, "reason: why it is so", func(i Issue) any { return i.Reason }),
		field(instant, "since: since when", func(i Issue) any { return i.Since }),
		field(instant, "until: until when, if that is known", func(i Issue) any { return i.Until }),
		field(texts, "machines: the machines it is about", func(i Issue) any {
			var names []string
			for _, m := range i.On {
				names = append(names, m.Called)
			}
			return names
		}),
		field(text, "item: the item it is about", func(i Issue) any { return i.Item }),
	}},
	{name: "events", says: "what was recorded, one after the other", short: "id at actor did item reason", stream: true, each: eachEvent, fields: []column{
		field(number, "id: its number in the ledger", func(e event) any { return int64(e.Sequence) }),
		field(instant, "at: when it was recorded", func(e event) any { return momentOf(e.Event) }),
		field(text, "actor: who did it", func(e event) any { return e.Actor }),
		field(text, "actor_kind: person, agent or satelle", func(e event) any { return e.ActorKind }),
		field(text, "did: what was done, as the log has it", func(e event) any { return strings.TrimPrefix(e.Operation, "engine.") }),
		field(text, "item: the item it is about", func(e event) any { return e.Subject }),
		field(text, "step: the step it was done at", func(e event) any { return e.Station }),
		field(text, "machine: the machine that recorded it", func(e event) any { return cloud.Called(e.Host, e.f.Hosts) }),
		field(text, "reason: the reason or the words that were given", func(e event) any { return e.reason() }),
		field(nested, "evidence: all that was recorded with it", func(e event) any {
			if !json.Valid([]byte(e.Evidence)) {
				return nil
			}
			return json.RawMessage(e.Evidence)
		}),
	}},
}

type story struct {
	*engine.Item
	f *Facts
}

func (s story) parked() bool {
	set := s.f.Applied.Sets[s.Version]
	return !s.Ended && set != nil && set.Workflows[s.Workflow].Steps[s.Step].Park
}

func branchOf(it *engine.Item) string {
	if it.Branch == nil {
		return ""
	}
	return it.Branch.Name
}

func trialOf(it *engine.Item) string {
	if it.Trial == nil {
		return ""
	}
	return it.Trial.Commit
}

func reasonOf(it *engine.Item) string {
	switch {
	case it.Ended:
	case it.Paused != nil && it.Paused.Reason != "":
		return it.Paused.Reason
	case it.Stay != "":
		return it.Stay
	}
	return it.Last.Reason
}

func (f *Facts) items(see func(it *engine.Item) bool) error {
	for _, id := range f.State.Order {
		if it := f.State.Items[id]; f.Reads(id) == nil && !see(it) {
			break
		}
	}
	return nil
}

func eachStory(f *Facts, look looking) error {
	return f.items(func(it *engine.Item) bool { return it.IsTask() || look.see(story{it, f}) })
}

func eachRelease(f *Facts, look looking) error {
	return f.items(func(it *engine.Item) bool { return it.Queue == "" || look.see(story{it, f}) })
}

type run struct {
	engine.Attempt
	it *engine.Item
	f  *Facts
}

func attempts(it *engine.Item) (all []engine.Attempt) {
	for _, key := range slices.Sorted(maps.Keys(it.Open)) {
		all = append(all, it.Open[key])
	}
	return all
}

func eachRun(f *Facts, look looking) error {
	return f.items(func(it *engine.Item) bool {
		for _, open := range attempts(it) {
			if open.Worker != "" {
				look.see(run{open, it, f})
			}
		}
		return true
	})
}

type action struct {
	engine.OpenCall
	it *engine.Item
}

func (a action) of() string {
	if a.For != engine.ForPerson || a.Unmarked() || a.it.Trial != nil {
		return engine.ForOrchestrator
	}
	return engine.ForPerson
}

func eachAction(f *Facts, look looking) error {
	return f.items(func(it *engine.Item) bool {
		if it.Ended {
			return true
		}
		if c := it.Call; c != nil && c.For != engine.ForReview {
			look.see(action{*c, it})
		}
		if asked := engine.Question(f.Applied, f.State, it.ID); asked != nil {
			look.see(action{*asked, it})
		}
		for _, open := range attempts(it) {
			switch {
			case open.Kind != engine.KindPerson:
			case open.Call != nil:
				c := *open.Call
				c.Gate = cmp.Or(c.Gate, open.Gate)
				look.see(action{c, it})
			default:
				asks := engine.Call{Kind: engine.CallDecide, Title: engine.WorkOf(open.Gate) + " asks " + open.Person, Reason: open.Reason, Gate: open.Gate}
				look.see(action{engine.OpenCall{Call: asks, ID: open.Event(), At: open.Started, Step: it.Step, For: engine.ForPerson}, it})
			}
		}
		return true
	})
}

type optionSaid struct {
	Title       string `json:"title"`
	Follows     string `json:"follows"`
	Recommended bool   `json:"recommended"`
}

func optionsOf(options []engine.Option) any {
	all := []optionSaid{}
	for _, o := range options {
		all = append(all, optionSaid(o))
	}
	return all
}

type adviceSaid struct {
	By     string `json:"by"`
	Answer string `json:"answer"`
	Reason string `json:"reason"`
}

func adviceOf(a *engine.Advice) any {
	if a == nil {
		return nil
	}
	return adviceSaid(*a)
}

type message struct {
	engine.Message
	wish   engine.Wish
	answer string
	it     *engine.Item
}

const stateNew = "new"

func eachMessage(f *Facts, look looking) (err error) {
	waiting := look.onlyWaiting()
	f.items(func(it *engine.Item) bool {
		fresh := it.NewMessages()
		if it.Ended && (!waiting || len(fresh) != 0) {
			var all engine.Item
			if all, _, err = f.Item(it.ID); err != nil {
				return false
			}
			it = &all
		}
		for _, w := range it.Wishes {
			m := message{it: it, wish: w, answer: w.Answer, Message: engine.Message{ID: w.ID, Direction: engine.MessageIn, From: w.From, To: engine.ForOrchestrator, At: w.At, Text: w.Text, State: w.State}}
			if w.State == engine.WishDeclined {
				m.Reason, m.answer = w.Answer, ""
			}
			look.see(m)
		}
		for _, m := range it.Messages {
			if slices.Contains(fresh, m.ID) {
				m.State = stateNew
			}
			look.see(message{Message: m, it: it})
		}
		return true
	})
	return err
}

func (l looking) onlyWaiting() bool {
	return slices.ContainsFunc(l.ask.where, func(c condition) bool {
		return l.ask.part.fields[c.field].name == "state" && !slices.ContainsFunc(c.one, func(v any) bool { return v != stateNew && v != engine.WishOpen })
	})
}

func eachMachine(f *Facts, look looking) error {
	for _, m := range Machines(f.Hosts, f.State) {
		if m.ID != 0 {
			look.see(m)
		}
	}
	return nil
}

type agentSaid struct {
	Name    string     `json:"name"`
	Program string     `json:"program"`
	Model   string     `json:"model"`
	State   string     `json:"state"`
	Reason  string     `json:"reason,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
}

func agentsOf(agents []cloud.Agent) any {
	all := []agentSaid{}
	for _, a := range agents {
		said := agentSaid{Name: a.Name, Program: a.Program, Model: a.Model, State: a.State, Reason: a.Reason}
		if !a.Until.IsZero() {
			until := a.Until.UTC()
			said.Until = &until
		}
		all = append(all, said)
	}
	return all
}

func eachIssue(f *Facts, look looking) error {
	due, err := f.Due()
	if err != nil {
		return err
	}
	acted := map[string]bool{}
	for _, v := range engine.Views(f.Applied, f.State, due, f.At, GoneOf(f.Hosts)) {
		if v.Kind != engine.InActions && v.Kind != engine.InStopped {
			continue
		}
		for _, e := range v.Entries {
			if it := f.State.Items[e.ID]; v.Kind == engine.InActions || it == nil || it.Trial == nil {
				acted[actedKey(e.ID, e.Queue)] = true
			}
		}
	}
	find := Finder{Applied: f.Applied, State: f.State, Hosts: f.Hosts, At: f.At, Full: engine.WhatNext(f.Applied, f.State, f.At).Full, Stalls: engine.Stalls(f.Applied, f.State, due),
		Acted: func(item, queue string) bool { return acted[actedKey(item, queue)] }}
	for _, s := range find.Stalls {
		look.turns(time.Unix(Late(s), 0))
	}
	for _, h := range f.Hosts {
		for _, a := range h.Agents {
			if a.State == cloud.AtLimit {
				look.turns(a.Until)
			}
		}
	}
	for _, i := range find.Issues() {
		if !i.Acted {
			look.see(i)
		}
	}
	return nil
}

func actedKey(item, queue string) string {
	if item != "" {
		return "item " + item
	}
	return "queue " + queue
}

type event struct {
	ledger.Event
	f *Facts
}

func momentOf(e ledger.Event) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	return at
}

func (e event) reason() string {
	var said struct{ Reason, Note, Text string }
	json.Unmarshal([]byte(e.Evidence), &said)
	return cmp.Or(said.Reason, said.Note, said.Text)
}

func eachEvent(f *Facts, look looking) error {
	see := func(e ledger.Event) bool { return f.Reads(e.Subject) != nil || look.see(event{e, f}) }
	if !look.whole {
		for _, e := range f.Fresh {
			see(e)
		}
		return nil
	}
	return f.Events(look.ask.span(), see)
}

func (a ask) span() Span {
	s := Span{Newest: a.newest()}
	least, most := int64(0), int64(math.MaxInt64)
	for _, c := range a.where {
		switch a.part.fields[c.field].name {
		case "item":
			if len(c.one) == 1 {
				s.Item = c.one[0].(string)
			}
		case "id":
			for i, v := range c.one {
				n := v.(int64)
				if i == 0 {
					least, most = n, n
				}
				least, most = min(least, n), max(most, n)
			}
			if c.min != nil {
				least = max(least, c.min.(int64))
			}
			if c.max != nil {
				most = min(most, c.max.(int64))
			}
		}
	}
	s.From, s.To = uint64(max(least, 0)), uint64(max(most, 0))
	return s
}
