package work_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStoryHasABranchAndAWorktreeOfItsOwn(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	q := w.Story("sto_2", "child")
	hosttest.Write(t, filepath.Join(p.Dir, "parts/one"), "2\n")
	if factory.Exists(filepath.Join(q.Dir, "parts/one")) || factory.Exists(filepath.Join(w.Child, "parts/one")) {
		t.Fatal("two stories share a folder")
	}
	if got := hosttest.Git(t, p.Dir, "symbolic-ref", "HEAD"); got != "refs/heads/satelle/sto_1" {
		t.Fatalf("the worktree is on %s", got)
	}
	hosttest.Must(t, os.RemoveAll(q.Dir))
	_, err := w.Made(t.Context(), "sto_2")
	hosttest.Must(t, err)
	if !factory.Exists(filepath.Join(q.Dir, "check.sh")) {
		t.Fatal("a worktree that was lost is not made again")
	}
	hosttest.Must(t, w.Book.Create("sto_3", engine.Created{Title: "a story", Repository: "moon"}, hosttest.Ann))
	_, err = w.Made(t.Context(), "sto_3")
	hosttest.Holds(t, err, "targets repository moon, and satelle.toml does not hold it")
}

func TestAStoryGivenAnotherRepositoryIsWorkedOnThere(t *testing.T) {
	for what, c := range map[string]struct {
		from  string
		older bool
	}{
		"a worktree":                        {"child", false},
		"a worktree of an older Satelle":    {"child", true},
		"a folder of files":                 {"", false},
		"a folder of files of an older one": {"", true},
	} {
		t.Run(what, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			w.ApplyNow()
			p := w.Story("sto_1", c.from)
			w.RevisionOf("sto_1")
			if c.older {
				hosttest.Write(t, p.Dir+".ready", "")
			}
			hosttest.Must(t, w.Book.Reword("sto_1", engine.Created{Title: "a story", Repository: "factory"}, hosttest.Ann))
			r := w.RevisionOf("sto_1")
			if !factory.Exists(filepath.Join(p.Dir, factory.Folder, factory.ConfigFile)) || factory.Exists(filepath.Join(p.Dir, "check.sh")) || r.ID != hosttest.Git(t, w.Root, "rev-parse", "HEAD") {
				t.Fatalf("it is still worked on in the repository it had: %+v", r)
			}
			if got := hosttest.Git(t, w.Child, "worktree", "list"); strings.Contains(got, "sto_1") {
				t.Fatalf("the repository it had still holds its worktree: %s", got)
			}
		})
	}
}

func TestAWorktreeThatIsRightIsNotMadeAgain(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": ""} {
		p := w.Story(id, repository)
		hosttest.Write(t, filepath.Join(p.Dir, "kept"), "x\n")
		w.RevisionOf(id)
		hosttest.Write(t, p.Dir+".ready", "")
		w.RevisionOf(id)
		w.RevisionOf(id)
		if !factory.Exists(filepath.Join(p.Dir, "kept")) {
			t.Errorf("the folder of %s was made again", id)
		}
	}
}

func TestOnlyAHalfMadeWorktreeOfAStoryIsRemoved(t *testing.T) {
	entry := func(w *hosttest.Trial, name, file string) string {
		return filepath.Join(w.Child, ".git", "worktrees", name, file)
	}
	for what, c := range map[string]struct {
		leaves  func(w *hosttest.Trial, p factory.Place)
		removed bool
		ready   bool
	}{
		"half made": {func(w *hosttest.Trial, p factory.Place) {
			hosttest.Must(w.T, os.Remove(p.Dir+".ready"))
			hosttest.Write(w.T, entry(w, "sto_1", "locked"), "initializing")
			hosttest.Write(w.T, entry(w, "sto_1", "commondir"), "")
		}, true, false},
		"half made, and its files were still written": {func(w *hosttest.Trial, p factory.Place) {
			hosttest.Must(w.T, os.Remove(p.Dir+".ready"))
			hosttest.Write(w.T, entry(w, "sto_1", "locked"), "initializing")
		}, true, false},
		"handed out": {func(w *hosttest.Trial, p factory.Place) {}, false, true},
		"finished, and not yet marked as ready": {func(w *hosttest.Trial, p factory.Place) {
			hosttest.Must(w.T, os.Remove(p.Dir+".ready"))
		}, false, true},
		"finished and locked by a person": {func(w *hosttest.Trial, p factory.Place) {
			hosttest.Must(w.T, os.Remove(p.Dir+".ready"))
			hosttest.Git(w.T, w.Child, "worktree", "lock", p.Dir)
		}, false, true},
		"finished and locked by a person with a reason": {func(w *hosttest.Trial, p factory.Place) {
			hosttest.Must(w.T, os.Remove(p.Dir+".ready"))
			hosttest.Git(w.T, w.Child, "worktree", "lock", "--reason", "I look at it", p.Dir)
		}, false, true},
	} {
		t.Run(what, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			w.ApplyNow()
			p := w.Story("sto_1", "child")
			commit := w.Commit(p, "done")
			hosttest.Write(t, filepath.Join(p.Dir, "open"), "x\n")
			mine := filepath.Join(filepath.Dir(w.Child), "mine", "sto_1")
			hosttest.Git(t, w.Child, "worktree", "add", "--quiet", "-b", "mine", mine)
			own := filepath.Base(hosttest.Git(t, mine, "rev-parse", "--git-dir"))
			hosttest.Write(t, entry(w, own, "locked"), "initializing")
			var said []string
			w.Say = func(s string) { said = append(said, s) }
			l, err := w.LockMaking()
			hosttest.Must(t, err)
			hosttest.Must(t, l.Write(work.Making{Story: "sto_1", Repository: "child", Path: w.Child, Since: time.Now()}))
			l.Release()
			c.leaves(w, p)
			hosttest.Must(t, w.Clears(t.Context()))
			if factory.Exists(p.Dir) == c.removed || factory.Exists(entry(w, "sto_1", "HEAD")) == c.removed || p.Ready() != c.ready {
				t.Errorf("its folder is there: %t, git holds it: %t, it is ready: %t", factory.Exists(p.Dir), factory.Exists(entry(w, "sto_1", "HEAD")), p.Ready())
			}
			if !c.removed && (len(said) != 0 || !factory.Exists(filepath.Join(p.Dir, "open"))) {
				t.Errorf("what it held is gone, and serve says %q", said)
			}
			if c.removed && (len(said) != 1 || !strings.Contains(said[0], "the worktree of sto_1 in repository child at "+w.Child+" was half made since ") || !strings.HasSuffix(said[0], ", and is removed")) {
				t.Errorf("serve says %q", said)
			}
			if !factory.Exists(filepath.Join(mine, "check.sh")) || !factory.Exists(entry(w, own, "HEAD")) {
				t.Error("a worktree of a person is gone")
			}
			_, err = w.Made(t.Context(), "sto_1")
			hosttest.Must(t, err)
			if at := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); at != commit {
				t.Errorf("the story goes on at %s and not at its commit %s", at, commit)
			}
		})
	}
}

func TestAWorktreeWhoseSecondMakingIsCutOffIsNotTakenAsReady(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	hosttest.Must(t, os.RemoveAll(p.Dir))
	halted, goOn := w.Halts()
	ctx, cut := context.WithCancel(t.Context())
	defer cut()
	over := make(chan error, 1)
	go func() {
		_, err := w.Made(ctx, "sto_1")
		over <- err
	}()
	testutil.Until(t, 10*time.Millisecond, "git writes the files", halted, nil)
	cut()
	if err := <-over; err == nil {
		t.Fatal("a making that was cut off is said to have ended well")
	}
	goOn()
	_, err := w.Made(t.Context(), "sto_1")
	hosttest.Must(t, err)
	if !factory.Exists(filepath.Join(p.Dir, "check.sh")) {
		t.Error("the story is worked on in half a checkout")
	}
}

