package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStoryHasABranchAndAWorktreeOfItsOwn(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	q := w.story("sto_2", "child")
	write(t, filepath.Join(p.dir, "parts/one"), "2\n")
	if exists(filepath.Join(q.dir, "parts/one")) || exists(filepath.Join(w.child, "parts/one")) {
		t.Fatal("two stories share a folder")
	}
	if got := git(t, p.dir, "symbolic-ref", "HEAD"); got != "refs/heads/satelle/sto_1" {
		t.Fatalf("the worktree is on %s", got)
	}
	must(t, os.RemoveAll(q.dir))
	_, err := w.made(t.Context(), "sto_2")
	must(t, err)
	if !exists(filepath.Join(q.dir, "check.sh")) {
		t.Fatal("a worktree that was lost is not made again")
	}
	must(t, w.Book.Create("sto_3", engine.Created{Title: "a story", Repository: "moon"}, ann))
	_, err = w.made(t.Context(), "sto_3")
	holds(t, err, "targets repository moon, and satelle.toml does not hold it")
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
			w := newTrial(t)
			w.apply()
			p := w.story("sto_1", c.from)
			if c.from != "" {
				w.commit(p, "paper")
			} else {
				write(t, filepath.Join(p.dir, "paper"), "x\n")
			}
			was := w.recorded("sto_1")
			if c.older {
				write(t, p.dir+".ready", "")
			}
			must(t, w.Book.Reword("sto_1", engine.Created{Title: "a story", Repository: "factory"}, ann))
			r := w.revision("sto_1")
			if !c.older {
				w.putAway("sto_1")
				at, ref := p.gitDir, p.left(was.ID)
				if c.from != "" {
					at, ref = w.child, p.branch()
				}
				if got := git(t, at, "rev-parse", ref); got != was.ID {
					t.Errorf("what it had there is kept as %s and not as %s", got, was.ID)
				}
			}
			_, err := w.made(t.Context(), "sto_1")
			must(t, err)
			if !exists(filepath.Join(p.dir, folder, configFile)) || exists(filepath.Join(p.dir, "check.sh")) || r.ID != git(t, w.Root, "rev-parse", "HEAD") {
				t.Fatalf("it is still worked on in the repository it had: %+v", r)
			}
			if got := git(t, w.child, "worktree", "list"); strings.Contains(got, "sto_1") {
				t.Fatalf("the repository it had still holds its worktree: %s", got)
			}
		})
	}
}

func TestAWorktreeThatIsRightIsNotMadeAgain(t *testing.T) {
	w := newTrial(t)
	w.apply()
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": ""} {
		p := w.story(id, repository)
		write(t, filepath.Join(p.dir, "kept"), "x\n")
		w.revision(id)
		write(t, p.dir+".ready", "")
		for range 2 {
			_, err := w.made(t.Context(), id)
			must(t, err)
		}
		if !exists(filepath.Join(p.dir, "kept")) {
			t.Errorf("the folder of %s was made again", id)
		}
	}
}

func TestOnlyAHalfMadeWorktreeOfAStoryIsRemoved(t *testing.T) {
	entry := func(w *trial, name, file string) string {
		return filepath.Join(w.child, ".git", "worktrees", name, file)
	}
	for what, c := range map[string]struct {
		leaves  func(w *trial, p place)
		removed bool
		ready   bool
	}{
		"half made": {func(w *trial, p place) {
			must(w.t, os.Remove(p.dir+".ready"))
			write(w.t, entry(w, "sto_1", "locked"), "initializing")
			write(w.t, entry(w, "sto_1", "commondir"), "")
		}, true, false},
		"half made, and its files were still written": {func(w *trial, p place) {
			must(w.t, os.Remove(p.dir+".ready"))
			write(w.t, entry(w, "sto_1", "locked"), "initializing")
		}, true, false},
		"handed out": {func(w *trial, p place) {}, false, true},
		"finished, and not yet marked as ready": {func(w *trial, p place) {
			must(w.t, os.Remove(p.dir+".ready"))
		}, false, true},
		"finished and locked by a person": {func(w *trial, p place) {
			must(w.t, os.Remove(p.dir+".ready"))
			git(w.t, w.child, "worktree", "lock", p.dir)
		}, false, true},
		"finished and locked by a person with a reason": {func(w *trial, p place) {
			must(w.t, os.Remove(p.dir+".ready"))
			git(w.t, w.child, "worktree", "lock", "--reason", "I look at it", p.dir)
		}, false, true},
	} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			w.apply()
			p := w.story("sto_1", "child")
			commit := w.commit(p, "done")
			write(t, filepath.Join(p.dir, "open"), "x\n")
			mine := filepath.Join(filepath.Dir(w.child), "mine", "sto_1")
			git(t, w.child, "worktree", "add", "--quiet", "-b", "mine", mine)
			own := filepath.Base(git(t, mine, "rev-parse", "--git-dir"))
			write(t, entry(w, own, "locked"), "initializing")
			var said []string
			w.tell = func(s string) { said = append(said, s) }
			l, err := w.lockMaking()
			must(t, err)
			must(t, l.write(making{Story: "sto_1", Repository: "child", Path: w.child, Since: time.Now()}))
			l.release()
			c.leaves(w, p)
			must(t, w.clears(t.Context()))
			if exists(p.dir) == c.removed || exists(entry(w, "sto_1", "HEAD")) == c.removed || p.ready() != c.ready {
				t.Errorf("its folder is there: %t, git holds it: %t, it is ready: %t", exists(p.dir), exists(entry(w, "sto_1", "HEAD")), p.ready())
			}
			if !c.removed && (len(said) != 0 || !exists(filepath.Join(p.dir, "open"))) {
				t.Errorf("what it held is gone, and serve says %q", said)
			}
			if c.removed && (len(said) != 1 || !strings.Contains(said[0], "the worktree of sto_1 in repository child at "+w.child+" was half made since ") || !strings.HasSuffix(said[0], ", and is removed")) {
				t.Errorf("serve says %q", said)
			}
			if !exists(filepath.Join(mine, "check.sh")) || !exists(entry(w, own, "HEAD")) {
				t.Error("a worktree of a person is gone")
			}
			_, err = w.made(t.Context(), "sto_1")
			must(t, err)
			if at := git(t, p.dir, "rev-parse", "HEAD"); at != commit {
				t.Errorf("the story goes on at %s and not at its commit %s", at, commit)
			}
		})
	}
}

func TestAWorktreeWhoseSecondMakingIsCutOffIsNotTakenAsReady(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	must(t, os.RemoveAll(p.dir))
	halted, goOn := w.halts()
	ctx, cut := context.WithCancel(t.Context())
	defer cut()
	over := make(chan error, 1)
	go func() {
		_, err := w.made(ctx, "sto_1")
		over <- err
	}()
	testutil.Until(t, 10*time.Millisecond, "git writes the files", halted, nil)
	cut()
	if err := <-over; err == nil {
		t.Fatal("a making that was cut off is said to have ended well")
	}
	goOn()
	_, err := w.made(t.Context(), "sto_1")
	must(t, err)
	if !exists(filepath.Join(p.dir, "check.sh")) {
		t.Error("the story is worked on in half a checkout")
	}
}

