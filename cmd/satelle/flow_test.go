package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

// flowRepo is a control checkout whose applied policy sets [flow]
// open_limit = limit, with person bob (the owner) and agent coder, both
// holding role intake.
func flowRepo(t *testing.T, limit int) (f *factory.Factory, repo, project string) {
	t.Helper()
	repo = testutil.TempDir(t)
	project = filepath.Join(repo, ".satelle")
	runtime := filepath.Join(project, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte(fmt.Sprintf("name = \"app\"\n[members.self]\n[flow]\nopen_limit = %d\n", limit)), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Flow = &kernel.FlowSettings{OpenLimit: &limit}
		return p, strings.Repeat("c3", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f, repo, project
}

func writeStory(t *testing.T, repo, rel, title string) (string, []byte) {
	t.Helper()
	p := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte("+++\ntitle = \"" + title + "\"\n+++\n## Description\n" + title + "\n")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p, data
}

func statusOf(t *testing.T, f *factory.Factory, project string) (string, map[string]any) {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr, err := monitorFrame(s, project, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(fr)
	if err != nil {
		t.Fatal(err)
	}
	var j map[string]any
	if err := json.Unmarshal(b, &j); err != nil {
		t.Fatal(err)
	}
	return strings.Join(tui.Status(fr, 120), "\n"), j
}

func TestAC2AC4AnAgentsStoryNewAtTheLimitWaitsForAPersonAndStatusShowsIt(t *testing.T) {
	f, repo, project := flowRepo(t, 2)
	ctx := context.Background()
	for _, rel := range []string{"stories/a.md", "stories/b.md"} {
		p, _ := writeStory(t, repo, rel, rel)
		if err := storyNew(ctx, f.Dir, project, "coder", p, ""); err != nil {
			t.Fatal(err)
		}
	}
	text, j := statusOf(t, f, project)
	if !strings.Contains(text, "open work: 2 of 2 not started ([flow] open_limit), at the limit") {
		t.Fatalf("AC4: status text:\n%s", text)
	}
	fl, _ := j["flow"].(map[string]any)
	if fl["open"] != 2.0 || fl["limit"] != 2.0 {
		t.Fatalf("AC4: status --json flow: %v", j["flow"])
	}

	path, _ := writeStory(t, repo, "stories/c.md", "c")
	if err := storyNew(ctx, f.Dir, project, "coder", path, ""); err != nil {
		t.Fatalf("AC2: story new at the limit: %v", err)
	}
	if now, _ := os.ReadFile(path); !strings.Contains(string(now), "id = ") {
		t.Fatalf("AC2: the raised file has no id:\n%s", now)
	}
	s, _ := f.Snapshot()
	waiting := s.AwaitingPersonStories()
	if len(waiting) != 1 || waiting[0].Title != "c" {
		t.Fatalf("AC2: waiting for a person: %+v", waiting)
	}
	id := waiting[0].ID
	text, j = statusOf(t, f, project)
	text = strings.Join(strings.Fields(text), " ")
	if !strings.Contains(text, "open work: 3 of 2 not started") || !strings.Contains(text, "1 waiting") ||
		!strings.Contains(text, "waiting for role owner or operator: "+id+" \"c\" raised by coder") ||
		!strings.Contains(text, "satelle story confirm "+id+" (role owner or operator)") || strings.Contains(text, "a person") {
		t.Fatalf("AC4: status text at the limit:\n%s", text)
	}
	fl, _ = j["flow"].(map[string]any)
	if aw, _ := fl["awaiting_person"].([]any); len(aw) != 1 || aw[0].(map[string]any)["id"] != id {
		t.Fatalf("AC4: status --json awaiting_person: %v", fl)
	}

	if _, err := f.ConfirmStory("bob", id); err != nil {
		t.Fatalf("AC2: a person confirms: %v", err)
	}
	text, _ = statusOf(t, f, project)
	if strings.Contains(text, "waiting for role") {
		t.Fatalf("AC4: a confirmed story is still listed:\n%s", text)
	}
}

// AC4 through the command: an agent's story new --superseding ID at the
// limit raises the story.
func TestStoryNewSupersedingFlag(t *testing.T) {
	t.Setenv("SATELLE_ITEM", "")
	f, repo, project := flowRepo(t, 1)
	ctx := context.Background()
	p, _ := writeStory(t, repo, "a.md", "a")
	if err := storyNew(ctx, f.Dir, project, "coder", p, ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	old := s.Stories()[0].ID
	file, superseding, ok := storyNewArgs([]string{"--superseding", old, "b.md"})
	if !ok || file != "b.md" || superseding != old {
		t.Fatalf("args: %q %q %v", file, superseding, ok)
	}
	for _, bad := range [][]string{{"--superseding"}, {"b.md", "--superseding", ""}, {"b.md", "c.md"}, {}} {
		if _, _, ok := storyNewArgs(bad); ok {
			t.Fatalf("args %q accepted", bad)
		}
	}
	p, _ = writeStory(t, repo, "b.md", "b")
	if err := storyNew(ctx, f.Dir, project, "bob", p, old); err != nil {
		t.Fatalf("superseding at the limit: %v", err)
	}
}
