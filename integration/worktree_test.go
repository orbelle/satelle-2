package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// worktreeRepo is appliedRepo with the policy applied, an origin to push to,
// a second story, and member self declared with a worktree root beside the
// checkout.
func worktreeRepo(t *testing.T, c *cli) (repo, project, root string, stories []string) {
	t.Helper()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.com",
		"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.com"} {
		t.Setenv(k, v)
	}
	repo, project, first := appliedRepo(t, c)
	commit(t, repo, "delivery policy")
	c.expect(0, repo, "policy", "apply", "main")
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	git(t, filepath.Dir(repo), "init", "-q", "--bare", "-b", "main", origin)
	git(t, repo, "remote", "add", "origin", origin)
	git(t, repo, "push", "-q", "origin", "main")
	second := strings.TrimSpace(c.expect(0, repo, "story", "new", writeTemp(t, "+++\ntitle = \"second\"\n+++\n")))
	root = filepath.Join(filepath.Dir(repo), "app-wt")
	if out := c.expect(2, repo, "open", first, "--no-launch"); !strings.Contains(out, "satelle member add self") {
		t.Fatalf("an undeclared worktree root must name the repair: %s", out)
	}
	c.expect(0, repo, "member", "add", "self", "--checkout", repo, "--worktrees", root)
	c.expect(2, repo, "member", "add", "ghost", "--checkout", repo, "--worktrees", root)
	if local, _ := os.ReadFile(filepath.Join(project, "members.local.toml")); !strings.Contains(string(local), root) {
		t.Fatalf("members.local.toml: %s", local)
	}
	return repo, project, root, []string{first, second}
}