func TestTheChangeIsTheSameAfterARebaseAndAnotherAfterAnyEdit(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	if r := w.revision("sto_1"); r.Change != "" || len(r.Paths) != 0 {
		t.Fatalf("a story with no change has one: %+v", r)
	}
	write(t, filepath.Join(p.dir, "check.sh"), strings.Replace(read(t, p.dir, "check.sh"), "only 10 fit", "ten fit", 1))
	write(t, filepath.Join(p.dir, "a file\nwith lines"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Change")
	before := w.revision("sto_1")
	if !slices.Equal(before.Paths, []string{"a file\nwith lines", "check.sh"}) || before.ID != git(t, p.dir, "rev-parse", "HEAD") {
		t.Fatalf("%+v", before)
	}
	write(t, filepath.Join(w.child, "check.sh"), "# a line above\n"+read(t, w.child, "check.sh"))
	git(t, w.child, "commit", "--quiet", "-am", "Another")
	if r := w.revision("sto_1"); r.Change != before.Change {
		t.Fatal("the change of a story moved with its base")
	}
	git(t, p.dir, "rebase", "--quiet", "main")
	after := w.revision("sto_1")
	if after.ID == before.ID || after.Change != before.Change || !slices.Equal(after.Paths, before.Paths) {
		t.Fatalf("after a rebase %+v, before it %+v", after, before)
	}
	seen := map[string]bool{after.Change: true}
	for what, act := range map[string]func(){
		"a space": func() { write(t, filepath.Join(p.dir, "a file\nwith lines"), "x \n") },
		"a mode":  func() { must(t, os.Chmod(filepath.Join(p.dir, "check.sh"), 0o755)) },
		"a byte":  func() { write(t, filepath.Join(p.dir, "image"), "\x00\x01") },
	} {
		act()
		git(t, p.dir, "add", "--all")
		git(t, p.dir, "commit", "--quiet", "-m", what)
		if r := w.revision("sto_1"); seen[r.Change] {
			t.Errorf("%s does not count as a change", what)
		} else {
			seen[r.Change] = true
		}
	}
	landed := w.revision("sto_1")
	git(t, w.child, "merge", "--quiet", "--ff-only", landed.ID)
	if r := w.revision("sto_1"); r.Change != landed.Change || r.ID != landed.ID {
		t.Fatal("the change of a story is gone once it has landed")
	}
}

func (w *trial) fileOf(id, path string) engine.FileChange {
	w.t.Helper()
	r := w.revision(id)
	i := slices.Index(r.Paths, path)
	if i < 0 || len(r.Files) != len(r.Paths) {
		w.t.Fatalf("it is not known how %s of %s is changed: %+v", path, id, r)
	}
	return r.Files[i]
}

func TestAFileIsChangedInTheSameWayAfterARebaseAndNotAfterItsLinesMoved(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	far, twice := strings.Repeat("far\n", 9), strings.Repeat("same\n", 20)
	w.commitChild(map[string]string{"long": far + "one\ntwo\nthree\nfour\n", "twice": twice, "link": "x\n", "tool": "x\n"})
	p := w.story("sto_1", "child")
	commits := func(what string) {
		t.Helper()
		git(t, p.dir, "add", "--all")
		git(t, p.dir, "commit", "--quiet", "-m", what)
	}
	insertAt := func(line int) {
		write(t, filepath.Join(p.dir, "twice"), strings.Repeat("same\n", line)+"new\n"+strings.Repeat("same\n", 20-line))
	}
	write(t, filepath.Join(p.dir, "long"), far+"one\ntwo\nthree\nfour\nfive\n")
	write(t, filepath.Join(p.dir, "image"), "\x00\x01")
	must(t, os.Remove(filepath.Join(p.dir, "link")))
	must(t, os.Symlink("long", filepath.Join(p.dir, "link")))
	must(t, os.Chmod(filepath.Join(p.dir, "tool"), 0o755))
	insertAt(8)
	commits("Change")
	paths := []string{"image", "link", "long", "tool", "twice"}
	before := map[string]engine.FileChange{}
	for _, path := range paths {
		before[path] = w.fileOf("sto_1", path)
	}
	w.commitChild(map[string]string{"long": "above\n" + far + "one\ntwo\nthree\nfour\n"})
	git(t, p.dir, "rebase", "--quiet", "main")
	for _, path := range paths {
		if now := w.fileOf("sto_1", path); now.Patch != before[path].Patch || (path == "long") != (now.From != before[path].From && now.To != before[path].To) {
			t.Errorf("after a rebase %s is changed as %+v, and before it as %+v", path, now, before[path])
		}
	}
	insertAt(12)
	commits("The same lines at another place")
	if was, now := before["twice"], w.fileOf("sto_1", "twice"); now.Patch != was.Patch || now.From != was.From || now.To == was.To {
		t.Errorf("the lines moved, and it is changed as %+v and was as %+v", now, was)
	}
	write(t, filepath.Join(p.dir, "long"), "above\n"+far+"one\ntwo\nthree\nfour\nsix\n")
	write(t, filepath.Join(p.dir, "image"), "\x00\x02")
	must(t, os.Remove(filepath.Join(p.dir, "link")))
	must(t, os.Symlink("tool", filepath.Join(p.dir, "link")))
	write(t, filepath.Join(p.dir, "tool"), "y\n")
	commits("Edits")
	for _, path := range paths[:4] {
		if now := w.fileOf("sto_1", path); now.Patch == before[path].Patch {
			t.Errorf("after an edit %s is still changed as %+v", path, now)
		}
	}

	q := w.story("sto_2", "")
	write(t, filepath.Join(q.dir, "article"), "x\n")
	write(t, filepath.Join(q.dir, "other"), "x\n")
	was := w.fileOf("sto_2", "article")
	write(t, filepath.Join(q.dir, "other"), "y\n")
	if now := w.fileOf("sto_2", "article"); now != was {
		t.Errorf("the edit of another file changed %+v to %+v", was, now)
	}
	write(t, filepath.Join(q.dir, "article"), "y\n")
	if now := w.fileOf("sto_2", "article"); now.Patch == was.Patch || now.To == was.To {
		t.Errorf("after an edit it is still changed as %+v", now)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	must(t, err)
	return string(data)
}

func TestWhatAnAgentWroteOutsideIsUndoneAndTheRestIsCommitted(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	w.commitChild(map[string]string{"parts/base": "1\n1\n"})
	git(t, p.dir, "merge", "--quiet", "main")
	begun := w.revision("sto_1").ID
	was := read(t, p.dir, "check.sh")
	w.commitChild(map[string]string{"check.sh": was + "true\n"})
	start := p.start(1)
	must(t, p.begin(t.Context(), start, begun))
	write(t, filepath.Join(p.dir, "parts/one"), "2\n")
	write(t, filepath.Join(p.dir, "locked/file"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "The agent's own")
	must(t, os.Remove(filepath.Join(p.dir, "check.sh")))
	write(t, filepath.Join(p.dir, "parts/two"), "3\n")
	must(t, p.begin(t.Context(), start, git(t, p.dir, "rev-parse", "HEAD")))
	outside, clashed, err := p.keep(t.Context(), start, []string{"parts"}, "A story\n")
	must(t, err)
	if len(clashed) != 0 || read(t, p.dir, "check.sh") != was || p.within(t.Context(), "main", "HEAD") {
		t.Fatalf("a commit of the target branch that was not taken in counts: %v", clashed)
	}
	if slices.Sort(outside); !slices.Equal(outside, []string{"check.sh", "locked/file"}) {
		t.Fatalf("outside: %v", outside)
	}
	if got := w.revision("sto_1").Paths; !slices.Equal(got, []string{"parts/one", "parts/two"}) {
		t.Fatalf("the branch holds %v", got)
	}
	if got := git(t, p.dir, "status", "--porcelain"); got != "" {
		t.Fatalf("this is left over: %s", got)
	}
	if got := git(t, p.dir, "log", "-1", "--format=%an %s"); got != "Satelle A story" {
		t.Fatalf("the commit is by %s", got)
	}
}

func (w *trial) commitChild(files map[string]string) {
	w.t.Helper()
	for name, text := range files {
		write(w.t, filepath.Join(w.child, name), text)
	}
	git(w.t, w.child, "add", "--all")
	git(w.t, w.child, "commit", "--quiet", "-m", "Another story")
}

func (w *trial) judged(at engine.Revision) engine.Report {
	w.t.Helper()
	r, err := w.perform(w.t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 1, Revision: at, Writes: []string{"parts"}, Source: git(w.t, w.Root, "rev-parse", "HEAD")})
	must(w.t, err)
	return r
}

func (w *trial) stepBegun(files map[string]string) (place, engine.Revision) {
	w.t.Helper()
	w.apply()
	w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nlast\n", "alone": "x\n", "dropped": "x\n", "parts/both": "x\n"})
	p := w.story("sto_1", "child")
	if len(files) != 0 {
		for name, text := range files {
			write(w.t, filepath.Join(p.dir, name), text)
		}
		git(w.t, p.dir, "add", "--all")
		git(w.t, p.dir, "commit", "--quiet", "-m", "An earlier step")
	}
	at := w.revision("sto_1")
	must(w.t, p.begin(w.t.Context(), p.start(1), at.ID))
	return p, at
}

func TestWhatCameFromTheTargetBranchDuringAStepStaysAsGitMergedIt(t *testing.T) {
	const story, both = "story\n2\n3\n4\n5\nlast\n", "story\n2\n3\n4\n5\nmain\n"
	for what, c := range map[string]struct {
		files map[string]string
		takes func(t *testing.T, p place)
		own   []string
	}{
		"merged and committed": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--no-edit", "main")
		}, []string{"shared"}},
		"merged and not committed": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--no-commit", "main")
		}, []string{"shared"}},
		"rebased": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "rebase", "--quiet", "main")
		}, []string{"shared"}},
		"a story with no change": {nil, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--ff-only", "main")
		}, nil},
		"a conflict that the agent may resolve": {map[string]string{"shared": story, "parts/both": "story\n"}, func(t *testing.T, p place) {
			if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			write(t, filepath.Join(p.dir, "parts/both"), "resolved\n")
		}, []string{"parts/both", "shared"}},
	} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			p, at := w.stepBegun(c.files)
			must(t, os.Remove(filepath.Join(w.child, "dropped")))
			w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "alone": "main\n", "added": "main\n", "parts/both": "main\n"})
			c.takes(t, p)
			if r := w.judged(at); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if !p.within(t.Context(), "main", "HEAD") {
				t.Fatal("the branch does not hold the target branch")
			}
			list, err := p.git(t.Context(), "diff", "-z", "--name-only", "--no-renames", "main", "HEAD")
			must(t, err)
			if got := names(list); !slices.Equal(got, c.own) {
				t.Errorf("the branch differs from the target branch in %q and not in %q", got, c.own)
			}
			if slices.Contains(c.own, "shared") && read(t, p.dir, "shared") != both {
				t.Errorf("shared holds %q", read(t, p.dir, "shared"))
			}
			if slices.Contains(c.own, "parts/both") && read(t, p.dir, "parts/both") != "resolved\n" {
				t.Errorf("parts/both holds %q", read(t, p.dir, "parts/both"))
			}
			if got := git(t, p.dir, "status", "--porcelain"); got != "" {
				t.Errorf("this is left over: %s", got)
			}
		})
	}
}

