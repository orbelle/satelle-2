package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

type Tale struct {
	Ways     []Visited `json:",omitempty"`
	Stays    []Stay    `json:",omitempty"`
	Checks   []Checked `json:",omitempty"`
	Named    []uint64  `json:",omitempty"`
	Breaches []Breach  `json:",omitempty"`
	Start    *Start    `json:",omitempty"`

	Took      []uint64             `json:",omitempty"`
	Workers   []WorkedBy           `json:",omitempty"`
	Judges    map[string]Judge     `json:",omitempty"`
	Released  map[uint64]bool      `json:",omitempty"`
	Questions map[uint64]*Exchange `json:",omitempty"`
	Moving    []uint64             `json:",omitempty"`
	Judging   []Judging            `json:",omitempty"`
	Judged    map[uint64]uint64    `json:",omitempty"`
	Results   map[string]uint64    `json:",omitempty"`
}

type WorkedBy struct {
	Since uint64
	Where string
}

type Judge struct {
	Who            string
	At             time.Time
	Kind           Kind   `json:",omitempty"`
	Agent, Command string `json:",omitempty"`
}

type Exchange struct {
	Asked uint64 `json:",omitempty"`
	At    uint64 `json:",omitempty"`
	Moves uint64 `json:",omitempty"`
}

type Judging struct {
	ID    uint64
	Gate  string `json:",omitempty"`
	Part  int    `json:",omitempty"`
	Visit int
}

type Start struct {
	Passed map[string]bool `json:",omitempty"`
	Left   []Departure     `json:",omitempty"`
}

type Departure struct {
	Version, To string
	Passed, All bool
}

type Visited struct {
	Step    string
	At      time.Time
	Skipped bool `json:",omitempty"`
	Hand    bool `json:",omitempty"`
}

type Stay struct {
	Step string
	At   time.Time
}

type Checked struct {
	Event  uint64
	Step   string
	Gate   string
	At     time.Time
	Worded uint64
}

func ReadTale(text []byte) (*Tale, error) {
	t := &Tale{}
	return t, whole.ReadText(text, t, nil)
}

func (t *Tale) Text() ([]byte, error) { return whole.WriteText(*t, nil) }

func (t *Tale) Visited() (steps []string) {
	for i, v := range t.Ways {
		if !v.Skipped && (i == 0 || t.Ways[i-1].Step != v.Step) && !slices.Contains(steps, v.Step) {
			steps = append(steps, v.Step)
		}
	}
	return steps
}

func (t *Tale) Stood(it *Item) (at time.Time) {
	if n := len(t.Stays); n != 0 {
		at = t.Stays[n-1].At
	}
	if it.Ended && it.Entered.After(at) {
		at = it.Entered
	}
	return at
}

func (t *Tale) LastCheck() (at time.Time) {
	if n := len(t.Checks); n != 0 {
		at = t.Checks[n-1].At
	}
	return at
}

func byHand(e ledger.Event) (hand, skips bool) {
	var v struct{ Cause, By string }
	json.Unmarshal([]byte(e.Evidence), &v)
	switch e.Operation {
	case OpMoved:
		return v.Cause == CauseRequest, v.Cause == CauseSkip
	case OpAdopted:
		return v.By != "", false
	}
	return e.Operation == OpReworded, false
}

func (t *Tale) Worker(asked ledger.Event) (where string, worked bool) {
	if !EndsWork(asked) {
		return "", false
	}
	for _, w := range t.Workers {
		if w.Since < asked.Sequence {
			where, worked = w.Where, true
		}
	}
	return where, worked
}

func (t *Tale) question(id uint64) *Exchange {
	q := t.Questions[id]
	if q == nil {
		q = &Exchange{}
		puts(&t.Questions, id, q)
	}
	return q
}

func puts[K comparable, V any](all *map[K]V, key K, value V) {
	if *all == nil {
		*all = map[K]V{}
	}
	(*all)[key] = value
}

type recounted struct {
	Kind                         Kind
	Gate, Command, Agent, Family string
	Worker, Machine              string
	Verdict                      Verdict
	Part, Visit                  int
	Withdrawn, Again             bool
	Stood                        *Stood
	ID, Reply                    uint64
	Call                         *struct{}
	Answered                     *struct{ ID uint64 }
}