func snapshotOf(t *testing.T, project string) *factory.State {
	t.Helper()
	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eventsOf(s *factory.State, op, subject string) []string {
	var out []string
	for _, e := range s.Events {
		if e.Operation == op && (subject == "" || e.Subject == subject) {
			out = append(out, e.Evidence)
		}
	}
	return out
}

// Stage 4: two stories of one member open at once, each in its own worktree
// on its own branch; commit, push (the story branch only) and done act on
// the lease found from the working directory; done presents the pushed tip
// and returns at once.
func TestParallelStoryWorktreesCommitPushDone(t *testing.T) {
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	wt := map[string]string{}
	for _, id := range ids {
		out := c.expect(0, repo, "open", id, "--no-launch")
		wt[id] = filepath.Join(root, id)
		if !strings.Contains(out, wt[id]) || !strings.Contains(out, "story/"+id) {
			t.Fatalf("open: %s", out)
		}
		if b := strings.TrimSpace(git(t, wt[id], "branch", "--show-current")); b != "story/"+id {
			t.Fatalf("%s is on %q", wt[id], b)
		}
		if _, err := os.Stat(filepath.Join(project, "runtime", "leases", id+".json")); err != nil {
			t.Fatalf("lease file: %v", err)
		}
	}
	if out := c.expect(2, repo, "open", ids[0], "--no-launch"); !strings.Contains(out, "lease") {
		t.Fatalf("a second open of a leased story: %s", out)
	}
	s := snapshotOf(t, project)
	for _, id := range ids {
		it := s.Items[id]
		if it.Lease == nil || !it.Lease.Interactive || it.Git == nil || it.Git.Branch != "story/"+id || it.Git.Base == "" {
			t.Fatalf("%s: lease %+v git %+v", id, it.Lease, it.Git)
		}
	}

	// Commands outside a story worktree are refused with the reason.
	if out := c.expect(2, repo, "commit", "-m", "x"); !strings.Contains(out, "story worktree") {
		t.Fatal(out)
	}

	// Story one: commit, done before push is refused, push, done.
	a := wt[ids[0]]
	writeFile(t, filepath.Join(a, "feature.go"), "package app\n")
	c.expect(2, a, "commit", "-m", "nothing staged")
	git(t, a, "add", "feature.go")
	c.expect(0, a, "commit", "-m", "feature")
	head := strings.TrimSpace(git(t, a, "rev-parse", "HEAD"))
	if out := c.expect(2, a, "done"); !strings.Contains(out, "satelle push") {
		t.Fatalf("done before push: %s", out)
	}
	c.expect(0, a, "push")
	if remote := strings.TrimSpace(git(t, repo, "ls-remote", "origin", "refs/heads/story/"+ids[0])); !strings.HasPrefix(remote, head) {
		t.Fatalf("origin story branch %q, want %s", remote, head)
	}
	if remote := strings.TrimSpace(git(t, repo, "ls-remote", "origin", "refs/heads/main")); strings.HasPrefix(remote, head) {
		t.Fatal("push moved main")
	}
	writeFile(t, filepath.Join(a, "scratch.txt"), "x")
	if out := c.expect(2, a, "done"); !strings.Contains(out, "not clean") {
		t.Fatalf("done with an untracked file: %s", out)
	}
	os.Remove(filepath.Join(a, "scratch.txt"))
	if out := c.expect(0, a, "done"); !strings.Contains(out, "presented "+ids[0]) {
		t.Fatalf("done: %s", out)
	}
	s = snapshotOf(t, project)
	p, ok := s.PresentedRevision(ids[0])
	if !ok || p.Revision != head || p.Station != "code" || p.Epoch == 0 || p.Base == "" || p.Policy != s.Policy.Revision {
		t.Fatalf("presented: %+v %v", p, ok)
	}
	if it := s.Items[ids[0]]; it.Lease != nil {
		t.Fatalf("done must end the lease: %+v", it.Lease)
	}
	if _, err := os.Stat(filepath.Join(project, "runtime", "leases", ids[0]+".json")); !os.IsNotExist(err) {
		t.Fatalf("done left the lease file: %v", err)
	}
	if out := c.expect(2, a, "push"); !strings.Contains(out, "lease") {
		t.Fatalf("push after done: %s", out)
	}

	// Story two, at the same time: an out-of-scope commit is recorded as
	// would_refuse (observe) and still made.
	b := wt[ids[1]]
	writeFile(t, filepath.Join(b, ".satelle", "notes.md"), "n\n")
	writeFile(t, filepath.Join(b, "other.go"), "package app\n")
	git(t, b, "add", "-f", ".satelle/notes.md", "other.go")
	if out := c.expect(0, b, "commit", "-m", "notes"); !strings.Contains(out, "would refuse") {
		t.Fatalf("observe commit: %s", out)
	}
	refusals := eventsOf(snapshotOf(t, project), factory.OpWouldRefuse, ids[1])
	if len(refusals) != 1 || !strings.Contains(refusals[0], `"command":"commit"`) || !strings.Contains(refusals[0], ".satelle/notes.md") ||
		strings.Contains(refusals[0], "other.go") {
		t.Fatalf("would_refuse: %v", refusals)
	}

	// The frame shows one story at its gates and one running.
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, st := range fr.Stories {
		states[st.ID] = st.State
	}
	if states[ids[0]] != "gates" || states[ids[1]] != "running" {
		t.Fatalf("frame states: %v", states)
	}
}

// A remote story branch that moved without a recorded push is a fault with
// cause diverged: nothing is pushed or merged, the remote tip is kept as an
// orphan branch, and in observe mode the story is not held.
func TestDivergedPushIsRecordedAndKept(t *testing.T) {
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	// Someone else writes the story branch on origin.
	writeFile(t, filepath.Join(repo, "elsewhere.txt"), "x")
	git(t, repo, "switch", "-q", "-c", "elsewhere")
	foreign := commit(t, repo, "foreign")
	git(t, repo, "push", "-q", "origin", "elsewhere:refs/heads/story/"+id)
	git(t, repo, "switch", "-q", "main")
	writeFile(t, filepath.Join(wt, "mine.txt"), "y")
	git(t, wt, "add", "mine.txt")
	c.expect(0, wt, "commit", "-m", "mine")
	out := c.expect(2, wt, "push")
	if !strings.Contains(out, "diverged") {
		t.Fatalf("push: %s", out)
	}
	if remote := strings.TrimSpace(git(t, repo, "ls-remote", "origin", "refs/heads/story/"+id)); !strings.HasPrefix(remote, foreign) {
		t.Fatalf("the diverged remote was overwritten: %s", remote)
	}
	s := snapshotOf(t, project)
	faults := eventsOf(s, factory.OpFault, id)
	if len(faults) != 1 || !strings.Contains(faults[0], `"cause":"diverged"`) || !strings.Contains(faults[0], foreign) {
		t.Fatalf("faults: %v", faults)
	}
	it := s.Items[id]
	if it.Hold != nil || it.Lease == nil || it.Git.Pushed != "" {
		t.Fatalf("observe: recorded, not held: hold %+v lease %+v git %+v", it.Hold, it.Lease, it.Git)
	}
	orphan := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+id+"-1"))
	if orphan != foreign {
		t.Fatalf("orphan branch at %s, want %s", orphan, foreign)
	}
}