func TestWhatAnAgentWroteOutsideIsUndoneToTheMergeWithoutIt(t *testing.T) {
	w := newTrial(t)
	p, at := w.stepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
	w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "added": "main\n", "parts/both": "main\n"})
	write(t, filepath.Join(p.dir, "shared"), "story\n2\n3\n4\n5\nagent\n")
	git(t, p.dir, "commit", "--quiet", "-am", "The agent's own")
	if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
		t.Fatal("there is no conflict")
	}
	write(t, filepath.Join(p.dir, "shared"), "story\n2\n3\n4\n5\nresolved\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Merge")
	write(t, filepath.Join(p.dir, "alone"), "agent\n")
	must(t, os.Remove(filepath.Join(p.dir, "added")))
	write(t, filepath.Join(p.dir, "parts/both"), "x\n")
	r := w.judged(at)
	if r.Verdict != engine.Failed || r.Reason != "the agent wrote outside what the step lets it write, and that was undone: added, alone, shared" {
		t.Fatalf("%+v", r)
	}
	for name, want := range map[string]string{"shared": "story\n2\n3\n4\n5\nmain\n", "alone": "x\n", "added": "main\n", "parts/both": "x\n"} {
		if got := read(t, p.dir, name); got != want {
			t.Errorf("%s holds %q and not %q", name, got, want)
		}
	}
	if !p.within(t.Context(), "main", "HEAD") || git(t, p.dir, "status", "--porcelain") != "" {
		t.Error("the branch does not hold the target branch, or something is left over")
	}
}

func TestAStepGoesBackToItsStartWhenGitCannotMergeAFileItMayNotWrite(t *testing.T) {
	for what, resolved := range map[string]bool{"the agent resolved it": true, "the agent left it": false} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			p, at := w.stepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
			base := p.ref(t.Context(), p.base())
			w.commitChild(map[string]string{"shared": "main\n2\n3\n4\n5\nlast\n", "added": "main\n"})
			if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			if resolved {
				write(t, filepath.Join(p.dir, "shared"), "both\n2\n3\n4\n5\nlast\n")
				git(t, p.dir, "add", "--all")
				git(t, p.dir, "commit", "--quiet", "-m", "Merge")
				w.revision("sto_1")
				if p.ref(t.Context(), p.base()) == base {
					t.Fatal("the base has not moved")
				}
			}
			write(t, filepath.Join(p.dir, "parts/both"), "agent\n")
			write(t, filepath.Join(p.dir, "parts/new"), "agent\n")
			r := w.judged(at)
			if r.Verdict != engine.Failed || r.Reason != "what came from the target branch conflicts in files that the step may not write: shared; "+
				"the branch is back at the revision the step started on, and what was written in the step is gone" {
				t.Fatalf("%+v", r)
			}
			if git(t, p.dir, "rev-parse", "HEAD") != at.ID || git(t, p.dir, "symbolic-ref", "HEAD") != "refs/heads/"+p.branch() {
				t.Error("the branch is not at the revision that the step started on")
			}
			if got := git(t, p.dir, "status", "--porcelain"); got != "" || exists(filepath.Join(p.dir, "parts/new")) || read(t, p.dir, "parts/both") != "x\n" {
				t.Errorf("this is left over: %s", got)
			}
			if got := w.revision("sto_1"); p.ref(t.Context(), p.base()) != base || got.Change != at.Change || !slices.Equal(got.Paths, at.Paths) {
				t.Errorf("the change of the story is %+v and was %+v", got, at)
			}
		})
	}
}