func TestTheChangeIsTheSameAfterARebaseAndAnotherAfterAnyEdit(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	if r := w.RevisionOf("sto_1"); r.Change != "" || len(r.Paths) != 0 {
		t.Fatalf("a story with no change has one: %+v", r)
	}
	hosttest.Write(t, filepath.Join(p.Dir, "check.sh"), strings.Replace(hosttest.Read(t, p.Dir, "check.sh"), "only 10 fit", "ten fit", 1))
	hosttest.Write(t, filepath.Join(p.Dir, "a file\nwith lines"), "x\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Change")
	before := w.RevisionOf("sto_1")
	if !slices.Equal(before.Paths, []string{"a file\nwith lines", "check.sh"}) || before.ID != hosttest.Git(t, p.Dir, "rev-parse", "HEAD") {
		t.Fatalf("%+v", before)
	}
	hosttest.Write(t, filepath.Join(w.Child, "check.sh"), "# a line above\n"+hosttest.Read(t, w.Child, "check.sh"))
	hosttest.Git(t, w.Child, "commit", "--quiet", "-am", "Another")
	if r := w.RevisionOf("sto_1"); r.Change != before.Change {
		t.Fatal("the change of a story moved with its base")
	}
	hosttest.Git(t, p.Dir, "rebase", "--quiet", "main")
	after := w.RevisionOf("sto_1")
	if after.ID == before.ID || after.Change != before.Change || !slices.Equal(after.Paths, before.Paths) {
		t.Fatalf("after a rebase %+v, before it %+v", after, before)
	}
	seen := map[string]bool{after.Change: true}
	for what, act := range map[string]func(){
		"a space": func() { hosttest.Write(t, filepath.Join(p.Dir, "a file\nwith lines"), "x \n") },
		"a mode":  func() { hosttest.Must(t, os.Chmod(filepath.Join(p.Dir, "check.sh"), 0o755)) },
		"a byte":  func() { hosttest.Write(t, filepath.Join(p.Dir, "image"), "\x00\x01") },
	} {
		act()
		hosttest.Git(t, p.Dir, "add", "--all")
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", what)
		if r := w.RevisionOf("sto_1"); seen[r.Change] {
			t.Errorf("%s does not count as a change", what)
		} else {
			seen[r.Change] = true
		}
	}
	landed := w.RevisionOf("sto_1")
	hosttest.Git(t, w.Child, "merge", "--quiet", "--ff-only", landed.ID)
	if r := w.RevisionOf("sto_1"); r.Change != landed.Change || r.ID != landed.ID {
		t.Fatal("the change of a story is gone once it has landed")
	}
}

func TestAFileIsChangedInTheSameWayAfterARebaseAndNotAfterItsLinesMoved(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	far, twice := strings.Repeat("far\n", 9), strings.Repeat("same\n", 20)
	w.CommitChild(map[string]string{"long": far + "one\ntwo\nthree\nfour\n", "twice": twice, "link": "x\n", "tool": "x\n"})
	p := w.Story("sto_1", "child")
	commits := func(what string) {
		t.Helper()
		hosttest.Git(t, p.Dir, "add", "--all")
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", what)
	}
	insertAt := func(line int) {
		hosttest.Write(t, filepath.Join(p.Dir, "twice"), strings.Repeat("same\n", line)+"new\n"+strings.Repeat("same\n", 20-line))
	}
	hosttest.Write(t, filepath.Join(p.Dir, "long"), far+"one\ntwo\nthree\nfour\nfive\n")
	hosttest.Write(t, filepath.Join(p.Dir, "image"), "\x00\x01")
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "link")))
	hosttest.Must(t, os.Symlink("long", filepath.Join(p.Dir, "link")))
	hosttest.Must(t, os.Chmod(filepath.Join(p.Dir, "tool"), 0o755))
	insertAt(8)
	commits("Change")
	paths := []string{"image", "link", "long", "tool", "twice"}
	before := map[string]engine.FileChange{}
	for _, path := range paths {
		before[path] = w.FileOf("sto_1", path)
	}
	w.CommitChild(map[string]string{"long": "above\n" + far + "one\ntwo\nthree\nfour\n"})
	hosttest.Git(t, p.Dir, "rebase", "--quiet", "main")
	for _, path := range paths {
		if now := w.FileOf("sto_1", path); now.Patch != before[path].Patch || (path == "long") != (now.From != before[path].From && now.To != before[path].To) {
			t.Errorf("after a rebase %s is changed as %+v, and before it as %+v", path, now, before[path])
		}
	}
	insertAt(12)
	commits("The same lines at another place")
	if was, now := before["twice"], w.FileOf("sto_1", "twice"); now.Patch != was.Patch || now.From != was.From || now.To == was.To {
		t.Errorf("the lines moved, and it is changed as %+v and was as %+v", now, was)
	}
	hosttest.Write(t, filepath.Join(p.Dir, "long"), "above\n"+far+"one\ntwo\nthree\nfour\nsix\n")
	hosttest.Write(t, filepath.Join(p.Dir, "image"), "\x00\x02")
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "link")))
	hosttest.Must(t, os.Symlink("tool", filepath.Join(p.Dir, "link")))
	hosttest.Write(t, filepath.Join(p.Dir, "tool"), "y\n")
	commits("Edits")
	for _, path := range paths[:4] {
		if now := w.FileOf("sto_1", path); now.Patch == before[path].Patch {
			t.Errorf("after an edit %s is still changed as %+v", path, now)
		}
	}

	q := w.Story("sto_2", "")
	hosttest.Write(t, filepath.Join(q.Dir, "article"), "x\n")
	hosttest.Write(t, filepath.Join(q.Dir, "other"), "x\n")
	was := w.FileOf("sto_2", "article")
	hosttest.Write(t, filepath.Join(q.Dir, "other"), "y\n")
	if now := w.FileOf("sto_2", "article"); now != was {
		t.Errorf("the edit of another file changed %+v to %+v", was, now)
	}
	hosttest.Write(t, filepath.Join(q.Dir, "article"), "y\n")
	if now := w.FileOf("sto_2", "article"); now.Patch == was.Patch || now.To == was.To {
		t.Errorf("after an edit it is still changed as %+v", now)
	}
}

func TestWhatAnAgentWroteOutsideIsUndoneAndTheRestIsCommitted(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	w.CommitChild(map[string]string{"parts/base": "1\n1\n"})
	hosttest.Git(t, p.Dir, "merge", "--quiet", "main")
	begun := w.RevisionOf("sto_1").ID
	was := hosttest.Read(t, p.Dir, "check.sh")
	w.CommitChild(map[string]string{"check.sh": was + "true\n"})
	start := p.Start(1)
	hosttest.Must(t, p.Begin(t.Context(), start, begun))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/one"), "2\n")
	hosttest.Write(t, filepath.Join(p.Dir, "locked/file"), "x\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "The agent's own")
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "check.sh")))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/two"), "3\n")
	hosttest.Must(t, p.Begin(t.Context(), start, hosttest.Git(t, p.Dir, "rev-parse", "HEAD")))
	outside, clashed, err := p.Keep(t.Context(), start, []string{"parts"}, "A story\n")
	hosttest.Must(t, err)
	if len(clashed) != 0 || hosttest.Read(t, p.Dir, "check.sh") != was || p.Within(t.Context(), "main", "HEAD") {
		t.Fatalf("a commit of the target branch that was not taken in counts: %v", clashed)
	}
	if slices.Sort(outside); !slices.Equal(outside, []string{"check.sh", "locked/file"}) {
		t.Fatalf("outside: %v", outside)
	}
	if got := w.RevisionOf("sto_1").Paths; !slices.Equal(got, []string{"parts/one", "parts/two"}) {
		t.Fatalf("the branch holds %v", got)
	}
	if got := hosttest.Git(t, p.Dir, "status", "--porcelain"); got != "" {
		t.Fatalf("this is left over: %s", got)
	}
	if got := hosttest.Git(t, p.Dir, "log", "-1", "--format=%an %s"); got != "Satelle A story" {
		t.Fatalf("the commit is by %s", got)
	}
}