func (t *Tale) judge(e ledger.Event, of recounted) {
	if of.Gate == "" || of.Again {
		return
	}
	j := t.Judges[key(of.Gate, of.Part)]
	switch e.Operation {
	case OpStarted:
		j.Kind, j.Agent, j.Command = of.Kind, of.Agent, of.Command
	case OpSkipped:
		j.Who, j.At = e.Actor, momentOf(e)
	case OpStood:
		j.Who, j.At = of.Stood.By, of.Stood.At
	case OpFinished:
		j.Who, j.At = e.Actor, momentOf(e)
		if j.Kind != KindPerson {
			j.Who = cmp.Or(j.Agent, j.Command, e.Actor)
		}
		if of.Family != "" {
			j.Who += " (" + of.Family + ")"
		}
	default:
		return
	}
	puts(&t.Judges, key(of.Gate, of.Part), j)
}

func (t *Tale) notes(e ledger.Event) {
	var s recounted
	json.Unmarshal([]byte(e.Evidence), &s)
	t.judge(e, s)
	switch e.Operation {
	case OpAsked:
		if s.Call != nil {
			t.question(e.Sequence).Asked = e.Sequence
		}
	case OpReplied:
		if q := t.question(s.ID); q.At == 0 {
			q.At = e.Sequence
		}
	case OpTakenBack:
		if q := t.question(s.ID); q.At == s.Reply {
			q.At = 0
		}
	case OpReleased:
		puts(&t.Released, s.ID, e.ActorKind == ledger.KindAgent)
	case OpStarted:
		where := cmp.Or(s.Machine, s.Worker)
		if n := len(t.Workers); s.Gate == "" && (n == 0 || t.Workers[n-1].Where != where) {
			t.Workers = append(t.Workers, WorkedBy{e.Sequence, where})
		}
		if s.Kind == KindPerson {
			t.Judging = append(t.Judging, Judging{e.Sequence, s.Gate, s.Part, s.Visit})
		}
	case OpFinished:
		t.Judging = slices.DeleteFunc(t.Judging, func(q Judging) bool {
			same := q.Gate == s.Gate && q.Part == s.Part && q.Visit == s.Visit
			if same {
				puts(&t.Judged, q.ID, e.Sequence)
			}
			return same
		})
		if s.Gate == "" && (s.Verdict == Passed || s.Verdict == Failed) {
			puts(&t.Results, e.Station, e.Sequence)
		}
	case OpMoved:
		t.Moving = nil
	}
	if e.Operation == OpDeclined || e.Operation == OpReworded && s.Withdrawn {
		for _, of := range t.Moving {
			if q := t.question(of); q.At == q.Moves {
				q.At = 0
			}
		}
		t.Moving = nil
	}
	if moved := e.Operation == OpMoved; s.Answered != nil && (moved || e.Operation == OpRequested) {
		q := Exchange{Asked: e.Sequence, At: e.Sequence}
		if !moved {
			q.Moves = e.Sequence
			t.Moving = append(t.Moving, s.Answered.ID)
		}
		puts(&t.Questions, s.Answered.ID, &q)
	}
}

func momentOf(e ledger.Event) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	return at
}

func (t *Tale) follow(e ledger.Event, visit int, it *Item) {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	if n := len(t.Ways); n == 0 || it.Visit != visit {
		hand, skips := byHand(e)
		if n != 0 && skips {
			t.Ways[n-1].Skipped = true
		}
		t.Ways = append(t.Ways, Visited{Step: it.Step, At: at, Hand: hand})
	}
	step := it.Step
	if it.Ended || it.Paused != nil {
		step = ""
	}
	if n := len(t.Stays); n == 0 || t.Stays[n-1].Step != step {
		t.Stays = append(t.Stays, Stay{step, at})
	}
}

func (f *folder) tale(id string) *Tale {
	v := f.live
	if t, there := v.tales[id]; there {
		return t
	}
	row, kept := v.rows[id]
	if !kept || f.state.Items[id] == nil {
		return nil
	}
	if v.tales[id] = nil; row.Tale != "" {
		t, err := ReadTale([]byte(row.Tale))
		f.fails(err)
		same, err := t.Text()
		f.fails(err)
		row.Tale = string(same)
		v.rows[id], v.tales[id] = row, t
	}
	return v.tales[id]
}

type stoodAt struct {
	there  bool
	visit  int
	text   uint64
	answer bool
	taken  map[string]int
}