func TestWhatCameFromTheRemoteDuringAStepStaysWhateverTheCheckoutHolds(t *testing.T) {
	begun := func(t *testing.T) (w *trial, p place, at engine.Revision, bare string, asks func()) {
		w = newTrial(t)
		p, at = w.stepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
		bare = w.upstream("origin", "main")
		return w, p, at, bare, func() {
			t.Helper()
			given, err := w.Factory.newest(t.Context(), engine.Action{Item: "sto_1", Visit: 1, Revision: w.revision("sto_1")})
			must(t, err)
			if head := git(t, p.dir, "rev-parse", "HEAD"); given.Revision.ID != head {
				t.Fatalf("the step starts on %s and not on %s", given.Revision.ID, head)
			}
		}
	}
	t.Run("the checkout is behind the remote", func(t *testing.T) {
		w, p, at, bare, asks := begun(t)
		tip := lands(t, bare, "main", "landed")
		asks()
		git(t, p.dir, "merge", "--quiet", "--no-edit", tip)
		if r := w.judged(at); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got := w.revision("sto_1"); !exists(filepath.Join(p.dir, "landed")) || got.Base != tip || !slices.Equal(got.Paths, []string{"shared"}) {
			t.Errorf("the revision is %+v, and %s was taken in", got, tip)
		}
	})
	t.Run("another story landed in the checkout since the step began", func(t *testing.T) {
		w, p, at, _, asks := begun(t)
		asks()
		w.commitChild(map[string]string{"landed": "x\n"})
		git(t, p.dir, "merge", "--quiet", "--no-edit", "main")
		if r := w.judged(at); r.Verdict != engine.Passed || !exists(filepath.Join(p.dir, "landed")) {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("git cannot merge what the remote holds", func(t *testing.T) {
		w, p, _, bare, asks := begun(t)
		earlier := lands(t, bare, "main", "earlier")
		asks()
		git(t, p.dir, "merge", "--quiet", "--no-edit", earlier)
		at := w.revision("sto_1")
		git(t, p.dir, "update-ref", p.start(1), at.ID)
		tip := lands(t, bare, "main", "shared")
		asks()
		if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", tip); err == nil {
			t.Fatal("there is no conflict")
		}
		if r := w.judged(at); r.Verdict != engine.Failed || !strings.Contains(r.Reason, "conflicts in files that the step may not write: shared;") {
			t.Fatalf("%+v", r)
		}
		if got := w.revision("sto_1"); got.ID != at.ID || got.Base != earlier || p.ref(t.Context(), p.base()) != earlier || !slices.Equal(got.Paths, at.Paths) {
			t.Errorf("the revision is %+v and was %+v", got, at)
		}
	})
}

func TestACommandStartsFromWhatIsCommitted(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	write(t, filepath.Join(p.dir, ".gitignore"), "cache\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Ignore the cache")
	source := git(t, w.Root, "rev-parse", "HEAD")
	started := make(chan struct{}, 2)
	run := func(command string) engine.Report {
		return w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			started <- struct{}{}
			return w.command(ctx, a)
		}).Run(t.Context(), engine.Action{Item: "sto_1", Command: command, Source: source})
	}
	dirty := func() {
		write(t, filepath.Join(p.dir, "check.sh"), "exit 0\n")
		write(t, filepath.Join(p.dir, "new/one"), "x\n")
		write(t, filepath.Join(p.dir, "cache/one"), "x\n")
		write(t, git(t, p.dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock"), "")
	}
	dirty()
	must(t, os.Remove(git(t, p.dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")))
	must(t, p.unlock(t.Context()))
	dirty()
	if r := run("vet"); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if exists(filepath.Join(p.dir, "new")) || read(t, p.dir, "check.sh") != read(t, w.child, "check.sh") {
		t.Error("the command judged what is not committed")
	}
	if !exists(filepath.Join(p.dir, "cache/one")) {
		t.Error("the build cache is gone")
	}
	turns := &turn{}
	first, second := 0, 0
	one, err := turns.command(func() error { first++; return nil })
	must(t, err)
	two, err := turns.command(func() error { second++; return nil })
	must(t, err)
	one()
	two()
	three, err := turns.command(func() error { first++; return nil })
	must(t, err)
	three()
	if first != 2 || second != 0 {
		t.Errorf("the worktree was put back %d times for a first command and %d for a second beside it", first, second)
	}
}

func TestAWorktreeThatStaysIsToldOnce(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	must(t, w.Book.Move("sto_1", "blocked", "", "stop", ann))
	w.edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.apply()
	must(t, w.Book.Move("sto_1", engine.Prior, "", "again", ann))
	must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", ann))
	write(t, filepath.Join(p.dir, "left"), "x\n")
	var said []string
	tell := once(func(s string) { said = append(said, s) })
	w.tidy(t.Context(), tell)
	w.tidy(t.Context(), tell)
	if len(said) != 1 || !strings.HasPrefix(said[0], "the worktree of sto_1 stays: ") {
		t.Fatalf("%q", said)
	}
	must(t, os.Remove(filepath.Join(p.dir, "left")))
	w.tidy(t.Context(), tell)
	if exists(p.dir) || len(said) != 1 {
		t.Fatalf("%q", said)
	}
}

func TestAnItemWithNoRepositoryHasFilesAndTheirHash(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "")
	empty := w.revision("sto_1")
	must(t, p.begin(t.Context(), p.start(1), empty.ID))
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "x\n")
	write(t, filepath.Join(p.dir, "other.txt"), "x\n")
	outside, _, err := p.keep(t.Context(), p.start(1), []string{"attachments"}, "A story\n")
	if err != nil || !slices.Equal(outside, []string{"other.txt"}) {
		t.Fatalf("%v %v", outside, err)
	}
	one := w.revision("sto_1")
	if one.ID == empty.ID || !slices.Equal(one.Paths, []string{"attachments/a.txt"}) {
		t.Fatalf("%+v", one)
	}
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "y\n")
	if w.revision("sto_1").ID == one.ID {
		t.Fatal("the hash does not follow the files")
	}
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "x\n")
	if w.revision("sto_1").ID != one.ID {
		t.Fatal("the same files have another hash")
	}
	must(t, w.Book.Revise("sto_1", one, ann))
	w.two(offer{Items: 9})
	a := engine.Action{Item: "sto_1", Step: "code", Kind: engine.KindCommand, Worker: "host 1", Revision: one}
	w.goes("with no git remote of the factory an item with no repository", a, "host 1", "")
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "z\n")
	if r := w.safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now()); r.Verdict != engine.Passed || r.Now != nil || r.Lost != "" {
		t.Errorf("with no git remote of the factory the result is %+v", r)
	}
	if now := w.revision("sto_1"); now.ID == one.ID || read(t, p.dir, "attachments/a.txt") != "z\n" {
		t.Errorf("with no git remote of the factory the change does not count: %+v", now)
	}
	w.starts(begun{})
	w.two(offer{Items: 9})
	w.goes("on a started machine with no git remote of the factory an item with no repository", a, "", "would be lost with this machine")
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
		if got := covers([]string{c.pattern}, c.path); got != c.want {
			t.Errorf("%s over %s: %v", c.pattern, c.path, got)
		}
	}
	if covers(nil, "a") {
		t.Error("no writes let a write through")
	}
}

func TestATaskOverTwoRepositoriesCouldNotBeDone(t *testing.T) {
	w := newTrial(t)
	w.apply()
	w.story("sto_1", "child")
	w.story("sto_2", "factory")
	events, err := w.store.Read(0)
	must(t, err)
	made := engine.Created{Queue: "release", Workflow: "release", Carries: []engine.Carried{{Item: "sto_1"}, {Item: "sto_2"}}}
	for _, id := range []string{"tsk_1", "tsk_2"} {
		c := made
		if id == "tsk_2" {
			c.Carries = c.Carries[:1]
		}
		events = record(t, events, id, c)
	}
	must(t, w.store.Append(events[len(events)-2:]))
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
	_, err = w.place(t.Context(), "tsk_1")
	holds(t, err, "carries items of more than one repository (child, factory)")
	p, err := w.place(t.Context(), "tsk_2")
	if err != nil || p.repository.Path != w.child {
		t.Fatalf("%+v %v", p, err)
	}
}

func record(t *testing.T, events []ledger.Event, id string, c engine.Created) []ledger.Event {
	t.Helper()
	applied, _, err := engine.Fold(events)
	must(t, err)
	c.Version = applied.Current
	text, err := json.Marshal(c)
	must(t, err)
	last := events[len(events)-1]
	return ledger.Append(events, ledger.Event{At: last.At, Host: last.Host, Actor: satelle.Name, ActorKind: satelle.Kind, Subject: id,
		Station: applied.Sets[c.Version].Workflows[c.Workflow].Start, Operation: engine.OpCreated, Evidence: string(text)})
}

func TestCommitsThatAResetLeavesAreKeptUntilTheItemEnds(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.apply()
	var said []string
	w.tell = func(s string) { said = append(said, s) }
	p := w.story("sto_1", "child")
	base := w.revision("sto_1")
	record := func(commit string) {
		t.Helper()
		must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit, Base: base.ID}, ann))
		if got := w.revision("sto_1").ID; got != commit {
			t.Fatalf("the worktree is at %s and not at %s", got, commit)
		}
	}
	loose := func(on, name string) string {
		return git(t, w.child, "commit-tree", on+"^{tree}", "-p", on, "-m", name)
	}
	left := func(want ...string) {
		t.Helper()
		got := strings.Fields(git(t, w.child, "for-each-ref", "--format=%(objectname) %(refname)", "refs/satelle/left/"))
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
	w.commit(p, "one")
	two := w.commit(p, "two")
	other := loose(base.ID, "other")
	record(other)
	left(two)
	third := loose(base.ID, "third")
	record(third)
	left(two, other)
	record(loose(third, "ahead"))
	left(two, other)
	git(t, w.child, "branch", "held", w.commit(p, "held"))
	record(loose(third, "fourth"))
	left(two, other)

	for _, ref := range []string{judgedRefs + "sto_1/step", stoppedRef("sto_1", "step", "gate", two), unjudgedRef("sto_1", "step", other)} {
		git(t, w.child, "update-ref", ref, two)
	}
	must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", ann))
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	if got := git(t, w.child, "for-each-ref", "refs/satelle/left/", judgedRefs, stoppedRefs, unjudgedRefs); got != "" || exists(p.dir) || exists(p.known()) {
		t.Errorf("this stays of an item that ended: %q", got)
	}
}

const manySteps = `name = "small"
start = "first"
[steps.first]
command = "small"
pass = "plan"
[steps.plan]
command = "small"
gates = ["review"]
pass = "code"
fail = "triage"
[steps.triage]
gates = ["review"]
pass = "code"
[steps.code]
command = "small"
pass = "last"
fail = "plan"
[steps.last]
end = true
[[route]]
from = ["*"]
to = "first"
[[route]]
from = ["*"]
to = "plan"
[[route]]
from = ["*"]
to = "triage"
`

const stoppable = "[steps.blocked]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"blocked\"\n[[route]]\nfrom = [\"blocked\"]\nto = \"@prior\"\n"

func newStepped(t *testing.T, flow string, more ...string) *trial {
	t.Helper()
	w := newSmall(t)
	files := map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": strings.Replace(seen, "gates.seen]\ncommand = \"look\"", "gates.review]\ncommand = \"small\"", 1)}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	w.put(files)
	return w
}