func TestWhatCameFromTheTargetBranchDuringAStepStaysAsGitMergedIt(t *testing.T) {
	const story, both = "story\n2\n3\n4\n5\nlast\n", "story\n2\n3\n4\n5\nmain\n"
	for what, c := range map[string]struct {
		files map[string]string
		takes func(t *testing.T, p factory.Place)
		own   []string
	}{
		"merged and committed": {map[string]string{"shared": story}, func(t *testing.T, p factory.Place) {
			hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", "main")
		}, []string{"shared"}},
		"merged and not committed": {map[string]string{"shared": story}, func(t *testing.T, p factory.Place) {
			hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-commit", "main")
		}, []string{"shared"}},
		"rebased": {map[string]string{"shared": story}, func(t *testing.T, p factory.Place) {
			hosttest.Git(t, p.Dir, "rebase", "--quiet", "main")
		}, []string{"shared"}},
		"a story with no change": {nil, func(t *testing.T, p factory.Place) {
			hosttest.Git(t, p.Dir, "merge", "--quiet", "--ff-only", "main")
		}, nil},
		"a conflict that the agent may resolve": {map[string]string{"shared": story, "parts/both": "story\n"}, func(t *testing.T, p factory.Place) {
			if _, err := p.Git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			hosttest.Write(t, filepath.Join(p.Dir, "parts/both"), "resolved\n")
		}, []string{"parts/both", "shared"}},
	} {
		t.Run(what, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			p, at := w.StepBegun(c.files)
			hosttest.Must(t, os.Remove(filepath.Join(w.Child, "dropped")))
			w.CommitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "alone": "main\n", "added": "main\n", "parts/both": "main\n"})
			c.takes(t, p)
			if r := w.JudgedAt(at); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if !p.Within(t.Context(), "main", "HEAD") {
				t.Fatal("the branch does not hold the target branch")
			}
			list, err := p.Git(t.Context(), "diff", "-z", "--name-only", "--no-renames", "main", "HEAD")
			hosttest.Must(t, err)
			if got := factory.Names(list); !slices.Equal(got, c.own) {
				t.Errorf("the branch differs from the target branch in %q and not in %q", got, c.own)
			}
			if slices.Contains(c.own, "shared") && hosttest.Read(t, p.Dir, "shared") != both {
				t.Errorf("shared holds %q", hosttest.Read(t, p.Dir, "shared"))
			}
			if slices.Contains(c.own, "parts/both") && hosttest.Read(t, p.Dir, "parts/both") != "resolved\n" {
				t.Errorf("parts/both holds %q", hosttest.Read(t, p.Dir, "parts/both"))
			}
			if got := hosttest.Git(t, p.Dir, "status", "--porcelain"); got != "" {
				t.Errorf("this is left over: %s", got)
			}
		})
	}
}

func TestWhatAnAgentWroteOutsideIsUndoneToTheMergeWithoutIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	p, at := w.StepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
	w.CommitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "added": "main\n", "parts/both": "main\n"})
	hosttest.Write(t, filepath.Join(p.Dir, "shared"), "story\n2\n3\n4\n5\nagent\n")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-am", "The agent's own")
	if _, err := p.Git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
		t.Fatal("there is no conflict")
	}
	hosttest.Write(t, filepath.Join(p.Dir, "shared"), "story\n2\n3\n4\n5\nresolved\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Merge")
	hosttest.Write(t, filepath.Join(p.Dir, "alone"), "agent\n")
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "added")))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/both"), "x\n")
	r := w.JudgedAt(at)
	if r.Verdict != engine.Failed || r.Reason != "the agent wrote outside what the step lets it write, and that was undone: added, alone, shared" {
		t.Fatalf("%+v", r)
	}
	for name, want := range map[string]string{"shared": "story\n2\n3\n4\n5\nmain\n", "alone": "x\n", "added": "main\n", "parts/both": "x\n"} {
		if got := hosttest.Read(t, p.Dir, name); got != want {
			t.Errorf("%s holds %q and not %q", name, got, want)
		}
	}
	if !p.Within(t.Context(), "main", "HEAD") || hosttest.Git(t, p.Dir, "status", "--porcelain") != "" {
		t.Error("the branch does not hold the target branch, or something is left over")
	}
}

func TestAStepGoesBackToItsStartWhenGitCannotMergeAFileItMayNotWrite(t *testing.T) {
	for what, resolved := range map[string]bool{"the agent resolved it": true, "the agent left it": false} {
		t.Run(what, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			p, at := w.StepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
			base := p.Ref(t.Context(), p.Base())
			w.CommitChild(map[string]string{"shared": "main\n2\n3\n4\n5\nlast\n", "added": "main\n"})
			if _, err := p.Git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			if resolved {
				hosttest.Write(t, filepath.Join(p.Dir, "shared"), "both\n2\n3\n4\n5\nlast\n")
				hosttest.Git(t, p.Dir, "add", "--all")
				hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Merge")
				w.RevisionOf("sto_1")
				if p.Ref(t.Context(), p.Base()) == base {
					t.Fatal("the base has not moved")
				}
			}
			hosttest.Write(t, filepath.Join(p.Dir, "parts/both"), "agent\n")
			hosttest.Write(t, filepath.Join(p.Dir, "parts/new"), "agent\n")
			r := w.JudgedAt(at)
			if r.Verdict != engine.Failed || r.Reason != "what came from the target branch conflicts in files that the step may not write: shared; "+
				"the branch is back at the revision the step started on, and what was written in the step is gone" {
				t.Fatalf("%+v", r)
			}
			if hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != at.ID || hosttest.Git(t, p.Dir, "symbolic-ref", "HEAD") != "refs/heads/"+p.Branch() {
				t.Error("the branch is not at the revision that the step started on")
			}
			if got := hosttest.Git(t, p.Dir, "status", "--porcelain"); got != "" || factory.Exists(filepath.Join(p.Dir, "parts/new")) || hosttest.Read(t, p.Dir, "parts/both") != "x\n" {
				t.Errorf("this is left over: %s", got)
			}
			if got := w.RevisionOf("sto_1"); p.Ref(t.Context(), p.Base()) != base || got.Change != at.Change || !slices.Equal(got.Paths, at.Paths) {
				t.Errorf("the change of the story is %+v and was %+v", got, at)
			}
		})
	}
}

