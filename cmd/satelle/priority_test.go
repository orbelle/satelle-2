package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

func priorityRun(t *testing.T, f *factory.Factory, actor string, args ...string) (string, error) {
	t.Helper()
	return stdout(t, func() error { return priorityCommand(args, globals{dir: f.Dir, actor: actor}) })
}

func priorityEvents(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpPrioritySet || e.Operation == factory.OpPriorityClear {
			out = append(out, e)
		}
	}
	return out
}

func TestPriorityAC1SetOnATagRecordsOneEventAndNoneForItsStories(t *testing.T) {
	f, ids := taggingRepo(t)
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	out, err := priorityRun(t, f, "orch", "set", "--tag", "sprint:1", "high")
	if err != nil || !strings.Contains(out, "tag sprint:1 has priority high, set by orch") {
		t.Fatalf("AC1: %q %v", out, err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Sequence != before.Sequence+1 {
		t.Fatalf("AC1: %d events, want one", s.Sequence-before.Sequence)
	}
	e := s.Events[len(s.Events)-1]
	if e.Operation != factory.OpPrioritySet || e.Actor != "orch" || e.Subject != "" || e.Evidence != `{"level":"high","tag":"sprint:1"}` {
		t.Fatalf("AC1: the event %+v", e)
	}
	for _, id := range ids {
		if slices.Contains(s.Items[id].Tags, factory.PriorityHigh) {
			t.Errorf("AC1: story %s was retagged", id)
		}
	}
	if _, err := priorityRun(t, f, "op", "set", "--tag", "epic:ledger", "priority:urgent"); err != nil {
		t.Fatalf("AC1: an operator: %v", err)
	}
	if _, err := priorityRun(t, f, "coder", "set", "--tag", "web", "low"); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "lacks role orchestrator or operator") {
		t.Errorf("AC1: a principal with role intake only: %v", err)
	}
	if _, err := priorityRun(t, f, "op", "set", "--tag", "web", "soon"); !errors.Is(err, errRefused) {
		t.Errorf("AC1: an unknown level: %v", err)
	}
	for _, bad := range [][]string{{"set", "--tag", "web"}, {"set", "high"}, {"set", "--tag", "web", "--story", ids[0], "high"}, {"clear"}, {"bump", "--tag", "web"}, {"ls", "--all"}} {
		if _, err := priorityRun(t, f, "op", bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("AC1: %v: %v", bad, err)
		}
	}
	if n := len(priorityEvents(t, f)); n != 2 {
		t.Fatalf("AC1: %d priority events, want two", n)
	}
}

func TestPriorityAC1IsRefusedInsideALease(t *testing.T) {
	f, ids := taggingRepo(t)
	t.Setenv("SATELLE_ITEM", ids[0])
	_, err := priorityRun(t, f, "orch", "set", "--tag", "sprint:1", "urgent")
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "does not reorder the queue") {
		t.Fatalf("AC1: %v", err)
	}
	if n := len(priorityEvents(t, f)); n != 0 {
		t.Fatalf("AC1: %d events", n)
	}
}

