package factory_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func record(t *testing.T, f *factory.Factory, id string) factory.DependencyBlock {
	t.Helper()
	b, err := f.RecordDependencies(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func item(t *testing.T, f *factory.Factory, id string) *factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

func closeStory(t *testing.T, f *factory.Factory, id string) {
	t.Helper()
	if err := f.Park("bob", id, "closing"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", id, strings.Repeat("a", 40), "landed"); err != nil {
		t.Fatal(err)
	}
}

func TestAC1StoryWaitsAtStartForOpenDependency(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "docs/stories/dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "docs/stories/main.md", "main", "## Depends on\ndep.md"))
	it := item(t, f, main)
	s, _ := f.Snapshot()
	if !s.AtDependencyStart(it) || it.Station != "backlog" {
		t.Fatalf("main is not at its start station: %q", it.Station)
	}
	b := record(t, f, main)
	if !b.Wrote || !slices.Equal(b.WaitsFor, []string{dep}) || b.Cancelled != "" {
		t.Fatalf("block: %+v", b)
	}
	it = item(t, f, main)
	if it.Station != "backlog" || it.Hold != nil || it.CheckWait == nil || !strings.Contains(it.CheckWait.Reason(), dep) ||
		!slices.Equal(it.CheckWait.WaitsFor, []string{dep}) {
		t.Fatalf("main: station %q hold %+v wait %+v", it.Station, it.Hold, it.CheckWait)
	}
	if again := record(t, f, main); again.Wrote {
		t.Fatalf("the same wait was recorded twice: %+v", again)
	}
}

func TestAC1DependencyNamedOnALineAndById(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "docs/stories/dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "main.md", "main", "## Description\nAs an owner.\n\nDepends on: "+dep+"."))
	s, _ := f.Snapshot()
	if got := s.Dependencies(main); !slices.Equal(got, []string{dep}) {
		t.Fatalf("dependencies: %v", got)
	}
	if got := s.Dependencies(dep); len(got) != 0 {
		t.Fatalf("dep names nothing, got %v", got)
	}
}

func TestAC2StoryIsPlacedOnceDependencyIsDone(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	record(t, f, main)
	closeStory(t, f, dep)
	s, _ := f.Snapshot()
	if s.DependencyBlockOf(main).Blocked() {
		t.Fatalf("still blocked: %+v", s.DependencyBlockOf(main))
	}
	b := record(t, f, main)
	it := item(t, f, main)
	if !b.Wrote || b.Blocked() || it.CheckWait != nil || it.Hold != nil || it.Station != "backlog" {
		t.Fatalf("block %+v, wait %+v, hold %+v", b, it.CheckWait, it.Hold)
	}
}

func TestAC3CancelledDependencyHoldsWithEvidence(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	record(t, f, main)
	if err := f.CancelStory("bob", dep, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	b := record(t, f, main)
	it := item(t, f, main)
	if !b.Wrote || b.Cancelled != dep || it.Hold == nil || it.Hold.Obligation != factory.DependencyCancelled || it.CheckWait != nil {
		t.Fatalf("block %+v, hold %+v", b, it.Hold)
	}
	var ev struct{ Cause, Cancelled, Why string }
	if err := json.Unmarshal([]byte(it.Hold.Evidence), &ev); err != nil || ev.Cancelled != dep || !strings.Contains(ev.Why, dep) {
		t.Fatalf("evidence %q: %v", it.Hold.Evidence, err)
	}
	if !strings.Contains(it.Hold.Recovery, dep) || !strings.Contains(it.Hold.Recovery, "--superseded-by") {
		t.Fatalf("recovery: %q", it.Hold.Recovery)
	}
}

func TestAC4SupersededDependencyWaitsForSuperseder(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	next := raise(t, f, "bob", flowStory(t, "next.md", "next", ""))
	if err := f.CancelStory("bob", dep, "replaced", next); err != nil {
		t.Fatal(err)
	}
	b := record(t, f, main)
	if !slices.Equal(b.WaitsFor, []string{next}) || b.Cancelled != "" || item(t, f, main).Hold != nil {
		t.Fatalf("block: %+v", b)
	}
	closeStory(t, f, next)
	if b := record(t, f, main); b.Blocked() {
		t.Fatalf("still blocked once the superseder is done: %+v", b)
	}
}

func TestAC4OpenStorySupersededAtRaisingWaitsForSuperseder(t *testing.T) {
	f := flowFactory(t, nil)
	dep := raise(t, f, "bob", flowStory(t, "dep.md", "dep", ""))
	main := raise(t, f, "bob", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	st := flowStory(t, "next.md", "next", "")
	st.Superseding = dep
	next := raise(t, f, "bob", st)
	if b := record(t, f, main); !slices.Equal(b.WaitsFor, []string{next}) {
		t.Fatalf("block: %+v", b)
	}
}

func TestAC5StoryNewRefusesDependencyCycle(t *testing.T) {
	f := flowFactory(t, nil)
	first := raise(t, f, "bob", flowStory(t, "docs/stories/a.md", "a", "## Depends on\nb.md"))
	_, err := f.NewStory("bob", flowStory(t, "docs/stories/b.md", "b", "## Depends on\na.md"))
	if err == nil || !strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), "docs/stories/b.md") {
		t.Fatalf("want the cycle refused naming %s, got %v", first, err)
	}
	s, _ := f.Snapshot()
	if s.UnstartedStories() != 1 || len(s.DependencyCycles()) != 0 {
		t.Fatalf("open %d, cycles %v", s.UnstartedStories(), s.DependencyCycles())
	}
}

func TestAC5StoryNewRefusesLongerCycle(t *testing.T) {
	f := flowFactory(t, nil)
	raise(t, f, "bob", flowStory(t, "a.md", "a", "## Depends on\nc.md"))
	raise(t, f, "bob", flowStory(t, "b.md", "b", "## Depends on\na.md"))
	if _, err := f.NewStory("bob", flowStory(t, "c.md", "c", "## Depends on\nb.md")); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("want a cycle refused, got %v", err)
	}
	if _, err := f.NewStory("bob", flowStory(t, "d.md", "d", "## Depends on\nb.md")); err != nil {
		t.Fatalf("a chain without a cycle was refused: %v", err)
	}
}

func TestAC5StoryReviseRefusesDependencyCycle(t *testing.T) {
	f := flowFactory(t, nil)
	raise(t, f, "bob", flowStory(t, "a.md", "a", "## Depends on\nb.md"))
	r, err := f.NewStory("coder", flowStory(t, "b.md", "b", "## Description\nb"))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Item.AwaitsConfirmation() {
		t.Fatalf("b is placed at %q, not in the inbox", r.Item.Station)
	}
	revised := flowStory(t, "b.md", "b", "## Description\nb\n\n## Depends on\na.md")
	revised.ID = r.ID
	if _, err := f.ReviseStory("bob", revised, "names its dependency"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("want the cycle refused, got %v", err)
	}
}

func TestAC5FinishedStoryNamingTheNewStoryIsNoCycle(t *testing.T) {
	f := flowFactory(t, nil)
	done := raise(t, f, "bob", flowStory(t, "old.md", "old", "## Depends on\nnew.md"))
	closeStory(t, f, done)
	cancelled := raise(t, f, "bob", flowStory(t, "gone.md", "gone", "## Depends on\nnew.md"))
	if err := f.CancelStory("bob", cancelled, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("bob", flowStory(t, "new.md", "new", "## Depends on\nold.md\ngone.md")); err != nil {
		t.Fatalf("a finished story is not part of a cycle: %v", err)
	}
	s, _ := f.Snapshot()
	if c := s.DependencyCycles(); len(c) != 0 {
		t.Fatalf("cycles: %v", c)
	}
}

func TestAC5CycleClosedThroughASupersededStoryIsRefused(t *testing.T) {
	f := flowFactory(t, nil)
	a := raise(t, f, "bob", flowStory(t, "a.md", "a", "## Depends on\nold.md"))
	old := raise(t, f, "bob", flowStory(t, "old.md", "old", ""))
	st := flowStory(t, "b.md", "b", "## Depends on\na.md")
	st.Superseding = old
	if _, err := f.NewStory("bob", st); err == nil || !strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), a) {
		t.Fatalf("want the cycle through %s refused, got %v", old, err)
	}
	next := raise(t, f, "bob", flowStory(t, "next.md", "next", "## Depends on\na.md"))
	if err := f.CancelStory("bob", old, "replaced", next); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if c := s.DependencyCycles(); len(c) != 1 || !slices.Contains(c[0], a) || !slices.Contains(c[0], next) {
		t.Fatalf("want the cycle of %s and %s, got %v", a, next, c)
	}
}

func TestAC5NewStorySupersedingTheSuccessorOfItsDependencysDependencyIsRefused(t *testing.T) {
	f := flowFactory(t, nil)
	x := raise(t, f, "bob", flowStory(t, "x.md", "x", ""))
	a := raise(t, f, "bob", flowStory(t, "a.md", "a", "## Depends on\nx.md"))
	st := flowStory(t, "m.md", "m", "")
	st.Superseding = x
	m := raise(t, f, "bob", st)
	b := flowStory(t, "b.md", "b", "## Depends on\na.md")
	b.Superseding = m
	if _, err := f.NewStory("bob", b); err == nil || !strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), a) {
		t.Fatalf("want the cycle through %s and %s refused, got %v", x, m, err)
	}
	s, _ := f.Snapshot()
	if c := s.DependencyCycles(); len(c) != 0 {
		t.Fatalf("cycles: %v", c)
	}
}