func TestWhatCameFromTheRemoteDuringAStepStaysWhateverTheCheckoutHolds(t *testing.T) {
	begun := func(t *testing.T) (w *hosttest.Trial, p factory.Place, at engine.Revision, bare string, asks func()) {
		w = hosttest.NewTrial(t)
		p, at = w.StepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
		bare = w.Upstream("origin", "main")
		return w, p, at, bare, func() {
			t.Helper()
			given, err := w.Factory.Newest(t.Context(), engine.Action{Item: "sto_1", Visit: 1, Revision: w.RevisionOf("sto_1")})
			hosttest.Must(t, err)
			if head := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); given.Revision.ID != head {
				t.Fatalf("the step starts on %s and not on %s", given.Revision.ID, head)
			}
		}
	}
	t.Run("the checkout is behind the remote", func(t *testing.T) {
		w, p, at, bare, asks := begun(t)
		tip := hosttest.Lands(t, bare, "main", "landed")
		asks()
		hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", tip)
		if r := w.JudgedAt(at); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got := w.RevisionOf("sto_1"); !factory.Exists(filepath.Join(p.Dir, "landed")) || got.Base != tip || !slices.Equal(got.Paths, []string{"shared"}) {
			t.Errorf("the revision is %+v, and %s was taken in", got, tip)
		}
	})
	t.Run("another story landed in the checkout since the step began", func(t *testing.T) {
		w, p, at, _, asks := begun(t)
		asks()
		w.CommitChild(map[string]string{"landed": "x\n"})
		hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", "main")
		if r := w.JudgedAt(at); r.Verdict != engine.Passed || !factory.Exists(filepath.Join(p.Dir, "landed")) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("git cannot merge what the remote holds", func(t *testing.T) {
		w, p, _, bare, asks := begun(t)
		earlier := hosttest.Lands(t, bare, "main", "earlier")
		asks()
		hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", earlier)
		at := w.RevisionOf("sto_1")
		hosttest.Git(t, p.Dir, "update-ref", p.Start(1), at.ID)
		tip := hosttest.Lands(t, bare, "main", "shared")
		asks()
		if _, err := p.Git(t.Context(), "merge", "--quiet", "--no-edit", tip); err == nil {
			t.Fatal("there is no conflict")
		}
		if r := w.JudgedAt(at); r.Verdict != engine.Failed || !strings.Contains(r.Reason, "conflicts in files that the step may not write: shared;") {
			t.Fatalf("%+v", r)
		}
		if got := w.RevisionOf("sto_1"); got.ID != at.ID || got.Base != earlier || p.Ref(t.Context(), p.Base()) != earlier || !slices.Equal(got.Paths, at.Paths) {
			t.Errorf("the revision is %+v and was %+v", got, at)
		}
	})
}

func TestACommandStartsFromWhatIsCommitted(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	hosttest.Write(t, filepath.Join(p.Dir, ".gitignore"), "cache\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Ignore the cache")
	source := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	started := make(chan struct{}, 2)
	run := func(command string) engine.Report {
		return w.Runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			started <- struct{}{}
			return w.RunCommand(ctx, a)
		}).Run(t.Context(), engine.Action{Item: "sto_1", Command: command, Source: source})
	}
	dirty := func() {
		hosttest.Write(t, filepath.Join(p.Dir, "check.sh"), "exit 0\n")
		hosttest.Write(t, filepath.Join(p.Dir, "new/one"), "x\n")
		hosttest.Write(t, filepath.Join(p.Dir, "cache/one"), "x\n")
		hosttest.Write(t, hosttest.Git(t, p.Dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock"), "")
	}
	dirty()
	hosttest.Must(t, os.Remove(hosttest.Git(t, p.Dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")))
	hosttest.Must(t, p.Unlock(t.Context()))
	dirty()
	if r := run("vet"); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if factory.Exists(filepath.Join(p.Dir, "new")) || hosttest.Read(t, p.Dir, "check.sh") != hosttest.Read(t, w.Child, "check.sh") {
		t.Error("the command judged what is not committed")
	}
	if !factory.Exists(filepath.Join(p.Dir, "cache/one")) {
		t.Error("the build cache is gone")
	}
	turns := &work.Turn{}
	first, second := 0, 0
	one, err := turns.Command(func() error { first++; return nil })
	hosttest.Must(t, err)
	two, err := turns.Command(func() error { second++; return nil })
	hosttest.Must(t, err)
	one()
	two()
	three, err := turns.Command(func() error { first++; return nil })
	hosttest.Must(t, err)
	three()
	if first != 2 || second != 0 {
		t.Errorf("the worktree was put back %d times for a first command and %d for a second beside it", first, second)
	}
}

func TestAWorktreeThatStaysIsToldOnce(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Move("sto_1", "blocked", "", "stop", hosttest.Ann))
	w.Edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.ApplyNow()
	hosttest.Must(t, w.Book.Move("sto_1", engine.Prior, "", "again", hosttest.Ann))
	hosttest.Must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", hosttest.Ann))
	hosttest.Write(t, filepath.Join(p.Dir, "left"), "x\n")
	var said []string
	tell := factory.Once(func(s string) { said = append(said, s) })
	w.Tidy(t.Context(), tell)
	w.Tidy(t.Context(), tell)
	if len(said) != 1 || !strings.HasPrefix(said[0], "the worktree of sto_1 stays: ") {
		t.Fatalf("%q", said)
	}
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "left")))
	w.Tidy(t.Context(), tell)
	if factory.Exists(p.Dir) || len(said) != 1 {
		t.Fatalf("%q", said)
	}
}

func TestAnItemWithNoRepositoryHasFilesAndTheirHash(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "")
	empty := w.RevisionOf("sto_1")
	hosttest.Must(t, p.Begin(t.Context(), p.Start(1), empty.ID))
	hosttest.Write(t, filepath.Join(p.Dir, "attachments/a.txt"), "x\n")
	hosttest.Write(t, filepath.Join(p.Dir, "other.txt"), "x\n")
	outside, _, err := p.Keep(t.Context(), p.Start(1), []string{"attachments"}, "A story\n")
	if err != nil || !slices.Equal(outside, []string{"other.txt"}) {
		t.Fatalf("%v %v", outside, err)
	}
	one := w.RevisionOf("sto_1")
	if one.ID == empty.ID || !slices.Equal(one.Paths, []string{"attachments/a.txt"}) {
		t.Fatalf("%+v", one)
	}
	hosttest.Write(t, filepath.Join(p.Dir, "attachments/a.txt"), "y\n")
	if w.RevisionOf("sto_1").ID == one.ID {
		t.Fatal("the hash does not follow the files")
	}
	hosttest.Write(t, filepath.Join(p.Dir, "attachments/a.txt"), "x\n")
	if w.RevisionOf("sto_1").ID != one.ID {
		t.Fatal("the same files have another hash")
	}
	hosttest.Must(t, w.Book.Revise("sto_1", one, hosttest.Ann))
	w.Two(factory.Offer{Items: 9})
	a := engine.Action{Item: "sto_1", Step: "code", Kind: engine.KindCommand, Worker: "host 1", Revision: one}
	w.GoesAs("with no git remote of the factory an item with no repository", a, "host 1", "")
	hosttest.Write(t, filepath.Join(p.Dir, "attachments/a.txt"), "z\n")
	if r := w.Safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now()); r.Verdict != engine.Passed || r.Now != nil || r.Lost != "" {
		t.Errorf("with no git remote of the factory the result is %+v", r)
	}
	if now := w.RevisionOf("sto_1"); now.ID == one.ID || hosttest.Read(t, p.Dir, "attachments/a.txt") != "z\n" {
		t.Errorf("with no git remote of the factory the change does not count: %+v", now)
	}
	w.Starts(factory.Begun{})
	w.Two(factory.Offer{Items: 9})
	w.GoesAs("on a started machine with no git remote of the factory an item with no repository", a, "", "would be lost with this machine")
}

func TestWritesCoverWhatTheyName(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"**", "a/b/c.go", true},
		{"src", "src/a/b.go", true},
		{"src", "src2/a.go", false},
		{"src/*.go", "src/a.go", true},
		{"src/*.go", "src/a/b.go", false},
		{"src/**", "src/a/b.go", true},
		{"**/x.go", "x.go", true},
		{"**/x.go", "a/b/x.go", true},
		{"a.go", "abgo", false},
		{"a?.go", "ab.go", true},
		{"**", "a\nb", true},
		{"src", "src/a\nb", true},
		{"src/*", "src/a\nb", true},
		{".satelle/**", "satelle/x", false},
	} {
		if got := factory.Covers([]string{c.pattern}, c.path); got != c.want {
			t.Errorf("%s over %s: %v", c.pattern, c.path, got)
		}
	}
	if factory.Covers(nil, "a") {
		t.Error("no writes let a write through")
	}
}

func TestATaskOverTwoRepositoriesCouldNotBeDone(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	w.Story("sto_2", "factory")
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	made := engine.Created{Queue: "release", Workflow: "release", Carries: []engine.Carried{{Item: "sto_1"}, {Item: "sto_2"}}}
	for _, id := range []string{"tsk_1", "tsk_2"} {
		c := made
		if id == "tsk_2" {
			c.Carries = c.Carries[:1]
		}
		events = record(t, events, id, c)
	}
	hosttest.Must(t, w.Store.Append(events[len(events)-2:]))
	due, err := w.Book.Due()
	if err != nil || len(due) == 0 {
		t.Fatal(err)
	}
	var ends []string
	for _, a := range due {
		if a.Kind == engine.KindEnd {
			ends = append(ends, a.Item+": "+a.Reason)
		}
	}
	if want := []string{"tsk_1: it carries stories of 2 repositories (child, factory), and a task works in one"}; !slices.Equal(ends, want) {
		t.Fatalf("these tasks are to end: %q", ends)
	}
	_, err = w.Place(t.Context(), "tsk_1")
	hosttest.Holds(t, err, "carries items of more than one repository (child, factory)")
	p, err := w.Place(t.Context(), "tsk_2")
	if err != nil || p.Repository.Path != w.Child {
		t.Fatalf("%+v %v", p, err)
	}
}

