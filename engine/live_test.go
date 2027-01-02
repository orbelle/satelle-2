package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

type liveTables struct {
	events    []ledger.Event
	head      LiveHead
	items     map[string]LiveItem
	revisions map[string][]LiveRevision
	schedules map[string]json.RawMessage
	sets      map[string]LiveSet
	whole     bool
	ahead     LiveAhead
}

func (s *liveTables) puts(c LiveChange) error {
	state, err := patched(s.head.State, c.State)
	if err != nil {
		return err
	}
	s.head, s.head.State = c.LiveHead, state
	for _, it := range c.Items {
		was := s.items[it.ID]
		state, err := patched(json.RawMessage(was.State), json.RawMessage(it.State))
		if err != nil {
			return err
		}
		it.State = string(state)
		if it.Words == nil {
			it.Words = was.Words
		}
		columns := &Item{ID: it.ID, Title: it.Title, Category: it.Category, Tags: it.Tags, Repository: it.Repository, Workflow: it.Workflow, Version: it.Version,
			Step: it.Step, Entered: it.Entered, First: it.First, Ended: it.Ended, Task: it.Task}
		it.Item = columns
		s.items[it.ID] = it
	}
	for _, r := range c.Revisions {
		if len(r.Files) != 0 {
			return fmt.Errorf("the patch of %s is kept twice", r.ID)
		}
		s.revisions[r.Item] = append(s.revisions[r.Item], r)
	}
	for name, patch := range c.Schedules {
		if s.schedules[name], err = patched(s.schedules[name], patch); err != nil {
			return err
		}
	}
	for _, set := range c.Sets {
		s.sets[set.Version] = set
	}
	return nil
}

func patched(was, patch json.RawMessage) (json.RawMessage, error) {
	now, by := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(was) != 0 {
		if err := json.Unmarshal(was, &now); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(patch, &by); err != nil {
		return nil, err
	}
	maps.Copy(now, by)
	return json.Marshal(now)
}

func (s *liveTables) which(want func(LiveItem) bool) (rows []LiveItem, err error) {
	for id, it := range s.items {
		if want(it) {
			own := *it.Item
			own.Tags = slices.Clone(own.Tags)
			it.Item, it.Revisions = &own, slices.Clone(s.revisions[id])
			it.Source = s.sets[it.Version].Source
			var looks map[string]json.RawMessage
			if text := s.sets[it.Version].Looks; len(text) != 0 {
				if err := json.Unmarshal(text, &looks); err != nil {
					return nil, err
				}
			}
			it.Look = looks[it.Workflow]
			rows = append(rows, it)
		}
	}
	slices.SortFunc(rows, func(a, b LiveItem) int { return a.Place - b.Place })
	return rows, nil
}

func (s *liveTables) Items(ids []string) ([]LiveItem, error) {
	return s.which(func(it LiveItem) bool { return slices.Contains(ids, it.ID) })
}

func (s *liveTables) Ahead(ask LiveAhead) error {
	s.ahead = ask
	return nil
}

func narrowed(rows []LiveItem, err error) ([]LiveItem, error) {
	for i, it := range rows {
		if !it.Ended || it.Open || it.Asks {
			continue
		}
		state := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(it.State), &state); err != nil {
			return nil, err
		}
		maps.DeleteFunc(state, func(name string, _ json.RawMessage) bool { return !slices.Contains(LiveNarrow, name) })
		var given []GivenAnswer
		json.Unmarshal(state["Given"], &given)
		if given != nil {
			for n, g := range given {
				given[n] = GivenAnswer{Event: g.Event}
			}
			state["Given"], _ = json.Marshal(given)
		}
		text, err := json.Marshal(state)
		if err != nil {
			return nil, err
		}
		rows[i].State = string(text)
		rows[i].Narrow, rows[i].Revisions = true, nil
	}
	return rows, err
}

