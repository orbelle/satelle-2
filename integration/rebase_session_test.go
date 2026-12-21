package integration

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
)

// lingering starts a process in its own process group standing in for a
// session left on the story's tree, reaped as soon as it ends (so a probe
// sees it gone). It returns its pid and a channel closed when it ended.
func lingering(t *testing.T) (int, <-chan struct{}) {
	t.Helper()
	cmd := fixtureCommand(t, "sleep", "300")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-ended
	})
	return cmd.Process.Pid, ended
}

func endedWithin(ended <-chan struct{}, d time.Duration) bool {
	select {
	case <-ended:
		return true
	case <-time.After(d):
		return false
	}
}

// AC2: a session still recorded live on the story's tree when the story
// reaches the rebase station (it runs without a lease) is stopped and
// confirmed stopped before the driver merges main into the tree.
func TestRebaseStopsALingeringSessionBeforeMerging(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	var ended <-chan struct{}
	id, from := x.codedWith("Linger on", map[string]string{"linger.txt": "linger\n"}, "dev", false, func(id string, epoch uint64) {
		var pid int
		pid, ended = lingering(t)
		if err := x.f.RecordLaunch(id, epoch, factory.Run{Session: id + "-1", Launcher: "headless"}, map[string]string{"session": id + "-1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.SetRunState(id, epoch, factory.RunLive, pid, "launched"); err != nil {
			t.Fatal(err)
		}
	})
	if it := x.state().Items[id]; !it.Run.Unresolved() {
		t.Fatalf("the session is not left on the tree: %+v", it.Run)
	}
	main := x.advanceMain("NEWS.md", "news\n")
	x.sweep()
	if !endedWithin(ended, 10*time.Second) {
		t.Fatalf("the lingering session still runs after the rebase\n%s", x.log)
	}
	s := x.state()
	it := s.Items[id]
	if it.Run.Unresolved() || !strings.Contains(stateWhy(s, id, it.Run.Epoch), "runs without a lease") {
		t.Fatalf("the lingering session was not reconciled: %+v (%s)\n%s", it.Run, stateWhy(s, id, it.Run.Epoch), x.log)
	}
	if it.Station != "approved" || it.Git.Pushed == from || it.Git.Base != main || x.remoteTip("story/"+id) != it.Git.Pushed {
		t.Fatalf("%s at %s, pushed %s (was %s), base %s (main %s)\n%s", id, it.Station, it.Git.Pushed, from, it.Git.Base, main, x.log)
	}
	stopped := seqOf(s, id, factory.OpRunState, stoppedRun(it.Run.Epoch))
	if rebased := seqOf(s, id, factory.OpRebase, nil); stopped == 0 || rebased == 0 || stopped > rebased {
		t.Fatalf("the session was not confirmed stopped before the merge (stopped %d, rebased %d)", stopped, rebased)
	}
}

// AC2: an interactive session (satelle open) still running on the story's
// tree is never stopped by the driver: the rebase waits (driver.wait, no
// round, no merge, the branch untouched) and updates the story once the
// session has ended.
func TestRebaseWaitsForAnInteractiveSessionOnTheTree(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	var pid int
	var ended <-chan struct{}
	id, from := x.codedWith("Steered", map[string]string{"steered.txt": "steered\n"}, "bob", true, func(id string, epoch uint64) {
		pid, ended = lingering(t)
		if err := x.f.LaunchInteractive("bob", id, epoch, factory.Run{Session: id + "-open", Launcher: "open", Dir: x.root}); err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.SetOwnRunState("bob", id, epoch, factory.RunLive, pid, "launched"); err != nil {
			t.Fatal(err)
		}
	})
	main := x.advanceMain("NEWS.md", "news\n")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "update" || it.Hold != nil || len(it.Rejections) != 0 || it.Git.Pushed != from || x.remoteTip("story/"+id) != from ||
		it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "not free to update") || !strings.Contains(it.CheckWait.Cause, "interactive session") {
		t.Fatalf("the rebase did not wait for the interactive session: %s at %s, wait %+v\n%s", id, it.Station, it.CheckWait, x.log)
	}
	if w := events(s, id, factory.OpDriverWait); len(w) == 0 || len(events(s, id, factory.OpRebase)) != 0 || len(events(s, id, factory.OpReturn)) != 0 {
		t.Fatalf("driver.wait %+v, rebases %d, returns %d", w, len(events(s, id, factory.OpRebase)), len(events(s, id, factory.OpReturn)))
	}
	if endedWithin(ended, 100*time.Millisecond) {
		t.Fatal("the driver stopped an interactive session")
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if !endedWithin(ended, 10*time.Second) {
		t.Fatal("the interactive session did not end")
	}
	x.sweep()
	it = x.state().Items[id]
	if it.Station != "approved" || it.Run.Unresolved() || it.Git.Pushed == from || it.Git.Base != main || x.remoteTip("story/"+id) != it.Git.Pushed {
		t.Fatalf("after the session ended: %s at %s, run %+v, pushed %s base %s\n%s", id, it.Station, it.Run, it.Git.Pushed, it.Git.Base, x.log)
	}
}

// A rebase station feeding a review station with a check, a cold judge and
// an approval, as the delivery workflow places it.
const rebaseReviewWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", agent = "author", task = "code", worktree = true, next = "update" }
update = { action = "rebase", return = "code", rounds = 3, next = "review" }
review = { gates = ["unit", "cold", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }
`

// reviewed is one review session the judge runner launched: its agent,
// the revision checked out where it ran, and its prompt.
type reviewed struct{ agent, head, prompt string }

// approvingLauncher stands in for the reviewers: it records what each
// session was given and approves.
type approvingLauncher struct {
	env   []string
	mu    sync.Mutex
	calls []reviewed
}

func (l *approvingLauncher) Launch(_ context.Context, s judge.Session) ([]byte, int, error) {
	cmd := exec.Command("git", "-C", s.Dir, "rev-parse", "HEAD")
	cmd.Env = l.env
	head, err := cmd.Output()
	if err != nil {
		return nil, -1, err
	}
	l.mu.Lock()
	l.calls = append(l.calls, reviewed{s.Agent, strings.TrimSpace(string(head)), s.Prompt})
	l.mu.Unlock()
	return []byte("APPROVED"), 0, nil
}

// runnerJudge drives judge and approval stations with judge.Runner.Run
// (which records its own per-gate results).
type runnerJudge struct {
	f       *factory.Factory
	control string
	runner  judge.Runner
}

func (j runnerJudge) Judge(ctx context.Context, id string) (factory.Verdict, error) {
	_, err := j.runner.Run(ctx, j.f, j.control, id)
	return factory.Verdict{}, err
}

// AC5: after action = "rebase" merged the new main into the story branch,
// judge.Runner.Run at the downstream review station reviews that merged
// revision: every reviewer is given the diff from the new main to it and
// its checkout, the station's check and every verdict are bound to it and
// the new base, and the approval records it as the story's approved
// revision for the release train.
func TestRebaseBindsTheDownstreamReviewToTheMergedRevision(t *testing.T) {
	t.Parallel()
	x := rebaseRepoWith(t, rebaseReviewWorkflow, map[string]string{
		".satelle/skills/approval.md": read(t, filepath.Join("testdata", "approval.md")),
		".satelle/agents.toml": `[agents]
author = { harness = "test", family = "A", launch = ["author", "{prompt}"] }
independent = { harness = "test", family = "C", launch = ["independent", "{prompt}"] }
approver = { harness = "test", family = "D", launch = ["approver", "{prompt}"] }
[rosters]
review = ["independent", "approver"]
`,
		".satelle/gates.toml": `[gates]
unit = { kind = "check", command = "unit", timeout = "5m", mode = "enforce" }
cold = { kind = "judge", roster = "review", combine = "all", panel = 1, mode = "enforce", timeout = "1m" }
approve = { kind = "approval", role = "reviewer", mode = "enforce" }
`,
	}, map[string]kernel.Principal{
		"author":   {Roles: []string{"developer"}},
		"approver": {Roles: []string{"reviewer"}},
	})
	launcher := &approvingLauncher{env: commandEnv(t)}
	x.d.Judge = runnerJudge{f: x.f, control: x.repo, runner: judge.Runner{Launcher: launcher}}
	id, from := x.codedWith("Add a reviewed feature", map[string]string{"feature.txt": "feature\n"}, "author", false, nil)
	main := x.advanceMain("NEWS.md", "news\n")
	x.sweep() // update: merge main, present the merged revision, move to review
	it := x.state().Items[id]
	merged := it.Git.Pushed
	if it.Station != "review" || merged == from || it.Git.Base != main {
		t.Fatalf("%s at %s, pushed %s (was %s), base %s (main %s)\n%s", id, it.Station, merged, from, it.Git.Base, main, x.log)
	}
	if len(launcher.calls) != 0 {
		t.Fatal("a reviewer was launched before the story reached its review station")
	}
	x.sweep() // review: judge.Runner.Run
	s := x.state()
	it = s.Items[id]
	if it.Station != "approved" || it.Hold != nil || it.Revision != merged || it.ApprovedBy != "approver" {
		t.Fatalf("%s at %s, hold %v, approved revision %s by %q, want %s\n%s", id, it.Station, it.Hold, it.Revision, it.ApprovedBy, merged, x.log)
	}
	var agents []string
	for _, c := range launcher.calls {
		agents = append(agents, c.agent)
		if c.head != merged {
			t.Fatalf("%s reviewed a checkout at %s, not the merged %s", c.agent, c.head, merged)
		}
		if !strings.Contains(c.prompt, "Diff "+main+".."+merged) || !strings.Contains(c.prompt, "+feature") || strings.Contains(c.prompt, "+news") {
			t.Fatalf("%s was not given the diff from the new main to the merged revision:\n%s", c.agent, c.prompt)
		}
	}
	if slices.Sort(agents); !slices.Equal(agents, []string{"approver", "independent"}) {
		t.Fatalf("reviewers launched: %v", agents)
	}
	presented := uint64(0)
	for _, e := range events(s, id, factory.OpPresent) {
		if strings.Contains(e.Evidence, `"rebase":true`) {
			presented = e.Sequence
		}
	}
	gates := map[string]factory.CheckResult{}
	for _, e := range events(s, id, factory.OpGateResult) {
		var r factory.CheckResult
		if e.Station == "review" && json.Unmarshal([]byte(e.Evidence), &r) == nil {
			gates[r.Gate] = r
		}
	}
	for _, name := range []string{"unit", "cold", "approve"} {
		r, ok := gates[name]
		if !ok || r.Result != "pass" || r.Revision != merged || r.Base != main {
			t.Fatalf("review gate %s: %+v (recorded %v), want a pass on %s from %s", name, r, ok, merged, main)
		}
		if name != "unit" && (presented == 0 || r.Presented != presented) {
			t.Fatalf("review gate %s bound to presentation %d, not the rebase's %d", name, r.Presented, presented)
		}
	}
}