func TestPriorityAC2AC3StoryListRowsShowTheEffectivePriority(t *testing.T) {
	f, ids := taggingRepo(t)
	if _, err := priorityRun(t, f, "op", "set", "--tag", "sprint:1", "urgent"); err != nil {
		t.Fatal(err)
	}
	later, err := f.NewStory("bob", factory.StoryFile{Title: "Raised after", Tags: []string{"sprint:1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := priorityRun(t, f, "op", "set", "--story", ids[2], "high"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ids[0]: "urgent", ids[1]: "urgent", ids[2]: "high", later.ID: "urgent"}
	for _, r := range listedRows(t, f) {
		if r.Priority != want[r.ID] {
			t.Errorf("AC2/AC3: %s shows priority %q, want %q", r.ID, r.Priority, want[r.ID])
		}
	}
	if _, err := priorityRun(t, f, "op", "clear", "--story", ids[2]); err != nil {
		t.Fatal(err)
	}
	for _, r := range listedRows(t, f) {
		if r.ID == ids[2] && r.Priority != factory.NoPriority {
			t.Errorf("AC2: a cleared story shows priority %q", r.Priority)
		}
	}
}

func TestPriorityAC4ListsEachTagAndClearFallsBack(t *testing.T) {
	f, ids := taggingRepo(t)
	if _, err := priorityRun(t, f, "op", "set", "--tag", "sprint:1", "urgent"); err != nil {
		t.Fatal(err)
	}
	if _, err := priorityRun(t, f, "orch", "set", "--tag", "web", "low"); err != nil {
		t.Fatal(err)
	}
	out, err := priorityRun(t, f, "bob", "ls")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[1]), " ") != "sprint:1 urgent op 2" || strings.Join(strings.Fields(lines[2]), " ") != "web low orch 1" {
		t.Fatalf("AC4: priority ls:\n%s", out)
	}
	out, err = priorityRun(t, f, "bob", "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []factory.TagPriorityRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 || rows[0].Tag != "sprint:1" || rows[0].By != "op" || rows[0].Open != 2 || rows[0].At == "" {
		t.Fatalf("AC4: --json %v %s", err, out)
	}
	queue := func() []string {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range s.Queue() {
			out = append(out, it.ID)
		}
		return out
	}
	if got, want := queue(), []string{ids[0], ids[1], ids[2]}; !slices.Equal(got, want) {
		t.Fatalf("AC4: queue %v", got)
	}
	out, err = priorityRun(t, f, "op", "clear", "--tag", "web")
	if err != nil || !strings.Contains(out, "tag web has no priority, cleared by op") {
		t.Fatalf("AC4: clear %q %v", out, err)
	}
	if events := priorityEvents(t, f); len(events) != 3 || events[2].Operation != factory.OpPriorityClear || events[2].Actor != "op" {
		t.Fatalf("AC4: %+v", events)
	}
	if _, err := priorityRun(t, f, "op", "clear", "--tag", "sprint:1"); err != nil {
		t.Fatal(err)
	}
	if got, want := queue(), []string{ids[0], ids[1], ids[2]}; !slices.Equal(got, want) {
		t.Fatalf("AC4: after clear the queue is %v, want the order raised %v", got, want)
	}
	if out, err := priorityRun(t, f, "bob", "ls"); err != nil || strings.TrimSpace(out) != "no tag has a priority" {
		t.Fatalf("AC4: %q %v", out, err)
	}
	if _, err := priorityRun(t, f, "op", "clear", "--tag", "web"); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "has no priority") {
		t.Fatalf("AC4: clearing twice: %v", err)
	}
}

func joinAs(t *testing.T, x *followedHub, principal string) *replica.Store {
	t.Helper()
	token, err := hub.AddToken(x.f, "bob", principal)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), ".satelle", "runtime")
	if err := replica.Join(t.Context(), dir, x.url, token); err != nil {
		t.Fatal(err)
	}
	s, err := replica.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Poll = followPoll
	return s
}

