package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type LiveHead struct {
	Sequence uint64
	Hash     string
	At       time.Time
	Version  string
	Places   int
	Placed   int
	Worked   time.Duration
	Crowd    time.Duration
	State    json.RawMessage
	Stopped  uint64
	Fault    string
	Turns    *Turns
}

type Turns struct {
	Of map[uint64]uint64
	To uint64
}

type LiveStop struct {
	Event uint64
	Fault string
}

type LiveItem struct {
	*Item
	Place     int
	Open      bool
	Asks      bool
	Closed    uint64
	Revised   uint64
	Text      uint64
	Lands     bool
	Homes     []string
	Words     *string
	State     string
	Stopped   uint64
	Fault     string
	Revisions []LiveRevision
	Source    string
	Look      json.RawMessage
	Narrow    bool
	Last      time.Time
	Tale      string
	Moves     bool
	Values    bool
}

type LiveRevision struct {
	Item  string
	Event uint64
	Revision
}

type LiveSet struct {
	Version string
	Event   uint64
	Source  string
	Looks   json.RawMessage
}

type LiveRows interface {
	Items(ids []string) ([]LiveItem, error)
	Small(ids []string) ([]LiveItem, error)
	Open() ([]LiveItem, error)
	Asking() ([]LiveItem, error)
	Ended(since time.Time) ([]LiveItem, error)
	Sets(versions []string) (map[string]*Set, error)
	Schedules(name string) (map[string]json.RawMessage, error)
	Events(sequences []uint64) ([]ledger.Event, error)
	Told(ids []string) ([]ledger.Event, error)
	Carriers(ids []string, spans []Span) ([]ledger.Event, error)
}

type LiveAhead struct {
	Small  []string
	Named  []string
	Met    []string
	Ended  time.Time
	Events []uint64
}

type LiveReader interface {
	LiveRows
	Ahead(LiveAhead) error
}

var LiveNarrow = []string{"Placed", "Branch", "Queue", "Carries", "Trial", "Run", "Origin", "Raised", "From", "Stories", "Process", "Last", "Entered", "EnteredBy", "Fresh", "end",
	"Messages", "Wishes", "Given", "Closed", "Entries"}

type LiveChange struct {
	LiveHead
	Items     []LiveItem
	Revisions []LiveRevision
	Schedules map[string]json.RawMessage
	Sets      []LiveSet
}

type liveRest struct {
	Limits        map[Account]Limit
	Pace          Pace
	Line          []string
	Moved         map[Spot]time.Time
	Finished      map[string]int
	Questions     map[Posed]string
	Asks          []Asked
	Orchestrating []Begun
	Orchestrated  time.Time
	Removed       map[string]string
	Troubles      []Trouble
	Exceptions    []Exception
	Strays        []Stray
	Stops         map[string]LiveStop
	At            time.Time
	Until         time.Time
	Brought       Brought
	Members       []staff.Member
	Out           map[string]bool
	Maker         string
	Running       Running
	Pool          *OpenPoolCall
}

type live struct {
	LiveRows
	worked, crowd time.Duration
	others        int
	reads         bool
	all, asked    bool
	again         bool
	event         uint64
	rest          []byte
	was           map[string][]byte
	columns       map[string]string
	values        map[string]string
	rows          map[string]LiveItem
	revisions     map[string][]LiveRevision
	fresh         []LiveRevision
	plans         map[string][]byte
	sets          []LiveSet
	stops         map[string]LiveStop
	narrow        map[string]bool
	ahead         func() error
	turns         *Turns
	turned        bool
	tales         map[string]*Tale
	judges        []string
	crews         func() ([]Crew, error)
}

type liveStock struct{ *live }

func (s liveStock) given(rows []LiveItem, err error) ([]ShelfRow, error) {
	all := make([]ShelfRow, len(rows))
	for i := range rows {
		all[i] = ShelfRow{ID: rows[i].ID, Live: &rows[i]}
	}
	return all, err
}

func (s liveStock) Head() (uint64, string)                 { return 0, "" }
func (s liveStock) Rest() ([]byte, error)                  { return nil, nil }
func (s liveStock) Rows() ([]ShelfRow, error)              { return s.given(s.Open()) }
func (s liveStock) Row(string) ([]byte, bool, error)       { return nil, false, nil }
func (s liveStock) Item(string) ([]byte, error)            { return nil, nil }
func (s liveStock) Set(string) ([]byte, error)             { return nil, nil }
func (s liveStock) Read([]byte, any) error                 { return nil }
func (s liveStock) Small(ids []string) ([]ShelfRow, error) { return s.given(s.LiveRows.Small(ids)) }
func (s liveStock) Ended(since time.Time) ([]ShelfRow, error) {
	return s.given(s.LiveRows.Ended(since))
}
func (s liveStock) Act(string) (string, uint64, bool, error) { return "", 0, false, nil }