func (s *liveTables) Small(ids []string) ([]LiveItem, error) {
	if s.whole {
		return s.Items(ids)
	}
	rows, err := narrowed(s.Items(ids))
	for i, it := range rows {
		if it.Narrow && slices.Contains(s.ahead.Named, it.ID) && slices.Contains(s.ahead.Met, it.Step) {
			rows[i].State = "{}"
		}
	}
	return rows, err
}

func (s *liveTables) Open() ([]LiveItem, error) {
	rows, err := s.which(func(it LiveItem) bool { return it.Open })
	for i, it := range rows {
		if s.whole || !s.pathless(it.Item) {
			continue
		}
		rows[i].Revisions = slices.Clone(it.Revisions)
		for n, r := range it.Revisions {
			if len(r.Paths) != 0 {
				rows[i].Revisions[n].Paths = []string{""}
			}
		}
	}
	return rows, err
}

func (s *liveTables) pathless(it *Item) bool {
	sets, err := s.Sets([]string{it.Version, s.head.Version})
	return err == nil && !sets[it.Version].ReadsPaths(it.Workflow) && !sets[s.head.Version].ReadsPaths(it.Workflow)
}

func (s *liveTables) Asking() ([]LiveItem, error) {
	return s.which(func(it LiveItem) bool { return it.Asks })
}

func (s *liveTables) Ended(since time.Time) ([]LiveItem, error) {
	last, at := "", uint64(0)
	for id, it := range s.items {
		if it.Ended && it.Closed >= at {
			last, at = id, it.Closed
		}
	}
	rows, err := s.which(func(it LiveItem) bool { return it.Ended && (it.ID == last || !it.Entered.Before(since)) })
	if s.whole {
		return rows, err
	}
	return narrowed(rows, err)
}

func (s *liveTables) Sets(versions []string) (map[string]*Set, error) {
	sets := map[string]*Set{}
	for _, version := range versions {
		at, is := s.sets[version]
		if !is {
			continue
		}
		set, _, err := SetIn(s.events[at.Event-1])
		if err != nil {
			return nil, err
		}
		sets[version] = set
	}
	return sets, nil
}

func (s *liveTables) Schedules(name string) (map[string]json.RawMessage, error) {
	if name == "" {
		return maps.Clone(s.schedules), nil
	}
	if t, is := s.schedules[name]; is {
		return map[string]json.RawMessage{name: t}, nil
	}
	return nil, nil
}

func (s *liveTables) Events(sequences []uint64) (events []ledger.Event, err error) {
	for _, at := range sequences {
		events = append(events, s.events[at-1])
	}
	return events, nil
}

func (s *liveTables) Told(ids []string) (all []ledger.Event, err error) {
	for _, e := range s.events {
		if slices.Contains(ids, e.Subject) {
			all = append(all, e)
		}
	}
	return all, nil
}

func (s *liveTables) Carriers(ids []string, spans []Span) ([]ledger.Event, error) {
	for id, it := range s.items {
		if it.Closed != 0 && !slices.Contains(ids, id) && slices.ContainsFunc(spans, func(of Span) bool { return of.From < it.Closed && it.Closed < of.To }) {
			ids = append(ids, id)
		}
	}
	return s.Told(ids)
}

func (s *liveTables) tellsAlike(t *testing.T, batch int) {
	t.Helper()
	staff, about := s.told()
	for id, it := range s.items {
		alone, err := TaleOf(s.head, s, id, about[id], func() ([]Crew, error) { return Crews(staff) })
		if err != nil {
			t.Errorf("the history of %s from its own events: %v", id, err)
			continue
		}
		text, err := alone.Text()
		if err != nil {
			t.Fatal(err)
		}
		if it.Tale != string(text) {
			t.Errorf("the history of %s written %d events at a time breaks the rules with %+v and from its own events with %+v, and is\n%s\nand\n%s", id, batch, broken(it.Tale), alone.Breaches, it.Tale, text)
		}
	}
}