func (f *folder) stood(e ledger.Event) (b stoodAt) {
	if it := f.state.Items[e.Subject]; it != nil {
		b.there, b.visit, b.text = true, it.Visit, f.live.rows[it.ID].Text
		if e.Operation == OpFinished {
			with(e, func(v Result) {
				b.answer = v.Gate != "" && f.crewed(e).Answers(e, f.applied.set(it.Version).Gates[v.Gate])
			})
		}
	}
	if takes := TakenBy(e); takes != nil {
		b.taken = map[string]int{}
		for _, id := range takes.Requests {
			if it := f.state.Items[id]; it != nil {
				b.taken[id] = it.Visit
			}
		}
	}
	return b
}

func (f *folder) tells(e ledger.Event, was stoodAt) {
	v, it := f.live, f.state.Items[e.Subject]
	if it == nil {
		return
	}
	if !was.there {
		v.tales[it.ID] = &Tale{}
	}
	t := f.tale(it.ID)
	if t != nil {
		if e.Operation == OpFinished {
			with(e, func(r Result) {
				if len(r.Criteria) != 0 {
					at, _ := time.Parse(time.RFC3339Nano, e.At)
					t.Checks = append(t.Checks, Checked{e.Sequence, e.Station, r.Gate, at, was.text})
				}
			})
		}
		if was.answer {
			t.Named = append(t.Named, e.Sequence)
		}
		t.notes(e)
		t.follow(e, was.visit, it)
		f.leaves(t, e, it)
		if it.Ended && aboutWork(e) && !it.IsTask() && it.Trial == nil && !slices.Contains(v.judges, it.ID) {
			v.judges = append(v.judges, it.ID)
		}
	}
	for id, visit := range was.taken {
		if t := f.tale(id); t != nil {
			t.Took = append(t.Took, e.Sequence)
			t.follow(e, visit, f.state.Items[id])
		}
	}
}

func (f *folder) leaves(t *Tale, e ledger.Event, it *Item) {
	var s struct {
		Gate, To, Cause, Version string
		Verdict                  Verdict
		Part                     int
		Again                    bool
	}
	json.Unmarshal([]byte(e.Evidence), &s)
	if it.IsTask() || s.Again {
		return
	}
	if it.Worded == e.Sequence {
		t.Start = nil
		return
	}
	version, passed := it.Version, true
	switch e.Operation {
	case OpFinished:
		passed = s.Verdict == Passed || s.Verdict == Skipped
	case OpSkipped, OpStood:
	case OpMoved:
		version = s.Version
	default:
		return
	}
	flow := f.applied.set(version).Workflows[it.Workflow]
	if flow.Start == "" || e.Station != flow.Start {
		return
	}
	if t.Start == nil {
		t.Start = &Start{}
	}
	if e.Operation != OpMoved {
		if t.Start.Passed == nil {
			t.Start.Passed = map[string]bool{}
		}
		t.Start.Passed[key(s.Gate, s.Part)] = passed
		return
	}
	left := Departure{version, s.To, s.Cause == CausePass, true}
	for _, gate := range slices.Concat(flow.Steps[e.Station].Gates...) {
		judged := false
		for part, passed := range t.Start.Passed {
			if of, _, _ := strings.Cut(part, "#"); of == gate {
				judged, left.All = true, left.All && passed
			}
		}
		left.All = left.All && judged
	}
	if !slices.Contains(t.Start.Left, left) {
		t.Start.Left = append(t.Start.Left, left)
	}
}

func aboutWork(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "engine.") }

func versionsIn(events []ledger.Event) (all []string) {
	for _, e := range events {
		var v struct{ Version, Onto string }
		if aboutWork(e) && json.Unmarshal([]byte(e.Evidence), &v) == nil {
			all = append(all, v.Version, v.Onto)
		}
	}
	return all
}

type Span struct{ From, To uint64 }

