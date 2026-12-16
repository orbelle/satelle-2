package factory

import (
	"path/filepath"
	"testing"
)

func TestObserveOnceAndBoundStory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rt")
	f, err := InitOwned(dir, "x", Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Origin = Origin{Host: "h", Session: "s1"}
	ok, err := f.Observe(OpSessionSeen, "s1", map[string]string{"harness": "claude"}, true)
	if err != nil || !ok {
		t.Fatalf("first: %v %v", ok, err)
	}
	if ok, err = f.Observe(OpSessionSeen, "s1", map[string]string{"harness": "claude"}, true); err != nil || ok {
		t.Fatalf("duplicate session.seen written: %v %v", ok, err)
	}
	f.Origin.Session = "s2"
	if ok, _ = f.Observe(OpSessionSeen, "s2", 1, true); !ok {
		t.Fatal("another session must record")
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := s.ObservationLines()
	if err != nil || len(lines) != 2 {
		t.Fatalf("session.seen lines: %+v %v", lines, err)
	}
	last := lines[len(lines)-1]
	if last.Actor != "satelle" || last.Session != "s2" || last.Host != "h" || last.Op != OpSessionSeen {
		t.Fatalf("attribution: %+v", last)
	}
	if s.BoundStory("s1") != nil || s.BoundStory("") != nil {
		t.Fatal("no story is bound yet")
	}
	f.Origin.Session = "s3"
	r, err := f.NewStory("bob", StoryFile{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	// Raising a story does not bind the session: binding is by the first hook
	// event from a leased worktree (stage 4, TestBindRecordsTheFirstSession).
	if it := s.BoundStory("s3"); it != nil || s.Items[r.ID] == nil {
		t.Fatalf("raising %s bound the session: %+v", r.ID, it)
	}
}