func (s *liveTables) told() (staff []ledger.Event, about map[string][]ledger.Event) {
	about = map[string][]ledger.Event{}
	for _, e := range s.events {
		if e.Operation == OpApplied || strings.HasPrefix(e.Operation, "member.") {
			staff = append(staff, e)
		}
		if s.items[e.Subject].Item != nil {
			about[e.Subject] = append(about[e.Subject], e)
		}
		if takes := TakenBy(e); takes != nil {
			for _, id := range takes.Requests {
				about[id] = append(about[id], e)
			}
		}
	}
	return staff, about
}

func broken(tale string) []Breach {
	t, err := ReadTale([]byte(tale))
	if err != nil {
		return []Breach{{Missing: err.Error()}}
	}
	return t.Breaches
}

func livesFrom(events []ledger.Event, filled, batch int) (*liveTables, error) {
	s := &liveTables{whole: true, events: events, head: LiveHead{Turns: &Turns{}}, items: map[string]LiveItem{}, revisions: map[string][]LiveRevision{}, schedules: map[string]json.RawMessage{}, sets: map[string]LiveSet{}}
	if filled != 0 {
		if err := s.fills(filled); err != nil {
			return nil, err
		}
	}
	for some := range slices.Chunk(events[filled:], batch) {
		l, err := ResumeLive(s.head, s)
		if err != nil {
			return nil, err
		}
		for _, e := range some {
			if err := l.Follow(e); err != nil {
				return nil, fmt.Errorf("event %d (%s): %w", e.Sequence, e.Operation, err)
			}
		}
		c, err := l.Changes()
		if err != nil {
			return nil, err
		}
		if err := s.puts(c); err != nil {
			return nil, err
		}
	}
	s.whole = false
	return s, nil
}

func (s *liveTables) fills(cut int) error {
	b, err := Open(&memory{events: s.events[:cut]}, "host", time.Now)
	if err != nil {
		return err
	}
	var c LiveChange
	about := map[string][]ledger.Event{}
	for _, e := range s.events[:cut] {
		about[e.Subject] = append(about[e.Subject], e)
		if takes := TakenBy(e); takes != nil {
			for _, id := range takes.Requests {
				about[id] = append(about[id], e)
			}
		}
		if e.Operation == OpApplied || e.Operation == OpTried {
			set, err := LiveSetIn(e)
			if err != nil {
				return err
			}
			c.Sets = append(c.Sets, set)
		}
	}
	if c.LiveHead, c.Schedules, err = b.LiveHead(); err == nil {
		c.Items, c.Revisions, err = b.Lives(b.f.state.Order, about)
	}
	if err != nil {
		return err
	}
	for i, it := range c.Items {
		if it.IsTask() && it.Ended {
			c.Items[i].Homes, c.Items[i].Lands = []string{""}, true
		}
	}
	return s.puts(c)
}

