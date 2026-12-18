package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const gatedWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"
mode = "enforce"
[stations]
backlog = { gates = ["ready"], next = "code", rounds = 2 }
code = { next = "done" }
done = { terminal = true }
`

const spareWorkflow = `name = "spare"
kind = "story"
prefix = "sto"
version = 1
start = "done"
[stations]
done = { terminal = true }
`

func gatedRepo(t *testing.T) (f *factory.Factory, repo string, apply func()) {
	t.Helper()
	repo = testutil.TempDir(t)
	project := filepath.Join(repo, ".satelle")
	files := map[string]string{
		"satelle.toml":            "name = \"app\"\n[members.self]\n",
		"workflows/delivery.toml": gatedWorkflow,
		"workflows/spare.toml":    spareWorkflow,
		"gates.toml":              "[gates]\nready = { kind = \"check\", builtin = \"fields\", fields = [{field = \"description\", op = \"matches\", value = \"ready\"}] }\n",
		".gitignore":              "runtime/\n",
	}
	for name, text := range files {
		path := filepath.Join(project, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-qm", "policy")
	revision := git("rev-parse", "HEAD")
	runtime := filepath.Join(project, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	apply = func() {
		t.Helper()
		if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
			p, err := policy.Load(repo, revision)
			if err != nil {
				return kernel.Process{}, "", err
			}
			return p.Process, p.Revision, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return f, repo, apply
}

func gatedStory(t *testing.T, path, front, description string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("+++\n"+front+"+++\n## Description\n"+description+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func reviseStoryFile(t *testing.T, path, from, to string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), from) {
		t.Fatalf("%s lacks %q:\n%s", path, from, data)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), from, to, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func stationOf(t *testing.T, f *factory.Factory, id string) *factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

func submit(t *testing.T, g globals, args ...string) string {
	t.Helper()
	out, err := stdout(t, func() error { return storyCommand(context.Background(), append([]string{"new"}, args...), g) })
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(out)[0]
}

func TestStoryNewAC1RunsTheFieldsOnlyStartGatesAtPlacement(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	apply()
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	gatedStory(t, filepath.Join(repo, "stories/ready.md"), "title = \"ready story\"\nworkflow = \"delivery\"\n", "ready to start")
	gatedStory(t, filepath.Join(repo, "stories/draft.md"), "title = \"draft story\"\nworkflow = \"delivery\"\n", "a draft")
	passed := submit(t, g, filepath.Join(repo, "stories/ready.md"))
	if _, err := confirmCommand(t, f, "bob", passed); err != nil {
		t.Fatal(err)
	}
	if it := stationOf(t, f, passed); it.Station != "code" {
		t.Fatalf("a story passing its start gates did not move past backlog: %+v", it)
	}
	rejected := submit(t, g, filepath.Join(repo, "stories/draft.md"))
	if _, err := confirmCommand(t, f, "bob", rejected); err != nil {
		t.Fatal(err)
	}
	if it := stationOf(t, f, rejected); it.InboxState() != factory.InboxReturned {
		t.Fatalf("a story failing its start gates in enforce was not returned to the inbox: %+v", it)
	}
}

func TestUnparkAC2RunsTheStartGatesOnTheCurrentRevision(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	apply()
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	path := filepath.Join(repo, "stories/parked.md")
	gatedStory(t, path, "title = \"parked story\"\nworkflow = \"delivery\"\n", "a draft")
	id := submit(t, g, "--park", path)
	confirmed(t, f, id)
	if it := stationOf(t, f, id); !it.ParkedInInbox() {
		t.Fatalf("not parked: %+v", it)
	}
	reviseStoryFile(t, path, "a draft", "ready to start")
	if _, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", path, "--why", "ready now"}, g)
	}); err != nil {
		t.Fatal(err)
	}
	if it := stationOf(t, f, id); !it.ParkedInInbox() {
		t.Fatalf("a revision of a parked story placed it: %+v", it)
	}
	if _, err := stdout(t, func() error { return parkCommand("unpark", []string{id}, g) }); err != nil {
		t.Fatal(err)
	}
	if it := stationOf(t, f, id); it.Station != "code" {
		t.Fatalf("unpark did not run the start gates on the current revision: %+v", it)
	}
}

func TestStoryReviseAC3PlacesAndRunsTheStartGates(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	path := filepath.Join(repo, "stories/waiting.md")
	gatedStory(t, path, "title = \"waiting story\"\n", "a draft")
	id := submit(t, g, path)
	confirmed(t, f, id)
	apply()
	if it := stationOf(t, f, id); !it.InInbox() || it.ParkedInInbox() {
		t.Fatalf("not waiting unparked in the inbox: %+v", it)
	}
	reviseStoryFile(t, path, "title = \"waiting story\"\n", "title = \"waiting story\"\nworkflow = \"delivery\"\n")
	reviseStoryFile(t, path, "a draft", "ready to start")
	out, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", path, "--why", "workflow named and description corrected"}, g)
	})
	if err != nil || !strings.Contains(out, "placed at backlog") {
		t.Fatalf("story revise did not place: %s %v", out, err)
	}
	if it := stationOf(t, f, id); it.Station != "code" {
		t.Fatalf("story revise placed without running the start gates: %+v", it)
	}
}

func TestStoryReviseAC3AC5RefusedInALeasedSession(t *testing.T) {
	f, repo, _ := flowRepo(t, 10)
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	path, _ := writeStory(t, repo, "stories/leased.md", "leased story")
	id := submit(t, g, "--park", path)
	reviseStoryFile(t, path, "## Description\nleased story", "## Description\nleased story, changed")
	before := stationOf(t, f, id).InboxRevision()
	t.Setenv("SATELLE_ITEM", "sto_00000001")
	err := storyCommand(context.Background(), []string{"revise", path, "--why", "from a lease"}, g)
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "SATELLE_ITEM") {
		t.Fatalf("story revise in a leased session: %v", err)
	}
	if after := stationOf(t, f, id).InboxRevision(); after != before {
		t.Fatalf("a refused revise recorded revision %d", after)
	}
}