func (w *trial) startsAt(what, id, commit string, given engine.Action) {
	w.t.Helper()
	r := w.revision(id)
	if given.Revision.ID != commit || r.ID != commit || r.Base != commit || len(r.Paths) != 0 {
		w.t.Errorf("%s: %s works from %s, and is at %s with base %s, and not at %s", what, given.Step, given.Revision.ID, r.ID, r.Base, commit)
	}
}

func TestAStoryLeavesItsFirstStepFromTheNewestCommitAtTheRemote(t *testing.T) {
	t.Parallel()
	for what, first := range map[string]string{
		"a gate":    "gates = [\"review\"]",
		"a command": "command = \"small\"",
		"a person":  "person = \"owner\"",
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, strings.Replace(manySteps, "command = \"small\"", first, 1))
			bare := w.upstream("origin", "main")
			w.story("sto_1", "child")
			if given := w.does("sto_1", verdictOf(engine.Passed)); given.Step != "first" {
				t.Fatalf("%+v", given)
			}
			tip := lands(t, bare, "main", "landed")
			given := w.does("sto_1", verdictOf(engine.Passed))
			if given.Step != "plan" {
				t.Fatalf("%+v", given)
			}
			w.startsAt(what, "sto_1", tip, given)
		})
	}
	t.Run("a step where stories wait after the first", func(t *testing.T) {
		t.Parallel()
		w := newStepped(t, "name = \"small\"\nstart = \"inbox\"\nwaits = \"first\"\n[steps.inbox]\ncommand = \"small\"\npass = \"sorted\"\n[steps.sorted]\ncommand = \"small\"\npass = \"first\"\n"+
			"[steps.first]\ncommand = \"small\"\npass = \"plan\"\n[steps.plan]\ncommand = \"small\"\npass = \"code\"\n[steps.code]\ncommand = \"small\"\npass = \"last\"\nfail = \"first\"\n[steps.last]\nend = true\n")
		bare := w.upstream("origin", "main")
		w.story("sto_1", "child")
		var tip string
		for i, c := range []struct {
			step    string
			verdict engine.Verdict
			moves   bool
		}{{"inbox", engine.Passed, true}, {"sorted", engine.Passed, true}, {"first", engine.Passed, true}, {"plan", engine.Passed, true}, {"code", engine.Failed, false}, {"first", engine.Passed, true}, {"plan", engine.Passed, true}} {
			if landed := lands(t, bare, "main", fmt.Sprint("landed", i)); c.moves {
				tip = landed
			}
			given := w.does("sto_1", verdictOf(c.verdict))
			if given.Step != c.step {
				t.Fatalf("it is at %s and not at %s", given.Step, c.step)
			}
			w.startsAt(c.step, "sto_1", tip, given)
		}
	})
	t.Run("a checkout with a commit of its own", func(t *testing.T) {
		t.Parallel()
		w := newStepped(t, manySteps)
		w.upstream("origin", "main")
		tip := git(t, w.child, "rev-parse", "HEAD")
		git(t, w.child, "commit", "--quiet", "--allow-empty", "-m", "Not pushed")
		w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
		w.story("sto_1", "child")
		if r := w.recorded("sto_1"); r.ID == tip {
			t.Fatal("the checkout has no commit of its own")
		}
		w.startsAt("another commit in the checkout", "sto_1", tip, w.does("sto_1", verdictOf(engine.Passed)))
	})
}

func TestAStoryGoesToTheNewestCommitUntilWorkRestsOnIt(t *testing.T) {
	t.Parallel()
	passed, failed := verdictOf(engine.Passed), verdictOf(engine.Failed)
	move := func(w *trial, to string) {
		t.Helper()
		must(t, w.Book.Move("sto_1", to, "", "it is asked for", ann))
	}
	planned := func(w *trial) { w.does("sto_1", passed); w.does("sto_1", passed); w.does("sto_1", passed) }
	for what, c := range map[string]struct {
		do    func(w *trial)
		step  string
		moves bool
	}{
		"a plan that failed":               {func(w *trial) { w.does("sto_1", passed); w.does("sto_1", failed); w.does("sto_1", passed) }, "code", true},
		"a story that code sent to plan":   {func(w *trial) { planned(w); w.does("sto_1", failed) }, "plan", true},
		"a story sent to its first step":   {func(w *trial) { planned(w); w.recorded("sto_1"); w.begin("sto_1", worker); move(w, "first") }, "first", true},
		"a plan that was accepted":         {planned, "code", false},
		"a story that was stopped at code": {func(w *trial) { planned(w); w.begin("sto_1", worker); move(w, "blocked"); move(w, engine.Prior) }, "code", false},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps+stoppable)
			bare := w.upstream("origin", "main")
			w.story("sto_1", "child")
			c.do(w)
			old, tip := git(t, w.child, "rev-parse", "HEAD"), lands(t, bare, "main", "landed")
			given := w.does("sto_1", passed)
			if given.Step != c.step {
				t.Fatalf("it is at %s", given.Step)
			}
			if !c.moves {
				tip = old
			}
			w.startsAt(what, "sto_1", tip, given)
		})
	}
	t.Run("a trial that did its first step", func(t *testing.T) {
		t.Parallel()
		w := newStepped(t, manySteps)
		bare := w.upstream("origin", "main")
		w.allows("code", "")
		id := w.tried(w.beside(func() {}))
		w.does(id, passed)
		tip := lands(t, bare, "main", "landed")
		given := w.does(id, passed)
		if given.Step != "plan" {
			t.Fatalf("it is at %s", given.Step)
		}
		w.startsAt("a trial", id, tip, given)
	})
	t.Run("a task that was tested", func(t *testing.T) {
		t.Parallel()
		w := newStepped(t, placesFlow, "workflows/rules.toml", "", "workflows/train.toml", "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"publish\"\n"+
			"[steps.publish]\ncommand = \"small\"\npass = \"out\"\nfail = \"publish\"\n[steps.out]\nend = true\ncarried = \"pass\"\n")
		bare := w.upstream("origin", "main")
		w.story("sto_1", "child")
		w.does("sto_1", passed)
		w.does("sto_1", passed)
		w.carry("sto_1", engine.KindMove)
		w.carry("tsk_1", engine.KindTask)
		tested := lands(t, bare, "main", "one")
		w.startsAt("the first step of a task", "tsk_1", tested, w.does("tsk_1", passed))
		lands(t, bare, "main", "two")
		for range 2 {
			given := w.does("tsk_1", failed)
			if given.Step != "publish" {
				t.Fatalf("%+v", given)
			}
			w.startsAt("a task that was tested", "tsk_1", tested, given)
		}
	})
}

func TestThePrimeGoesOnFromWhatAnotherHostDidAndItsWorkIsKept(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ own, bare bool }{{}, {own: true}, {bare: true}, {own: true, bare: true}} {
		own := c.own
		t.Run(fmt.Sprintf("the other host made a commit %v, the prime has no worktree %v", own, c.bare), func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			p := w.story("sto_1", "child")
			w.recorded("sto_1")
			w.recorded("sto_1")
			base := lands(t, bare, "main", "landed")
			done := engine.Revision{ID: base, Base: base}
			if own {
				git(t, bare, "branch", "made", "main")
				done = engine.Revision{ID: lands(t, bare, "made", "made"), Base: base, Paths: []string{"made"}, Change: "made"}
			}
			first := w.begin("sto_1", "host 2").Answer(engine.Passed, "")
			first.After = &done
			must(t, w.Book.Finish(first, satelle))
			if _, err := w.Revision(t.Context(), "sto_1"); err == nil {
				t.Fatal("the prime holds the commit of the other host")
			}
			if c.bare {
				must(t, w.unmake(t.Context(), p))
				must(t, errors.Join(os.Remove(p.dir+".ready"), os.Remove(p.known())))
				git(t, w.child, "worktree", "prune")
				for _, ref := range []string{"refs/heads/" + p.branch(), p.base(), p.at()} {
					git(t, w.child, "update-ref", "-d", ref)
				}
			}
			want := done.ID
			if tip := lands(t, bare, "main", "later"); !own {
				want = tip
			}

			a, last := w.begin("sto_1", "host 1"), ""
			run := w.runner(func(_ context.Context, given engine.Action) (engine.Report, error) {
				if head := git(t, p.dir, "rev-parse", "HEAD"); given.Revision.ID != want || head != want {
					t.Errorf("it works from %s at %s, and not from %s", given.Revision.ID, head, want)
				}
				last = w.commit(p, "last")
				return engine.Report{Verdict: engine.Passed}, nil
			})
			r := run.Run(t.Context(), a)
			if own {
				if last != "" || !strings.Contains(r.Lost, done.ID+", which this machine does not hold") {
					t.Fatalf("it does not wait for the commit of the other host: %+v", r)
				}
				git(t, bare, "update-ref", shared("sto_1", done.ID), done.ID)
				r = run.Run(t.Context(), a)
			}
			if r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if got := w.revision("sto_1"); got.ID != last || git(t, p.dir, "rev-parse", "HEAD~1") != want {
				t.Errorf("the revision is %+v, and the work is %s on %s", got, last, want)
			}
			if left := git(t, w.child, "for-each-ref", "refs/satelle/left/"); left != "" {
				t.Errorf("work was left: %s", left)
			}
		})
	}
}

