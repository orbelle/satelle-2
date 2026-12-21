package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// The driver's action = "rebase" station, with real repositories: a bare
// origin, the control repository app (member self, whose worktrees the
// driver updates) and a developer clone the story is coded in.

const rebaseWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, next = "update" }
update = { action = "rebase", gates = ["unit"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }
`

type rebaseFixture struct {
	t                         *testing.T
	root, origin, repo, other string
	wt, dev                   string
	f                         *factory.Factory
	d                         *driver.Driver
	log                       *strings.Builder
	slots                     string // the test's own gate slot directory
	fetchStory                bool
}

func rebaseRepo(t *testing.T) *rebaseFixture {
	t.Helper()
	return rebaseRepoWith(t, rebaseWorkflow, nil, nil)
}

// rebaseRepoWith is rebaseRepo with its own workflow, extra .satelle files
// and principals (added before the policy is applied).
func rebaseRepoWith(t *testing.T, workflow string, extra map[string]string, principals map[string]kernel.Principal) *rebaseFixture {
	t.Helper()
	// The fixture identity is the process's (TestMain); the train runs in
	// process under the test's own gate slots, so the test may run in parallel.
	x := &rebaseFixture{t: t, root: t.TempDir(), log: &strings.Builder{}}
	testutil.Reap(t, x.root)
	x.slots = t.TempDir()
	x.origin = filepath.Join(x.root, "origin.git")
	git(t, x.root, "init", "-q", "--bare", "-b", "main", x.origin)
	x.repo = filepath.Join(x.root, "app")
	git(t, x.root, "clone", "-q", x.origin, x.repo)
	x.wt = filepath.Join(x.root, "app-wt")
	files := map[string]string{
		".satelle/.gitignore": "runtime/\n*.local.toml\n",
		".satelle/satelle.toml": fmt.Sprintf("name = \"app\"\nmode = \"observe\"\n[members.self]\norigin = %q\nmain = \"main\"\n"+
			"[members.self.commands]\nunit = \"sh check.sh\"\n", x.origin),
		".satelle/gates.toml":              "[gates]\nunit = { kind = \"check\", command = \"unit\", timeout = \"5m\", mode = \"enforce\" }\n",
		".satelle/workflows/delivery.toml": workflow,
		"check.sh":                         "#!/bin/sh\nif [ -e broken ]; then echo 'SATELLE-FINDING broken the tree holds broken'; exit 1; fi\n",
		"README.md":                        "app\n",
	}
	for name, body := range extra {
		files[name] = strings.ReplaceAll(body, "{origin}", x.origin)
	}
	for name, body := range files {
		writeFile(t, filepath.Join(x.repo, name), body)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", "app with a rebase station")
	git(t, x.repo, "push", "-q", "origin", "HEAD:refs/heads/main")
	rev := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(x.repo, ".satelle", "members.local.toml"), fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", x.repo, x.wt))
	x.dev = filepath.Join(x.root, "dev")
	git(t, x.root, "clone", "-q", x.origin, x.dev)
	x.other = filepath.Join(x.root, "other")
	git(t, x.root, "clone", "-q", x.origin, x.other)
	f, err := factory.InitOwned(filepath.Join(x.repo, ".satelle", "runtime"), "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	for name, p := range principals {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(x.repo, rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	x.f = f
	x.d = &driver.Driver{Factory: f, Control: x.repo, Log: x, Installed: func([]string) bool { return false }, SlotDir: x.slots}
	return x
}

func (x *rebaseFixture) Write(p []byte) (int, error) { return x.log.Write(p) }

// coded raises a story and works it through code as the developer (claim,
// worktree, commit files, push, present): code has no gates, so its check
// run moves it to update. It returns the story and its pushed tip.
func (x *rebaseFixture) coded(title string, files map[string]string) (string, string) {
	x.t.Helper()
	return x.codedWith(title, files, "dev", false, nil)
}

// codedWith is coded by actor (on an interactive lease when interactive),
// with a session recorded on the story's tree under the code lease
// (session, when not nil, records it) that stays unresolved after the
// story is presented: a lingering session the rebase must reconcile before
// it touches the tree.
func (x *rebaseFixture) codedWith(title string, files map[string]string, actor string, interactive bool, session func(id string, epoch uint64)) (string, string) {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := x.f.Claim(actor, factory.Claim{Item: id, Interactive: interactive})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	if session != nil {
		session(id, epoch)
	}
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree(actor, id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		writeFile(t, filepath.Join(w.Path, name), body)
	}
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := x.f.Push(actor, id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	if err := x.f.PushConfirmed(actor, id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present(actor, id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if x.fetchStory {
		git(t, x.repo, "fetch", "-q", "origin", w.Branch)
	}
	if _, err := gate.Run(gate.WithSlotDir(t.Context(), x.slots), x.f, x.repo, id, w.Base, rev); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "update" {
		t.Fatalf("%s at %s, not update", id, it.Station)
	}
	return id, rev
}

// advanceMain lands a commit on origin's main from another clone.
func (x *rebaseFixture) advanceMain(name, body string) string {
	t := x.t
	t.Helper()
	git(t, x.other, "pull", "-q", "--ff-only", "origin", "main")
	writeFile(t, filepath.Join(x.other, name), body)
	git(t, x.other, "add", ".")
	git(t, x.other, "commit", "-q", "-m", "main moves: "+name)
	git(t, x.other, "push", "-q", "origin", "HEAD:refs/heads/main")
	return strings.TrimSpace(git(t, x.other, "rev-parse", "HEAD"))
}

func (x *rebaseFixture) sweep() {
	x.t.Helper()
	if err := x.d.Sweep(x.t.Context()); err != nil {
		x.t.Fatalf("sweep: %v\n%s", err, x.log)
	}
	x.d.Wait()
}

func (x *rebaseFixture) state() *factory.State {
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *rebaseFixture) remoteTip(branch string) string {
	out := strings.Fields(git(x.t, x.repo, "ls-remote", x.origin, "refs/heads/"+branch))
	if len(out) == 0 {
		return ""
	}
	return out[0]
}

// AC2, AC5: main moved since the story branched and merges cleanly: the
// driver merges it into story/<id> in the story's worktree under the
// driver's Git identity, pushes with a lease, records the new tip, base and
// presentation, runs the station's gate on the updated revision and moves
// the story on, its review bound to the updated revision and new main.
func TestRebaseMergesMainIntoTheStoryBranch(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, from := x.coded("Add a feature", map[string]string{"feature.txt": "feature\n"})
	main := x.advanceMain("NEWS.md", "news\n")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	merged := it.Git.Pushed
	if it.Station != "approved" || merged == from || it.Git.Base != main {
		t.Fatalf("%s at %s, pushed %s (was %s), base %s (main %s)\n%s", id, it.Station, merged, from, it.Git.Base, main, x.log)
	}
	if tip := x.remoteTip("story/" + id); tip != merged {
		t.Fatalf("origin story/%s at %s, recorded %s", id, tip, merged)
	}
	parents := strings.Fields(git(t, x.repo, "rev-list", "--parents", "-n", "1", merged))
	if len(parents) != 3 || parents[1] != from || parents[2] != main {
		t.Fatalf("merge parents %v, want %s and %s", parents, from, main)
	}
	if who := strings.TrimSpace(git(t, x.repo, "log", "-1", "--format=%an <%ae>|%cn <%ce>", merged)); who !=
		kernel.DefaultGitName+" <"+kernel.DefaultGitEmail+">|"+kernel.DefaultGitName+" <"+kernel.DefaultGitEmail+">" {
		t.Fatalf("merge made as %s, not the driver identity", who)
	}
	tree := filepath.Join(x.wt, id)
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != merged {
		t.Fatalf("worktree at %s, not %s", head, merged)
	}
	if status := strings.TrimSpace(git(t, tree, "status", "--porcelain", "--untracked-files=no")); status != "" {
		t.Fatalf("worktree left dirty: %s", status)
	}
	if rebases := events(s, id, factory.OpRebase); len(rebases) != 1 || !strings.Contains(rebases[0].Evidence, `"merged":true`) {
		t.Fatalf("driver.rebase events: %+v", rebases)
	}
	var checked bool
	for _, e := range events(s, id, factory.OpGateResult) {
		var r factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && e.Station == "update" && r.Gate == "unit" {
			checked = r.Result == "pass" && r.Revision == merged && r.Base == main
		}
	}
	if !checked {
		t.Fatalf("the update station's gate did not pass on the merged revision\n%s", x.log)
	}
	// AC5: what the next review sees is the updated revision on the new main.
	if pres, ok := s.ReviewPresentation(id); !ok || pres.Revision != merged || pres.Base != main {
		t.Fatalf("review presentation %+v (%v)", pres, ok)
	}
	if diff := git(t, x.repo, "diff", "--name-only", main, merged); strings.TrimSpace(diff) != "feature.txt" {
		t.Fatalf("review diff %s..%s holds %q, not only the story's change", main, merged, diff)
	}
}

// AC3: a branch that already contains main is not merged again: no merge
// commit, the tip stays and the story moves on once its gate passes.
func TestRebaseLeavesAnUpToDateBranch(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, from := x.coded("Up to date", map[string]string{"fresh.txt": "fresh\n"})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "approved" || it.Git.Pushed != from || x.remoteTip("story/"+id) != from {
		t.Fatalf("%s at %s, pushed %s, origin %s, want %s\n%s", id, it.Station, it.Git.Pushed, x.remoteTip("story/"+id), from, x.log)
	}
	if merges := strings.TrimSpace(git(t, x.repo, "rev-list", "--merges", "--count", from)); merges != "0" {
		t.Fatalf("%s merge commits on the branch", merges)
	}
	if rebases := events(s, id, factory.OpRebase); len(rebases) != 1 || !strings.Contains(rebases[0].Evidence, `"merged":false`) {
		t.Fatalf("driver.rebase events: %+v", rebases)
	}
}

// AC4: a branch that conflicts with main is aborted (the tree clean at its
// tip), the conflict output kept as evidence, and the story returns to code
// with a finding naming each conflicting path exactly (one holding a
// space too); nothing is reviewed.
func TestRebaseReturnsAConflictToCode(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	spaced := "docs/read me.md"
	id, from := x.coded("Rename the app", map[string]string{"README.md": "the story's app\n", spaced: "the story's notes\n"})
	x.advanceMain("README.md", "main's app\n")
	x.advanceMain(spaced, "main's notes\n")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "code" || it.Hold != nil || it.Rejections["update"] != 1 || it.Git.Pushed != from || x.remoteTip("story/"+id) != from {
		t.Fatalf("%s at %s, hold %v, rejections %v, pushed %s, want %s\n%s", id, it.Station, it.Hold, it.Rejections, it.Git.Pushed, from, x.log)
	}
	tree := filepath.Join(x.wt, id)
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != from {
		t.Fatalf("worktree at %s after the abort, not %s", head, from)
	}
	if status := strings.TrimSpace(git(t, tree, "status", "--porcelain", "--untracked-files=no")); status != "" {
		t.Fatalf("worktree left dirty after the abort: %s", status)
	}
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatal(err)
	}
	returns := events(s, id, factory.OpReturn)
	if len(returns) != 1 {
		t.Fatalf("returns: %+v", returns)
	}
	var ret struct {
		Failed []struct {
			Gate     string
			Output   string
			Paths    []string
			Findings []factory.Finding
		}
	}
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ret); err != nil || len(ret.Failed) != 1 || len(ret.Failed[0].Findings) != 1 ||
		!strings.Contains(ret.Failed[0].Findings[0].Text, "README.md") || !strings.Contains(ret.Failed[0].Findings[0].Text, spaced) {
		t.Fatalf("return evidence: %s", returns[0].Evidence)
	}
	// AC4: the paths are read NUL-separated, never split at whitespace.
	if paths := ret.Failed[0].Paths; !slices.Equal(paths, []string{"README.md", spaced}) {
		t.Fatalf("conflicting paths %q, want README.md and %q", paths, spaced)
	}
	out, err := x.f.Blob(ret.Failed[0].Output)
	if err != nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("conflict evidence %q: %v", out, err)
	}
	for _, e := range events(s, id, factory.OpGateResult) {
		if e.Station != "code" {
			t.Fatalf("a gate ran after the conflict: %+v", e)
		}
	}
	if len(events(s, id, factory.OpLaunch)) != 0 {
		t.Fatal("a session was launched for the conflicting story")
	}
}

// AC6: a fetch or push that fails is a driver.wait: no round, no return,
// no hold, and a later sweep updates the story.
func TestRebaseWaitsOnTransientGitFailures(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, from := x.coded("Survive outages", map[string]string{"outage.txt": "outage\n"})
	main := x.advanceMain("NEWS.md", "news\n")
	waited := func(want string) {
		t.Helper()
		s := x.state()
		it := s.Items[id]
		if it.Station != "update" || it.Hold != nil || len(it.Rejections) != 0 || it.Git.Pushed != from || it.CheckWait == nil ||
			!strings.Contains(it.CheckWait.Cause, want) || len(events(s, id, factory.OpReturn)) != 0 {
			t.Fatalf("after a failed %s: %+v wait %+v\n%s", want, it, it.CheckWait, x.log)
		}
		if w := events(s, id, factory.OpDriverWait); len(w) == 0 || !strings.Contains(w[len(w)-1].Evidence, want) {
			t.Fatalf("no driver.wait for %s: %+v", want, w)
		}
	}
	// The origin is unreachable: the fetch fails.
	gone := x.origin + ".gone"
	if err := os.Rename(x.origin, gone); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	waited("cannot be fetched")
	if err := os.Rename(gone, x.origin); err != nil {
		t.Fatal(err)
	}
	// The origin refuses story pushes: the merge is not kept.
	hook := filepath.Join(x.origin, "hooks", "pre-receive")
	writeFile(t, hook, "#!/bin/sh\necho refused >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	waited("cannot be pushed")
	if head := strings.TrimSpace(git(t, filepath.Join(x.wt, id), "rev-parse", "HEAD")); head != from {
		t.Fatalf("worktree kept an unpushed merge: %s", head)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	it := x.state().Items[id]
	if it.Station != "approved" || it.Git.Base != main || it.Git.Pushed == from || x.remoteTip("story/"+id) != it.Git.Pushed {
		t.Fatalf("after the outages: %s pushed %s base %s\n%s", it.Station, it.Git.Pushed, it.Git.Base, x.log)
	}
}