func record(t *testing.T, events []ledger.Event, id string, c engine.Created) []ledger.Event {
	t.Helper()
	applied, _, err := engine.Fold(events)
	hosttest.Must(t, err)
	c.Version = applied.Current
	text, err := json.Marshal(c)
	hosttest.Must(t, err)
	last := events[len(events)-1]
	return ledger.Append(events, ledger.Event{At: last.At, Host: last.Host, Actor: factory.Satelle.Name, ActorKind: factory.Satelle.Kind, Subject: id,
		Station: applied.Sets[c.Version].Workflows[c.Workflow].Start, Operation: engine.OpCreated, Evidence: string(text)})
}

func TestCommitsThatAResetLeavesAreKeptUntilTheItemEnds(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.ApplyNow()
	var said []string
	w.Say = func(s string) { said = append(said, s) }
	p := w.Story("sto_1", "child")
	base := w.RevisionOf("sto_1")
	record := func(commit string) {
		t.Helper()
		hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit, Base: base.ID}, hosttest.Ann))
		if got := w.RevisionOf("sto_1").ID; got != commit {
			t.Fatalf("the worktree is at %s and not at %s", got, commit)
		}
	}
	loose := func(on, name string) string {
		return hosttest.Git(t, w.Child, "commit-tree", on+"^{tree}", "-p", on, "-m", name)
	}
	left := func(want ...string) {
		t.Helper()
		got := strings.Fields(hosttest.Git(t, w.Child, "for-each-ref", "--format=%(objectname) %(refname)", "refs/satelle/left/"))
		var refs []string
		for _, commit := range want {
			refs = append(refs, commit, "refs/satelle/left/sto_1/"+commit)
			if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "refs/satelle/left/sto_1/"+commit) }) {
				t.Errorf("%s is not named: %q", commit, said)
			}
		}
		if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(refs))) || len(said) != len(want) {
			t.Fatalf("these are kept: %q, and not %q; said: %q", got, refs, said)
		}
	}
	record(base.ID)
	w.Commit(p, "one")
	two := w.Commit(p, "two")
	other := loose(base.ID, "other")
	record(other)
	left(two)
	third := loose(base.ID, "third")
	record(third)
	left(two, other)
	record(loose(third, "ahead"))
	left(two, other)
	hosttest.Git(t, w.Child, "branch", "held", w.Commit(p, "held"))
	record(loose(third, "fourth"))
	left(two, other)

	for _, ref := range []string{factory.JudgedRefs + "sto_1/step", work.StoppedRef("sto_1", "step", "gate", two), work.UnjudgedRef("sto_1", "step", other)} {
		hosttest.Git(t, w.Child, "update-ref", ref, two)
	}
	hosttest.Must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", hosttest.Ann))
	w.Tidy(t.Context(), func(s string) { t.Error(s) })
	if got := hosttest.Git(t, w.Child, "for-each-ref", "refs/satelle/left/", factory.JudgedRefs, factory.StoppedRefs, factory.UnjudgedRefs); got != "" || factory.Exists(p.Dir) || factory.Exists(p.Known()) {
		t.Errorf("this stays of an item that ended: %q", got)
	}
}

const stoppable = "[steps.blocked]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"blocked\"\n[[route]]\nfrom = [\"blocked\"]\nto = \"@prior\"\n"

func TestAStoryLeavesItsFirstStepFromTheNewestCommitAtTheRemote(t *testing.T) {
	testutil.Beside(t)
	for what, first := range map[string]string{
		"a gate":    "gates = [\"review\"]",
		"a command": "command = \"small\"",
		"a person":  "person = \"owner\"",
	} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, strings.Replace(hosttest.ManySteps, "command = \"small\"", first, 1))
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			if given := w.Does("sto_1", verdictOf(engine.Passed)); given.Step != "first" {
				t.Fatalf("%+v", given)
			}
			tip := hosttest.Lands(t, bare, "main", "landed")
			given := w.Does("sto_1", verdictOf(engine.Passed))
			if given.Step != "plan" {
				t.Fatalf("%+v", given)
			}
			w.StartsAt(what, "sto_1", tip, given)
		})
	}
	t.Run("a step where stories wait after the first", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, "name = \"small\"\nstart = \"inbox\"\nwaits = \"first\"\n[steps.inbox]\ncommand = \"small\"\npass = \"sorted\"\n[steps.sorted]\ncommand = \"small\"\npass = \"first\"\n"+
			"[steps.first]\ncommand = \"small\"\npass = \"plan\"\n[steps.plan]\ncommand = \"small\"\npass = \"code\"\n[steps.code]\ncommand = \"small\"\npass = \"last\"\nfail = \"first\"\n[steps.last]\nend = true\n")
		bare := w.Upstream("origin", "main")
		w.Story("sto_1", "child")
		var tip string
		for i, c := range []struct {
			step    string
			verdict engine.Verdict
			moves   bool
		}{{"inbox", engine.Passed, true}, {"sorted", engine.Passed, true}, {"first", engine.Passed, true}, {"plan", engine.Passed, true}, {"code", engine.Failed, false}, {"first", engine.Passed, true}, {"plan", engine.Passed, true}} {
			if landed := hosttest.Lands(t, bare, "main", fmt.Sprint("landed", i)); c.moves {
				tip = landed
			}
			given := w.Does("sto_1", verdictOf(c.verdict))
			if given.Step != c.step {
				t.Fatalf("it is at %s and not at %s", given.Step, c.step)
			}
			w.StartsAt(c.step, "sto_1", tip, given)
		}
	})
	t.Run("a checkout with a commit of its own", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, hosttest.ManySteps)
		w.Upstream("origin", "main")
		tip := hosttest.Git(t, w.Child, "rev-parse", "HEAD")
		hosttest.Git(t, w.Child, "commit", "--quiet", "--allow-empty", "-m", "Not pushed")
		w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
		w.Story("sto_1", "child")
		if r := w.Recorded("sto_1"); r.ID == tip {
			t.Fatal("the checkout has no commit of its own")
		}
		w.StartsAt("another commit in the checkout", "sto_1", tip, w.Does("sto_1", verdictOf(engine.Passed)))
	})
}

func TestAStoryGoesToTheNewestCommitUntilWorkRestsOnIt(t *testing.T) {
	testutil.Beside(t)
	passed, failed := verdictOf(engine.Passed), verdictOf(engine.Failed)
	move := func(w *hosttest.Trial, to string) {
		t.Helper()
		hosttest.Must(t, w.Book.Move("sto_1", to, "", "it is asked for", hosttest.Ann))
	}
	planned := func(w *hosttest.Trial) { w.Does("sto_1", passed); w.Does("sto_1", passed); w.Does("sto_1", passed) }
	for what, c := range map[string]struct {
		do    func(w *hosttest.Trial)
		step  string
		moves bool
	}{
		"a plan that failed":             {func(w *hosttest.Trial) { w.Does("sto_1", passed); w.Does("sto_1", failed); w.Does("sto_1", passed) }, "code", true},
		"a story that code sent to plan": {func(w *hosttest.Trial) { planned(w); w.Does("sto_1", failed) }, "plan", true},
		"a story sent to its first step": {func(w *hosttest.Trial) {
			planned(w)
			w.Recorded("sto_1")
			w.Begin("sto_1", factory.Worker)
			move(w, "first")
		}, "first", true},
		"a plan that was accepted": {planned, "code", false},
		"a story that was stopped at code": {func(w *hosttest.Trial) {
			planned(w)
			w.Begin("sto_1", factory.Worker)
			move(w, "blocked")
			move(w, engine.Prior)
		}, "code", false},
	} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps+stoppable)
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			c.do(w)
			old, tip := hosttest.Git(t, w.Child, "rev-parse", "HEAD"), hosttest.Lands(t, bare, "main", "landed")
			given := w.Does("sto_1", passed)
			if given.Step != c.step {
				t.Fatalf("it is at %s", given.Step)
			}
			if !c.moves {
				tip = old
			}
			w.StartsAt(what, "sto_1", tip, given)
		})
	}
	t.Run("a trial that did its first step", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, hosttest.ManySteps)
		bare := w.Upstream("origin", "main")
		w.Allows("code", "")
		id := w.Tried(w.Beside(func() {}))
		w.Does(id, passed)
		tip := hosttest.Lands(t, bare, "main", "landed")
		given := w.Does(id, passed)
		if given.Step != "plan" {
			t.Fatalf("it is at %s", given.Step)
		}
		w.StartsAt("a trial", id, tip, given)
	})
	t.Run("a task that was tested", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, hosttest.PlacesFlow, "workflows/rules.toml", "", "workflows/train.toml", "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"publish\"\n"+
			"[steps.publish]\ncommand = \"small\"\npass = \"out\"\nfail = \"publish\"\n[steps.out]\nend = true\ncarried = \"pass\"\n")
		bare := w.Upstream("origin", "main")
		w.Story("sto_1", "child")
		w.Does("sto_1", passed)
		w.Does("sto_1", passed)
		w.CarryKinds("sto_1", engine.KindMove)
		w.CarryKinds("tsk_1", engine.KindTask)
		tested := hosttest.Lands(t, bare, "main", "one")
		w.StartsAt("the first step of a task", "tsk_1", tested, w.Does("tsk_1", passed))
		hosttest.Lands(t, bare, "main", "two")
		for range 2 {
			given := w.Does("tsk_1", failed)
			if given.Step != "publish" {
				t.Fatalf("%+v", given)
			}
			w.StartsAt("a task that was tested", "tsk_1", tested, given)
		}
	})
}

