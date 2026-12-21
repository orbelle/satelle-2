package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// worktreeRepo is appliedRepo with the policy applied, an origin to push to,
// a second story, and member self declared with a worktree root beside the
// checkout.
func worktreeRepo(t *testing.T, c *cli) (repo, project, root string, stories []string) {
	t.Helper()
	return worktreeRepoWith(t, c, nil)
}

// worktreeRepoWith is worktreeRepo with edit applied to the policy files
// before they are committed and applied.
func worktreeRepoWith(t *testing.T, c *cli, edit func(project string)) (repo, project, root string, stories []string) {
	t.Helper()
	// The fixture identity is the process's (TestMain).
	repo, project, first := appliedRepo(t, c)
	if edit != nil {
		edit(project)
	}
	commit(t, repo, "delivery policy")
	c.expect(0, repo, "policy", "apply", "main")
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	git(t, filepath.Dir(repo), "init", "-q", "--bare", "-b", "main", origin)
	git(t, repo, "remote", "add", "origin", origin)
	git(t, repo, "push", "-q", "origin", "main")
	second := c.confirm(repo, c.expect(0, repo, "story", "new", writeTemp(t, "+++\ntitle = \"second\"\n+++\n")))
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
	runtime := filepath.Join(project, "runtime")
	s, err := factory.ReadSnapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	x, err := (&factory.Factory{Dir: runtime}).Expiries()
	if err != nil {
		t.Fatal(err)
	}
	return factory.Overlaid(s, x)
}