func TestPriorityAC6TwoJoinedDriversFollowTheSameOrderAndNeitherIsNamed(t *testing.T) {
	x := newFollowedHub(t)
	for name, p := range map[string]kernel.Principal{
		"driver-b": {Roles: []string{factory.DriverRole}},
		"op":       {Roles: []string{"operator"}, Person: true},
	} {
		if err := x.f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, st := range []factory.StoryFile{
		{Title: "Oldest, plain"},
		{Title: "Low in the epic", Tags: []string{factory.PriorityLow, "epic:ledger"}},
		{Title: "High on its own", Tags: []string{factory.PriorityHigh}},
		{Title: "In the sprint", Tags: []string{"sprint:1"}},
	} {
		r, err := x.f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	operator := joinAs(t, x, "op")
	if err := operator.SetTagPriority("op", "epic:ledger", "urgent"); err != nil {
		t.Fatal(err)
	}
	if err := operator.SetTagPriority("op", "sprint:1", "low"); err != nil {
		t.Fatal(err)
	}
	later, err := x.f.NewStory("bob", factory.StoryFile{Title: "Raised later in the epic", Tags: []string{"epic:ledger"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ids[1], later.ID, ids[2], ids[0], ids[3]}
	for _, name := range []string{"driver", "driver-b"} {
		d := joinAs(t, x, name)
		if err := d.Sync(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s, err := d.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range s.Queue() {
			got = append(got, it.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("AC6: %s claims in order %v, want %v", name, got, want)
		}
		named, err := json.Marshal(s.TagPriorities)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.TagPriorities) != 2 || strings.Contains(string(named), "driver") {
			t.Errorf("AC6: %s holds priorities %s", name, named)
		}
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range s.Events {
		if (e.Operation == factory.OpPrioritySet || e.Operation == factory.OpPriorityClear) && (e.Actor != "op" || strings.Contains(e.Evidence, "driver")) {
			t.Errorf("AC6: a priority names a driver: %+v", e)
		}
	}
}

func joinedRuntime(t *testing.T, x *followedHub, principal string) string {
	t.Helper()
	token, err := hub.AddToken(x.f, "bob", principal)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), ".satelle", "runtime")
	if err := replica.Join(t.Context(), dir, x.url, token); err != nil {
		t.Fatal(err)
	}
	return dir
}

func ageReplica(t *testing.T, runtime string) {
	t.Helper()
	db, err := replicadb.Open(filepath.Join(runtime, "replica", replicadb.File))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, _, err := db.Position()
	if err != nil {
		t.Fatal(err)
	}
	m.Checked = time.Now().Add(-time.Minute)
	if err := db.Touch(m); err != nil {
		t.Fatal(err)
	}
}

func TestPriorityAC4LsReadsWithoutAnActor(t *testing.T) {
	f, _ := taggingRepo(t)
	if _, err := priorityRun(t, f, "op", "set", "--tag", "sprint:1", "urgent"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USER", "nobody-mapped")
	t.Setenv("LOGNAME", "nobody-mapped")
	out, err := stdout(t, func() error { return priorityCommand([]string{"ls"}, globals{dir: f.Dir}) })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(lines) != 2 || strings.Join(strings.Fields(lines[1]), " ") != "sprint:1 urgent op 2" {
		t.Fatalf("AC4: priority ls without --actor: %v\n%s", err, out)
	}
}

func TestPriorityAC4LsOnAJoinedReplicaRefreshesFromTheHub(t *testing.T) {
	x := newFollowedHub(t)
	if err := x.f.AddPrincipal("bob", "op", kernel.Principal{Roles: []string{"operator"}, Person: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.NewStory("bob", factory.StoryFile{Title: "In the epic", Tags: []string{"epic:ledger"}}); err != nil {
		t.Fatal(err)
	}
	runtime := joinedRuntime(t, x, "op")
	ls := func() string {
		out, err := stdout(t, func() error { return priorityCommand([]string{"ls"}, globals{dir: runtime}) })
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	if out := ls(); out != "no tag has a priority" {
		t.Fatalf("AC4: before any priority: %q", out)
	}
	if _, err := x.f.SetTagPriority("op", "epic:ledger", "urgent"); err != nil {
		t.Fatal(err)
	}
	ageReplica(t, runtime)
	lines := strings.Split(ls(), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[1]), " ") != "epic:ledger urgent op 1" {
		t.Fatalf("AC4: a joined replica's priority ls shows a stale cache:\n%s", strings.Join(lines, "\n"))
	}
}

func TestPriorityAC2StoryPriorityOnAStaleReplicaReplacesTheHubsPriorityTag(t *testing.T) {
	x := newFollowedHub(t)
	if err := x.f.AddPrincipal("bob", "op", kernel.Principal{Roles: []string{"operator"}, Person: true}); err != nil {
		t.Fatal(err)
	}
	cached, err := x.f.NewStory("bob", factory.StoryFile{Title: "Cached", Tags: []string{"epic:ledger"}})
	if err != nil {
		t.Fatal(err)
	}
	runtime := joinedRuntime(t, x, "op")
	t.Setenv("SATELLE_ITEM", "")
	fresh, err := x.f.NewStory("bob", factory.StoryFile{Title: "Raised after the cache", Tags: []string{factory.PriorityUrgent}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.TagStory("op", cached.ID, []string{factory.PriorityUrgent}, nil); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		_, err := stdout(t, func() error { return priorityCommand(args, globals{dir: runtime, actor: "op"}) })
		return err
	}
	tags := func(id string) []string {
		s, err := x.f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s.Items[id].Tags
	}
	for _, id := range []string{fresh.ID, cached.ID} {
		if err := run("set", "--story", id, "high"); err != nil {
			t.Fatalf("AC2: priority set --story %s over a stale cache: %v", id, err)
		}
		if got := tags(id); slices.Contains(got, factory.PriorityUrgent) || !slices.Contains(got, factory.PriorityHigh) {
			t.Fatalf("AC2: %s carries %v after set high", id, got)
		}
	}
	if err := run("clear", "--story", fresh.ID); err != nil {
		t.Fatal(err)
	}
	if got := tags(fresh.ID); factory.PriorityRank(got) != factory.PriorityRank(nil) {
		t.Fatalf("AC2: %s carries %v after clear", fresh.ID, got)
	}
	if err := run("clear", "--story", fresh.ID); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "nothing changes") {
		t.Fatalf("AC2: clearing twice: %v", err)
	}
}
