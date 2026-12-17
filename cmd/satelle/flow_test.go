package main

import (
	"context"
	"encoding/json"
	"errors"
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
	return strings.Join(tui.Render(fr, tui.View{}, 120, 0), "\n"), j
}

// AC2, AC3 and AC5 through the commands: status and status --json show the
// open count against the limit; an agent's story new at the limit exits
// refused naming both, records flow.deferred and leaves its file unchanged;
// once a story is cancelled below the limit, status lists the deferred file
// and story new FILE raises it.
func TestOpenLimitCommands(t *testing.T) {
	f, repo, project := flowRepo(t, 2)
	ctx := context.Background()
	var first string
	for i, rel := range []string{"stories/a.md", "stories/b.md"} {
		p, _ := writeStory(t, repo, rel, rel)
		if err := storyNew(ctx, f.Dir, project, "coder", p, ""); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			s, _ := f.Snapshot()
			first = s.Stories()[0].ID
		}
	}
	// AC2: the count against the limit, in text and JSON.
	text, j := statusOf(t, f, project)
	if !strings.Contains(text, "open work: 2 of 2 ([flow] open_limit)") {
		t.Fatalf("status text:\n%s", text)
	}
	fl, _ := j["flow"].(map[string]any)
	if fl["open"] != 2.0 || fl["limit"] != 2.0 {
		t.Fatalf("status --json flow: %v", j["flow"])
	}

	// AC3: deferred, refused, file unchanged.
	path, data := writeStory(t, repo, "stories/c.md", "c")
	err := storyNew(ctx, f.Dir, project, "coder", path, "")
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "2 stories open") || !strings.Contains(err.Error(), "limit 2") {
		t.Fatalf("story new at the limit: %v", err)
	}
	if now, _ := os.ReadFile(path); string(now) != string(data) {
		t.Fatalf("the story file changed:\n%s", now)
	}
	s, _ := f.Snapshot()
	if len(s.Stories()) != 2 || len(s.DeferredStories()) != 1 || s.DeferredStories()[0].Source != "stories/c.md" {
		t.Fatalf("after deferral: %d stories, deferred %+v", len(s.Stories()), s.DeferredStories())
	}

	// AC5: cancelled below the limit, status lists the waiting file and
	// story new FILE raises it.
	if err := f.CancelStory("bob", first, "obsolete", ""); err != nil {
		t.Fatal(err)
	}
	text, j = statusOf(t, f, project)
	if !strings.Contains(text, "open work: 1 of 2") || !strings.Contains(text, "deferred stories/c.md") {
		t.Fatalf("status text after cancel:\n%s", text)
	}
	fl, _ = j["flow"].(map[string]any)
	if deferred, _ := fl["deferred"].([]any); len(deferred) != 1 {
		t.Fatalf("status --json deferred: %v", fl)
	}
	if err := storyNew(ctx, f.Dir, project, "coder", path, ""); err != nil {
		t.Fatalf("raising the deferred file below the limit: %v", err)
	}
	if now, _ := os.ReadFile(path); !strings.Contains(string(now), "id = ") {
		t.Fatalf("the raised file has no id:\n%s", now)
	}
	text, _ = statusOf(t, f, project)
	if strings.Contains(text, "deferred stories/c.md") || !strings.Contains(text, "open work: 2 of 2") {
		t.Fatalf("status after raising the deferred file:\n%s", text)
	}
}

// AC4 through the command: an agent's story new --superseding ID at the
// limit raises the story.
func TestStoryNewSupersedingFlag(t *testing.T) {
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
	if err := storyNew(ctx, f.Dir, project, "coder", p, old); err != nil {
		t.Fatalf("superseding at the limit: %v", err)
	}
}