// The first hook event from a leased worktree binds its session to the
// lease; another session in the same worktree is unbound-session; writes
// outside the station scope are outside-scope. All observe.
func TestHookFromWorktreeBindsTheSession(t *testing.T) {
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	hook := func(session, event, tool, path string) string {
		t.Helper()
		in, _ := json.Marshal(map[string]any{"session_id": session, "cwd": wt, "hook_event_name": event,
			"tool_name": tool, "tool_input": map[string]any{"file_path": path, "content": "x"}})
		cmd := exec.Command(c.bin, "hook", "claude", event)
		cmd.Dir, cmd.Stdin = wt, strings.NewReader(string(in))
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+wt)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("hook %s: %v %s", event, err, out)
		}
		return string(out)
	}
	if out := hook("sess-a", "SessionStart", "", ""); !strings.Contains(out, id) {
		t.Fatalf("the bound session's context must name its story: %s", out)
	}
	s := snapshotOf(t, project)
	if l := s.Items[id].Lease; l == nil || l.Session != "sess-a" {
		t.Fatalf("lease after the first hook event: %+v", l)
	}
	hook("sess-a", "PreToolUse", "Write", filepath.Join(wt, "in-scope.go"))
	hook("sess-a", "PreToolUse", "Write", filepath.Join(wt, ".satelle", "x.toml"))
	hook("sess-b", "PreToolUse", "Write", filepath.Join(wt, "in-scope.go"))
	var rules []string
	for _, e := range snapshotOf(t, project).Events {
		if e.Operation == factory.OpWouldRefuse {
			var ev struct{ Rule string }
			json.Unmarshal([]byte(e.Evidence), &ev)
			rules = append(rules, e.Session+":"+ev.Rule)
		}
	}
	// .satelle/ is a protected path before it is out of scope.
	if got := strings.Join(rules, ","); got != "sess-a:protected-path,sess-b:unbound-session" {
		t.Fatalf("would_refuse: %s", got)
	}
	if l := snapshotOf(t, project).Items[id].Lease; l == nil || l.Session != "sess-a" {
		t.Fatalf("another session must not take the binding: %+v", l)
	}
}

// open without --no-launch runs the harness in the worktree with the item in
// its environment, and releases the lease when it ends without done.
func TestOpenLaunchesInTheWorktreeAndReleases(t *testing.T) {
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[1]
	mark := filepath.Join(testutil.TempDir(t), "seen")
	out := c.expect(0, repo, "open", id, "--", "sh", "-c", `printf '%s %s %s' "$SATELLE_ITEM" "$SATELLE_EPOCH" "$PWD" > "$0"`, mark)
	if !strings.Contains(out, "released "+id) {
		t.Fatalf("open: %s", out)
	}
	got, err := os.ReadFile(mark)
	if err != nil || string(got) != id+" 1 "+filepath.Join(root, id) {
		t.Fatalf("launched with %q %v", got, err)
	}
	s := snapshotOf(t, project)
	if s.Items[id].Lease != nil {
		t.Fatalf("lease not released: %+v", s.Items[id].Lease)
	}
	if _, err := os.Stat(filepath.Join(project, "runtime", "leases", id+".json")); !os.IsNotExist(err) {
		t.Fatalf("lease file left: %v", err)
	}
	// The worktree and branch stay; opening again reuses them at a new epoch.
	if out := c.expect(0, repo, "open", id, "--no-launch"); !strings.Contains(out, "epoch 2") {
		t.Fatalf("reopen: %s", out)
	}
	// open is an operator's act, refused under an item's lease.
	if code, _, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=" + id}, "open", ids[0], "--no-launch"); code != 2 || !strings.Contains(errOut, "SATELLE_ITEM") {
		t.Fatalf("open under a lease: %d %s", code, errOut)
	}
}