func liven(head LiveHead, rows LiveRows) (*folder, error) {
	f := newFolder()
	v := &live{LiveRows: rows, worked: head.Worked, crowd: head.Crowd, others: head.Placed, was: map[string][]byte{}, columns: map[string]string{}, values: map[string]string{}, rows: map[string]LiveItem{},
		revisions: map[string][]LiveRevision{}, plans: map[string][]byte{}, narrow: map[string]bool{}, tales: map[string]*Tale{}}
	if t := head.Turns; t != nil {
		v.turns, v.turned = &Turns{maps.Clone(t.Of), t.To}, t.To == head.Sequence
	}
	f.live, f.stock, f.shelf = v, liveStock{v}, liveStock{v}
	f.small, f.shades, f.absent, f.had = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	f.head.Sequence, f.head.Hash, f.places = head.Sequence, head.Hash, head.Places
	r := liveRest{Limits: f.state.Limits, Moved: f.state.Moved, Finished: f.state.Finished, Out: f.applied.Out}
	if len(head.State) != 0 {
		if err := whole.ReadText(head.State, &r, nil); err != nil {
			return nil, err
		}
	}
	s, a := &f.state, &f.applied
	s.Limits, s.Pace, s.Line, s.Moved, s.Finished, s.Questions, s.Asks = r.Limits, r.Pace, r.Line, r.Moved, r.Finished, r.Questions, r.Asks
	s.Orchestrating, s.Orchestrated, s.Removed, s.Troubles, s.Exceptions, s.strays = r.Orchestrating, r.Orchestrated, r.Removed, r.Troubles, r.Exceptions, r.Strays
	s.Pool = r.Pool
	s.Ends, f.at, v.stops = []End{{until: r.Until}}, r.At, r.Stops
	a.Current, a.Members, a.Out, a.Maker, a.Running = head.Version, r.Members, r.Out, r.Maker, r.Running
	if r.Brought != (Brought{}) {
		a.Brought[a.Current] = r.Brought
	}
	return f, nil
}

func (f *folder) restText() ([]byte, error) {
	s, a := f.state, f.applied
	r := liveRest{s.Limits, s.Pace, s.Line, s.Moved, s.Finished, s.Questions, s.Asks, s.Orchestrating, s.Orchestrated, s.Removed, s.Troubles, s.Exceptions, unsaid(s), f.live.stops, f.at, time.Time{},
		a.Brought[a.Current], a.Members, a.Out, a.Maker, a.Running, s.Pool}
	if n := len(s.Ends); n != 0 {
		r.Until = s.Ends[n-1].until
	}
	return whole.WriteText(r, nil)
}

func OpenLive(store Store, head LiveHead, rows LiveReader, now func() time.Time, also func(Applied, State) []uint64) (*Book, error) {
	f, err := liven(head, rows)
	if err != nil {
		return nil, err
	}
	f.live.reads = true
	f.live.ahead = func() error {
		ask := LiveAhead{Ended: f.since(), Events: also(f.applied, f.state)}
		held := func(id string) bool { return id == "" || f.state.Items[id] != nil }
		needs, names := f.near()
		ask.Small = slices.DeleteFunc(needs, held)
		ask.Named = slices.DeleteFunc(names, func(id string) bool { return held(id) || slices.Contains(ask.Small, id) })
		d, first := deciding(f.applied, f.state, f.at), true
		for _, it := range f.state.Items {
			if it.Ended {
				continue
			}
			ask.Events = append(ask.Events, f.patched(it, f.carried(it, true))...)
			met := d.view(it).depending().MetBy
			if first {
				ask.Met, first = slices.Clone(met), false
			}
			ask.Met = slices.DeleteFunc(ask.Met, func(step string) bool { return !slices.Contains(met, step) })
		}
		return rows.Ahead(ask)
	}
	f.plans("")
	if f.widens(); f.fault != nil {
		return nil, f.fault
	}
	for _, it := range f.state.Items {
		if !it.Ended {
			f.patches(it, true)
		}
	}
	return &Book{store: store, now: now, f: f}, f.fault
}

func OpenStories(head LiveHead, rows LiveRows, ids []string) (*Book, error) {
	f, err := liven(head, rows)
	if err != nil {
		return nil, err
	}
	f.live.all = true
	f.wholes(ids...)
	return &Book{now: time.Now, f: f}, f.fault
}

func (b *Book) Untold(ids []string) (events []uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range ids {
		it := b.f.state.Items[id]
		if it == nil {
			continue
		}
		events = append(events, b.f.live.rows[id].Text)
		if at := b.f.live.revision(id, it.Revision); at != nil {
			events = append(events, at.Event)
		}
		for _, w := range it.Wishes {
			events = append(events, w.ID, w.AnswerID)
		}
		for _, m := range it.Messages {
			events = append(events, m.ID)
		}
	}
	slices.Sort(events)
	return slices.Compact(slices.DeleteFunc(events, func(at uint64) bool { return at == 0 }))
}

func (b *Book) Tells(ids []string, events []ledger.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	said := map[uint64]ledger.Event{}
	for _, e := range events {
		said[e.Sequence] = e
	}
	for _, id := range ids {
		it := b.f.state.Items[id]
		if it == nil {
			continue
		}
		it.Text = TextOf(said[b.f.live.rows[id].Text])
		if at := b.f.live.revision(id, it.Revision); at != nil {
			it.Revision.Files = patchIn(said[at.Event], it.Revision.ID)
		}
		for i, w := range it.Wishes {
			it.Wishes[i].Text, it.Wishes[i].Answer = TextOf(said[w.ID]), TextOf(said[w.AnswerID])
		}
		for i, m := range it.Messages {
			it.Messages[i].Text = TextOf(said[m.ID])
		}
	}
}

func WithWords() []string {
	return []string{OpCreated, OpTried, OpMessageSent, OpFindingSettled, OpAlertAdded, OpAlertResolved}
}

func WriteItem(it Item) ([]byte, error) { return whole.WriteText(it, nil) }

func ReadItem(text []byte) (it Item, err error) { return it, whole.ReadText(text, &it, nil) }