func eventsOf(s *factory.State, op, subject string) []string {
	var out []string
	obs, _ := s.Observations()
	if s.Reduced() {
		obs = factory.AsObserved(s.HeldEvents())
	}
	for _, e := range obs {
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
	t.Parallel()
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
	t.Parallel()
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

// A push the hub recorded that never reached origin (recorded during a hub
// outage) leaves origin behind the recorded tip: its tip is an ancestor of
// the recorded tip, or the branch is missing. satelle push fast-forwards
// origin to the recorded tip, then pushes the new HEAD; no fault, no orphan.
func TestPushFastForwardsAnOriginBehindTheRecordedTip(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	ref := "refs/heads/story/" + id
	commitIn := func(name string) string {
		t.Helper()
		writeFile(t, filepath.Join(wt, name), name)
		git(t, wt, "add", name)
		c.expect(0, wt, "commit", "-m", name)
		return strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	}
	originAt := func() string {
		t.Helper()
		sha, _, _ := strings.Cut(strings.TrimSpace(git(t, repo, "ls-remote", "origin", ref)), "\t")
		return sha
	}
	a := commitIn("a.txt")
	c.expect(0, wt, "push")
	b := commitIn("b.txt")
	c.expect(0, wt, "push")
	// Origin falls back to a, an ancestor of the recorded b.
	git(t, repo, "push", "-q", "--force", "origin", a+":"+ref)
	out := c.expect(0, wt, "push")
	if !strings.Contains(out, "behind the recorded tip") || originAt() != b {
		t.Fatalf("a no-op push over an origin behind the recorded tip: origin %s, want %s: %s", originAt(), b, out)
	}
	// Behind again, with a new commit: fast-forward to b, then push c.
	git(t, repo, "push", "-q", "--force", "origin", a+":"+ref)
	cc := commitIn("c.txt")
	if out := c.expect(0, wt, "push"); !strings.Contains(out, "fast-forwarded") || originAt() != cc {
		t.Fatalf("push over an origin behind the recorded tip: origin %s, want %s: %s", originAt(), cc, out)
	}
	// The branch is gone from origin: it holds nothing the recorded tip lacks.
	git(t, repo, "push", "-q", "origin", "--delete", ref)
	if out := c.expect(0, wt, "push"); !strings.Contains(out, "was missing") || !strings.Contains(out, "recreated it at the recorded tip") || originAt() != cc {
		t.Fatalf("push over a missing origin branch: origin %s, want %s: %s", originAt(), cc, out)
	}
	s := snapshotOf(t, project)
	if faults := eventsOf(s, factory.OpFault, id); len(faults) != 0 {
		t.Fatalf("an origin behind the recorded tip recorded faults: %v", faults)
	}
	if it := s.Items[id]; it.Git.Pushed != cc {
		t.Fatalf("recorded tip %s, want %s", it.Git.Pushed, cc)
	}
	if out := git(t, wt, "branch", "--list", "orphan/*"); strings.TrimSpace(out) != "" {
		t.Fatalf("orphan branches kept: %s", out)
	}
}

// Review of 09e93c0f, P1: with origin behind the recorded tip, a HEAD that
// does not descend from the recorded tip (cut from origin's older tip) is
// refused before anything is pushed, naming the repair: the catch-up never
// lets the push replace the recorded tip with other history.
func TestPushRefusesAHeadOffTheRecordedHistoryWhenOriginIsBehind(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	ref := "refs/heads/story/" + id
	commitIn := func(name string) string {
		t.Helper()
		writeFile(t, filepath.Join(wt, name), name)
		git(t, wt, "add", name)
		c.expect(0, wt, "commit", "-m", name)
		return strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	}
	a := commitIn("a.txt")
	c.expect(0, wt, "push")
	m := commitIn("m.txt")
	c.expect(0, wt, "push")
	// Origin falls back to a; HEAD is cut from a, beside the recorded m.
	git(t, repo, "push", "-q", "--force", "origin", a+":"+ref)
	git(t, wt, "reset", "-q", "--hard", a)
	off := commitIn("off.txt")
	out := c.expect(2, wt, "push")
	if !strings.Contains(out, "does not descend from the recorded tip") || !strings.Contains(out, "rebase") || !strings.Contains(out, "nothing was pushed") {
		t.Fatalf("push of a HEAD off the recorded history: %s", out)
	}
	if got, _, _ := strings.Cut(strings.TrimSpace(git(t, repo, "ls-remote", "origin", ref)), "\t"); got != a {
		t.Fatalf("origin moved to %s, want it left at %s (HEAD %s, recorded %s)", got, a, off, m)
	}
	s := snapshotOf(t, project)
	if it := s.Items[id]; it.Git.Pushed != m {
		t.Fatalf("recorded tip %s, want %s kept", it.Git.Pushed, m)
	}
	if faults := eventsOf(s, factory.OpFault, id); len(faults) != 0 {
		t.Fatalf("faults: %v", faults)
	}
	// The repair: rebase onto the recorded tip, then push.
	git(t, wt, "rebase", "-q", m)
	head := strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	if out := c.expect(0, wt, "push"); !strings.Contains(out, "fast-forwarded") {
		t.Fatalf("push after the rebase: %s", out)
	}
	if got, _, _ := strings.Cut(strings.TrimSpace(git(t, repo, "ls-remote", "origin", ref)), "\t"); got != head {
		t.Fatalf("origin at %s, want the rebased HEAD %s", got, head)
	}
}

// Origin ahead of the recorded tip (it holds a commit the recorded tip does
// not contain, even one built on it) stays diverged.
func TestPushOverAnOriginAheadOfTheRecordedTipIsDiverged(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, "a.txt"), "a")
	git(t, wt, "add", "a.txt")
	c.expect(0, wt, "commit", "-m", "a")
	c.expect(0, wt, "push")
	a := strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	git(t, repo, "switch", "-q", "-c", "ahead", a)
	writeFile(t, filepath.Join(repo, "foreign.txt"), "x")
	foreign := commit(t, repo, "foreign on top of the recorded tip")
	git(t, repo, "push", "-q", "origin", "ahead:refs/heads/story/"+id)
	git(t, repo, "switch", "-q", "main")
	if out := c.expect(2, wt, "push"); !strings.Contains(out, "diverged") {
		t.Fatalf("push over an origin ahead of the recorded tip: %s", out)
	}
	faults := eventsOf(snapshotOf(t, project), factory.OpFault, id)
	if len(faults) != 1 || !strings.Contains(faults[0], `"cause":"diverged"`) || !strings.Contains(faults[0], foreign) {
		t.Fatalf("faults: %v", faults)
	}
	if got := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+id+"-1")); got != foreign {
		t.Fatalf("orphan branch at %s, want %s", got, foreign)
	}
}

