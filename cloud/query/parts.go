package query

import (
	"cmp"
	"encoding/json"
	"fmt"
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
	made    kind = "a text made for the answer"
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
	Events  func(span ledger.Span, each func(ledger.Event) bool) error
	Sorted  func(down []bool, fill func(add func(id int64, by []any) error) error, see func(id int64) (more bool, err error)) error
	Fresh   []ledger.Event
	Ended   func(talks bool) error
	Find    func(Asked) (Found, error)
	Of      func(part string, named []any) ([]Values, error)
	Stopped uint64
	Listed  []engine.Trouble
}

type Values map[string]any

type Asked struct {
	Part  string
	Where []Condition
	Give  []string
	Order []Sorting
	Span  ledger.Span
	Skip  int
	Most  int
	At    time.Time
}

type Condition struct {
	Field        string
	Kind         string
	One          []any
	Min, Max     any
	Older, Newer *time.Duration
}

type Sorting struct {
	Field string
	Down  bool
}

type Found struct {
	Rows    []any
	Total   int
	Digest  string
	Turn    time.Time
	Stopped uint64
}

type part struct {
	name   string
	says   string
	short  string
	rest   bool
	stream bool
	needs  string
	opens  string
	fields []column
	each   func(f *Facts, look looking) error
}

type looking struct {
	ask   ask
	whole bool
	see   func(of any) bool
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

func (r row) value(field int) any {
	if values, read := r.of.(Values); read {
		return values[r.part.fields[field].name]
	}
	return r.part.fields[field].get(r.of)
}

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

func Names() []string { return namesOf(parts) }

func namesOf(parts []part) (names []string) {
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

func Parts() ([]byte, error) {
	list := PartsOf(Names()...)
	for i, p := range parts {
		for j, f := range p.fields {
			if f.name == p.opens {
				list.Parts[i].Fields[j].Says += fmt.Sprintf("; give takes single fields of it too, each named with a point, such as %[1]s.Gate, and one within another, such as %[1]s.Revision.ID; not with --server", f.name)
			}
		}
	}
	return encoded(list)
}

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
	{name: "actions", says: "what waits for the word of the operator or the orchestrator, and the blockers and limits that satelle found or somebody raised", short: "id item title kind for since", each: eachAction, fields: []column{
		field(number, "id: its number, to answer it. A blocker or limit takes an answer only while it is for the operator", func(a action) any { return int64(a.ID) }),
		field(text, "item: the item it is about, none for a blocker or limit", func(a action) any { return a.it.ID }),
		field(text, "title: what is asked, or what is wrong", func(a action) any { return a.Title }),
		field(text, "step: the step it came from", func(a action) any { return a.Step }),
		field(instant, "since: when it was opened, or since when it is wrong", func(a action) any { return a.At }),
		field(text, "kind: do, decide, allow, blocker or limit", func(a action) any { return a.Kind }),
		field(text, "for: person for the operator, orchestrator, or nobody", func(a action) any { return a.of() }),
		field(text, "gate: the gate that asks", func(a action) any { return a.Gate }),
		field(text, "by: who asks, or raised it", func(a action) any { return a.By }),
		field(text, "reason: why it is asked, or why it is wrong", func(a action) any { return a.Reason }),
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
		field(text, "follows: what follows from a blocker or limit", func(a action) any { return a.trouble.Follows }),
		field(instant, "until: until when a blocker or limit lasts, if that is known", func(a action) any { return a.trouble.Until }),
		field(texts, "machines: the machines that a blocker or limit is about", func(a action) any { return a.machines }),
		field(texts, "stops: the items that a blocker or limit stops or slows", func(a action) any { return a.trouble.Stories() }),
		field(nested, "raised: who raised a blocker or limit, or joined it: by, as (agent, orchestrator, or none for a person), item, step, kind, at, wrong and mends", func(a action) any { return raisedOf(a.trouble) }),
		field(nested, "question: what the operator is asked about a blocker or limit: kind, title and reason", func(a action) any { return questionOf(a.trouble) }),
		field(nested, "answered: what the operator last answered about a blocker or limit: by, at, answer and note", func(a action) any { return answeredOf(a.trouble) }),
		field(nested, "resolved: what was done about a blocker or limit: by, at and reason, and until for one about an item that stands still, which comes back then", func(a action) any { return resolvedOf(a.trouble) }),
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
		field(text, "state: to the orchestrator: open, answered or declined, or note for one that the orchestrator left for the agent of the item; from outside: new until it is answered or the item moves on, then none; to the outside: "+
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
	{name: "work", says: "what an item asks for, and its current revision, for the items that where names by id", short: "id text revision", needs: "id", each: eachWork, fields: []column{
		field(text, "id: the ID of the item", func(it *engine.Item) any { return it.ID }),
		field(text, "text: its text", func(it *engine.Item) any { return it.Text }),
		field(text, "revision: its revision", func(it *engine.Item) any { return it.Revision.ID }),
		field(text, "base: the commit that the revision rests on", func(it *engine.Item) any { return it.Revision.Base }),
		field(text, "change: the change that the revision is of", func(it *engine.Item) any { return it.Revision.Change }),
		field(nested, "files: what the revision changes: path, from and to as Git names the content, and patch, the digest of the patch, whose text is in Git", func(it *engine.Item) any { return filesOf(it.Revision) }),
	}},
	{name: "runs", says: "the work that is under way", short: "id item step gate agent machine since", each: eachRun, fields: []column{
		field(number, "id: the event it began with", func(r run) any { return int64(r.Event()) }),
		field(text, "item: the item", func(r run) any { return r.it.ID }),
		field(text, "title: the title of the item", func(r run) any { return r.it.Title }),
		field(text, "step: the step", func(r run) any { return r.it.Step }),
		field(text, "gate: the gate, or none for the work of the step", func(r run) any { return r.Gate }),
		field(text, "agent: the agent that works", func(r run) any { return r.Agent }),
		field(text, "machine: the machine it runs on", func(r run) any { return r.f.Worker(r.Where()) }),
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
		field(texts, "tags: the tags that it has now", func(m Machine) any { return m.Tagged }),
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
	{name: "events", says: "what was recorded, one after the other", short: "id at actor did item reason", stream: true, opens: "evidence", each: eachEvent, fields: []column{
		field(number, "id: its number in the ledger", func(e event) any { return int64(e.Sequence) }),
		field(instant, "at: when it was recorded", func(e event) any { return momentOf(e.Event) }),
		field(text, "actor: who did it", func(e event) any { return e.Actor }),
		field(text, "actor_kind: person, agent or satelle", func(e event) any { return e.ActorKind }),
		field(text, "did: what was done, as the log has it", func(e event) any { return strings.TrimPrefix(e.Operation, "engine.") }),
		field(text, "item: the item it is about, or the number of the blocker or limit", func(e event) any { return e.Subject }),
		field(text, "step: the step it was done at", func(e event) any { return e.Station }),
		field(text, "machine: the machine that recorded it", func(e event) any { return cloud.Called(e.f.State.Named(e.Host), e.f.Hosts) }),
		field(text, "reason: the reason or the words that were given", func(e event) any { return e.reason() }),
		field(texts, "machine_tags: the tags that the machine of a run had when the run started, at the start and the end of the run", func(e event) any { return e.machineTags() }),
		field(nested, "evidence: all that was recorded with it", func(e event) any {
			if !json.Valid([]byte(e.Evidence)) {
				return nil
			}
			return json.RawMessage(e.Evidence)
		}),
	}},
}

func valued(k kind, declared string) column {
	return field(k, declared, func(Values) any { return nil })
}

const Versions = "workflows"

var forMachines = []part{
	{name: "item", says: "the whole state of a story, a task or a trial, open or ended, for the items that where names by id", needs: "id", each: eachValues, fields: []column{
		valued(text, "id: its ID"),
		valued(nested, "state: all that is known of it, as a machine works it out from the whole ledger"),
	}},
	{name: "applied", says: "what is in force", each: eachValues, fields: []column{
		valued(text, "version: the version of the applied workflows"),
		valued(nested, "commit: the applied commit: Source, Title and Date"),
		valued(nested, "brought: how that commit came to be applied"),
		valued(nested, "running: the running settings: taken, whether they were taken over from the files, and values"),
		valued(nested, "members: the members with their roles"),
		valued(nested, "out: who is a member no more"),
		valued(text, "maker: who made the factory"),
		valued(nested, "limits: the limits of the agents, each with agent, program and model"),
		valued(nested, "probes: when each agent was last looked at after a limit, each with agent, program and model"),
	}},
	{name: Versions, says: "the applied workflows and all that was applied with them, for the versions that where names by id", needs: "id", each: eachValues, fields: []column{
		valued(text, "id: the version"),
		valued(number, "event: the event that brought it"),
		valued(nested, "commit: the commit that it is of: Source, Title and Date"),
		valued(nested, "set: the workflows, the gates, the queues and the rules"),
	}},
	{name: "items", says: "every story, task and trial, as satelle story ls lists them", each: eachValues, fields: []column{
		valued(text, "id: its ID"),
		valued(text, "title: its title"),
		valued(text, "workflow: the workflow it goes through"),
		valued(text, "step: the step it is at"),
		valued(truth, "ended: whether it has ended"),
		valued(text, "category: its category"),
		valued(texts, "tags: its tags"),
		valued(text, "repository: the repository it changes"),
		valued(nested, "branch: the branch it goes to, and why"),
		valued(text, "queue: the queue it took its stories from, for a task"),
		valued(texts, "carries: the stories in it, for a task"),
		valued(text, "commit: the commit of its workflows"),
		valued(nested, "trial: what it tries, for a trial"),
		valued(text, "source: what it came from"),
		valued(text, "source_name: who or what it came from there"),
		valued(text, "source_link: the page it came from"),
		valued(texts, "from: the requests it was made from"),
		valued(nested, "stories: the stories that were made from it, each with its step"),
		valued(number, "new_messages: how many messages from outside wait for an answer"),
		valued(truth, "process: whether it changes the process of the factory"),
		valued(made, "became: what became of it, when it changes the process"),
	}},
	{name: "status", says: "all that satelle status says of the factory, with the names it has there", each: eachValues, fields: []column{
		valued(text, "applied: the applied commit"),
		valued(nested, "commit: its title and date"),
		valued(nested, "brought: how it came to be applied"),
		valued(text, "applies: the workflow that applies a commit"),
		valued(nested, "held: what is held, and by what"),
		valued(nested, "runs: what runs, and where"),
		valued(nested, "places: what waits for a place"),
		valued(nested, "waits: what waits, and why"),
		valued(nested, "actions: the open actions of the operator"),
		valued(nested, "troubles: the troubles of the machines and the work"),
		valued(nested, "person: what waits for a person"),
		valued(nested, "orchestrator: what waits for the orchestrator"),
		valued(nested, "on_hold: what is on hold"),
		valued(nested, "queues: the queues that wait"),
		valued(nested, "load: how many stories each group of steps has"),
		valued(nested, "intake: how much new work is taken"),
		valued(nested, "waiting: the stories that wait to begin"),
		valued(nested, "next: what begins next"),
		valued(nested, "progress: how many items have not ended, which has gone longest without coming nearer to its end, and what moves each next"),
		valued(nested, "views: the stories in the groups of the screen"),
		valued(nested, "joined: the machines, with their roles, places, types and words"),
		valued(nested, "others: what is on another commit than the applied one"),
		valued(nested, "parallel: how many stories go on at once"),
		valued(nested, "unpassed: the machines whose check has not passed"),
		valued(nested, "settings: the settings that are not the usual ones"),
		valued(nested, "ended_settings: the running settings that a commit ended and nobody has seen"),
		valued(nested, "unheard: the machines that are not heard, with their work"),
		valued(nested, "messages: the stories with new messages from outside"),
		valued(nested, "past: the last change past the process that nobody has seen"),
		valued(nested, "wishes: the messages of people that wait for an answer"),
		valued(nested, "asks: the questions to other factories, with the answers nobody has read"),
		valued(nested, "kept_from: the steps that a machine gave back for what it lacks"),
		valued(nested, "attached: the attachments of the open stories"),
		valued(nested, "schedules: the schedules, with their next runs"),
		valued(nested, "session: when a session of the orchestrator was last heard"),
		valued(nested, "exceptions: the exceptions that have not ended"),
		valued(nested, "pool: the machines that the lead starts and stops by the work that waits"),
	}},
	{name: "record", says: "an event as it was recorded, for the numbers that where names by id", needs: "id", each: eachValues, fields: []column{
		valued(number, "id: its number in the ledger"),
		valued(text, "hash: its hash"),
		valued(text, "prev: the hash of the event before it"),
		valued(nested, "event: all of it"),
	}},
}

var everyPart = slices.Concat(parts, forMachines)

func Nested(name, field string) bool {
	return slices.ContainsFunc(everyPart, func(p part) bool {
		return p.name == name && slices.ContainsFunc(p.fields, func(f column) bool { return f.name == field && (f.kind == nested || f.kind == texts) })
	})
}

func eachValues(f *Facts, look looking) error {
	rows, err := f.Of(look.ask.part.name, look.ask.namesOf(look.ask.part.needs))
	for _, r := range rows {
		look.see(r)
	}
	return err
}

type commitSaid struct {
	Source string
	engine.Commit
}

func CommitOf(set *engine.Set) any {
	if set == nil {
		return nil
	}
	return commitSaid{set.Source, set.Commit}
}

func broughtBy(b engine.Brought) any {
	if b == (engine.Brought{}) {
		return nil
	}
	return b
}

type runningSaid struct {
	Taken  bool                  `json:"taken"`
	Values []engine.RunningValue `json:"values"`
}

func InForce(applied engine.Applied, state engine.State) Values {
	order := func(a, b engine.Account) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Program, b.Program), cmp.Compare(a.Model, b.Model))
	}
	limits := slices.SortedFunc(maps.Values(state.Limits), func(a, b engine.Limit) int { return order(a.Account, b.Account) })
	probes := []engine.Probed{}
	for _, account := range slices.SortedFunc(maps.Keys(state.Probes), order) {
		probes = append(probes, engine.Probed{Account: account, Probe: state.Probes[account]})
	}
	return Values{"version": applied.Current, "commit": CommitOf(applied.Sets[applied.Current]), "brought": broughtBy(applied.Brought[applied.Current]), "running": runningSaid{applied.Running.Taken, applied.Running.All()},
		"members": applied.Members, "out": applied.Out, "maker": applied.Maker, "limits": limits, "probes": probes}
}

func (a ask) namesOf(field string) (named []any) {
	for _, c := range a.where {
		if a.part.fields[c.field].name == field {
			for _, one := range c.one {
				if !slices.Contains(named, one) {
					named = append(named, one)
				}
			}
		}
	}
	return named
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

func (f *Facts) items(see func(it *engine.Item) bool) error { return f.within(nil, see) }

func (l looking) onlyOpen() bool {
	return slices.ContainsFunc(l.ask.where, func(c condition) bool {
		return l.ask.part.fields[c.field].name == "ended" && c.one != nil && !slices.Contains(c.one, any(true))
	})
}

func (f *Facts) within(ended func() error, see func(it *engine.Item) bool) error {
	if ended != nil {
		if err := ended(); err != nil {
			return err
		}
	}
	for _, id := range f.State.Order {
		if it := f.State.Items[id]; f.Reads(id) == nil && !see(it) {
			break
		}
	}
	return nil
}

func (f *Facts) ended(look looking, talks bool) func() error {
	if f.Ended == nil || look.onlyOpen() {
		return nil
	}
	return func() error { return f.Ended(talks) }
}

func eachStory(f *Facts, look looking) error {
	return f.within(f.ended(look, false), func(it *engine.Item) bool { return it.IsTask() || look.see(story{it, f}) })
}

func eachRelease(f *Facts, look looking) error {
	return f.within(f.ended(look, false), func(it *engine.Item) bool { return it.Queue == "" || look.see(story{it, f}) })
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

func eachWork(f *Facts, look looking) error {
	for _, id := range look.ask.namesOf(look.ask.part.needs) {
		it, found, err := f.Item(id.(string))
		if err != nil {
			return err
		}
		if found && f.Reads(it.ID) == nil {
			look.see(&it)
		}
	}
	return nil
}

type fileSaid struct {
	Path  string `json:"path,omitempty"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Patch string `json:"patch"`
}

func filesOf(r engine.Revision) any {
	all := []fileSaid{}
	for i, f := range r.Files {
		said := fileSaid{From: f.From, To: f.To, Patch: f.Patch}
		if len(r.Paths) == len(r.Files) {
			said.Path = r.Paths[i]
		}
		all = append(all, said)
	}
	return all
}

type action struct {
	engine.OpenCall
	it       *engine.Item
	trouble  engine.Trouble
	machines []string
}

func (a action) of() string {
	if a.trouble.ID != 0 {
		return a.trouble.Whose()
	}
	if a.For != engine.ForPerson || a.Unmarked() || a.it.Trial != nil {
		return engine.ForOrchestrator
	}
	return engine.ForPerson
}

func eachAction(f *Facts, look looking) error {
	if err := f.eachTrouble(look); err != nil {
		return err
	}
	return f.items(func(it *engine.Item) bool {
		if it.Ended {
			return true
		}
		if c := it.Call; c != nil && c.For != engine.ForReview {
			look.see(action{OpenCall: *c, it: it})
		}
		if asked := engine.Question(f.Applied, f.State, it.ID); asked != nil {
			look.see(action{OpenCall: *asked, it: it})
		}
		for _, open := range attempts(it) {
			if open.Kind != engine.KindPerson {
				continue
			}
			call := open.Call
			if call == nil {
				call = engine.Wordless(f.Applied, f.State, f.At, it.ID, open)
			}
			c := *call
			c.Gate = cmp.Or(c.Gate, open.Gate)
			look.see(action{OpenCall: c, it: it})
		}
		return true
	})
}

func (f *Facts) eachTrouble(look looking) error {
	if len(f.State.Troubles) == 0 && len(f.Listed) == 0 || f.Reads("") != nil {
		return nil
	}
	all := f.Listed
	if f.Due != nil {
		due, err := f.Due()
		if err != nil {
			return err
		}
		all = Listed(f.Applied, f.State, due, f.At, slices.Concat(GoneOf(f.Hosts), LeftOf(f.Hosts, f.State)))
	}
	for _, t := range all {
		a := action{it: &engine.Item{}, trouble: t}
		if t.Call != nil {
			a.OpenCall = *t.Call
		}
		a.Kind, a.Title, a.Reason, a.By, a.ID, a.At = t.Kind, t.Title, t.Reason, t.By, t.ID, t.Since
		for _, name := range t.Machines {
			a.machines = append(a.machines, cloud.Called(name, f.Hosts))
		}
		look.see(a)
	}
	return nil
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

type raisedSaid struct {
	By    string    `json:"by"`
	As    string    `json:"as"`
	Item  string    `json:"item"`
	Step  string    `json:"step"`
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
	Wrong string    `json:"wrong"`
	Mends string    `json:"mends"`
}

func raisedOf(t engine.Trouble) any {
	all := []raisedSaid{}
	for _, r := range t.Raised {
		all = append(all, raisedSaid{r.By, r.As, r.Item, r.Step, r.Kind, r.At, r.Wrong, r.Mends})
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

type questionSaid struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

func questionOf(t engine.Trouble) any {
	if t.Call == nil {
		return nil
	}
	return questionSaid{t.Call.Kind, t.Call.Title, t.Call.Reason}
}

type answeredSaid struct {
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Answer string    `json:"answer"`
	Note   string    `json:"note"`
}

func answeredOf(t engine.Trouble) any {
	if t.Answered == nil {
		return nil
	}
	return answeredSaid{t.Answered.By, t.Answered.At.UTC(), t.Answered.Says(), t.Answered.Note}
}

type resolvedSaid struct {
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	Until  time.Time `json:"until,omitzero"`
}

func resolvedOf(t engine.Trouble) any {
	if t.Done == nil {
		return nil
	}
	return resolvedSaid{t.Done.By, t.Done.At.UTC(), t.Done.Reason, t.Done.Until.UTC()}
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
	ended := f.ended(look, true)
	if waiting {
		ended = nil
	}
	fault := f.within(ended, func(it *engine.Item) bool {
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
	return cmp.Or(err, fault)
}

func (l looking) onlyWaiting() bool {
	return slices.ContainsFunc(l.ask.where, func(c condition) bool {
		return l.ask.part.fields[c.field].name == "state" && !slices.ContainsFunc(c.one, func(v any) bool { return v != stateNew && v != engine.WishOpen })
	})
}

func eachMachine(f *Facts, look looking) error {
	for _, m := range Machines(f.Hosts) {
		m.Tagged = f.Applied.Running.Tags(m.Host.Machine, m.Host.Tags())
		look.see(m)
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

func actedOn(views []engine.View, state engine.State) map[string]bool {
	acted := map[string]bool{}
	for _, v := range views {
		if v.Kind != engine.InActions && v.Kind != engine.InStopped {
			continue
		}
		for _, e := range v.Entries {
			if it := state.Items[e.ID]; v.Kind == engine.InActions || it == nil || it.Trial == nil {
				acted[actedKey(e.ID, e.Queue)] = true
			}
		}
	}
	return acted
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

func (e event) machineTags() []string {
	var said struct{ MachineTags []string }
	json.Unmarshal([]byte(e.Evidence), &said)
	return said.MachineTags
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

func (q *Question) NeedsState() bool {
	return q.After != nil || slices.ContainsFunc(q.asks, ask.needsState)
}

func (a ask) needsState() bool {
	switch a.part.name {
	case "machines":
		return false
	case "events":
	default:
		return true
	}
	named := func(field int) bool { return a.part.fields[field].name == "machine" }
	return slices.ContainsFunc(a.give, named) ||
		slices.ContainsFunc(a.where, func(c condition) bool { return named(c.field) }) ||
		slices.ContainsFunc(a.order, func(s sorting) bool { return named(s.field) }) ||
		!slices.ContainsFunc(a.where, func(c condition) bool {
			return a.part.fields[c.field].name == "id" && (c.min != nil || len(c.one) != 0)
		})
}

func (a ask) span() ledger.Span {
	s := ledger.Span{Newest: a.newest()}
	least, most := int64(0), int64(math.MaxInt64)
	for _, c := range a.where {
		switch a.part.fields[c.field].name {
		case "item":
			if len(c.one) == 1 {
				s.Subject = c.one[0].(string)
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