func (it *Item) judgedRevisions() (all []*Revision) {
	all = append(all, &it.Revision)
	for _, o := range []**Outcome{&it.Work, &it.Queued} {
		if *o != nil {
			own := **o
			*o, all = &own, append(all, &own.Revision)
		}
	}
	return all
}

func (b *Book) TextsOf(id string) (events []uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := b.f.state.Items[id]
	if it == nil {
		return nil
	}
	events = append(events, b.f.live.rows[id].Text)
	for _, r := range b.f.live.revisions[id] {
		if len(r.Paths) != 0 {
			events = append(events, r.Event)
		}
	}
	for _, m := range it.Messages {
		events = append(events, m.ID)
	}
	for _, w := range it.Wishes {
		events = append(events, w.ID, w.AnswerID)
	}
	for _, w := range it.Entries {
		events = append(events, w.ID)
	}
	for _, a := range it.Attached {
		events = append(events, a.Event)
	}
	for _, l := range it.Talk.Lines {
		events = append(events, l.ID)
	}
	for _, d := range it.Talk.Drafts {
		events = append(events, d.Worded)
	}
	slices.Sort(events)
	return slices.Compact(slices.DeleteFunc(events, func(at uint64) bool { return at == 0 }))
}

func (b *Book) WholeItem(id string, events []ledger.Event) (it Item, found bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := b.f.state.Items[id]
	if at == nil {
		return it, false, nil
	}
	said := map[uint64]ledger.Event{}
	for _, e := range events {
		said[e.Sequence] = e
	}
	it = at.untold()
	it.Text = TextOf(said[b.f.live.rows[id].Text])
	files := func(r *Revision) {
		if of := b.f.live.revision(id, *r); of != nil {
			r.Files = patchIn(said[of.Event], r.ID)
		}
	}
	for _, r := range it.judgedRevisions() {
		files(r)
	}
	it.Results, it.Yes = maps.Clone(it.Results), maps.Clone(it.Yes)
	for k, r := range it.Results {
		files(&r.Revision)
		it.Results[k] = r
	}
	for k, yes := range it.Yes {
		files(&yes.Revision)
		it.Yes[k] = yes
	}
	for i, m := range it.Messages {
		it.Messages[i].Text = TextOf(said[m.ID])
	}
	for i, w := range it.Wishes {
		it.Wishes[i].Text, it.Wishes[i].Answer = TextOf(said[w.ID]), TextOf(said[w.AnswerID])
	}
	for i, w := range it.Entries {
		it.Entries[i].Text = TextOf(said[w.ID])
	}
	for i, a := range it.Attached {
		all, err := AttachedIn(said[a.Event])
		if err != nil {
			return it, true, err
		}
		if len(all) != 0 {
			it.Attached[i].Words = all[0].Words
		}
	}
	for i, l := range it.Talk.Lines {
		if it.Talk.Lines[i].Text = TextOf(said[l.ID]); l.Failed {
			err = cmp.Or(err, with(said[l.ID], func(v talkEnded) { it.Talk.Lines[i].Text = v.Reason }))
		}
	}
	for i, d := range it.Talk.Drafts {
		err = cmp.Or(err, with(said[d.Worded], func(v struct {
			Draft, Text string
			Drafts      []NewStory
		}) {
			if v.Draft == d.ID {
				it.Talk.Drafts[i].Text = v.Text
			}
			for _, of := range v.Drafts {
				if of.ID == d.ID {
					it.Talk.Drafts[i].Text = of.Text
				}
			}
		}))
	}
	for _, e := range events {
		switch e.Operation {
		case OpMessageSent:
			err = cmp.Or(err, with(e, func(v messageState) {
				if m := it.message(v.Message); m != nil {
					m.Sent = v.Text
				}
			}))
		case OpFindingSettled:
			err = cmp.Or(err, with(e, func(v Settling) {
				if w := it.entry(v.Entry); w != nil {
					w.Answer = v.Text
				}
			}))
		case OpCreated, OpTried, OpAlertAdded, OpAlertResolved:
			if it.Alerts == nil || e.Subject != id {
				continue
			}
			text := TextOf(e)
			switch e.Operation {
			case OpAlertAdded:
				it.Alerts.Last.Text = text
			case OpAlertResolved:
				it.Alerts.Resolving.Text = text
			default:
				it.Alerts.Text, it.Alerts.Last.Text = text, text
			}
		}
	}
	return it, true, err
}

func WithText() []string { return []string{OpCreated, OpTried, OpReworded, OpAsked, OpFinished} }

func TextsAt(events []ledger.Event) map[string]uint64 {
	at := map[string]uint64{}
	for _, e := range events {
		has := slices.Contains(WithText(), e.Operation)
		if e.Operation == OpAsked || e.Operation == OpFinished {
			with(e, func(v Result) { has = v.Wording != nil })
		}
		if has {
			at[e.Subject] = e.Sequence
		}
	}
	return at
}

func TextOf(e ledger.Event) (text string) {
	with(e, func(v struct {
		Text    string
		Wording *Wording
	}) {
		if text = v.Text; v.Wording != nil {
			text = v.Wording.Text
		}
	})
	return text
}

func (a Applied) kept(r Revision, repository, version, workflow string) Revision {
	if repository != "" || r.Base != "" || r.Change != "" || len(r.Paths)+len(r.Files) == 0 || a.set(version).ReadsPaths(workflow) || a.set(a.Current).ReadsPaths(workflow) {
		return r
	}
	return Revision{ID: r.ID}
}