func livesLike(t *testing.T, events []ledger.Event, all *Book, want map[string]any, now time.Time, filled, batch int) {
	t.Helper()
	s, err := livesFrom(events, filled, batch)
	if err != nil {
		t.Errorf("live rows filled at event %d and written %d events at a time: %v", filled, batch, err)
		return
	}
	if filled == 0 {
		s.tellsAlike(t, batch)
	}
	b, err := OpenLive(&memory{events: events}, s.head, s, func() time.Time { return now }, func(Applied, State) []uint64 { return nil })
	if err != nil {
		t.Errorf("the live rows cannot be opened: %v", err)
		return
	}
	due, err := b.Due()
	if err != nil {
		t.Error(err)
		return
	}
	seen := seenIn(b.f.applied, b.f.state, due, now)
	same := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			x, _ := whole.WriteText(struct{ V any }{got}, nil)
			y, _ := whole.WriteText(struct{ V any }{want}, nil)
			if len(x) == 0 {
				x, _ = json.Marshal(got)
				y, _ = json.Marshal(want)
			}
			from := 0
			for from < min(len(x), len(y)) && x[from] == y[from] {
				from++
			}
			from = max(0, from-200)
			t.Errorf("%s by live rows filled at event %d and written %d events at a time is\n%.600s\nand by the whole ledger\n%.600s", what, filled, batch, x[from:], y[from:])
		}
	}
	pathless := func(of any) []Action {
		actions := slices.Clone(of.([]Action))
		for i, a := range actions {
			if it := b.f.state.Items[a.Item]; it != nil && s.pathless(it) {
				actions[i].Revision.Paths = nil
				if a.Request != nil {
					asked := *a.Request
					asked.Revision.Paths = nil
					actions[i].Request = &asked
				}
			}
		}
		return actions
	}
	same("due", pathless(seen["due"]), pathless(want["due"]))
	for _, what := range []string{"live", "unheard", "views", "next", "progress", "holding", "intake", "waiting", "stuck", "current", "set", "line", "limits", "finished", "moved", "timetables", "troubles", "orchestrating", "asks", "exceptions", "pool", "roll", "schedules", "failures", "ended settings"} {
		same(what, seen[what], want[what])
	}
	same("the strays that nobody ruled on", append([]Stray{}, unsaid(b.f.state)...), append([]Stray{}, unsaid(all.f.state)...))
	same("the members", b.f.applied.Members, all.f.applied.Members)
	same("the running settings", b.f.applied.Running, all.f.applied.Running)
	same("what brought the applied commit", b.f.applied.Brought[b.f.applied.Current], all.f.applied.Brought[all.f.applied.Current])
	for _, id := range all.f.state.Order {
		few, err := OpenStories(s.head, s, []string{id})
		if err != nil {
			t.Error(err)
			return
		}
		numbers := few.TextsOf(id)
		var its []ledger.Event
		for _, e := range events {
			if e.Subject == id && (slices.Contains(numbers, e.Sequence) || slices.Contains(WithWords(), e.Operation)) {
				its = append(its, e)
			}
		}
		it, _, err := few.WholeItem(id, its)
		if err != nil {
			t.Errorf("%s cannot be told whole: %v", id, err)
			return
		}
		got, err := WriteItem(it)
		want, fault := WriteItem(*all.f.state.Items[id])
		if err != nil || fault != nil {
			t.Error(err, fault)
			return
		}
		same("the whole state of "+id, string(got), string(want))
	}
	untold := func(of any) []Unanswered {
		wishes := slices.Clone(of.([]Unanswered))
		for i := range wishes {
			wishes[i].Text = ""
		}
		return wishes
	}
	same("wishes", untold(seen["wishes"]), untold(want["wishes"]))
	bare := func(it *Item) string {
		text, err := whole.WriteText(it.untold(), &whole.Elsewhere{Of: reflect.TypeFor[Revision](), Name: func(of any) (string, bool) {
			r := of.(Revision)
			if s.pathless(it) && !it.Ended {
				r.Paths = []string{fmt.Sprint(len(r.Paths) != 0)}
			}
			return fmt.Sprint(r.ID, r.Base, r.Change, r.Paths), true
		}})
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	for _, id := range all.f.state.Order {
		if it := all.f.state.Items[id]; it.stillOpen() && b.f.state.Items[id] == nil {
			t.Errorf("%s is open and is not among the live rows", id)
		} else if !b.f.small[id] && b.f.state.Items[id] != nil {
			same("item "+id, bare(b.f.state.Items[id]), bare(it))
		}
	}
	var kept []string
	for id := range b.f.live.narrow {
		kept = append(kept, id)
	}
	for _, id := range b.f.state.Order {
		if b.f.live.narrow[id] && slices.Contains(s.ahead.Named, id) && slices.Contains(s.ahead.Met, b.f.state.Items[id].Step) {
			got, of := *b.f.state.Items[id], all.f.state.Items[id]
			same("row "+id+", of which only the columns are read", []any{got.Title, got.Step, got.Workflow, got.Version, got.Ended, got.Tags, got.Repository}, []any{of.Title, of.Step, of.Workflow, of.Version, of.Ended, of.Tags, of.Repository})
			continue
		}
		same("row "+id, seen["rows"].(map[string]any)[id], want["rows"].(map[string]any)[id])
	}
	if err := b.Meets(true, kept...); err != nil || len(b.f.live.narrow) != 0 {
		t.Errorf("%d of %d rows that were read in part stay so: %v", len(b.f.live.narrow), len(kept), err)
	}
	for _, id := range kept {
		same("item "+id+", read whole", bare(b.f.state.Items[id]), bare(all.f.state.Items[id]))
	}
	if filled != 0 {
		return
	}
	_, about := s.told()
	for id, it := range b.f.state.Items {
		if b.f.small[id] {
			continue
		}
		if err := b.Restores(id, about[id]); err != nil {
			t.Errorf("the texts of %s from its own events: %v", id, err)
		}
		texts := func(it *Item) any {
			return []any{it.Text, it.Messages, it.Wishes, it.Entries, it.Attached, it.Talk.Lines, it.Talk.Drafts, it.Alerts, it.Revision.Files}
		}
		same("what "+id+" says", texts(it), texts(all.f.state.Items[id]))
	}
}

