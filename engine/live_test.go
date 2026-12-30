package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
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
}

func (s *liveTables) puts(c LiveChange) error {
	state, err := patched(s.head.State, c.State)
	if err != nil {
		return err
	}
	s.head, s.head.State = c.LiveHead, state
	for _, it := range c.Items {
		was := s.items[it.ID]
		if it.State, err = patched(was.State, it.State); err != nil {
			return err
		}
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

func (s *liveTables) Open() ([]LiveItem, error) {
	return s.which(func(it LiveItem) bool { return it.Open })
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
	return s.which(func(it LiveItem) bool { return it.Ended && (it.ID == last || !it.Entered.Before(since)) })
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

func livesFrom(events []ledger.Event, filled, batch int) (*liveTables, error) {
	s := &liveTables{events: events, items: map[string]LiveItem{}, revisions: map[string][]LiveRevision{}, schedules: map[string]json.RawMessage{}, sets: map[string]LiveSet{}}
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
	b, err := OpenLive(&memory{events: events}, s.head, s, func() time.Time { return now })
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
	for _, what := range []string{"live", "unheard", "due", "views", "next", "holding", "intake", "waiting", "stuck", "current", "set", "line", "limits", "finished", "moved", "timetables", "troubles", "orchestrating", "asks", "schedules", "failures"} {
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
	for _, id := range b.f.state.Order {
		same("row "+id, seen["rows"].(map[string]any)[id], want["rows"].(map[string]any)[id])
	}
}