func (a Applied) keptOf(it *Item, r Revision) Revision {
	return a.kept(r, it.Repository, it.Version, it.Workflow)
}

func (f *folder) unnames(it *Item) {
	keep := func(r *Revision) { *r = f.applied.keptOf(it, *r) }
	keep(&it.Revision)
	keep(&it.Last.Revision)
	for _, o := range []**Outcome{&it.Work, &it.Queued} {
		if *o != nil {
			own := **o
			keep(&own.Revision)
			*o = &own
		}
	}
	if it.Request != nil {
		own := *it.Request
		keep(&own.Revision)
		it.Request = &own
	}
	for k, r := range it.Results {
		keep(&r.Revision)
		it.Results[k] = r
	}
	for k, y := range it.Yes {
		keep(&y.Revision)
		it.Yes[k] = y
	}
	for k, o := range it.Open {
		keep(&o.Revision)
		it.Open[k] = o
	}
}

func (s *Set) ReadsPaths(workflow string) bool {
	flow := s.Workflows[workflow]
	gates := flow.gates()
	if flow.Look != nil {
		gates = append(gates, flow.Look.Gate)
	}
	names := func(texts ...string) bool {
		return slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, holeFiles) })
	}
	return slices.ContainsFunc(gates, func(name string) bool {
		g := s.Gates[name]
		return g.CarryPaths || len(g.When.Paths) != 0 || names(g.Question, g.Yes, g.No)
	}) ||
		slices.ContainsFunc(flow.Routes, func(r Route) bool { return len(r.When.Paths) != 0 }) ||
		slices.ContainsFunc(slices.Collect(maps.Values(flow.Steps)), func(s Step) bool { return len(s.When.Paths) != 0 || names(s.Question, s.Yes, s.No) })
}

func (f *folder) fails(err error) {
	if err != nil {
		f.fault = cmp.Or(f.fault, err)
	}
}

func (f *folder) fetches(versions ...string) {
	var ask []string
	for _, version := range versions {
		if _, ok := f.applied.Sets[version]; version != "" && (!ok || f.shades[version]) && !f.had[version] {
			f.had[version] = true
			ask = append(ask, version)
		}
	}
	if len(ask) == 0 {
		return
	}
	sets, err := f.live.Sets(ask)
	f.fails(err)
	for version, set := range sets {
		f.applied.Sets[version] = set
		delete(f.shades, version)
	}
}

func (f *folder) plans(name string) {
	if _, asked := f.live.plans[name]; asked {
		return
	}
	f.live.plans[name] = nil
	all, err := f.live.Schedules(name)
	f.fails(err)
	for name, text := range all {
		t := &Timetable{}
		f.fails(whole.ReadText(text, t, nil))
		if t.Runs == nil {
			t.Runs = map[string]*Runs{}
		}
		f.state.Schedules[name] = t
		if !f.live.reads {
			f.live.plans[name], err = whole.WriteText(*t, nil)
			f.fails(err)
		}
	}
}

func (f *folder) widens() {
	if f.live == nil || f.live.all || f.fault != nil {
		return
	}
	f.live.all = true
	rows, err := f.shelf.Rows()
	if err == nil {
		err = f.puts(rows)
	}
	if err == nil && f.live.ahead != nil {
		err = f.live.ahead()
	}
	if err == nil {
		err = f.beside()
	}
	f.fails(err)
	f.state.Ends = nil
	f.state.endsAgain()
}

func (f *folder) asking() {
	if f.live == nil || f.live.asked {
		return
	}
	f.live.asked = true
	rows, err := f.live.Asking()
	given, err := liveStock{f.live}.given(rows, err)
	if err == nil {
		err = f.puts(given)
	}
	f.fails(err)
	for id, it := range f.state.Items {
		if it.Call != nil {
			f.called[id] = f.item(id)
		}
	}
}

func (f *folder) nextOf(it *Item) []Action {
	d := deciding(f.applied, f.state, f.at)
	if f.live == nil {
		return d.item(it)
	}
	f.meets(it.refers()...)
	d.state, d.known.narrow = f.state, !f.live.all
	next := d.item(it)
	if !d.known.short {
		return next
	}
	f.widens()
	return deciding(f.applied, f.state, f.at).item(it)
}

func (v *live) elsewhere(id string) *whole.Elsewhere {
	return &whole.Elsewhere{Of: reflect.TypeFor[Revision](), Name: func(of any) (string, bool) {
		r := of.(Revision)
		if at := v.revision(id, r); at != nil {
			return strconv.FormatUint(at.Event, 10) + ":" + r.ID, true
		}
		return "", false
	}, Find: func(name string, into any) error {
		for _, r := range v.revisions[id] {
			if name == strconv.FormatUint(r.Event, 10)+":"+r.ID {
				*into.(*Revision) = r.Revision
				return nil
			}
		}
		_, of, _ := strings.Cut(name, ":")
		if v.narrow[id] {
			*into.(*Revision) = Revision{ID: of}
			return nil
		}
		return fmt.Errorf("the revision %s of %s is not held", name, id)
	}}
}

func (v *live) revision(id string, r Revision) *LiveRevision {
	i := slices.IndexFunc(v.revisions[id], func(o LiveRevision) bool {
		return o.ID == r.ID && o.Base == r.Base && o.Change == r.Change && slices.Equal(o.Paths, r.Paths)
	})
	if i < 0 || len(r.Paths) == 0 {
		return nil
	}
	return &v.revisions[id][i]
}

