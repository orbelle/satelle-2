package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/kernel"
)

func orchestratedRepo(t *testing.T) (*factory.Factory, string, globals) {
	t.Helper()
	f, repo, _ := flowRepo(t, 10)
	if err := f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH"} {
		t.Setenv(k, "")
	}
	return f, repo, globals{dir: f.Dir}
}

func lastActor(t *testing.T, f *factory.Factory, op string) string {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Operation == op {
			return s.Events[i].Actor + "/" + s.Events[i].ActorKind
		}
	}
	return ""
}

func sequence(t *testing.T, f *factory.Factory) uint64 {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Sequence
}

func TestAC3AnAgentSessionWithNoLeaseNeverActsAsTheHostsPerson(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	p, _ := writeStory(t, repo, "stories/a.md", "a")
	if err := storyNew(context.Background(), f.Dir, "", "bob", p, ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	id := s.Stories()[0].ID
	t.Setenv("CLAUDECODE", "1")
	t.Setenv(principalEnv, "")
	before := sequence(t, f)
	for name, c := range map[string]struct {
		actor, principal string
		want             []string
	}{
		"no declared principal": {"", "", []string{"CLAUDECODE is set", "no declared principal", principalEnv + "=NAME", "satelle principal add NAME --kind agent --roles orchestrator"}},
		"the host's person":     {"bob", "", []string{"never as person \"bob\"", principalEnv + "=NAME"}},
		"a person by principal": {"", "bob", []string{"never as person \"bob\""}},
		"an undeclared agent":   {"", "ghost", []string{"\"ghost\" is not declared", principalEnv + "=NAME"}},
	} {
		t.Setenv(principalEnv, c.principal)
		err := parkCommand("park", []string{id, "--why", "hold"}, globals{dir: g.dir, actor: c.actor})
		if !errors.Is(err, errRefused) {
			t.Fatalf("%s: %v", name, err)
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %v lacks %q", name, err, w)
			}
		}
	}
	if after := sequence(t, f); after != before {
		t.Fatalf("refusals wrote %d events", after-before)
	}
	t.Setenv(principalEnv, "orc")
	if err := parkCommand("park", []string{id, "--why", "hold"}, g); err != nil {
		t.Fatal(err)
	}
	if got := lastActor(t, f, factory.OpPark); got != "orc/agent" {
		t.Fatalf("park recorded by %s", got)
	}
}

func TestAC1OrchestratorRunsTheFlowCommandsThroughTheCLI(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	t.Setenv("CLAUDECODE", "1")
	t.Setenv(principalEnv, "orc")
	var ids []string
	for _, rel := range []string{"stories/a.md", "stories/b.md"} {
		p, _ := writeStory(t, repo, rel, rel)
		if err := storyNew(context.Background(), f.Dir, "", "", p, ""); err != nil {
			t.Fatal(err)
		}
		if got := lastActor(t, f, "story.new"); got != "orc/agent" {
			t.Fatalf("story new recorded by %s", got)
		}
		s, _ := f.Snapshot()
		ids = append(ids, s.Stories()[len(s.Stories())-1].ID)
	}
	for _, step := range []struct {
		name, op string
		run      func() error
	}{
		{"park", factory.OpPark, func() error { return parkCommand("park", []string{ids[0], "--why", "hold"}, g) }},
		{"unpark", factory.OpUnpark, func() error { return parkCommand("unpark", []string{ids[0], "--why", "go"}, g) }},
		{"resume", factory.OpResume, func() error {
			if _, err := f.DriverHold(ids[0], "backlog", "not built"); err != nil {
				return err
			}
			return parkCommand("resume", []string{ids[0], "--why", "built"}, g)
		}},
		{"story cancel", factory.OpStoryCancel, func() error {
			return storyCancel([]string{ids[0], "--why", "superseded", "--superseded-by", ids[1]}, g)
		}},
	} {
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := lastActor(t, f, step.op); got != "orc/agent" {
			t.Fatalf("%s recorded by %s", step.name, got)
		}
	}
	if err := parkCommand("resume", []string{ids[1]}, g); err == nil || !strings.Contains(err.Error(), "--why") {
		t.Fatalf("resume without why: %v", err)
	}
	err := storyCancel([]string{ids[1], "--why", "not wanted"}, g)
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "role owner") {
		t.Fatalf("cancel without a successor: %v", err)
	}
}

func TestAC5HelpCommandsNamesEachGuardedCommandsLeastRole(t *testing.T) {
	topic, ok := help.Lookup("commands")
	if !ok {
		t.Fatal("no help commands")
	}
	lines := strings.Split(topic.Body, "\n")
	for _, g := range factory.Guards {
		entry := ""
		for i, l := range lines {
			if !strings.HasPrefix(l, "    satelle "+g.Command+" ") {
				continue
			}
			entry = l
			for _, next := range lines[i+1:] {
				if !strings.HasPrefix(next, strings.Repeat(" ", 20)) {
					break
				}
				entry += " " + strings.TrimSpace(next)
			}
			break
		}
		if entry == "" {
			t.Errorf("help commands has no entry for satelle %s", g.Command)
			continue
		}
		if want := "least role " + g.Role; !strings.Contains(entry, want) {
			t.Errorf("satelle %s does not name %q: %s", g.Command, want, entry)
		}
		if g.Person && !strings.Contains(entry, "or any person") {
			t.Errorf("satelle %s does not say any person may run it: %s", g.Command, entry)
		}
	}
}