func TestThePrimeGoesOnFromWhatAnotherHostDidAndItsWorkIsKept(t *testing.T) {
	testutil.Beside(t)
	for _, c := range []struct{ own, bare bool }{{}, {own: true}, {bare: true}, {own: true, bare: true}} {
		own := c.own
		t.Run(fmt.Sprintf("the other host made a commit %v, the prime has no worktree %v", own, c.bare), func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			p := w.Story("sto_1", "child")
			w.Recorded("sto_1")
			w.Recorded("sto_1")
			base := hosttest.Lands(t, bare, "main", "landed")
			done := engine.Revision{ID: base, Base: base}
			if own {
				hosttest.Git(t, bare, "branch", "made", "main")
				done = engine.Revision{ID: hosttest.Lands(t, bare, "made", "made"), Base: base, Paths: []string{"made"}, Change: "made"}
			}
			first := w.Begin("sto_1", "host 2").Answer(engine.Passed, "")
			first.After = &done
			hosttest.Must(t, w.Book.Finish(first, factory.Satelle))
			if _, err := w.Revision(t.Context(), "sto_1"); err == nil {
				t.Fatal("the prime holds the commit of the other host")
			}
			if c.bare {
				hosttest.Must(t, w.Unmake(t.Context(), p))
				hosttest.Must(t, errors.Join(os.Remove(p.Dir+".ready"), os.Remove(p.Known())))
				hosttest.Git(t, w.Child, "worktree", "prune")
				for _, ref := range []string{"refs/heads/" + p.Branch(), p.Base(), p.At()} {
					hosttest.Git(t, w.Child, "update-ref", "-d", ref)
				}
			}
			want := done.ID
			if tip := hosttest.Lands(t, bare, "main", "later"); !own {
				want = tip
			}

			a, last := w.Begin("sto_1", "host 1"), ""
			run := w.Runner(func(_ context.Context, given engine.Action) (engine.Report, error) {
				if head := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); given.Revision.ID != want || head != want {
					t.Errorf("it works from %s at %s, and not from %s", given.Revision.ID, head, want)
				}
				last = w.Commit(p, "last")
				return engine.Report{Verdict: engine.Passed}, nil
			})
			r := run.Run(t.Context(), a)
			if own {
				if last != "" || !strings.Contains(r.Lost, done.ID+", which this machine does not hold") {
					t.Fatalf("it does not wait for the commit of the other host: %+v", r)
				}
				hosttest.Git(t, bare, "update-ref", factory.Shared("sto_1", done.ID), done.ID)
				r = run.Run(t.Context(), a)
			}
			if r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if got := w.RevisionOf("sto_1"); got.ID != last || hosttest.Git(t, p.Dir, "rev-parse", "HEAD~1") != want {
				t.Errorf("the revision is %+v, and the work is %s on %s", got, last, want)
			}
			if left := hosttest.Git(t, w.Child, "for-each-ref", "refs/satelle/left/"); left != "" {
				t.Errorf("work was left: %s", left)
			}
		})
	}
}

func TestAStoryWhoseCommitCannotBePushedTakesTheNewestAgain(t *testing.T) {
	testutil.Beside(t)
	for what, rewritten := range map[string]bool{"the branch went on": false, "the branch was rewritten": true} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			w.Starts(factory.Begun{})
			hosttest.Write(t, filepath.Join(w.Child, "second"), "x\n")
			hosttest.Git(t, w.Child, "add", "--all")
			hosttest.Git(t, w.Child, "commit", "--quiet", "-m", "Second")
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			old := w.Recorded("sto_1")
			if rewritten {
				hosttest.Git(t, bare, "update-ref", "refs/heads/main", old.ID+"~1")
			}
			tip := hosttest.Lands(t, bare, "main", "landed")
			hosttest.Git(t, w.Child, "config", "remote.origin.pushurl", bare+".away")
			a := w.Begin("sto_1", "host 1")
			work := func() (given engine.Action) {
				w.Runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
					given = a
					return engine.Report{Verdict: engine.Passed}, nil
				}).Run(t.Context(), a)
				return given
			}
			w.StartsAt("the first try", "sto_1", tip, work())
			if r := w.Safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-factory.Stubborn)); r.Lost == "" {
				t.Fatalf("a commit that is only here counts: %+v", r)
			}
			if now := w.RevisionOf("sto_1"); now.ID != old.ID || now.Base != old.Base || len(now.Paths) != 0 {
				t.Errorf("it is at %+v and not at %+v", now, old)
			}
			w.StartsAt("the next try", "sto_1", tip, work())
		})
	}
}

func TestOnlyAnAcceptedPassHoldsAStory(t *testing.T) {
	testutil.Beside(t)
	passed, failed := verdictOf(engine.Passed), verdictOf(engine.Failed)
	for what, leave := range map[string]func(w *hosttest.Trial){
		"the gate of the plan failed": func(w *hosttest.Trial) { w.Does("sto_1", failed) },
		"a person moved it":           func(w *hosttest.Trial) { hosttest.Must(t, w.Book.Move("sto_1", "triage", "", "look", hosttest.Ann)) },
		"it was adopted": func(w *hosttest.Trial) {
			w.Put(map[string]string{"workflows/small.toml": strings.NewReplacer("steps.plan]", "steps.design]", "\"plan\"", "\"design\"").Replace(hosttest.ManySteps)})
			hosttest.Must(t, w.Book.Adopt("sto_1", "triage", "the step is gone", hosttest.Ann))
		},
	} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			w.Does("sto_1", passed)
			if given := w.Does("sto_1", passed); given.Step != "plan" {
				t.Fatalf("%+v", given)
			}
			leave(w)
			if given := w.Does("sto_1", passed); given.Step != "triage" || given.Gate == "" {
				t.Fatalf("%+v", given)
			}
			tip := hosttest.Lands(t, bare, "main", "landed")
			given := w.Does("sto_1", passed)
			if given.Step != "code" {
				t.Fatalf("%+v", given)
			}
			w.StartsAt(what, "sto_1", tip, given)
		})
	}
}

func TestAStepThatTakesTheBranchInGetsTheNewestCommit(t *testing.T) {
	testutil.Beside(t)
	for _, how := range []string{"merge", "reset"} {
		t.Run(how, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			p := w.Story("sto_1", "child")
			w.Does("sto_1", func(context.Context, engine.Action) (engine.Report, error) {
				w.Commit(p, "own")
				return engine.Report{Verdict: engine.Passed}, nil
			})
			tip := hosttest.Lands(t, bare, "main", "landed")
			w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				newest := w.Env(ctx, a, "SATELLE_BASE_COMMIT")
				if how == "merge" {
					hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", newest)
				} else {
					hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", newest)
				}
				return engine.Report{Verdict: engine.Passed}, nil
			})
			it, err := w.Item("sto_1")
			hosttest.Must(t, err)
			want := map[string][]string{"merge": {"own"}, "reset": nil}[how]
			if r := it.Revision; r.Base != tip || !slices.Equal(r.Paths, want) || how == "reset" && r.ID != tip {
				t.Fatalf("after a %s to %s it is %+v", how, tip, r)
			}
		})
	}
}