func (f *folder) keepsRevision(it *Item) {
	r := it.Revision
	if len(r.Paths) == 0 || f.live.revision(it.ID, r) != nil {
		return
	}
	r.Files = nil
	of := LiveRevision{it.ID, f.live.event, r}
	f.live.revisions[it.ID] = append(f.live.revisions[it.ID], of)
	f.live.fresh = append(f.live.fresh, of)
}

func (f *folder) livens(rows []ShelfRow) error {
	versions := []string{f.applied.Current}
	var fresh, open, unheard []string
	for _, row := range rows {
		if f.state.Items[row.ID] != nil {
			continue
		}
		of := *row.Live
		it := of.Item
		if err := f.live.holds(of); err != nil {
			return err
		}
		var also struct{ Placed bool }
		if strings.Contains(of.State, `"Placed"`) {
			if err := whole.ReadText(of.State, &also, nil); err != nil {
				return err
			}
		}
		if also.Placed {
			it.worked += f.live.worked
			it.crowd += f.live.crowd
			f.placed[it.ID] = it
			f.live.others--
		}
		f.state.Items[it.ID] = it
		fresh = append(fresh, it.ID)
		if !it.Ended {
			open = append(open, it.ID)
		}
		if it.unheard() {
			unheard = append(unheard, it.ID)
		}
		if it.Call != nil {
			f.called[it.ID] = it
		}
		if !it.settled() {
			versions = append(versions, it.versions()...)
			continue
		}
		f.small[it.ID] = true
		if _, ok := f.applied.Sets[it.Version]; !ok {
			f.applied.Sets[it.Version], f.shades[it.Version] = &Set{Source: of.Source, Workflows: map[string]Workflow{}}, true
		}
		if f.shades[it.Version] {
			var look *Look
			if len(of.Look) != 0 {
				if err := whole.ReadText(of.Look, &look, nil); err != nil {
					return err
				}
			}
			f.applied.Sets[it.Version].Workflows[it.Workflow] = Workflow{Look: look}
		}
	}
	s := &f.state
	s.Order, s.Live, s.Unheard = s.joined(s.Order, fresh), s.joined(s.Live, open), s.joined(s.Unheard, unheard)
	f.fetches(versions...)
	return f.fault
}

func (v *live) holds(of LiveItem) error {
	it := of.Item
	v.rows[it.ID], v.revisions[it.ID] = of, of.Revisions
	if delete(v.narrow, it.ID); of.Narrow {
		v.narrow[it.ID] = true
	}
	if err := whole.ReadText(of.State, it, v.elsewhere(it.ID)); err != nil {
		return fmt.Errorf("the row of %s cannot be read: %w", it.ID, err)
	}
	it.place = of.Place
	return nil
}

func (f *folder) wholes(ids ...string) {
	var ask []string
	for _, id := range ids {
		if id != "" && (f.live.narrow[id] || f.state.Items[id] == nil && !f.absent[id]) && !slices.Contains(ask, id) {
			f.absent[id] = f.state.Items[id] == nil
			ask = append(ask, id)
		}
	}
	if len(ask) == 0 {
		return
	}
	rows, err := f.live.Items(ask)
	for _, of := range rows {
		if !f.live.narrow[of.ID] {
			continue
		}
		f.fails(f.live.holds(of))
		*f.state.Items[of.ID] = *of.Item
	}
	given, err := liveStock{f.live}.given(rows, err)
	if err == nil {
		err = f.puts(given)
	}
	f.fails(err)
}

func (it *Item) versions() (all []string) {
	all = append(all, it.Version)
	for _, r := range it.Results {
		all = append(all, r.Version)
	}
	for _, yes := range it.Yes {
		all = append(all, yes.Version)
	}
	return all
}

func (f *folder) touches(it *Item) {
	if f.small[it.ID] {
		delete(f.small, it.ID)
		f.fetches(it.versions()...)
	}
	if f.live.reads {
		return
	}
	if _, touched := f.live.was[it.ID]; touched {
		return
	}
	if _, kept := f.live.rows[it.ID]; !kept {
		f.live.was[it.ID] = nil
		return
	}
	text, err := f.itemText(it)
	f.fails(err)
	f.live.was[it.ID], f.live.columns[it.ID], f.live.values[it.ID] = text, f.columns(it), it.values()
}

func (it *Item) values() string { return fmt.Sprintf("%q %q %q", it.Category, it.Tags, it.Repository) }

func (f *folder) columns(it *Item) string {
	return fmt.Sprintf("%q %q %q %q %q %q %q %q %t %d", it.Title, it.Category, it.Tags, it.Repository, it.Workflow, it.Version, it.Step, it.Task, it.Ended, f.live.rows[it.ID].Stopped)
}

func (it *Item) untold() Item {
	bare := *it
	bare.Text = ""
	bare.Messages, bare.Wishes, bare.Entries, bare.Attached = slices.Clone(it.Messages), slices.Clone(it.Wishes), slices.Clone(it.Entries), slices.Clone(it.Attached)
	bare.Talk.Lines, bare.Talk.Drafts = slices.Clone(it.Talk.Lines), slices.Clone(it.Talk.Drafts)
	for i := range bare.Messages {
		bare.Messages[i].Text, bare.Messages[i].Sent = "", ""
	}
	for i := range bare.Wishes {
		bare.Wishes[i].Text, bare.Wishes[i].Answer = "", ""
	}
	for i := range bare.Entries {
		bare.Entries[i].Text, bare.Entries[i].Answer = "", ""
	}
	for i := range bare.Attached {
		bare.Attached[i].Words = ""
	}
	for i := range bare.Talk.Lines {
		bare.Talk.Lines[i].Text = ""
	}
	for i := range bare.Talk.Drafts {
		bare.Talk.Drafts[i].Text = ""
	}
	if it.Alerts != nil {
		alerts := *it.Alerts
		alerts.Text, alerts.Last.Text, alerts.Resolving.Text = "", "", ""
		bare.Alerts = &alerts
	}
	return bare
}