func TestAStoryWhoseCommitCannotBePushedTakesTheNewestAgain(t *testing.T) {
	t.Parallel()
	for what, rewritten := range map[string]bool{"the branch went on": false, "the branch was rewritten": true} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			w.starts(begun{})
			write(t, filepath.Join(w.child, "second"), "x\n")
			git(t, w.child, "add", "--all")
			git(t, w.child, "commit", "--quiet", "-m", "Second")
			bare := w.upstream("origin", "main")
			w.story("sto_1", "child")
			old := w.recorded("sto_1")
			if rewritten {
				git(t, bare, "update-ref", "refs/heads/main", old.ID+"~1")
			}
			tip := lands(t, bare, "main", "landed")
			git(t, w.child, "config", "remote.origin.pushurl", bare+".away")
			a := w.begin("sto_1", "host 1")
			work := func() (given engine.Action) {
				w.runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
					given = a
					return engine.Report{Verdict: engine.Passed}, nil
				}).Run(t.Context(), a)
				return given
			}
			w.startsAt("the first try", "sto_1", tip, work())
			if r := w.safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-stubborn)); r.Lost == "" {
				t.Fatalf("a commit that is only here counts: %+v", r)
			}
			if now := w.revision("sto_1"); now.ID != old.ID || now.Base != old.Base || len(now.Paths) != 0 {
				t.Errorf("it is at %+v and not at %+v", now, old)
			}
			w.startsAt("the next try", "sto_1", tip, work())
		})
	}
}

func TestOnlyAnAcceptedPassHoldsAStory(t *testing.T) {
	t.Parallel()
	passed, failed := verdictOf(engine.Passed), verdictOf(engine.Failed)
	for what, leave := range map[string]func(w *trial){
		"the gate of the plan failed": func(w *trial) { w.does("sto_1", failed) },
		"a person moved it":           func(w *trial) { must(t, w.Book.Move("sto_1", "triage", "", "look", ann)) },
		"it was adopted": func(w *trial) {
			w.put(map[string]string{"workflows/small.toml": strings.NewReplacer("steps.plan]", "steps.design]", "\"plan\"", "\"design\"").Replace(manySteps)})
			must(t, w.Book.Adopt("sto_1", "triage", "the step is gone", ann))
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			w.story("sto_1", "child")
			w.does("sto_1", passed)
			if given := w.does("sto_1", passed); given.Step != "plan" {
				t.Fatalf("%+v", given)
			}
			leave(w)
			if given := w.does("sto_1", passed); given.Step != "triage" || given.Gate == "" {
				t.Fatalf("%+v", given)
			}
			tip := lands(t, bare, "main", "landed")
			given := w.does("sto_1", passed)
			if given.Step != "code" {
				t.Fatalf("%+v", given)
			}
			w.startsAt(what, "sto_1", tip, given)
		})
	}
}

func TestAStepThatTakesTheBranchInGetsTheNewestCommit(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"merge", "reset"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			p := w.story("sto_1", "child")
			w.does("sto_1", func(context.Context, engine.Action) (engine.Report, error) {
				w.commit(p, "own")
				return engine.Report{Verdict: engine.Passed}, nil
			})
			tip := lands(t, bare, "main", "landed")
			w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				newest := w.env(ctx, a, "SATELLE_BASE_COMMIT")
				if how == "merge" {
					git(t, p.dir, "merge", "--quiet", "--no-edit", newest)
				} else {
					git(t, p.dir, "reset", "--quiet", "--hard", newest)
				}
				return engine.Report{Verdict: engine.Passed}, nil
			})
			it, err := w.item("sto_1")
			must(t, err)
			want := map[string][]string{"merge": {"own"}, "reset": nil}[how]
			if r := it.Revision; r.Base != tip || !slices.Equal(r.Paths, want) || how == "reset" && r.ID != tip {
				t.Fatalf("after a %s to %s it is %+v", how, tip, r)
			}
		})
	}
}

func TestTheBranchIsTheOneThatTheFactoryNames(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	w.edit(configFile, "branch = \"main\"", "branch = \"trunk\"")
	git(t, w.child, "branch", "trunk")
	w.put(nil)
	bare := w.upstream("upstream", "trunk")
	lands(t, bare, "main", "another")
	tip := lands(t, bare, "trunk", "landed")
	w.story("sto_1", "child")
	w.startsAt("trunk", "sto_1", tip, w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if name, commit := w.env(ctx, a, "SATELLE_BASE"), w.env(ctx, a, "SATELLE_BASE_COMMIT"); name != "trunk" || commit != tip {
			t.Errorf("a script is given %s at %s", name, commit)
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}))
}

func TestTheCheckoutOfTheOwnerStaysAsItIs(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	bare := w.upstream("origin", "main")
	git(t, w.child, "fetch", "--quiet", "origin")
	git(t, w.child, "branch", "mine")
	write(t, filepath.Join(w.child, "check.sh"), "changed\n")
	write(t, filepath.Join(w.child, "untracked"), "x\n")
	look := func() string {
		refs := git(t, w.child, "for-each-ref", "--exclude=refs/satelle", "--exclude=refs/heads/satelle")
		return strings.Join([]string{git(t, w.child, "symbolic-ref", "HEAD"), git(t, w.child, "rev-parse", "HEAD"), refs, git(t, w.child, "status", "--porcelain"),
			read(t, w.child, "check.sh"), read(t, w.child, "untracked"), read(t, w.child, ".git/FETCH_HEAD")}, "\n")
	}
	before := look()
	tip := lands(t, bare, "main", "landed")
	w.story("sto_1", "child")
	w.startsAt("a checkout that is behind", "sto_1", tip, w.does("sto_1", verdictOf(engine.Passed)))
	if after := look(); after != before || !strings.Contains(before, "refs/remotes/origin/main") {
		t.Errorf("the checkout was\n%s\nand is\n%s", before, after)
	}
}

func TestARepositoryWithoutARemoteUsesItsOwnBranch(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	w.story("sto_1", "child")
	w.startsAt("no remote", "sto_1", git(t, w.child, "rev-parse", "main"), w.does("sto_1", verdictOf(engine.Passed)))
}

func TestAScriptThatResetsToTheOldBranchHasNoChange(t *testing.T) {
	t.Parallel()
	for what, hosts := range map[string][]cloud.Host{"one machine": nil, "two machines": {{ID: 1, This: true}, {ID: 2}}} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			w.role.know(hosts)
			p := w.story("sto_1", "child")
			tip, old := lands(t, bare, "main", "landed"), git(t, w.child, "rev-parse", "main")
			w.startsAt(what, "sto_1", tip, w.does("sto_1", verdictOf(engine.Passed)))
			w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				git(t, p.dir, "reset", "--quiet", "--hard", w.env(ctx, a, "SATELLE_BASE"))
				return engine.Report{Verdict: engine.Passed}, nil
			})
			it, err := w.item("sto_1")
			must(t, err)
			if r := it.Revision; r.ID != old || r.Base != old || len(r.Paths) != 0 {
				t.Fatalf("after a reset to %s it is %+v", old, r)
			}
		})
	}
}