// The first hook event from a leased worktree binds its session to the
// lease; another session in the same worktree is unbound-session; writes
// outside the station scope are outside-scope. All observe.
func TestHookFromWorktreeBindsTheSession(t *testing.T) {
	t.Parallel()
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
		cmd.Env = commandEnv(t, "CLAUDE_PROJECT_DIR="+wt)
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
	refusals, err := snapshotOf(t, project).Observations(factory.OpWouldRefuse) // in the observation log
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range refusals {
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
	// Once bound, commands run in the worktree are the bound session's acts.
	writeFile(t, filepath.Join(wt, ".satelle", "note.md"), "n\n")
	git(t, wt, "add", "-f", ".satelle/note.md")
	c.expect(0, wt, "commit", "-m", "note")
	var commitRefusal *factory.Event
	for _, e := range snapshotOf(t, project).Events {
		if e.Operation == factory.OpWouldRefuse && strings.Contains(e.Evidence, `"command":"commit"`) {
			commitRefusal = &e
		}
	}
	if commitRefusal == nil || commitRefusal.Session != "sess-a" {
		t.Fatalf("a command in a bound worktree must be the bound session's act: %+v", commitRefusal)
	}
}

// runHook runs satelle hook claude EVENT as a harness in dir would, with
// extra environment (a launched session's identity).
func runHook(t *testing.T, bin, dir string, env []string, session, event, tool, path string) string {
	t.Helper()
	in, _ := json.Marshal(map[string]any{"session_id": session, "cwd": dir, "hook_event_name": event,
		"tool_name": tool, "tool_input": map[string]any{"file_path": path, "content": "x", "command": "true"}})
	cmd := exec.Command(bin, "hook", "claude", event)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(string(in))
	cmd.Env = commandEnv(t, append([]string{"CLAUDE_PROJECT_DIR=" + dir}, env...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("hook %s must exit 0: %v %s", event, err, out)
	}
	return string(out)
}

// Rework item 1: after a story's first launch ends and it is opened again
// (epoch 2), the old child's identity is refused by commit, push and done,
// and its hooks neither bind nor renew; a child of another live story is
// refused in this story's worktree. Nothing they try is recorded.
func TestStaleOrForeignLaunchIsRefused(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id, other := ids[0], ids[1]
	mark := filepath.Join(testutil.TempDir(t), "identity")
	c.expect(0, repo, "open", id, "--", "sh", "-c", `printf '%s %s' "$SATELLE_ITEM" "$SATELLE_EPOCH" > "$0"`, mark)
	if got, _ := os.ReadFile(mark); string(got) != id+" 1" {
		t.Fatalf("first launch identity %q", got)
	}
	c.expect(0, repo, "open", id, "--no-launch")
	c.expect(0, repo, "open", other, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, "x.go"), "package app\n")
	git(t, wt, "add", "x.go")
	c.expect(0, wt, "commit", "-m", "x")
	before := len(snapshotOf(t, project).Events)
	stale := []string{"SATELLE_ITEM=" + id, "SATELLE_EPOCH=1"}
	foreign := []string{"SATELLE_ITEM=" + other, "SATELLE_EPOCH=1"}
	for _, env := range [][]string{stale, foreign} {
		for _, args := range [][]string{{"push"}, {"done"}, {"commit", "-m", "y"}} {
			code, _, errOut := c.exec(wt, "", env, args...)
			if code != 2 || !strings.Contains(errOut, "launched for") {
				t.Fatalf("%v under %v: exit %d %s", args, env, code, errOut)
			}
		}
		if out := runHook(t, c.bin, wt, env, "old-child", "SessionStart", "", ""); !strings.Contains(out, "launched for") {
			t.Fatalf("hook context: %s", out)
		}
	}
	s := snapshotOf(t, project)
	if l := s.Items[id].Lease; l == nil || l.Epoch != 2 || l.Session != "" {
		t.Fatalf("a stale or foreign hook bound the lease: %+v", l)
	}
	for _, e := range s.Events[before:] {
		if e.Subject == id && e.Operation != factory.OpSessionSeen {
			t.Fatalf("a refused process recorded %s on %s", e.Operation, id)
		}
	}
	// The current identity works.
	if code, out, errOut := c.exec(wt, "", []string{"SATELLE_ITEM=" + id, "SATELLE_EPOCH=2"}, "push"); code != 0 {
		t.Fatalf("push under the current identity: %d %s%s", code, out, errOut)
	}
}

// Rework item 3: the harness open launches is wired from the applied
// revision whatever the story branch tracks: its --settings register every
// hook, PostToolUse included, so a shell change trips the tripwire and the
// bound session's hooks renew the lease; a failing shim still exits 0.
//
// Review round 2: the launch is pinned to the binary that claimed the lease
// (SATELLE_BIN is set to open's own executable even when the parent has
// another), and an explicit "open ITEM -- claude ARGS" gets the same
// settings with its arguments kept.
func TestLaunchedHarnessRunsTheAppliedHooks(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	self, err := filepath.EvalSymlinks(c.bin)
	if err != nil {
		t.Fatal(err)
	}
	for name, extra := range map[string][]string{"default": nil, "explicit": {"--", "claude", "-p", "hello world"}} {
		t.Run(name, func(t *testing.T) { launchedHarness(t, c, self, extra) })
	}
	// A claude command that brings its own --settings is refused before any claim.
	repo, project, _, ids := worktreeRepo(t, c)
	for _, arg := range [][]string{{"--settings", "x.json"}, {"--settings=x.json"}} {
		if out := c.expect(2, repo, append([]string{"open", ids[0], "--", "claude"}, arg...)...); !strings.Contains(out, "supplies claude's --settings") {
			t.Fatalf("conflicting settings: %s", out)
		}
	}
	if l := snapshotOf(t, project).Items[ids[0]].Lease; l != nil {
		t.Fatalf("a refused open claimed: %+v", l)
	}
}

func launchedHarness(t *testing.T, c *cli, self string, extra []string) {
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	capture := testutil.TempDir(t)
	fake := filepath.Join(testutil.TempDir(t), "bin")
	writeFile(t, filepath.Join(fake, "claude"), "#!/bin/sh\nenv > \"$CAPTURE/env\"\nprintf '%s\\n' \"$@\" > \"$CAPTURE/args.part\"\nmv \"$CAPTURE/args.part\" \"$CAPTURE/args\"\nwhile [ ! -f \"$CAPTURE/stop\" ]; do sleep 0.05; done\n")
	if err := os.Chmod(filepath.Join(fake, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	open := exec.Command(c.bin, append([]string{"open", id}, extra...)...)
	open.Dir = repo
	// The parent names another satelle: the launch must not inherit it.
	open.Env = commandEnv(t, "PATH="+fake+string(os.PathListSeparator)+os.Getenv("PATH"), "CAPTURE="+capture,
		"SATELLE_BIN=/nonexistent/other-checkout/satelle")
	var openOut strings.Builder
	open.Stdout, open.Stderr = &openOut, &openOut
	if err := open.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		writeFile(t, filepath.Join(capture, "stop"), "")
		open.Wait()
	}()
	var args []byte
	for deadline := time.Now().Add(20 * time.Second); len(args) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the harness was not launched: %s", openOut.String())
		}
		args, _ = os.ReadFile(filepath.Join(capture, "args"))
	}
	// The fake harness writes env before args, so env is complete once args is.
	argv := strings.Split(strings.TrimSpace(string(args)), "\n")
	want := 2
	if len(extra) > 0 {
		want += len(extra) - 2 // the command's own arguments after "-- claude"
	}
	if len(argv) != want || argv[0] != "--settings" || len(extra) > 0 && strings.Join(argv[2:], "|") != strings.Join(extra[2:], "|") {
		t.Fatalf("launch arguments: %q", argv)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	data, err := os.ReadFile(argv[1])
	if err != nil || json.Unmarshal(data, &settings) != nil {
		t.Fatalf("launch settings: %v %s", err, data)
	}
	wt := filepath.Join(root, id)
	if _, err := os.Stat(filepath.Join(wt, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("the fixture branch must track no hooks")
	}
	var launched []string
	envData, _ := os.ReadFile(filepath.Join(capture, "env"))
	pinned := ""
	for _, kv := range strings.Split(string(envData), "\n") {
		if strings.HasPrefix(kv, "SATELLE_") {
			launched = append(launched, kv)
		}
		if v, ok := strings.CutPrefix(kv, "SATELLE_BIN="); ok {
			pinned = v
		}
	}
	if got, err := filepath.EvalSymlinks(pinned); err != nil || got != self {
		t.Fatalf("the launch's SATELLE_BIN is %q, not the test-built CLI %s", pinned, self)
	}
	shim := func(event string, extra []string, stdin string) {
		t.Helper()
		hs := settings.Hooks[event]
		if len(hs) != 1 || len(hs[0].Hooks) != 1 {
			t.Fatalf("%s not registered in the launch settings: %s", event, data)
		}
		cmd := exec.Command("sh", "-c", hs[0].Hooks[0].Command)
		cmd.Dir, cmd.Stdin = wt, strings.NewReader(stdin)
		cmd.Env = commandEnv(t, append(append([]string{"CLAUDE_PROJECT_DIR=" + wt}, launched...), extra...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s shim must exit 0: %v %s", event, err, out)
		}
	}
	input := func(event string) string {
		b, _ := json.Marshal(map[string]any{"session_id": "sess-l", "cwd": wt, "hook_event_name": event,
			"tool_name": "Bash", "tool_input": map[string]any{"command": "echo > .satelle/evil.toml"}})
		return string(b)
	}
	shim("SessionStart", nil, input("SessionStart"))
	s := snapshotOf(t, project)
	lease := s.Items[id].Lease
	if lease == nil || lease.Session != "sess-l" {
		t.Fatalf("the launched session did not bind: %+v", lease)
	}
	// A third of the lease has passed (the hub's record is moved back as a
	// renewal 101s ago would have left it).
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return time.Now().Add(-101 * time.Second) }
	if _, err := f.Renew(lease.Owner, id, lease.Epoch); err != nil {
		t.Fatal(err)
	}
	aged := snapshotOf(t, project).Items[id].Lease.Until
	writeFile(t, filepath.Join(wt, ".satelle", "evil.toml"), "x = 1\n") // the shell command's change
	shim("PostToolUse", nil, input("PostToolUse"))
	s = snapshotOf(t, project)
	if got := s.Items[id].Lease.Until; got <= aged {
		t.Fatalf("the bound session's PostToolUse did not renew the lease: %d <= %d", got, aged)
	}
	var trips []string
	hits, err := s.Observations(factory.OpTripwire) // in the observation log
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range hits {
		if e.Operation == factory.OpTripwire && e.Subject == id {
			trips = append(trips, e.Evidence)
		}
	}
	if len(trips) != 1 || !strings.Contains(trips[0], ".satelle/evil.toml") || !strings.Contains(trips[0], `"rule":"outside-scope"`) {
		t.Fatalf("tripwire after the shell change: %v", trips)
	}
	// Failures never block the harness.
	shim("PostToolUse", []string{"SATELLE_BIN=/nonexistent/satelle"}, input("PostToolUse"))
	shim("PostToolUse", nil, "}{")
}

// Rework item 10: observe never blocks the work it observes. A staged
// change far beyond the observation limit commits, and the would_refuse is
// recorded with a count, a digest and a bounded sample.
func TestLargeOutOfScopeCommitStillCommitsInObserve(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	const n = 3000
	for i := range n {
		writeFile(t, filepath.Join(wt, ".satelle", "bulk", fmt.Sprintf("%04d-%s.txt", i, strings.Repeat("long-name-", 8))), "x")
	}
	git(t, wt, "add", "-f", ".satelle/bulk")
	if out := c.expect(0, wt, "commit", "-m", "bulk"); !strings.Contains(out, "would refuse 3000 paths") {
		t.Fatalf("commit: %s", out)
	}
	if got := strings.TrimSpace(git(t, wt, "rev-list", "--count", "HEAD")); got == "1" {
		t.Fatal("nothing was committed")
	}
	refusals := eventsOf(snapshotOf(t, project), factory.OpWouldRefuse, id)
	if len(refusals) != 1 || len(refusals[0]) > 16<<10 {
		t.Fatalf("observation: %d records, %d bytes", len(refusals), len(refusals[0]))
	}
	var ev struct {
		Count  int
		Digest string
		Paths  []string
	}
	if err := json.Unmarshal([]byte(refusals[0]), &ev); err != nil || ev.Count != n || !strings.HasPrefix(ev.Digest, "sha256:") || len(ev.Paths) != 20 {
		t.Fatalf("bounded evidence: %+v %v", ev, err)
	}
}

// Rework item 7: a push with nothing new still checks the remote; a remote
// moved since the recorded push is a divergence, and a second divergence in
// the same epoch keeps its tip on a new orphan branch, never over the first.
func TestNoOpPushStillDetectsDivergence(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, "mine.go"), "package app\n")
	git(t, wt, "add", "mine.go")
	c.expect(0, wt, "commit", "-m", "mine")
	c.expect(0, wt, "push")
	foreign := func(name string) string {
		t.Helper()
		git(t, repo, "switch", "-q", "-c", name, "main")
		writeFile(t, filepath.Join(repo, name+".txt"), name)
		sha := commit(t, repo, name)
		git(t, repo, "push", "-q", "--force", "origin", name+":refs/heads/story/"+id)
		git(t, repo, "switch", "-q", "main")
		return sha
	}
	first := foreign("first")
	if out := c.expect(2, wt, "push"); !strings.Contains(out, "diverged") {
		t.Fatalf("no-op push over a moved remote: %s", out)
	}
	second := foreign("second")
	c.expect(2, wt, "push")
	if got := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+id+"-1")); got != first {
		t.Fatalf("the first orphan was replaced: %s", got)
	}
	if got := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+id+"-1-2")); got != second {
		t.Fatalf("the second orphan: %s", got)
	}
	if faults := eventsOf(snapshotOf(t, project), factory.OpFault, id); len(faults) != 2 {
		t.Fatalf("faults: %v", faults)
	}
}