func (f *folder) itemText(it *Item) ([]byte, error) {
	bare := it.untold()
	bare.ID, bare.Title, bare.Category, bare.Tags, bare.Repository, bare.Workflow, bare.Version = "", "", "", nil, "", "", ""
	bare.Step, bare.Ended, bare.Task, bare.place = "", false, "", 0
	_, placed := f.placed[it.ID]
	if placed {
		bare.worked -= f.live.worked
		bare.crowd -= f.live.crowd
	}
	text, err := whole.WriteText(bare, f.live.elsewhere(it.ID))
	if placed && err == nil {
		text = append([]byte(`{"Placed":true,`), text[1:]...)
	}
	return text, err
}

func revisionsIn(e ledger.Event) (all []Revision) {
	if e.Operation == OpRevised {
		with(e, func(v Revision) { all = []Revision{v} })
		return all
	}
	with(e, func(v struct {
		Revision json.RawMessage
		After    Revision
	}) {
		var own Revision
		if json.Unmarshal(v.Revision, &own) == nil {
			all = append(all, own)
		}
		all = append(all, v.After)
	})
	return all
}

func patchIn(e ledger.Event, id string) []FileChange {
	for _, r := range slices.Backward(revisionsIn(e)) {
		if r.ID == id && len(r.Files) != 0 {
			return r.Files
		}
	}
	return nil
}

func (f *folder) carried(it *Item, onlyCarried bool) map[string]*Revision {
	want, now := map[string]*Revision{}, it.Revision
	for k, yes := range it.Yes {
		gate, _, _ := strings.Cut(k, "#")
		if yes.Over || len(yes.Revision.Paths) == 0 || onlyCarried && (yes.Revision.ID == it.Revision.ID || !f.applied.set(yes.Version).Gates[gate].CarryPaths) {
			continue
		}
		want[k] = &yes.Revision
	}
	if len(want) != 0 {
		want[""] = &now
	}
	return want
}

func (f *folder) patched(it *Item, want map[string]*Revision) (ask []uint64) {
	for _, r := range want {
		if at := f.live.revision(it.ID, *r); at != nil && r.Files == nil {
			ask = append(ask, at.Event)
		}
	}
	return ask
}

func (f *folder) patches(it *Item, onlyCarried bool) {
	want := f.carried(it, onlyCarried)
	ask := f.patched(it, want)
	if len(ask) == 0 {
		return
	}
	events, err := f.live.Events(ask)
	f.fails(err)
	for _, r := range want {
		for _, e := range events {
			if at := f.live.revision(it.ID, *r); at != nil && at.Event == e.Sequence {
				r.Files = patchIn(e, r.ID)
			}
		}
	}
	it.Revision, it.Yes = *want[""], maps.Clone(it.Yes)
	for k, r := range want {
		if yes, is := it.Yes[k]; is {
			yes.Revision = *r
			it.Yes[k] = yes
		}
	}
}

type Live struct{ f *folder }

func ResumeLive(head LiveHead, rows LiveRows) (*Live, error) {
	f, err := liven(head, rows)
	if err != nil {
		return nil, err
	}
	if f.fetches(f.applied.Current); f.fault != nil {
		return nil, f.fault
	}
	f.live.rest, err = f.restText()
	return &Live{f}, err
}

func (l *Live) Again() { l.f.live.again = true }

func (l *Live) Broken() error { return l.f.fault }

func (l *Live) Expects(events ...ledger.Event) error {
	var ids, versions []string
	for _, e := range events {
		if about(e) {
			ids = append(ids, e.Subject)
		}
		switch e.Operation {
		case OpCreated, OpTried:
			with(e, func(v Created) {
				ids, versions = append(ids, v.From), append(versions, v.Version)
				if v.Takes != nil {
					ids = append(ids, v.Takes.Requests...)
				}
				for _, c := range v.Carries {
					ids = append(ids, c.Item)
				}
			})
		case OpStarted:
			with(e, func(v Action) { ids = append(ids, v.Passes...) })
		case OpFinished:
			with(e, func(v Result) {
				for _, a := range v.Along {
					ids = append(ids, a.Item)
				}
				if v.Stories != nil {
					ids = append(ids, v.Stories.Open...)
				}
			})
		}
	}
	l.f.meets(ids...)
	l.f.fetches(versions...)
	return l.f.fault
}

func about(e ledger.Event) bool {
	return !slices.ContainsFunc([]string{"trouble.", "question.", "schedule."}, func(of string) bool { return strings.HasPrefix(e.Operation, of) })
}

func SubjectOf(e ledger.Event) string {
	class, _, _ := strings.Cut(e.Operation, ".")
	return cmp.Or(e.Subject, class+".")
}

func (l *Live) About(e ledger.Event) (item string) {
	if e.Subject != "" && about(e) && l.f.state.Items[e.Subject] != nil {
		item = e.Subject
	}
	return item
}