func TestTheBranchIsTheOneThatTheFactoryNames(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.ManySteps)
	w.Edit(factory.ConfigFile, "branch = \"main\"", "branch = \"trunk\"")
	hosttest.Git(t, w.Child, "branch", "trunk")
	w.Put(nil)
	bare := w.Upstream("upstream", "trunk")
	hosttest.Lands(t, bare, "main", "another")
	tip := hosttest.Lands(t, bare, "trunk", "landed")
	w.Story("sto_1", "child")
	w.StartsAt("trunk", "sto_1", tip, w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if name, commit := w.Env(ctx, a, "SATELLE_BASE"), w.Env(ctx, a, "SATELLE_BASE_COMMIT"); name != "trunk" || commit != tip {
			t.Errorf("a script is given %s at %s", name, commit)
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}))
}

func TestTheCheckoutOfTheOwnerStaysAsItIs(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.ManySteps)
	bare := w.Upstream("origin", "main")
	hosttest.Git(t, w.Child, "fetch", "--quiet", "origin")
	hosttest.Git(t, w.Child, "branch", "mine")
	hosttest.Write(t, filepath.Join(w.Child, "check.sh"), "changed\n")
	hosttest.Write(t, filepath.Join(w.Child, "untracked"), "x\n")
	look := func() string {
		refs := hosttest.Git(t, w.Child, "for-each-ref", "--exclude=refs/satelle", "--exclude=refs/heads/satelle")
		return strings.Join([]string{hosttest.Git(t, w.Child, "symbolic-ref", "HEAD"), hosttest.Git(t, w.Child, "rev-parse", "HEAD"), refs, hosttest.Git(t, w.Child, "status", "--porcelain"),
			hosttest.Read(t, w.Child, "check.sh"), hosttest.Read(t, w.Child, "untracked"), hosttest.Read(t, w.Child, ".git/FETCH_HEAD")}, "\n")
	}
	before := look()
	tip := hosttest.Lands(t, bare, "main", "landed")
	w.Story("sto_1", "child")
	w.StartsAt("a checkout that is behind", "sto_1", tip, w.Does("sto_1", verdictOf(engine.Passed)))
	if after := look(); after != before || !strings.Contains(before, "refs/remotes/origin/main") {
		t.Errorf("the checkout was\n%s\nand is\n%s", before, after)
	}
}

func TestARepositoryWithoutARemoteUsesItsOwnBranch(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.ManySteps)
	w.Story("sto_1", "child")
	w.StartsAt("no remote", "sto_1", hosttest.Git(t, w.Child, "rev-parse", "main"), w.Does("sto_1", verdictOf(engine.Passed)))
}

func TestAScriptThatResetsToTheOldBranchHasNoChange(t *testing.T) {
	testutil.Beside(t)
	for what, hosts := range map[string][]cloud.Host{"one machine": nil, "two machines": {{ID: 1, This: true}, {ID: 2}}} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			w.Role.Know(hosts)
			p := w.Story("sto_1", "child")
			tip, old := hosttest.Lands(t, bare, "main", "landed"), hosttest.Git(t, w.Child, "rev-parse", "main")
			w.StartsAt(what, "sto_1", tip, w.Does("sto_1", verdictOf(engine.Passed)))
			w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", w.Env(ctx, a, "SATELLE_BASE"))
				return engine.Report{Verdict: engine.Passed}, nil
			})
			it, err := w.Item("sto_1")
			hosttest.Must(t, err)
			if r := it.Revision; r.ID != old || r.Base != old || len(r.Paths) != 0 {
				t.Fatalf("after a reset to %s it is %+v", old, r)
			}
		})
	}
}

func TestTheMoveLeavesWorkThatWasStarted(t *testing.T) {
	testutil.Beside(t)
	for what, start := range map[string]func(w *hosttest.Trial, p factory.Place) string{
		"a commit of its own": func(w *hosttest.Trial, p factory.Place) string { return w.Commit(p, "own") },
		"a session that was stopped": func(w *hosttest.Trial, p factory.Place) string {
			head := w.RevisionOf("sto_1").ID
			hosttest.Must(t, p.Begin(t.Context(), p.Start(1), head))
			hosttest.Write(t, filepath.Join(p.Dir, "half"), "x\n")
			return head
		},
	} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			p := w.Story("sto_1", "child")
			want := start(w, p)
			hosttest.Lands(t, bare, "main", "landed")
			if given := w.Does("sto_1", verdictOf(engine.Passed)); given.Revision.ID != want || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != want || !factory.Exists(filepath.Join(p.Dir, "half")) && what != "a commit of its own" {
				t.Fatalf("it goes on from %s and not from %s", given.Revision.ID, want)
			}
		})
	}
}

func TestAChangeInAWorktreeIsSeenAtTheNextLook(t *testing.T) {
	started := hosttest.CountsGit(t)
	for _, refs := range []string{"files", "reftable"} {
		t.Run(refs, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			w.ApplyNow()
			if refs != "files" {
				hosttest.Git(t, w.Child, "refs", "migrate", "--ref-format="+refs)
			}
			p := w.Story("sto_1", "child")
			first := w.Commit(p, "first")
			start := hosttest.Git(t, w.Child, "rev-parse", "main")
			sees := func(what, id, base string, paths ...string) {
				t.Helper()
				if r := w.RevisionOf("sto_1"); r.ID != id || r.Base != base || !slices.Equal(r.Paths, paths) {
					t.Errorf("after %s it is seen at %+v, and not at %s on %s with %v", what, r, id, base, paths)
				}
				w.Recorded("sto_1")
				started()
				w.RevisionOf("sto_1")
				asks := started()
				for range 50 {
					if len(asks) == 0 {
						break
					}
					time.Sleep(factory.FileTick)
					w.RevisionOf("sto_1")
					asks = started()
				}
				if len(asks) != 0 {
					t.Errorf("a look after %s, with nothing changed since the last, starts git: %q", what, asks)
				}
			}
			sees("its first commit", first, start, "first")
			second := w.Commit(p, "second")
			sees("another commit", second, start, "first", "second")
			hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", first)
			sees("a reset", first, start, "first")
			hosttest.Git(t, p.Dir, "checkout", "--quiet", "--detach", second)
			sees("another HEAD", second, start, "first", "second")
			hosttest.Git(t, p.Dir, "checkout", "--quiet", "satelle/sto_1")
			sees("the HEAD it had", first, start, "first")
			hosttest.Git(t, w.Child, "pack-refs", "--all")
			sees("its refs were packed", first, start, "first")
			hosttest.Git(t, w.Child, "update-ref", "refs/heads/satelle/sto_1", second)
			hosttest.Git(t, w.Child, "pack-refs", "--all")
			sees("a commit whose ref was packed", second, start, "first", "second")
			hosttest.Git(t, w.Child, "update-ref", "refs/heads/main", first)
			sees("the branch it goes to moved", second, first, "second")
			hosttest.Git(t, w.Child, "update-ref", p.Base(), second)
			hosttest.Git(t, w.Child, "update-ref", "refs/heads/main", second)
			sees("its base moved with the branch", second, second)
			hosttest.Git(t, w.Child, "update-ref", p.RemoteTip(), start)
			sees("the tip of the remote was fetched", second, start, "first", "second")
			for _, ref := range []string{p.Base(), p.At(), p.On()} {
				hosttest.Git(t, w.Child, "update-ref", "--no-deref", ref, first)
				started()
				if w.RevisionOf("sto_1"); len(started()) == 0 {
					t.Errorf("after %s changed, git is not asked", ref)
				}
				if ref != p.Base() {
					hosttest.Git(t, w.Child, "update-ref", "--no-deref", "-d", ref)
				}
				sees(ref+" was set and is as before", second, start, "first", "second")
			}
			hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", start)
			third := w.Commit(p, "third")
			hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", second)
			w.RevisionOf("sto_1")
			hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: third, Base: start, Paths: []string{"third"}}, hosttest.Ann))
			if at, now := w.RevisionOf("sto_1"), hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); at.ID != now || now != third {
				t.Errorf("after the ledger names %s it is seen at %s, and its worktree is at %s", third, at.ID, now)
			}
		})
	}
}

