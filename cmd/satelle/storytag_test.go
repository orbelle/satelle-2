package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func taggingRepo(t *testing.T) (*factory.Factory, []string) {
	t.Helper()
	f, _, _ := flowRepo(t, 10)
	for name, p := range map[string]kernel.Principal{
		"orch": {Roles: []string{factory.OrchestratorRole}},
		"op":   {Roles: []string{"operator"}, Person: true},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, st := range []factory.StoryFile{
		{Title: "Ledger index", Tags: []string{"epic:ledger", "sprint:1"}},
		{Title: "Ledger speed", Tags: []string{"sprint:1", "cli"}},
		{Title: "Web chips", Tags: []string{"web"}},
	} {
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	t.Setenv("SATELLE_ITEM", "")
	return f, ids
}

func tagCommand(t *testing.T, f *factory.Factory, actor string, args ...string) (string, error) {
	t.Helper()
	g := globals{dir: f.Dir, actor: actor}
	return stdout(t, func() error { return storyCommand(context.Background(), append([]string{"tag"}, args...), g) })
}

func listedRows(t *testing.T, f *factory.Factory, args ...string) []frame.Row {
	t.Helper()
	out, err := stdout(t, func() error { return storyList(append([]string{"--json"}, args...), globals{dir: f.Dir, actor: "bob"}) })
	if err != nil {
		t.Fatal(err)
	}
	var rows []frame.Row
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return rows
}

func rowIDs(rows []frame.Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	slices.Sort(out)
	return out
}

func storyTagEvents(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpStoryTag {
			out = append(out, e)
		}
	}
	return out
}

func TestStoryTagAC1ChangesTheTagsStoryListMatches(t *testing.T) {
	f, ids := taggingRepo(t)
	out, err := tagCommand(t, f, "orch", ids[1], "--add", "epic:ledger", "priority:high", "--rm", "sprint:1")
	if err != nil || !strings.Contains(out, ids[1]+" tagged by orch") {
		t.Fatalf("AC1: %q %v", out, err)
	}
	if _, err := tagCommand(t, f, "op", ids[2], "--add=sprint:2", "--rm", "web"); err != nil {
		t.Fatalf("AC1: an operator: %v", err)
	}
	events := storyTagEvents(t, f)
	if len(events) != 2 || events[0].Actor != "orch" || events[0].Subject != ids[1] ||
		!strings.Contains(events[0].Evidence, `"added":["epic:ledger","priority:high"]`) || !strings.Contains(events[0].Evidence, `"removed":["sprint:1"]`) {
		t.Fatalf("AC1: %+v", events)
	}
	if got, want := rowIDs(listedRows(t, f, "--tag", "epic:ledger")), slices.Sorted(slices.Values([]string{ids[0], ids[1]})); !slices.Equal(got, want) {
		t.Errorf("AC1: --tag epic:ledger lists %v, want %v", got, want)
	}
	if got, want := rowIDs(listedRows(t, f, "--tag", "sprint:1")), []string{ids[0]}; !slices.Equal(got, want) {
		t.Errorf("AC1: --tag sprint:1 lists %v, want %v", got, want)
	}
	if rows := listedRows(t, f, "--tag", "web"); len(rows) != 0 {
		t.Errorf("AC1: a removed tag still matches: %v", rowIDs(rows))
	}
	if _, err := tagCommand(t, f, "coder", ids[0], "--add", "priority:low"); !errors.Is(err, errRefused) {
		t.Errorf("AC1: a principal with role intake only: %v", err)
	}
	for _, bad := range [][]string{{ids[0]}, {"--add", "x"}, {ids[0], ids[1], "--add", "x"}, {ids[0], "--add", "x", "--why", "y"}} {
		if _, err := tagCommand(t, f, "orch", bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("AC1: %v: %v", bad, err)
		}
	}
}

func TestStoryTagAC2ARefusedTagRecordsNothing(t *testing.T) {
	f, ids := taggingRepo(t)
	if _, err := tagCommand(t, f, "orch", ids[0], "--add", "has space"); !errors.Is(err, errRefused) {
		t.Fatalf("AC2: %v", err)
	}
	if n := len(storyTagEvents(t, f)); n != 0 {
		t.Fatalf("AC2: %d events", n)
	}
}

func TestStoryTagAC4AFinishedStoryIsRefused(t *testing.T) {
	f, ids := taggingRepo(t)
	if err := f.CancelStory("bob", ids[2], "not needed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tagCommand(t, f, "orch", ids[2], "--add", "priority:high"); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("AC4: %v", err)
	}
}

func TestStoryListAC5TagMatchesExactlyAndJSONCarriesEveryTag(t *testing.T) {
	f, ids := taggingRepo(t)
	if _, err := tagCommand(t, f, "orch", ids[2], "--add", "sprint:10", "epic:ledgers"); err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string][]string{
		"epic:ledger": {ids[0]}, "sprint:1": {ids[0], ids[1]}, "sprint:10": {ids[2]}, "epic:none": nil,
	} {
		rows := listedRows(t, f, "--tag", tag)
		slices.Sort(want)
		if got := rowIDs(rows); !slices.Equal(got, want) {
			t.Errorf("AC5: --tag %s lists %v, want %v", tag, got, want)
		}
		for _, r := range rows {
			if r.ID == ids[0] && !slices.Equal(r.Tags, []string{"epic:ledger", "sprint:1"}) {
				t.Errorf("AC5: the row of %s carries %v", r.ID, r.Tags)
			}
			if r.ID == ids[2] && !slices.Equal(r.Tags, []string{"web", "sprint:10", "epic:ledgers"}) {
				t.Errorf("AC5: the row of %s carries %v", r.ID, r.Tags)
			}
		}
	}
}

func TestStoryTagAC6IsRefusedInsideALease(t *testing.T) {
	f, ids := taggingRepo(t)
	t.Setenv("SATELLE_ITEM", ids[0])
	_, err := tagCommand(t, f, "orch", ids[1], "--add", "priority:urgent")
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "does not reorder the queue") {
		t.Fatalf("AC6: %v", err)
	}
	if n := len(storyTagEvents(t, f)); n != 0 {
		t.Fatalf("AC6: %d events", n)
	}
}