func (l *Live) passed(e ledger.Event) bool {
	if l.f.live.again {
		return false
	}
	if id := l.About(e); id != "" {
		return l.f.live.rows[id].Stopped != 0
	}
	_, stopped := l.f.live.stops[SubjectOf(e)]
	return stopped
}

func (l *Live) Follow(e ledger.Event) error {
	f, v := l.f, l.f.live
	if v.event = e.Sequence; f.head.Sequence >= e.Sequence && !v.again {
		return fmt.Errorf("event %d is worked in already", e.Sequence)
	}
	if err := l.Expects(e); err != nil {
		return err
	}
	if l.passed(e) {
		f.head = e
		return nil
	}
	head := f.head
	var carried []Carried
	runs := false
	it := f.state.Items[e.Subject]
	if it != nil && strings.HasPrefix(e.Operation, "engine.") {
		carried, runs = it.Carries, it.Queue != "" && it.Trial == nil && !it.Ended
		if len(carried) != 0 {
			f.meets(it.refers()...)
		}
		f.item(it.ID)
		f.patches(it, false)
	}
	was := f.stood(e)
	if err := f.worksIn(e); err != nil || f.fault != nil {
		return cmp.Or(f.fault, err)
	}
	if about(e) {
		f.tells(e, was)
	}
	if v.again {
		f.head = head
	}
	if v.turns != nil && (v.again || v.turned) {
		if err := v.turns.follow(e, f.state.Troubles); err != nil {
			return err
		}
	}
	switch e.Operation {
	case OpApplied, OpTried:
		set, err := LiveSetIn(e)
		if err != nil {
			return err
		}
		if set.Version != "" {
			v.sets = append(v.sets, set)
		}
	}
	it = f.state.Items[e.Subject]
	if it == nil || !strings.HasPrefix(e.Operation, "engine.") && !strings.HasPrefix(e.Operation, "exception.") {
		return f.fault
	}
	f.keepsRevision(it)
	row := v.rows[it.ID]
	if row.Item = it; it.Worded == e.Sequence && e.Operation != OpDescribed {
		words := searched(it)
		row.Words, row.Text = &words, e.Sequence
	}
	if runs && it.Ended {
		row.Homes = f.homes(it, carried)
		row.Lands = len(row.Homes) != 0
	}
	v.rows[it.ID] = row
	return f.fault
}

func (t *Turns) follow(e ledger.Event, open []Trouble) (err error) {
	if !strings.HasPrefix(e.Operation, "trouble.") {
		return nil
	}
	if t.Of == nil {
		t.Of = map[uint64]uint64{}
	}
	if id, _ := strconv.ParseUint(e.Subject, 10, 64); e.Operation == OpTroubleChanged && t.Of[id] < e.Sequence {
		err = with(e, func(v troubleEvent) {
			if v.Was != "" && v.Was != v.Kind {
				t.Of[id] = e.Sequence
			}
		})
	}
	t.drops(open)
	return err
}

func (t *Turns) drops(open []Trouble) {
	maps.DeleteFunc(t.Of, func(id, _ uint64) bool {
		return !slices.ContainsFunc(open, func(o Trouble) bool { return o.ID == id })
	})
}

func (h LiveHead) Turned(changed []ledger.Event, to uint64) (*Turns, error) {
	var of struct{ Troubles []Trouble }
	if len(h.State) != 0 {
		if err := whole.ReadText(h.State, &of, nil); err != nil {
			return nil, err
		}
	}
	t := &Turns{maps.Clone(h.Turns.Of), to}
	for _, e := range changed {
		if err := t.follow(e, of.Troubles); err != nil {
			return nil, err
		}
	}
	t.drops(of.Troubles)
	return t, nil
}

func (f *folder) homes(it *Item, carries []Carried) (homes []string) {
	if it.Repository != "" {
		return []string{it.Repository}
	}
	var ids []string
	for _, c := range carries {
		ids = append(ids, c.Item)
	}
	f.meets(ids...)
	for _, id := range ids {
		if story := f.state.Items[id]; story != nil && !slices.Contains(homes, story.Repository) {
			homes = append(homes, story.Repository)
		}
	}
	return homes
}

func LiveSetIn(e ledger.Event) (of LiveSet, err error) {
	set, version, err := SetIn(e)
	if err != nil || set == nil {
		return of, err
	}
	looks := map[string]*Look{}
	for name, flow := range set.Workflows {
		if flow.Look != nil {
			looks[name] = flow.Look
		}
	}
	of = LiveSet{Version: version, Event: e.Sequence, Source: set.Source}
	of.Looks, err = whole.WriteText(looks, nil)
	return of, err
}

func (l *Live) Stops(e ledger.Event, why string) error {
	if err := l.Expects(e); err != nil {
		return err
	}
	l.Mends(e.Subject, e.Sequence, why)
	if l.About(e) == "" {
		if l.f.live.stops == nil {
			l.f.live.stops = map[string]LiveStop{}
		}
		l.f.live.stops[SubjectOf(e)] = LiveStop{e.Sequence, why}
	}
	if !l.f.live.again {
		l.f.head = e
	}
	return l.f.fault
}

func (l *Live) Stopped() (stops map[string]LiveStop) { return maps.Clone(l.f.live.stops) }

func (l *Live) Mends(subject string, event uint64, why string) {
	if it := l.f.item(subject); it != nil {
		row := l.f.live.rows[subject]
		row.Item, row.Stopped, row.Fault = it, event, why
		l.f.live.rows[subject] = row
	}
	delete(l.f.live.stops, subject)
}