func TestTheMoveLeavesWorkThatWasStarted(t *testing.T) {
	t.Parallel()
	for what, start := range map[string]func(w *trial, p place) string{
		"a commit of its own": func(w *trial, p place) string { return w.commit(p, "own") },
		"a session that was stopped": func(w *trial, p place) string {
			head := w.revision("sto_1").ID
			must(t, p.begin(t.Context(), p.start(1), head))
			write(t, filepath.Join(p.dir, "half"), "x\n")
			return head
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			p := w.story("sto_1", "child")
			want := start(w, p)
			lands(t, bare, "main", "landed")
			if given := w.does("sto_1", verdictOf(engine.Passed)); given.Revision.ID != want || git(t, p.dir, "rev-parse", "HEAD") != want || !exists(filepath.Join(p.dir, "half")) && what != "a commit of its own" {
				t.Fatalf("it goes on from %s and not from %s", given.Revision.ID, want)
			}
		})
	}
}

func TestAChangeInAWorktreeIsSeenAtTheNextLook(t *testing.T) {
	started := countsGit(t)
	for _, refs := range []string{"files", "reftable"} {
		t.Run(refs, func(t *testing.T) {
			w := newTrial(t)
			w.apply()
			if refs != "files" {
				git(t, w.child, "refs", "migrate", "--ref-format="+refs)
			}
			p := w.story("sto_1", "child")
			first := w.commit(p, "first")
			start := git(t, w.child, "rev-parse", "main")
			sees := func(what, id, base string, paths ...string) {
				t.Helper()
				if r := w.revision("sto_1"); r.ID != id || r.Base != base || !slices.Equal(r.Paths, paths) {
					t.Errorf("after %s it is seen at %+v, and not at %s on %s with %v", what, r, id, base, paths)
				}
				w.recorded("sto_1")
				started()
				w.revision("sto_1")
				asks := started()
				for range 50 {
					if len(asks) == 0 {
						break
					}
					time.Sleep(fileTick)
					w.revision("sto_1")
					asks = started()
				}
				if len(asks) != 0 {
					t.Errorf("a look after %s, with nothing changed since the last, starts git: %q", what, asks)
				}
			}
			sees("its first commit", first, start, "first")
			second := w.commit(p, "second")
			sees("another commit", second, start, "first", "second")
			git(t, p.dir, "reset", "--quiet", "--hard", first)
			sees("a reset", first, start, "first")
			git(t, p.dir, "checkout", "--quiet", "--detach", second)
			sees("another HEAD", second, start, "first", "second")
			git(t, p.dir, "checkout", "--quiet", "satelle/sto_1")
			sees("the HEAD it had", first, start, "first")
			git(t, w.child, "pack-refs", "--all")
			sees("its refs were packed", first, start, "first")
			git(t, w.child, "update-ref", "refs/heads/satelle/sto_1", second)
			git(t, w.child, "pack-refs", "--all")
			sees("a commit whose ref was packed", second, start, "first", "second")
			git(t, w.child, "update-ref", "refs/heads/main", first)
			sees("the branch it goes to moved", second, first, "second")
			git(t, w.child, "update-ref", p.base(), second)
			git(t, w.child, "update-ref", "refs/heads/main", second)
			sees("its base moved with the branch", second, second)
			git(t, w.child, "update-ref", p.remoteTip(), start)
			sees("the tip of the remote was fetched", second, start, "first", "second")
			for _, ref := range []string{p.base(), p.at(), p.on()} {
				git(t, w.child, "update-ref", "--no-deref", ref, first)
				started()
				if w.revision("sto_1"); len(started()) == 0 {
					t.Errorf("after %s changed, git is not asked", ref)
				}
				if ref != p.base() {
					git(t, w.child, "update-ref", "--no-deref", "-d", ref)
				}
				sees(ref+" was set and is as before", second, start, "first", "second")
			}
			git(t, p.dir, "reset", "--quiet", "--hard", start)
			third := w.commit(p, "third")
			git(t, p.dir, "reset", "--quiet", "--hard", second)
			w.revision("sto_1")
			must(t, w.Book.Revise("sto_1", engine.Revision{ID: third, Base: start, Paths: []string{"third"}}, ann))
			if at, now := w.revision("sto_1"), git(t, p.dir, "rev-parse", "HEAD"); at.ID != now || now != third {
				t.Errorf("after the ledger names %s it is seen at %s, and its worktree is at %s", third, at.ID, now)
			}
		})
	}
}

func startsNone(t *testing.T, started func() []string, look func()) {
	t.Helper()
	var asks []string
	testutil.Until(t, fileTick, "a look at which nothing changed starts no git", func() bool {
		started()
		look()
		asks = started()
		return len(asks) == 0
	}, func() string { return fmt.Sprintf("it starts %q", asks) })
}

func plainly(t *testing.T, dir string) (r engine.Revision) {
	t.Helper()
	at := []string{"--git-dir=" + filepath.Join(t.TempDir(), "plain.git"), "--work-tree=" + dir}
	plain := func(args ...string) string { return git(t, dir, append(slices.Clone(at), args...)...) }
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
	started := countsGit(t)
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "")
	at := func(name string) string { return filepath.Join(p.dir, name) }
	write(t, at("paper"), "one\n")
	write(t, at("parts/deep/list"), "a\n")
	w.recorded("sto_1")
	for _, c := range []struct {
		what   string
		change func()
	}{
		{"a file was rewritten with the same size and time", func() {
			was, err := os.Stat(at("paper"))
			must(t, err)
			write(t, at("paper"), "two\n")
			must(t, os.Chtimes(at("paper"), was.ModTime(), was.ModTime()))
		}},
		{"a file was added", func() { write(t, at("more"), "x\n") }},
		{"a file was renamed", func() { must(t, os.Rename(at("more"), at("other"))) }},
		{"a file was made executable", func() { must(t, os.Chmod(at("other"), 0o755)) }},
		{"a file was removed", func() { must(t, os.Remove(at("other"))) }},
		{"a file in a subfolder was changed", func() { write(t, at("parts/deep/list"), "b\n") }},
	} {
		before := w.revision("sto_1").ID
		startsNone(t, started, func() { w.revision("sto_1") })
		c.change()
		got, want := w.revision("sto_1"), plainly(t, p.dir)
		if got.ID == before || !reflect.DeepEqual(got, want) {
			t.Errorf("after %s it is seen at %+v, and git gives %+v", c.what, got, want)
		}
		w.recorded("sto_1")
		startsNone(t, started, func() { got = w.revision("sto_1") })
		if !reflect.DeepEqual(got, want) {
			t.Errorf("after %s the kept answer is %+v, and git gives %+v", c.what, got, want)
		}
	}
}

func TestWhatAStepAGateOrTheLedgerChangesInAFolderIsSeenAtTheNextLook(t *testing.T) {
	started := countsGit(t)
	w := newSmall(t)
	w.apply()
	w.published()
	p := w.story("sto_1", "")
	paper := filepath.Join(p.dir, "paper")
	write(t, paper, "first\n")
	first := w.recorded("sto_1")
	for _, gate := range []string{"", "seen"} {
		startsNone(t, started, func() { w.revision("sto_1") })
		text := "written at gate " + gate + "\n"
		a := engine.Action{Item: "sto_1", Step: "first", Gate: gate, Kind: engine.KindCommand, Worker: worker, Revision: w.revision("sto_1")}
		if r := w.runner(func(context.Context, engine.Action) (engine.Report, error) {
			return engine.Report{Verdict: engine.Passed}, os.WriteFile(paper, []byte(text), 0o644)
		}).Run(t.Context(), a); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got, want := w.revision("sto_1"), plainly(t, p.dir); got.ID != want.ID || read(t, p.dir, "paper") != text {
			t.Errorf("after the work at gate %q it is seen at %s, and git gives %s", gate, got.ID, want.ID)
		}
		w.recorded("sto_1")
	}
	startsNone(t, started, func() { w.revision("sto_1") })
	must(t, w.Book.Revise("sto_1", first, satelle))
	if got := w.revision("sto_1"); got.ID != first.ID || read(t, p.dir, "paper") != "first\n" {
		t.Errorf("after revision %s in the ledger it is seen at %s", first.ID, got.ID)
	}
}