func TestALimitThatBecameABlockerKeepsTheEventOfItsChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	keeps := func(when string, want map[uint64]uint64) {
		t.Helper()
		events, err := w.store.Read(0)
		w.must(err)
		last := uint64(len(events))
		for _, batch := range []int{1, 3, len(events)} {
			s, err := livesFrom(events, 0, batch)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.head.Turns; got == nil || got.To != last || !maps.Equal(got.Of, want) {
				t.Errorf("%s, with %d events at a time, the live rows say at event %d that the kinds changed at %+v and not at %v", when, batch, last, got, want)
			}
			for cut := range len(events) {
				before, err := livesFrom(events[:cut], 0, len(events))
				if err != nil {
					t.Fatal(err)
				}
				var changed []ledger.Event
				for _, e := range events[cut:] {
					if e.Operation == OpTroubleChanged {
						changed = append(changed, e)
					}
				}
				late := s.head
				late.Turns = before.head.Turns
				if got, err := late.Turned(changed, last); err != nil || got.To != last || !maps.Equal(got.Of, want) {
					t.Errorf("%s, brought forward from event %d, the kinds changed at %+v and not at %v: %v", when, cut, got, want, err)
				}
			}
		}
	}
	now := func() uint64 { return w.book.f.head.Sequence }

	found := w.finds(quillLacks(KindLimit))[0].ID
	other := quillLacks(KindLimit)
	other.Title = "quill: gone"
	w.finds(other)
	keeps("while a limit is a limit", nil)
	w.finds(quillLacks(KindBlocker, "sto_1"))
	became := now()
	keeps("once it is a blocker", map[uint64]uint64{found: became})
	w.finds(quillLacks(KindBlocker, "sto_1", "sto_2"))
	keeps("while it is a blocker of more", map[uint64]uint64{found: became})
	w.finds(quillLacks(KindLimit))
	became = now()
	keeps("once it is a limit again", map[uint64]uint64{found: became})

	raised := w.raisesAs(orchestrator, limitOn("sto_1"), 0)
	w.raisesAs(orchestrator, blockerOn("sto_2"), raised)
	joined := now()
	keeps("once a blocker joined what was raised by hand", map[uint64]uint64{found: became, raised: joined})
	w.must(w.book.Resolve(raised, "a faster disk", time.Time{}, orchestrator))
	keeps("once what was raised by hand is resolved", map[uint64]uint64{found: became})
	w.finds()
	keeps("once nothing is open", nil)
}