func (f *folder) breaches(id string, t *Tale) error {
	events, err := f.live.Told([]string{id})
	if err != nil {
		return err
	}
	events = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Sequence > f.live.event })
	if f.fetches(versionsIn(events)...); f.fault != nil {
		return f.fault
	}
	var spans []Span
	from := uint64(0)
	for _, e := range events {
		var v struct{ Version, Workflow, Step, Cause string }
		if e.Operation != OpMoved || json.Unmarshal([]byte(e.Evidence), &v) != nil {
			continue
		}
		if v.Cause == CausePass && f.applied.set(v.Version).Workflows[v.Workflow].Steps[v.Step].Queue != "" {
			spans = append(spans, Span{from, e.Sequence})
		}
		from = e.Sequence
	}
	if len(spans) != 0 {
		var ids []string
		for _, it := range f.state.Items {
			if it.IsTask() && it.Ended && slices.ContainsFunc(spans, func(s Span) bool { return s.From < it.end.seq && it.end.seq < s.To }) {
				ids = append(ids, it.ID)
			}
		}
		more, err := f.live.Carriers(ids, spans)
		if err != nil {
			return err
		}
		events = append(events, more...)
		slices.SortFunc(events, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
		if f.fetches(versionsIn(more)...); f.fault != nil {
			return f.fault
		}
	}
	trail := NewTrail(id)
	for _, e := range events {
		trail.Follow(f.applied, e, slices.Contains(t.Named, e.Sequence))
	}
	t.Breaches = trail.Breaches()
	return nil
}

type Ordeal struct {
	Trouble
	Over time.Time
}

func OrdealOf(events []ledger.Event) (o *Ordeal, err error) {
	return o, OrdealBy(events, func(_ ledger.Event, now Ordeal) { o = &now })
}

func OrdealBy(events []ledger.Event, each func(e ledger.Event, now Ordeal)) error {
	f, err := liven(LiveHead{}, alone{})
	if err != nil {
		return err
	}
	f.live.again, f.live.all, f.live.asked = true, true, true
	var o Ordeal
	for _, e := range events {
		if err := f.troubled(e); err != nil {
			return fmt.Errorf("event %d (%s %s): %w", e.Sequence, e.Operation, e.Subject, err)
		}
		if len(f.state.Troubles) != 0 {
			o = Ordeal{Trouble: f.state.Troubles[0]}
		} else if o.ID != 0 && o.Over.IsZero() {
			o.Over, _ = time.Parse(time.RFC3339Nano, e.At)
			o.Call = nil
		}
		if o.ID != 0 {
			each(e, o)
		}
	}
	return nil
}

type Crew struct {
	from uint64
	Applied
}

func Crews(events []ledger.Event) (all []Crew, err error) {
	f := newFolder()
	for _, e := range events {
		if e.Operation == OpApplied {
			err = with(e, func(v appliedEvent) { f.applied.puts(v) })
		} else {
			err = f.member(e)
		}
		if err != nil {
			return nil, fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
		}
		now, set := f.applied, f.applied.set(f.applied.Current)
		now.Sets, now.Out = map[string]*Set{now.Current: {Roles: set.Roles, People: set.People}}, maps.Clone(now.Out)
		f.applied.Sets = map[string]*Set{now.Current: now.Sets[now.Current]}
		all = append(all, Crew{e.Sequence, now})
	}
	return all, nil
}

func (f *folder) crewed(e ledger.Event) Applied {
	if f.live.crews == nil || f.fault != nil {
		return f.applied
	}
	crews, err := f.live.crews()
	f.fails(err)
	for _, c := range slices.Backward(crews) {
		if c.from < e.Sequence {
			return c.Applied
		}
	}
	return newFolder().applied
}

type alone struct {
	LiveRows
	events []ledger.Event
}

func (a alone) Items([]string) ([]LiveItem, error)                   { return nil, nil }
func (a alone) Small([]string) ([]LiveItem, error)                   { return nil, nil }
func (a alone) Open() ([]LiveItem, error)                            { return nil, nil }
func (a alone) Asking() ([]LiveItem, error)                          { return nil, nil }
func (a alone) Ended(time.Time) ([]LiveItem, error)                  { return nil, nil }
func (a alone) Schedules(string) (map[string]json.RawMessage, error) { return nil, nil }

func (a alone) Sets(versions []string) (map[string]*Set, error) {
	if a.LiveRows == nil {
		return nil, nil
	}
	return a.LiveRows.Sets(versions)
}

func (a alone) Told(ids []string) (all []ledger.Event, err error) {
	for _, e := range a.events {
		if slices.Contains(ids, e.Subject) {
			all = append(all, e)
		}
	}
	return all, nil
}

