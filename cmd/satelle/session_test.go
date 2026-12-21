package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

func orchestratedRepo(t *testing.T) (*factory.Factory, string, globals) {
	t.Helper()
	f, repo, _ := flowRepo(t, 10)
	for name, roles := range map[string][]string{"orc": {factory.OrchestratorRole}, "dev": {"developer"}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 2, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("c4", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH"} {
		t.Setenv(k, "")
	}
	return f, repo, globals{dir: f.Dir}
}

func signedInOrchestrator(t *testing.T, f *factory.Factory, session string) string {
	t.Helper()
	owner, err := localOwner()
	if err != nil {
		t.Skip("no OS user:", err)
	}
	if err := f.AddPrincipal("bob", owner.Name, kernel.Principal{Person: true, Roles: []string{factory.OperatorRole}, OSUser: owner.OSUser}); err != nil {
		t.Fatal(err)
	}
	interactive(t, session)
	return factory.OrchestratorPrincipal(owner.Name, orchestratorHost(), session)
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
		"no declared principal": {"", "", []string{"CLAUDECODE is set", "never acts as the host's person", "satelle login"}},
		"the host's person":     {"bob", "", []string{"CLAUDECODE is set", "never acts as the host's person", "satelle login"}},
		"a person by principal": {"", "bob", []string{principalEnv + " is set", "never acts as the host's person", "satelle login"}},
		"an undeclared agent":   {"", "ghost", []string{principalEnv + " is set", "satelle login"}},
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
	principal := signedInOrchestrator(t, f, "sess-park")
	if err := parkCommand("park", []string{id, "--why", "hold"}, g); err != nil {
		t.Fatal(err)
	}
	if got := lastActor(t, f, factory.OpPark); got != principal+"/agent" {
		t.Fatalf("park recorded by %s, not the orchestrator session %s", got, principal)
	}
}

func TestAC1OrchestratorRunsTheFlowCommandsThroughTheCLI(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	t.Setenv(principalEnv, "orc")
	principal := signedInOrchestrator(t, f, "sess-flow")
	var ids []string
	for _, rel := range []string{"stories/a.md", "stories/b.md"} {
		p, _ := writeStory(t, repo, rel, rel)
		if err := storyNew(context.Background(), f.Dir, "", "", p, ""); err != nil {
			t.Fatal(err)
		}
		if got := lastActor(t, f, "story.new"); got != principal+"/agent" {
			t.Fatalf("story new recorded by %s", got)
		}
		s, _ := f.Snapshot()
		ids = append(ids, s.Stories()[len(s.Stories())-1].ID)
		t.Setenv("SATELLE_ITEM", "")
		if _, err := stdout(t, func() error { return storyCommand(context.Background(), []string{"confirm", ids[len(ids)-1]}, g) }); err != nil {
			t.Fatal(err)
		}
		if got := lastActor(t, f, factory.OpStoryConfirm); got != principal+"/agent" {
			t.Fatalf("story confirm recorded by %s", got)
		}
	}
	for _, step := range []struct {
		name, op string
		run      func() error
	}{
		{"park", factory.OpPark, func() error { return parkCommand("park", []string{ids[0], "--why", "hold"}, g) }},
		{"unpark", factory.OpUnpark, func() error { return parkCommand("unpark", []string{ids[0], "--why", "go"}, g) }},
		{"resume", factory.OpResume, func() error {
			it, err := f.Claim("dev", factory.Claim{Item: ids[0]})
			if err != nil {
				return err
			}
			if held, err := f.Lapse(ids[0], it.Lease.Epoch, factory.LapseEnded, 0, nil); !held || err != nil {
				return fmt.Errorf("abandon held %v: %w", held, err)
			}
			return resumeCommand([]string{ids[0], "--why", "the harness is fixed"}, g)
		}},
		{"story cancel", factory.OpStoryCancel, func() error {
			return storyCancel([]string{ids[0], "--why", "superseded", "--superseded-by", ids[1]}, g)
		}},
	} {
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := lastActor(t, f, step.op); got != principal+"/agent" {
			t.Fatalf("%s recorded by %s", step.name, got)
		}
	}
	if err := resumeCommand([]string{ids[1]}, g); err == nil || !strings.Contains(err.Error(), "--why") {
		t.Fatalf("resume without why: %v", err)
	}
	if err := storyCancel([]string{ids[1], "--why", "not wanted"}, g); err != nil {
		t.Fatalf("cancel without a successor: %v", err)
	}
	if got := lastActor(t, f, factory.OpStoryCancel); got != principal+"/agent" {
		t.Fatalf("cancel without a successor recorded by %s", got)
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

func TestAC3AnAgentSessionCannotBorrowAnotherIdentity(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	if err := f.AddPrincipal("bob", "orc2", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	p, _ := writeStory(t, repo, "stories/a.md", "a")
	if err := storyNew(context.Background(), f.Dir, "", "bob", p, ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	id := s.Stories()[0].ID
	t.Setenv("CLAUDECODE", "1")
	before := sequence(t, f)
	for name, c := range map[string]struct{ principal, item, epoch string }{
		"an epoch with no lease":         {"", "", "1"},
		"an item and epoch nobody holds": {"orc", id, "1"},
	} {
		t.Setenv(principalEnv, c.principal)
		t.Setenv("SATELLE_ITEM", c.item)
		t.Setenv("SATELLE_EPOCH", c.epoch)
		if _, _, err := guardedLedger(g.dir, ""); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "not a live lease") {
			t.Errorf("%s: %v, want %q", name, err, "not a live lease")
		}
	}
	t.Setenv("SATELLE_ITEM", "")
	t.Setenv("SATELLE_EPOCH", "")
	t.Setenv(principalEnv, "")
	ask := filepath.Join(repo, "ask.toml")
	if err := os.WriteFile(ask, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"ask":      func() error { return askCommand([]string{"--file", ask}, g) },
		"fault":    func() error { return faultCommand([]string{id, "--gate", "unit"}, g) },
		"classify": func() error { return classifyCommand([]string{"1", "fp"}, g) },
		"open":     func() error { return openCommand([]string{id, "--no-launch"}, g) },
		"answer":   func() error { return answerCommand([]string{"req_1", "yes"}, g) },
		"hub seed": func() error {
			return seedSignedIn(context.Background(), "https://hub.invalid", "", g.dir, hub.SeedOptions{})
		},
		"hub seed --token-file": func() error {
			return hubCommand(context.Background(), "hub", []string{"seed", "https://hub.invalid", "--token-file", ask}, g)
		},
		"hub init": func() error {
			return hubCommand(context.Background(), "hub", []string{"init", "https://hub.invalid"}, g)
		},
		"hub grants": func() error { return grantsCommand(context.Background(), []string{"ls"}, g) },
		"hub invite": func() error {
			return inviteCommand(context.Background(), []string{"bob2", "--person", "--roles", "owner"}, g)
		},
		"hub members":  func() error { return membersCommand(context.Background(), []string{"rm", "bob"}, g) },
		"pull --reset": func() error { return hubCommand(context.Background(), "pull", []string{"--reset"}, g) },
	} {
		if err := run(); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "CLAUDECODE is set") {
			t.Errorf("%s in an unleased agent session: %v", name, err)
		}
	}
	if after := sequence(t, f); after != before {
		t.Fatalf("refusals wrote %d events", after-before)
	}
	principal := signedInOrchestrator(t, f, "sess-borrow")
	for name, c := range map[string]struct{ actor, principal string }{
		"-actor names the host's person":    {"bob", "orc"},
		"-actor names another orchestrator": {"orc2", "orc"},
		"-actor names a declared principal": {"orc", ""},
	} {
		t.Setenv(principalEnv, c.principal)
		want := "-actor " + c.actor + " is not " + principal
		if _, _, err := guardedLedger(g.dir, c.actor); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	t.Setenv(principalEnv, "orc")
	for name, run := range map[string]func() error{
		"hub invite": func() error {
			return inviteCommand(context.Background(), []string{"bob2", "--person", "--roles", "owner"}, g)
		},
		"hub members": func() error { return membersCommand(context.Background(), []string{"rm", "bob"}, g) },
		"hub seed": func() error {
			return seedSignedIn(context.Background(), "https://hub.invalid", "", g.dir, hub.SeedOptions{})
		},
		"hub init": func() error {
			return hubCommand(context.Background(), "hub", []string{"init", "https://hub.invalid"}, g)
		},
	} {
		if err := run(); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "role owner") {
			t.Errorf("AC2: %s by an orchestrator does not name role owner: %v", name, err)
		}
	}
	t.Setenv(principalEnv, "orc")
	if _, actor, err := guardedLedger(g.dir, principal); err != nil || actor != principal {
		t.Fatalf("its own name: %s %v", actor, err)
	}
}

func TestAC3ALeasedAgentSessionActsAsItsLeaseHolder(t *testing.T) {
	const now = int64(1_000_000)
	s := &factory.State{
		Authority: kernel.Authority{"claude": {Roles: []string{"developer"}}, "bob": {Person: true, Roles: []string{factory.OwnerRole}}},
		Items: map[string]*factory.Item{
			"sto_a": {ID: "sto_a", Lease: &factory.Lease{Owner: "claude", Epoch: 2, Until: now + 1}},
			"sto_p": {ID: "sto_p", Lease: &factory.Lease{Owner: "bob", Epoch: 1, Until: now + 1}},
			"sto_x": {ID: "sto_x", Lease: &factory.Lease{Owner: "claude", Epoch: 3, Until: now}},
		}}
	if got, err := sessionPrincipal(s, "CLAUDECODE", "sto_a", "2", "orc", now); err != nil || got != "claude" {
		t.Fatalf("leased agent: %q %v", got, err)
	}
	s.Authority["orc"] = kernel.Principal{Roles: []string{factory.OrchestratorRole}}
	if got, err := sessionPrincipal(s, "CLAUDECODE", "sto_a", "", "orc", now); err != nil || got != "orc" {
		t.Fatalf("an item with no epoch names an item, not a lease: %q %v", got, err)
	}
	for name, c := range map[string]struct{ item, epoch, want string }{
		"a person's lease": {"sto_p", "1", "never as person \"bob\""},
		"a stale epoch":    {"sto_a", "1", "not a live lease"},
		"an expired lease": {"sto_x", "3", "not a live lease"},
		"no item":          {"", "2", "not a live lease"},
	} {
		if _, err := sessionPrincipal(s, "CLAUDECODE", c.item, c.epoch, "", now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestAC3PolicyApplyCancelInAnAgentSessionIsNeverTheHostsPerson(t *testing.T) {
	f, _, g := orchestratedRepo(t)
	t.Setenv("CLAUDECODE", "1")
	t.Setenv(principalEnv, "")
	before := sequence(t, f)
	if err := cancelPendingApply(g, "stale"); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "satelle login") {
		t.Fatalf("no person signed in: %v", err)
	}
	if after := sequence(t, f); after != before {
		t.Fatalf("refusals wrote %d events", after-before)
	}
	t.Setenv(principalEnv, "orc")
	signedInOrchestrator(t, f, "sess-cancel")
	if err := cancelPendingApply(g, "stale"); err == nil || !strings.Contains(err.Error(), "role owner") || errors.Is(err, factory.ErrNoPendingApply) {
		t.Fatalf("orchestrator: %v", err)
	}
}

func TestAC3AGrokSessionIsAnAgentSession(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	p, _ := writeStory(t, repo, "stories/a.md", "a")
	if err := storyNew(context.Background(), f.Dir, "", "bob", p, ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	id := s.Stories()[0].ID
	t.Setenv("GROK_SESSION_ID", "grok-1")
	t.Setenv(principalEnv, "")
	before := sequence(t, f)
	err := parkCommand("park", []string{id, "--why", "hold"}, g)
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "GROK_SESSION_ID is set") || !strings.Contains(err.Error(), "satelle login") {
		t.Fatalf("an unleased grok session with no person signed in: %v", err)
	}
	if after := sequence(t, f); after != before {
		t.Fatalf("the refusal wrote %d events", after-before)
	}
}

func TestAC3StoryReviseInAnUnleasedAgentSessionIsNeverTheHostsPerson(t *testing.T) {
	f, repo, g := orchestratedRepo(t)
	path, _ := writeStory(t, repo, "stories/draft.md", "draft story")
	id := submit(t, globals{dir: g.dir, actor: "bob"}, "--park", path)
	reviseStoryFile(t, path, "## Description\ndraft story", "## Description\ndraft story, changed")
	before := sequence(t, f)
	t.Setenv("CLAUDECODE", "1")
	for name, c := range map[string]struct{ actor, principal, want string }{
		"no person signed in":     {"", "", "satelle login"},
		"the host's person named": {"bob", "", "satelle login"},
	} {
		t.Setenv(principalEnv, c.principal)
		err := storyCommand(context.Background(), []string{"revise", path, "--why", "agent"}, globals{dir: g.dir, actor: c.actor})
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if after := sequence(t, f); after != before {
		t.Fatalf("refusals wrote %d events", after-before)
	}
	t.Setenv(principalEnv, "orc")
	signedInOrchestrator(t, f, "sess-revise")
	if err := storyCommand(context.Background(), []string{"revise", path, "--why", "agent"}, g); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "not a person") {
		t.Errorf("an orchestrator: %v, want %q", err, "not a person")
	}
	if it := stationOf(t, f, id); it.InboxRevision() != 1 {
		t.Fatalf("story %s revised by an agent session: revision %d", id, it.InboxRevision())
	}
}