func plainly(t *testing.T, dir string) (r engine.Revision) {
	t.Helper()
	at := []string{"--git-dir=" + filepath.Join(t.TempDir(), "plain.git"), "--work-tree=" + dir}
	plain := func(args ...string) string { return hosttest.Git(t, dir, append(slices.Clone(at), args...)...) }
	plain("init", "--quiet")
	plain("add", "--all", "--force", ".")
	r = engine.Revision{ID: plain("write-tree"), Paths: []string{}}
	for line := range strings.Lines(plain("ls-tree", "-r", r.ID)) {
		about, path, _ := strings.Cut(strings.TrimSpace(line), "\t")
		of := strings.Fields(about)
		r.Paths = append(r.Paths, path)
		r.Files = append(r.Files, engine.FileChange{To: of[2], Patch: of[0] + " " + of[2]})
	}
	return r
}

func TestAChangeInAFolderWithoutCommitsIsSeenAtTheNextLook(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "")
	at := func(name string) string { return filepath.Join(p.Dir, name) }
	hosttest.Write(t, at("paper"), "one\n")
	hosttest.Write(t, at("parts/deep/list"), "a\n")
	w.Recorded("sto_1")
	for _, c := range []struct {
		what   string
		change func()
	}{
		{"a file was rewritten with the same size and time", func() {
			was, err := os.Stat(at("paper"))
			hosttest.Must(t, err)
			hosttest.Write(t, at("paper"), "two\n")
			hosttest.Must(t, os.Chtimes(at("paper"), was.ModTime(), was.ModTime()))
		}},
		{"a file was added", func() { hosttest.Write(t, at("more"), "x\n") }},
		{"a file was renamed", func() { hosttest.Must(t, os.Rename(at("more"), at("other"))) }},
		{"a file was made executable", func() { hosttest.Must(t, os.Chmod(at("other"), 0o755)) }},
		{"a file was removed", func() { hosttest.Must(t, os.Remove(at("other"))) }},
		{"a file in a subfolder was changed", func() { hosttest.Write(t, at("parts/deep/list"), "b\n") }},
	} {
		before := w.RevisionOf("sto_1").ID
		hosttest.StartsNone(t, started, func() { w.RevisionOf("sto_1") })
		c.change()
		got, want := w.RevisionOf("sto_1"), plainly(t, p.Dir)
		if got.ID == before || !reflect.DeepEqual(got, want) {
			t.Errorf("after %s it is seen at %+v, and git gives %+v", c.what, got, want)
		}
		w.Recorded("sto_1")
		hosttest.StartsNone(t, started, func() { got = w.RevisionOf("sto_1") })
		if !reflect.DeepEqual(got, want) {
			t.Errorf("after %s the kept answer is %+v, and git gives %+v", c.what, got, want)
		}
	}
}

func TestWhatAStepAGateOrTheLedgerChangesInAFolderIsSeenAtTheNextLook(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Published()
	p := w.Story("sto_1", "")
	paper := filepath.Join(p.Dir, "paper")
	hosttest.Write(t, paper, "first\n")
	first := w.Recorded("sto_1")
	for _, gate := range []string{"", "seen"} {
		hosttest.StartsNone(t, started, func() { w.RevisionOf("sto_1") })
		text := "written at gate " + gate + "\n"
		a := engine.Action{Item: "sto_1", Step: "first", Gate: gate, Kind: engine.KindCommand, Worker: factory.Worker, Revision: w.RevisionOf("sto_1")}
		if r := w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
			return engine.Report{Verdict: engine.Passed}, os.WriteFile(paper, []byte(text), 0o644)
		}).Run(t.Context(), a); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got, want := w.RevisionOf("sto_1"), plainly(t, p.Dir); got.ID != want.ID || hosttest.Read(t, p.Dir, "paper") != text {
			t.Errorf("after the work at gate %q it is seen at %s, and git gives %s", gate, got.ID, want.ID)
		}
		w.Recorded("sto_1")
	}
	hosttest.StartsNone(t, started, func() { w.RevisionOf("sto_1") })
	hosttest.Must(t, w.Book.Revise("sto_1", first, factory.Satelle))
	if got := w.RevisionOf("sto_1"); got.ID != first.ID || hosttest.Read(t, p.Dir, "paper") != "first\n" {
		t.Errorf("after revision %s in the ledger it is seen at %s", first.ID, got.ID)
	}
}

func TestTheFolderOfAnEndedItemWithoutCommitsIsRemoved(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"small\"\n"})
	done, bare, open := w.Story("sto_done", ""), w.Story("sto_bare", ""), w.Story("sto_open", "")
	for _, p := range []factory.Place{done, open} {
		hosttest.Write(t, filepath.Join(p.Dir, "parts/paper"), "x\n")
	}
	for _, p := range []factory.Place{done, bare, open} {
		w.Recorded(p.ID)
		w.RevisionOf(p.ID)
		if !factory.Exists(p.Known()) {
			t.Fatalf("nothing lies beside the folder of %s", p.ID)
		}
	}
	for _, p := range []factory.Place{done, bare} {
		hosttest.Must(t, w.Book.Move(p.ID, "dropped", "", "not wanted", hosttest.Ann))
	}
	half := w.WorkDir("sto_cut.gone")
	hosttest.Write(t, filepath.Join(half, "paper"), "x\n")
	w.Close()
	var err error
	w.Factory, err = host.Open(w.Root)
	hosttest.Must(t, err)
	w.Tidy(t.Context(), func(s string) { t.Error(s) })
	for _, path := range []string{done.Dir, done.Dir + ".ready", done.Known(), bare.Dir, bare.Dir + ".ready", bare.Known(), half} {
		if factory.Exists(path) {
			t.Errorf("%s stays", path)
		}
	}
	if !factory.Exists(done.GitDir) || !factory.Exists(filepath.Join(open.Dir, "parts/paper")) || !open.Ready() {
		t.Error("the files that the ledger names, or those of the open item, are gone")
	}
}

func TestAFolderOfAnEndedItemThatHoldsSomethingElseStaysAndIsToldOnce(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"small\"\n"})
	for id, c := range map[string]struct {
		says        string
		change, end func(dir string)
	}{
		"sto_changed": {"it holds something else than revision ", func(dir string) { hosttest.Write(t, filepath.Join(dir, "paper"), "y\n") },
			func(dir string) { hosttest.Write(t, filepath.Join(dir, "paper"), "x\n") }},
		"sto_more": {"it holds something else than revision ", func(dir string) { hosttest.Write(t, filepath.Join(dir, "more"), "x\n") },
			func(dir string) { hosttest.Must(t, os.Remove(filepath.Join(dir, "more"))) }},
		"sto_git": {"it holds a git repository", func(dir string) { hosttest.Git(t, dir, "init", "--quiet") },
			func(dir string) { hosttest.Must(t, os.RemoveAll(filepath.Join(dir, ".git"))) }},
	} {
		t.Run(id, func(t *testing.T) {
			p := w.Story(id, "")
			hosttest.Write(t, filepath.Join(p.Dir, "paper"), "x\n")
			w.Recorded(id)
			hosttest.Must(t, w.Book.Move(id, "dropped", "", "not wanted", hosttest.Ann))
			c.change(p.Dir)
			var said []string
			tell := factory.Once(func(s string) { said = append(said, s) })
			w.Tidy(t.Context(), tell)
			w.Tidy(t.Context(), tell)
			hosttest.StartsNone(t, started, func() { w.Tidy(t.Context(), tell) })
			if len(said) != 1 || !strings.HasPrefix(said[0], "the folder of "+id+" stays: "+c.says) || !factory.Exists(filepath.Join(p.Dir, "paper")) {
				t.Fatalf("%q", said)
			}
			c.end(p.Dir)
			w.Tidy(t.Context(), tell)
			if factory.Exists(p.Dir) || len(said) != 1 {
				t.Fatalf("it stays with the files of the ledger: %q", said)
			}
		})
	}
}
