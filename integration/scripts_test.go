package integration

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

// factoryTrainRepo is a factory layout: the control repository control
// holds .satelle/ (and the pack's scripts) and is not a member; stories sit
// on member app, whose origin and checkout have no .satelle/ at all. The
// member's commands reach the scripts only through {scripts}.
func factoryTrainRepo(t *testing.T) *trainFixture {
	t.Helper()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.com",
		"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.com", "XDG_CACHE_HOME": t.TempDir()} {
		t.Setenv(k, v)
	}
	x := &trainFixture{t: t, root: testutil.TempDir(t), log: &strings.Builder{}, member: "app"}
	x.now.Store(time.Now().UnixMilli())
	x.origin = filepath.Join(x.root, "app.git")
	git(t, x.root, "init", "-q", "--bare", "-b", "main", x.origin)
	seed := filepath.Join(x.root, "seed")
	git(t, x.root, "clone", "-q", x.origin, seed)
	writeFile(t, filepath.Join(seed, "README.md"), "app\n")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-q", "-m", "app")
	git(t, seed, "push", "-q", "origin", "HEAD:refs/heads/main")
	pack, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := fs.ReadFile(pack, "scripts/land.sh")
	release, _ := fs.ReadFile(pack, "workflows/release.toml")
	x.repo = filepath.Join(x.root, "control")
	git(t, x.root, "init", "-q", "-b", "main", x.repo)
	files := map[string]string{
		".satelle/.gitignore": "runtime/\n*.local.toml\n",
		".satelle/satelle.toml": fmt.Sprintf("name = \"factory\"\nmode = \"observe\"\n[members.self]\nmain = \"main\"\n"+
			"[members.app]\norigin = %q\nmain = \"main\"\ndefault_workflow = \"delivery\"\n"+
			"[members.app.commands]\nintegration = \"sh {scripts}/check.sh\"\nland = \"sh {scripts}/land.sh {sha} {main} {remote}\"\n", "git@example.com:me/app.git"),
		".satelle/gates.toml":              "[gates]\nintegration = { kind = \"check\", command = \"integration\", timeout = \"5m\", mode = \"enforce\" }\n",
		".satelle/workflows/delivery.toml": "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations]\ncode = { role = \"developer\", task = \"code\", worktree = true, next = \"approved\" }\napproved = { wait = \"candidate\", next = \"done\" }\ndone = { terminal = true }\n",
		".satelle/workflows/release.toml":  string(release),
		".satelle/scripts/land.sh":         string(script),
		".satelle/scripts/check.sh":        trainCheck,
	}
	for name, body := range files {
		writeFile(t, filepath.Join(x.repo, name), body)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", "factory with the release train")
	x.rev = strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	x.wt = x.machine(x.repo, filepath.Join(x.root, "app"))
	x.dev = filepath.Join(x.root, "dev")
	git(t, x.root, "clone", "-q", x.origin, x.dev)
	x.f = x.ledger(filepath.Join(x.repo, ".satelle", "runtime"))
	return x
}

// machine maps member app on a host whose control checkout is control to a
// fresh clone of the member origin at app; it returns the worktree root.
func (x *trainFixture) machine(control, app string) string {
	git(x.t, x.root, "clone", "-q", x.origin, app)
	writeFile(x.t, filepath.Join(control, ".satelle", "members.local.toml"),
		fmt.Sprintf("[members.app]\ncheckout = %q\nworktrees = %q\n", app, app+"-wt"))
	return app + "-wt"
}

// AC3, AC2, AC5: in a factory whose member checkout is a separate
// repository without .satelle/, the train runs its integration check and
// lands with {scripts}, from the applied policy revision's objects: the
// control working tree's edited scripts never run, satelle.toml names no
// absolute path, and a second machine whose paths differ lands the same way.
func TestFactoryTrainLandsWithAppliedScripts(t *testing.T) {
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	x := factoryTrainRepo(t)
	settings, err := os.ReadFile(filepath.Join(x.repo, ".satelle", "satelle.toml"))
	if err != nil || strings.Contains(string(settings), x.root) || strings.Contains(string(settings), ".satelle/scripts") {
		t.Fatalf("satelle.toml names a path: %s %v", settings, err)
	}
	// The control working tree's copies differ from the applied revision:
	// running either would fail the train.
	for _, name := range []string{"land.sh", "check.sh"} {
		writeFile(t, filepath.Join(x.repo, ".satelle", "scripts", name), "#!/bin/sh\necho working tree copy ran; exit 9\n")
	}
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(x.train(x.f, "satelle", x.repo))
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 || !cs[0].Done || cs[0].Train.Landed == "" || x.remoteMain() != cs[0].Train.Landed || !s.Items[a].Done {
		t.Fatalf("the factory train did not land: %+v\n%s", cs, x.logged())
	}
	if strings.Contains(x.logged(), "working tree copy ran") {
		t.Fatalf("a working tree script ran:\n%s", x.logged())
	}
	if _, err := os.Stat(filepath.Join(x.root, "app", ".satelle")); !os.IsNotExist(err) {
		t.Fatalf("the member checkout has .satelle/: %v", err)
	}
	// Another machine: its own control clone and member checkout, at other
	// paths, under the same satelle.toml.
	m2 := filepath.Join(x.root, "machine2")
	control2 := filepath.Join(m2, "control")
	git(t, x.root, "clone", "-q", x.repo, control2)
	x.wt = x.machine(control2, filepath.Join(m2, "app"))
	b := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(x.train(x.f, "satelle", control2))
	s = x.state(x.f)
	if !s.Items[b].Done || s.Items[b].Revision != x.remoteMain() {
		t.Fatalf("the second machine did not land %s: %+v main %s\n%s", b, s.Items[b], x.remoteMain(), x.logged())
	}
	if strings.Contains(x.logged(), "working tree copy ran") || strings.Contains(x.logged(), "not run") {
		t.Fatalf("scripts not materialised:\n%s", x.logged())
	}
	if !strings.Contains(x.logged(), "tested at integration-tests") || !strings.Contains(x.logged(), "/land.sh '") {
		t.Fatalf("the check or the land did not run through {scripts}:\n%s", x.logged())
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "satelle-scripts-*")); len(left) != 0 {
		t.Fatalf("materialised scripts left behind: %v", left)
	}
}
