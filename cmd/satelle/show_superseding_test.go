package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func showJSONField(t *testing.T, dir, id, field string) (any, bool) {
	t.Helper()
	out, err := stdout(t, func() error { return showCommand([]string{id, "--json"}, globals{dir: dir}) })
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("show --json: %v\n%s", err, out)
	}
	got, ok := v[field]
	return got, ok
}

func TestShowSupersedingAC1AStoryRaisedWithSupersedingNamesItInJSON(t *testing.T) {
	f := confirmingRepo(t)
	other := raiseAs(t, f, "bob", "The story to replace", "")
	if _, err := f.ConfirmStory("bob", other); err != nil {
		t.Fatal(err)
	}
	id, _ := raiseFile(t, f, "bob", "replacement", "--superseding", other)
	if got, ok := showJSONField(t, f.Dir, id, "superseding"); !ok || got != other {
		t.Fatalf("AC1: superseding = %v (present %v), want %s", got, ok, other)
	}
	human, err := stdout(t, func() error { return showCommand([]string{id}, globals{dir: f.Dir}) })
	if err != nil || !strings.Contains(human, "supersedes: "+other) {
		t.Fatalf("AC1: show does not name the superseded story: %v\n%s", err, human)
	}
}

func TestShowSupersedingAC2AStoryRaisedWithoutItHasAnEmptyField(t *testing.T) {
	f := confirmingRepo(t)
	id, _ := raiseFile(t, f, "bob", "plain")
	if got, ok := showJSONField(t, f.Dir, id, "superseding"); !ok || got != "" {
		t.Fatalf("AC2: superseding = %v (present %v), want empty", got, ok)
	}
	human, err := stdout(t, func() error { return showCommand([]string{id}, globals{dir: f.Dir}) })
	if err != nil || strings.Contains(human, "supersedes:") {
		t.Fatalf("AC2: show names a superseded story: %v\n%s", err, human)
	}
}
