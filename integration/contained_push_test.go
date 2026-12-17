package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func codeGateResults(s *factory.State, id string) []int {
	var out []int
	for i, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpGateResult && e.Station == "code" {
			out = append(out, i)
		}
	}
	return out
}

func TestAC1AC2AC5AC7AContainedSessionPresentsAndTheDriverPushesItsRevisionBeforeTheGates(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "the lease holder", "contained")
	s, log := x.until(t, 8, atJudge(id))
	if _, err := os.Stat(filepath.Join(x.agentDir, "reachable-"+id)); err == nil {
		t.Fatal("the fixture's contained session reached the remote")
	}
	push, _ := os.ReadFile(filepath.Join(x.agentDir, "push-"+id+".out"))
	if !strings.Contains(string(push), "the driver will push it") {
		t.Fatalf("push in a contained session: %s", push)
	}
	if done, _ := os.ReadFile(filepath.Join(x.agentDir, "done-"+id+".out")); !strings.Contains(string(done), "presented "+id) {
		t.Fatalf("done in a contained session with sandbox placeholders in its tree: %s\n%s", done, log)
	}
	var presented, delivered int
	var revision string
	for i, e := range s.Events {
		if e.Subject != id {
			continue
		}
		switch e.Operation {
		case factory.OpPush:
			if !strings.Contains(e.Evidence, `"by":"driver"`) {
				t.Fatalf("the contained push was not recorded for the driver: %s", e.Evidence)
			}
		case factory.OpPresent:
			presented = i
		case factory.OpDelivered:
			delivered = i
			if e.Actor != "satelle" {
				t.Fatalf("push.deliver by %s", e.Actor)
			}
		}
	}
	gates := codeGateResults(s, id)
	if presented == 0 || delivered < presented || len(gates) == 0 || gates[0] < delivered {
		t.Fatalf("present %d, push.deliver %d, code gates %v: the driver must push before the first gate\n%s", presented, delivered, gates, log)
	}
	results := evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id)
	for _, r := range results {
		if r.Gate == "scope" || r.Gate == "unit" {
			revision = r.Revision
		}
	}
	remote := strings.Fields(git(t, x.repo, "ls-remote", "origin", "refs/heads/story/"+id))
	if len(remote) == 0 || remote[0] != revision || s.Items[id].Git.Pushed != revision {
		t.Fatalf("origin story/%s %v, gates ran on %s, recorded %s", id, remote, revision, s.Items[id].Git.Pushed)
	}
	tree := strings.Fields(git(t, x.repo, "ls-tree", "-r", "--name-only", revision))
	if slices.Contains(tree, ".bashrc") || slices.Contains(tree, ".mcp.json") || !slices.Contains(tree, "work-"+id+".txt") {
		t.Fatalf("the presented tree: %v", tree)
	}
}

func TestAC3AFailedDriverPushHoldsTheStoryAndRunsNoGate(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	hook := filepath.Join(filepath.Dir(x.repo), "origin.git", "hooks", "pre-receive")
	writeFile(t, hook, "#!/bin/sh\necho 'story branches are refused here'\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	id := x.story(t, "the lease holder", "contained")
	s, log := x.until(t, 8, func(s *factory.State) bool { return s.Items[id].Hold != nil })
	h := s.Items[id].Hold
	if h.Obligation != factory.PushFailed || h.Station != "code" || !strings.Contains(h.Evidence, "story branches are refused here") {
		t.Fatalf("hold: %+v\n%s", h, log)
	}
	x.serve(t)
	x.serve(t)
	s = snapshotOf(t, x.project)
	if gates := codeGateResults(s, id); len(gates) != 0 {
		t.Fatalf("a gate ran on a revision the driver could not push: %v", gates)
	}
	if l := evidenceOf[launchRecord](t, s, factory.OpLaunch, id); len(l) != 1 {
		t.Fatalf("the held story was dispatched again: %d launches", len(l))
	}
	if remote := strings.TrimSpace(git(t, x.repo, "ls-remote", "origin", "refs/heads/story/"+id)); remote != "" {
		t.Fatalf("origin has the story branch: %s", remote)
	}
}

func TestAC4AC7AReachableSessionPushesItselfAndSandboxPlaceholdersAreNeverCommitted(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, ".bashrc"), "")
	writeFile(t, filepath.Join(wt, "feature.go"), "package app\n")
	git(t, wt, "add", ".bashrc", "feature.go")
	if out := c.expect(0, wt, "commit", "-m", "feature"); !strings.Contains(out, "left out .bashrc") {
		t.Fatalf("commit with a staged placeholder: %s", out)
	}
	tree := strings.Fields(git(t, wt, "ls-tree", "-r", "--name-only", "HEAD"))
	if slices.Contains(tree, ".bashrc") || !slices.Contains(tree, "feature.go") {
		t.Fatalf("committed tree: %v", tree)
	}
	head := strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	if out := c.expect(0, wt, "push"); !strings.Contains(out, "pushed ") || strings.Contains(out, "driver will push") {
		t.Fatalf("push from a session that reaches the remote: %s", out)
	}
	if remote := strings.Fields(git(t, repo, "ls-remote", "origin", "refs/heads/story/"+id)); len(remote) == 0 || remote[0] != head {
		t.Fatalf("origin story branch %v, want %s", remote, head)
	}
	s := snapshotOf(t, project)
	if g := s.Items[id].Git; g.Pushed != head || g.Pending != "" || g.Deliver != "" {
		t.Fatalf("recorded: %+v", g)
	}
	writeFile(t, filepath.Join(wt, ".zshrc"), "export PATH=x\n")
	out := c.expect(2, wt, "done")
	if !strings.Contains(out, "not clean") || !strings.Contains(out, ".zshrc") || strings.Contains(out, ".bashrc") {
		t.Fatalf("done with a placeholder and a file with content: %s", out)
	}
	os.Remove(filepath.Join(wt, ".zshrc"))
	if out := c.expect(0, wt, "done"); !strings.Contains(out, "presented "+id) {
		t.Fatalf("done beside a placeholder: %s", out)
	}
	if _, ok := snapshotOf(t, project).Undelivered(id); ok {
		t.Fatal("a pushed presentation is left to the driver")
	}
}