func TestTheFolderOfAnEndedItemWithoutCommitsIsRemoved(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": looks + "command = \"small\"\n"})
	done, bare, open := w.story("sto_done", ""), w.story("sto_bare", ""), w.story("sto_open", "")
	for _, p := range []place{done, open} {
		write(t, filepath.Join(p.dir, "parts/paper"), "x\n")
	}
	for _, p := range []place{done, bare, open} {
		w.recorded(p.id)
		w.revision(p.id)
		if !exists(p.known()) {
			t.Fatalf("nothing lies beside the folder of %s", p.id)
		}
	}
	for _, p := range []place{done, bare} {
		must(t, w.Book.Move(p.id, "dropped", "", "not wanted", ann))
	}
	half := w.workDir("sto_cut.gone")
	write(t, filepath.Join(half, "paper"), "x\n")
	w.Close()
	var err error
	w.Factory, err = Open(w.Root)
	must(t, err)
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	for _, path := range []string{done.dir, done.dir + ".ready", done.known(), bare.dir, bare.dir + ".ready", bare.known(), open.dir, half} {
		if exists(path) {
			t.Errorf("%s stays", path)
		}
	}
	_, err = w.made(t.Context(), open.id)
	must(t, err)
	if !exists(done.gitDir) || !exists(filepath.Join(open.dir, "parts/paper")) {
		t.Error("the files that the ledger names, or those of the open item, are gone")
	}
}

func TestAFolderOfAnEndedItemThatHoldsSomethingElseStaysAndIsToldOnce(t *testing.T) {
	started := countsGit(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": looks + "command = \"small\"\n"})
	for id, c := range map[string]struct {
		says        string
		change, end func(dir string)
	}{
		"sto_changed": {"it holds something else than revision ", func(dir string) { write(t, filepath.Join(dir, "paper"), "y\n") },
			func(dir string) { write(t, filepath.Join(dir, "paper"), "x\n") }},
		"sto_more": {"it holds something else than revision ", func(dir string) { write(t, filepath.Join(dir, "more"), "x\n") },
			func(dir string) { must(t, os.Remove(filepath.Join(dir, "more"))) }},
		"sto_git": {"it holds a git repository", func(dir string) { git(t, dir, "init", "--quiet") },
			func(dir string) { must(t, os.RemoveAll(filepath.Join(dir, ".git"))) }},
	} {
		t.Run(id, func(t *testing.T) {
			p := w.story(id, "")
			write(t, filepath.Join(p.dir, "paper"), "x\n")
			w.recorded(id)
			must(t, w.Book.Move(id, "dropped", "", "not wanted", ann))
			c.change(p.dir)
			var said []string
			tell := once(func(s string) { said = append(said, s) })
			w.tidy(t.Context(), tell)
			w.tidy(t.Context(), tell)
			startsNone(t, started, func() { w.tidy(t.Context(), tell) })
			if len(said) != 1 || !strings.HasPrefix(said[0], "the folder of "+id+" stays: "+c.says) || !exists(filepath.Join(p.dir, "paper")) {
				t.Fatalf("%q", said)
			}
			c.end(p.dir)
			w.tidy(t.Context(), tell)
			if exists(p.dir) || len(said) != 1 {
				t.Fatalf("it stays with the files of the ledger: %q", said)
			}
		})
	}
}

func (w *trial) putAway(id string) {
	w.t.Helper()
	w.tidy(w.t.Context(), func(s string) { w.t.Error(s) })
	if exists(w.workDir(id)) || exists(w.workDir(id)+".ready") {
		w.t.Fatalf("the folder of %s stays", id)
	}
}

func TestAnOpenItemHasItsFolderOnlyWhileARunNeedsIt(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		id, repository string
		older, behind  bool
	}{
		"a story with a repository":                        {id: "sto_1", repository: "child"},
		"a story whose branch stands behind the ledger":    {id: "sto_1", repository: "child", behind: true},
		"a request that waits for its stories":             {id: "req_1"},
		"a story of an older Satelle":                      {id: "sto_1", repository: "child", older: true},
		"a request of an older Satelle, which waits still": {id: "req_1", older: true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.put(map[string]string{"workflows/ask.toml": asking, "workflows/rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n[gates.seen]\ncommand = \"small\"\n[requests]\nworkflow = \"ask\"\n"})
			w.apply()
			if c.repository == "" {
				_, _, err := w.Book.Request(c.id, engine.Created{Title: "a wish"}, ann)
				must(t, err)
				w.does(c.id, func(ctx context.Context, a engine.Action) (engine.Report, error) {
					write(t, filepath.Join(w.workDir(c.id), "parts/paper"), "x\n")
					return engine.Report{Verdict: engine.Passed, Stories: &engine.Given{New: []engine.NewStory{{ID: "sto_2", Created: engine.Created{Title: "a part"}}}}}, nil
				})
				w.begin(c.id, w.me())
				if it, err := w.item(c.id); err != nil || it.Step != "wait" {
					t.Fatalf("it does not wait for its stories: %+v %v", it, err)
				}
			} else {
				p := w.story(c.id, c.repository)
				write(t, filepath.Join(p.dir, "run"), "#!/bin/sh\n")
				must(t, os.Chmod(filepath.Join(p.dir, "run"), 0o755))
				w.commit(p, "paper")
			}
			now := w.recorded(c.id)
			w.revision(c.id)
			p, err := w.place(t.Context(), c.id)
			must(t, err)
			if c.older {
				write(t, p.dir+".ready", "")
			}
			type given struct {
				env   []string
				files map[string]string
			}
			runs := func(gate string) (got given) {
				t.Helper()
				a := engine.Action{Item: c.id, Step: "first", Gate: gate, Kind: engine.KindCommand, Command: "small", Worker: worker, Revision: now, Visit: 1}
				if r := w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
					w.tidy(ctx, func(s string) { t.Error(s) })
					if a.Revision.ID != now.ID {
						t.Errorf("gate %q runs at %s and not at %s", gate, a.Revision.ID, now.ID)
					}
					s, err := w.setting(ctx, a)
					got.env, got.files = slices.Sorted(slices.Values(s.env)), map[string]string{}
					return engine.Report{Verdict: engine.Passed}, errors.Join(err, filepath.WalkDir(p.dir, func(path string, d fs.DirEntry, err error) error {
						if err != nil || d.Name() == ".git" || d.IsDir() {
							return err
						}
						about, err := d.Info()
						if err == nil {
							got.files[path] = about.Mode().String() + " " + read(t, filepath.Dir(path), d.Name())
						}
						return err
					}))
				}).Run(t.Context(), a); r.Verdict != engine.Passed {
					t.Fatalf("gate %q: %+v", gate, r)
				}
				return got
			}
			for _, gate := range []string{"", "seen"} {
				stayed := runs(gate)
				if len(stayed.files) == 0 || len(stayed.env) == 0 {
					t.Fatalf("the run got %+v", stayed)
				}
				h := w.enter(engine.Action{Item: c.id}, cloud.Lease{ID: 7})
				w.tidy(t.Context(), func(s string) { t.Error(s) })
				if !exists(p.dir) {
					t.Errorf("the folder is gone as work that another machine gave begins")
				}
				w.letGo(h)
				w.putAway(c.id)
				if r := w.revision(c.id); !reflect.DeepEqual(r.ID, now.ID) || exists(p.dir) {
					t.Errorf("a look sees %+v, or makes the folder", r)
				}
				if c.behind {
					git(t, w.child, "update-ref", "refs/heads/"+p.branch(), "main")
				}
				if again := runs(gate); !reflect.DeepEqual(again, stayed) {
					t.Errorf("at gate %q the run got %+v, and with the folder that stayed %+v", gate, again, stayed)
				}
			}
			w.putAway(c.id)
		})
	}
}

func TestACommitMadeByHandIsRecordedBeforeItsWorktreeGoes(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	w.recorded("sto_1")
	made := w.commit(p, "one")
	silent := func(s string) { t.Error(s) }
	w.tidy(t.Context(), silent)
	if !exists(p.dir) {
		t.Fatal("the worktree went with a commit that the ledger does not have")
	}
	if got := w.recorded("sto_1"); got.ID != made {
		t.Fatalf("the ledger has %s and not %s", got.ID, made)
	}
	w.role.set(true, true, 0, time.Time{})
	other := w.commit(p, "two")
	w.tidy(t.Context(), silent)
	if !exists(p.dir) {
		t.Errorf("on a machine that does not lead the worktree went with %s, which no ledger has", other)
	}
	git(t, p.dir, "reset", "--quiet", "--hard", made)
	w.putAway("sto_1")
	if got := git(t, w.child, "rev-parse", p.branch()); got != made {
		t.Errorf("the branch is at %s and not at %s", got, made)
	}
}