// open without --no-launch runs the harness in the worktree with the item in
// its environment, and releases the lease when it ends without done.
func TestOpenLaunchesInTheWorktreeAndReleases(t *testing.T) {
	t.Parallel()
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

// Review round 2 follow-up: done presents; the station's gates check exactly
// the presented revision, base and policy (another revision or base is
// refused), wait while the host cannot prepare a check tree (an
// infrastructure wait keeps the presentation, and a new policy revision is
// refused until the gates advance the story), then advance the story,
// retire the presentation and apply the new revision.
func TestDoneThenGateWaitThenAdvance(t *testing.T) {
	c := newCLI(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	repo, project, root, ids := worktreeRepoWith(t, c, func(project string) {
		edit := func(name, from, to string) {
			t.Helper()
			p := filepath.Join(project, name)
			b, err := os.ReadFile(p)
			if err != nil || !strings.Contains(string(b), from) {
				t.Fatalf("%s: %v", name, err)
			}
			writeFile(t, p, strings.Replace(string(b), from, to, 1))
		}
		edit("satelle.toml", "test = \"go test ./...\"\n", "test = \"go test ./...\"\nready = 'test -f feature.go'\n")
		edit("gates.toml", "[gates]\n", "[gates]\nready = { kind = \"check\", command = \"ready\" }\n")
		edit(filepath.Join("workflows", "delivery.toml"), "gates = [\"scope\"]", "gates = [\"scope\", \"ready\"]")
	})
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, "feature.go"), "package app\n")
	git(t, wt, "add", "feature.go")
	c.expect(0, wt, "commit", "-m", "feature")
	c.expect(0, wt, "push")
	c.expect(0, wt, "done")
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	p, ok := s.PresentedRevision(id)
	if !ok {
		t.Fatal("nothing presented")
	}
	ctx := context.Background()
	tmp := os.TempDir()
	t.Setenv("TMPDIR", filepath.Join(testutil.TempDir(t), "gone")) // the host cannot prepare a check tree
	mainTip := strings.TrimSpace(git(t, repo, "rev-parse", "main"))
	for _, wrong := range [][2]string{{p.Base, mainTip}, {p.Revision, p.Revision}} {
		if _, err := gate.Run(ctx, f, repo, id, wrong[0], wrong[1]); err == nil || !strings.Contains(err.Error(), "exactly those") {
			t.Fatalf("checks ran on base %s revision %s: %v", wrong[0], wrong[1], err)
		}
	}
	results, err := gate.Run(ctx, f, repo, id, p.Base, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	it := s.Items[id]
	if len(results) != 2 || results[1].Result != "wait" || it.Station != "code" || it.CheckWait == nil {
		t.Fatalf("wait: %+v at %s wait %+v", results, it.Station, it.CheckWait)
	}
	if still, ok := s.PresentedRevision(id); !ok || still != p {
		t.Fatal("a wait must keep the presentation")
	}
	t.Setenv("TMPDIR", tmp)
	// Review round 3: a new main tip cannot be applied while the
	// presentation waits; the apply names the story and changes nothing.
	writeFile(t, filepath.Join(repo, "NOTES"), "unrelated control change\n")
	git(t, repo, "add", "NOTES")
	next := commit(t, repo, "unrelated control change")
	if code, out, errOut := c.exec(repo, "", nil, "policy", "apply", next); code == 0 || !strings.Contains(out+errOut, id) || !strings.Contains(out+errOut, "waits for its gates") {
		t.Fatalf("apply during the wait: exit %d: %s%s", code, out, errOut)
	}
	s, _ = f.Snapshot()
	if still, ok := s.PresentedRevision(id); !ok || still != p || s.Policy.Revision != p.Policy {
		t.Fatalf("the refused apply changed the presentation or policy: %+v %s", still, s.Policy.Revision)
	}
	if results, err = gate.Run(ctx, f, repo, id, p.Base, p.Revision); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	it = s.Items[id]
	if it.Station != "review" || it.Git.Presented != nil || it.CheckWait != nil {
		t.Fatalf("advance: at %s, presented %+v", it.Station, it.Git.Presented)
	}
	if _, ok := s.PresentedRevision(id); ok {
		t.Fatal("the presentation outlived its gates")
	}
	var checked []factory.CheckResult
	for _, e := range s.Events {
		if e.Operation == factory.OpGateResult && e.Subject == id {
			var r factory.CheckResult
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				t.Fatal(err)
			}
			checked = append(checked, r)
		}
	}
	if len(checked) != 4 {
		t.Fatalf("gate results: %+v", checked)
	}
	for _, r := range checked {
		if r.Revision != p.Revision || r.Base != p.Base || r.Policy != p.Policy {
			t.Fatalf("a gate checked something else than the presentation: %+v", r)
		}
	}
	// Advanced, the new tip applies.
	c.expect(0, repo, "policy", "apply", next)
	if s, _ = f.Snapshot(); s.Policy.Revision != next {
		t.Fatalf("applied %s, want %s", s.Policy.Revision, next)
	}
}
