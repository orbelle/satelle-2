package integration

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AC2AC6ResumeARebaseHoldOnceTheBranchMergesWithMain(t *testing.T) {
	t.Parallel()
	x := rebaseRepoWith(t, strings.Replace(rebaseWorkflow, "rounds = 3", "rounds = 1", 1), nil, nil)
	bin := filepath.Join(t.TempDir(), "satelle")
	buildSatelle(t, bin)
	satelle := func(args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-dir", filepath.Join(x.repo, ".satelle", "runtime"), "-actor", "bob"}, args...)...)
		cmd.Dir, cmd.Env = x.repo, commandEnv(t)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode()
		}
		if err != nil {
			t.Fatalf("satelle %v: %v", args, err)
		}
		return string(out), 0
	}
	id, from := x.coded("Rename the app", map[string]string{"README.md": "the story's app\n", "a_test.go": "package a\n"})
	x.advanceMain("README.md", "main's app\n")
	x.advanceMain("a_test.go", "package main\n")
	x.sweep()
	it := x.state().Items[id]
	if it.Hold == nil || it.Station != "update" || factory.ResumeCause(it) != factory.ResumeRebase {
		t.Fatalf("not held for rebase: %+v %+v\n%s", it, it.Hold, x.log)
	}
	if out, code := satelle("show", id); code != 0 || !strings.Contains(out, "recovery: merge main into the story branch") ||
		!strings.Contains(out, "satelle resume "+id) || strings.Contains(out, "not built") {
		t.Fatalf("show (%d): %s", code, out)
	}
	before := len(x.state().Events)
	if out, code := satelle("resume", id, "--why", "resolved"); code != 2 || !strings.Contains(out, "still conflicts") ||
		!strings.Contains(out, "README.md, a_test.go") || !strings.Contains(out, "the hold stays") {
		t.Fatalf("resume of a conflicting branch (%d): %s", code, out)
	}
	if s := x.state(); len(s.Events) != before || s.Items[id].Hold == nil {
		t.Fatal("a refused resume recorded or released the hold")
	}
	tree := filepath.Join(x.wt, id)
	git(t, tree, "fetch", "-q", "origin", "main")
	if out, err := fixtureCommand(t, "git", "-C", tree, "merge", "-q", "origin/main").CombinedOutput(); err == nil {
		t.Fatalf("the merge did not conflict: %s", out)
	}
	writeFile(t, filepath.Join(tree, "README.md"), "the story's app, after main's\n")
	writeFile(t, filepath.Join(tree, "a_test.go"), "package main\n")
	git(t, tree, "add", ".")
	git(t, tree, "commit", "-q", "--no-edit")
	resolved := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	git(t, tree, "push", "-q", "origin", "HEAD:refs/heads/story/"+id)
	if out, code := satelle("resume", id, "--why", "conflicts in two files resolved and pushed"); code != 0 || !strings.Contains(out, "resumed at update") {
		t.Fatalf("resume (%d): %s", code, out)
	}
	s := x.state()
	it = s.Items[id]
	if it.Hold != nil || it.Station != "update" || it.Rejections != nil || it.Git.Pushed != resolved {
		t.Fatalf("after resume: %+v %+v", it, it.Git)
	}
	if resumes := events(s, id, factory.OpResume); len(resumes) != 1 || resumes[0].Actor != "bob" ||
		!strings.Contains(resumes[0].Evidence, `"tip":"`+resolved) || !strings.Contains(resumes[0].Evidence, `"recorded":"`+from) {
		t.Fatalf("item.resume: %+v", resumes)
	}
	x.sweep()
	if it := x.state().Items[id]; it.Station != "approved" || it.Git.Pushed != resolved || x.remoteTip("story/"+id) != resolved {
		t.Fatalf("after the sweep: %s pushed %s\n%s", it.Station, it.Git.Pushed, x.log)
	}
}