func alongOf(head LiveHead, rows LiveRows, events []ledger.Event, crews func() ([]Crew, error), each func(f *folder, e ledger.Event, was stoodAt)) (f *folder, err error) {
	defer func() {
		if why := recover(); why != nil {
			err = fmt.Errorf("the rules broke off: %v", why)
		}
	}()
	head = LiveHead{Version: head.Version, State: head.State}
	if f, err = liven(head, alone{rows, events}); err != nil {
		return f, err
	}
	f.state.Troubles, f.state.Orchestrating, f.state.Asks, f.state.Questions, f.state.Ends, f.state.Line, f.live.stops = nil, nil, nil, nil, nil, nil, nil
	f.live.again, f.live.all, f.live.asked, f.live.crews = true, true, true, crews
	f.fetches(append(versionsIn(events), f.applied.Current)...)
	for _, e := range events {
		var was stoodAt
		if crews != nil {
			was = f.stood(e)
		}
		f.live.event = e.Sequence
		if err := f.worksIn(e); err != nil || f.fault != nil {
			return f, cmp.Or(f.fault, err)
		}
		if it := f.state.Items[e.Subject]; it != nil {
			row := f.live.rows[it.ID]
			if row.Item = it; it.Worded == e.Sequence && e.Operation != OpDescribed {
				row.Text = e.Sequence
			}
			f.live.rows[it.ID] = row
		}
		each(f, e, was)
	}
	return f, nil
}

func TaleOf(head LiveHead, rows LiveRows, id string, events []ledger.Event, crews func() ([]Crew, error)) (*Tale, error) {
	f, err := alongOf(head, rows, events, crews, func(f *folder, e ledger.Event, was stoodAt) { f.tells(e, was) })
	if f == nil || f.live.tales[id] == nil {
		return &Tale{}, cmp.Or(err, fmt.Errorf("no event brought %s", id))
	}
	t := f.live.tales[id]
	if err == nil && slices.Contains(f.live.judges, id) {
		err = f.breaches(id, t)
	}
	return t, err
}

func (b *Book) Talkative(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := b.f.state.Items[id]
	return it != nil && (len(it.Entries)+len(it.Attached)+len(it.Talk.Lines)+len(it.Talk.Drafts) != 0 || it.Alerts != nil ||
		slices.ContainsFunc(it.Messages, func(m Message) bool { return m.WayID != "" }))
}

func (b *Book) Restores(id string, events []ledger.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := b.f.state.Items[id]
	if it == nil {
		return nil
	}
	drafted := map[string]string{}
	f, err := alongOf(LiveHead{Version: b.f.applied.Current}, b.f.live.LiveRows, events, nil, func(f *folder, _ ledger.Event, _ stoodAt) {
		if of := f.state.Items[id]; of != nil {
			for _, d := range of.Talk.Drafts {
				drafted[d.ID] = d.Text
			}
		}
	})
	if f == nil || f.state.Items[id] == nil {
		return err
	}
	from := f.state.Items[id]
	it.Text = from.Text
	for i := range min(len(it.Messages), len(from.Messages)) {
		it.Messages[i].Text, it.Messages[i].Sent = from.Messages[i].Text, from.Messages[i].Sent
	}
	for i := range min(len(it.Wishes), len(from.Wishes)) {
		it.Wishes[i].Text, it.Wishes[i].Answer = from.Wishes[i].Text, from.Wishes[i].Answer
	}
	for i := range min(len(it.Entries), len(from.Entries)) {
		it.Entries[i].Text, it.Entries[i].Answer = from.Entries[i].Text, from.Entries[i].Answer
	}
	for i := range min(len(it.Attached), len(from.Attached)) {
		it.Attached[i].Words = from.Attached[i].Words
	}
	for i := range min(len(it.Talk.Lines), len(from.Talk.Lines)) {
		it.Talk.Lines[i].Text = from.Talk.Lines[i].Text
	}
	for i, d := range it.Talk.Drafts {
		it.Talk.Drafts[i].Text = drafted[d.ID]
	}
	if it.Alerts != nil && from.Alerts != nil {
		it.Alerts.Text, it.Alerts.Last.Text, it.Alerts.Resolving.Text = from.Alerts.Text, from.Alerts.Last.Text, from.Alerts.Resolving.Text
	}
	if at := b.f.live.revision(id, it.Revision); at != nil {
		for _, e := range events {
			if e.Sequence == at.Event {
				it.Revision.Files = patchIn(e, it.Revision.ID)
			}
		}
	}
	return nil
}