func (l *Live) Changes() (c LiveChange, err error) {
	f, v := l.f, l.f.live
	c.LiveHead = LiveHead{Sequence: f.head.Sequence, Hash: f.head.Hash, At: f.at, Version: f.applied.Current, Places: f.places, Placed: len(f.placed) + v.others, Worked: v.worked, Crowd: v.crowd}
	for _, s := range v.stops {
		if c.Stopped == 0 || s.Event < c.Stopped {
			c.Stopped, c.Fault = s.Event, s.Fault
		}
	}
	if v.turns != nil && (v.again || v.turned) {
		c.Turns = &Turns{v.turns.Of, v.turns.To}
		if !v.again {
			c.Turns.To = f.head.Sequence
		}
	}
	text, err := f.restText()
	if err != nil {
		return c, err
	}
	if c.State, _, err = changed(v.rest, text); err != nil {
		return c, err
	}
	for _, id := range v.judges {
		if err := f.breaches(id, v.tales[id]); err != nil {
			return c, err
		}
	}
	for id := range v.was {
		now, err := f.liveRow(f.state.Items[id])
		if err != nil {
			return c, err
		}
		patch, some, err := changed(v.was[id], []byte(now.State))
		if err != nil {
			return c, err
		}
		now.State = string(patch)
		if t := f.tale(id); t != nil {
			text, err := t.Text()
			if err != nil {
				return c, err
			}
			now.Tale = string(text)
		}
		now.Moves = v.was[id] == nil || now.Tale != v.rows[id].Tale || f.columns(now.Item) != v.columns[id]
		now.Values = v.was[id] == nil || now.values() != v.values[id]
		if some || now.Moves || v.again && now.Stopped != 0 {
			c.Items = append(c.Items, now)
		}
	}
	slices.SortFunc(c.Items, func(a, b LiveItem) int { return cmp.Compare(a.Place, b.Place) })
	c.Revisions, c.Sets, c.Schedules = v.fresh, v.sets, map[string]json.RawMessage{}
	for name, t := range f.state.Schedules {
		if text, err = whole.WriteText(*t, nil); err != nil {
			return c, err
		}
		patch, some, err := changed(v.plans[name], text)
		if err != nil {
			return c, err
		}
		if some || v.plans[name] == nil {
			c.Schedules[name] = patch
		}
	}
	return c, f.fault
}

func (f *folder) liveRow(it *Item) (now LiveItem, err error) {
	row := f.live.rows[it.ID]
	now = LiveItem{Item: it, Place: it.place, Open: it.stillOpen(), Asks: it.Call != nil, Closed: it.end.seq, Text: row.Text, Lands: row.Lands, Homes: row.Homes, Words: row.Words, Stopped: row.Stopped, Fault: row.Fault}
	if !it.IsTask() || !row.Lands {
		if now.Homes = f.homes(it, it.Carries); len(now.Homes) == 0 {
			now.Homes = []string{""}
		}
	}
	if !it.IsTask() {
		now.Lands = false
		for _, step := range f.applied.set(it.Version).Workflows[it.Workflow].Steps {
			now.Lands = now.Lands || step.Queue != ""
		}
	}
	if at := f.live.revision(it.ID, it.Revision); at != nil {
		now.Revised = at.Event
	}
	state, err := f.itemText(it)
	now.State = string(state)
	return now, err
}

func changed(was, now []byte) (patch json.RawMessage, some bool, err error) {
	all, err := whole.Changes(was, now)
	if err != nil {
		return nil, false, err
	}
	patch, err = json.Marshal(all)
	return patch, len(all) != 0, err
}

func SetIn(e ledger.Event) (set *Set, version string, err error) {
	of := newFolder().applied
	err = with(e, func(v triedEvent) {
		of.add(v.Version, v.Set, v.Head)
		set, version = of.Sets[v.Version], v.Version
	})
	return set, version, err
}

func (b *Book) Lives(ids []string, events map[string][]ledger.Event) (rows []LiveItem, all []LiveRevision, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := *b.f
	v := &live{rows: map[string]LiveItem{}, revisions: map[string][]LiveRevision{}}
	f.live = v
	for _, id := range ids {
		it := f.state.Items[id]
		for _, e := range events[id] {
			v.event = e.Sequence
			for _, r := range revisionsIn(e) {
				of := *it
				of.Revision = r
				f.keepsRevision(&of)
			}
		}
		row, err := f.liveRow(it)
		if err != nil {
			return nil, nil, err
		}
		words := searched(it)
		row.Text, row.Words = it.Worded, &words
		rows = append(rows, row)
	}
	return rows, v.fresh, b.f.fault
}

func (b *Book) LiveHead() (head LiveHead, schedules map[string]json.RawMessage, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := *b.f
	f.live = &live{}
	head = LiveHead{Sequence: f.head.Sequence, Hash: f.head.Hash, At: f.at, Version: f.applied.Current, Places: f.places, Placed: len(f.placed)}
	if head.State, err = f.restText(); err != nil {
		return head, nil, err
	}
	schedules = map[string]json.RawMessage{}
	for name, t := range f.state.Schedules {
		if schedules[name], err = whole.WriteText(*t, nil); err != nil {
			return head, nil, err
		}
	}
	return head, schedules, b.f.fault
}

func searched(it *Item) string { return strings.ToLower(it.ID + "\n" + it.Title + "\n" + it.Text) }
