package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	routeOut    = "[[route]]\nfrom = [\"*\"]\nto = \"gone\"\n"
	directFlow  = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n[steps.gone]\nend = true\n" + routeOut
	queuedFlow  = "name = \"queued\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"ready\"\n[steps.ready]\nqueue = \"train\"\npass = \"last\"\nfail = \"first\"\n[steps.last]\nend = true\n[steps.gone]\nend = true\n" + routeOut
	trainFlow   = "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n[steps.gone]\nend = true\ncarried = \"queue\"\n" + routeOut
	branchRules = "[queues.train]\nworkflow = \"train\"\nstart = \"auto\"\nmin = 1\n[[workflows.rule]]\nworkflow = \"small\"\n"
)

func newBranched(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": directFlow, "workflows/queued.toml": queuedFlow, "workflows/train.toml": trainFlow, "workflows/rules.toml": branchRules})
	return w
}

func (w *trial) hands(dir, name string, at time.Time) (commit string) {
	w.t.Helper()
	write(w.t, filepath.Join(dir, name), name+"\n")
	git(w.t, dir, "add", "--all")
	cmd := exec.Command("git", "-C", dir, "-c", "user.name=Mal", "commit", "--quiet", "-m", "By hand: "+name)
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339), "GIT_AUTHOR_DATE="+at.Format(time.RFC3339))
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("%v\n%s", err, out)
	}
	return git(w.t, dir, "rev-parse", "HEAD")
}

func (w *trial) raised(id, repository, workflow string) place {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: repository, Workflow: workflow}, ann))
	p, err := w.made(w.t.Context(), id)
	must(w.t, err)
	return p
}

func (w *trial) atIt(id string) (p place, done func()) {
	w.t.Helper()
	w.recorded(id)
	a := w.begin(id, worker)
	p, err := w.made(w.t.Context(), id)
	must(w.t, err)
	return p, func() {
		w.t.Helper()
		r := w.revision(id)
		result := a.Answer(engine.Passed, "")
		result.After = &r
		must(w.t, w.Book.Finish(result, satelle))
	}
}

func (w *trial) built(id, workflow, name string) (revision string) {
	w.t.Helper()
	w.raised(id, "child", workflow)
	p, done := w.atIt(id)
	revision = w.commit(p, name)
	done()
	return revision
}

func (w *trial) looksAt() (said []string) {
	w.t.Helper()
	must(w.t, w.compare(w.t.Context(), func(s string) { said = append(said, s) }))
	return said
}

func (w *trial) strays() (list []engine.Stray) {
	w.Book.View(func(_ engine.Applied, state engine.State) { list = state.Strays() })
	return list
}

func (w *trial) recordedAre(when string, want ...string) {
	w.t.Helper()
	if said := w.looksAt(); len(said) != 0 {
		w.t.Errorf("%s it says %q", when, said)
	}
	var got []string
	for _, s := range w.strays() {
		got = append(got, s.Subject)
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("%s these are recorded: %q, and not %q\n%s", when, got, want, git(w.t, w.child, "log", "--graph", "--all", "--format=%h %s %d"))
	}
}

func (w *trial) onChild(args ...string) { w.t.Helper(); git(w.t, w.child, args...) }

func TestACommitThatNoStoryBroughtIsRecordedWithWhoMadeItAndWhen(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	bare := w.upstream("origin", "main")
	at := filepath.Join(t.TempDir(), "mal")
	git(t, filepath.Dir(at), "clone", "--quiet", bare, at)
	w.raised("sto_1", "child", "small")
	w.recorded("sto_1")
	w.raised("sto_2", "factory", "small")
	w.recorded("sto_2")
	w.recordedAre("before anything was pushed,")

	made := time.Now().Add(time.Hour).Truncate(time.Second)
	first := w.hands(at, "one", made)
	git(t, at, "push", "--quiet", "origin", "main")
	w.recordedAre("after a push by hand,", "By hand: one")
	want := engine.Past{Repository: "child", Branch: "main", Commit: first, Author: "Mal", At: made.UTC(), Subject: "By hand: one"}
	if got := w.strays()[0].Past; got != want {
		t.Errorf("it is recorded as %+v and not as %+v", got, want)
	}
	must(t, w.Close())
	again, err := Open(w.Root)
	must(t, err)
	t.Cleanup(func() { again.Close() })
	w.Factory = again
	w.recordedAre("after another start,", "By hand: one")

	p, done := w.atIt("sto_1")
	w.commit(p, "two")
	git(t, p.dir, "pull", "--quiet", "--no-rebase", "--no-edit", "origin", "main")
	git(t, p.dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	done()
	w.carry("sto_1", engine.KindMove)
	w.recordedAre("after a story took it in and landed,", "By hand: one")

	git(t, at, "pull", "--quiet", "origin", "main")
	w.hands(at, "three", made)
	git(t, at, "push", "--quiet", "origin", "main")
	must(t, w.Book.Revise("sto_2", engine.Revision{ID: w.hands(w.Root, "four", made)}, satelle))
	must(t, os.Rename(bare, bare+".gone"))
	if said := w.looksAt(); len(said) != 1 || !strings.Contains(said[0], "what reached branch main of repository child is not known") {
		t.Errorf("of a remote that does not answer it says %q", said)
	}
	if s := w.strays(); len(s) != 2 || s[1].Repository != "factory" || s[1].Subject != "By hand: four" {
		t.Errorf("while the remote does not answer these are recorded: %+v", s)
	}
	must(t, os.Rename(bare+".gone", bare))
	w.recordedAre("when it answers again,", "By hand: one", "By hand: four", "By hand: three")
}

func TestCommitsOfAStoryAndMergesOfAReleaseBelongToThem(t *testing.T) {
	t.Parallel()
	loads := func(w *trial) (done func()) {
		w.built("sto_1", "queued", "one")
		w.built("sto_2", "queued", "two")
		w.carry("sto_1", engine.KindMove)
		w.carry("sto_2", engine.KindMove)
		w.carry("tsk_1", engine.KindTask)
		p, done := w.atIt("tsk_1")
		for _, id := range []string{"sto_1", "sto_2"} {
			git(t, p.dir, "merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
		}
		w.onChild("merge", "--quiet", "--ff-only", "satelle/tsk_1")
		return done
	}
	ends := func(w *trial, task string) {
		w.carry(task, engine.KindMove)
		w.carry("sto_1", engine.KindMove)
		w.carry("sto_2", engine.KindMove)
	}
	for name, lands := range map[string]func(*trial){
		"a story with several commits that took the branch in": func(w *trial) {
			w.raised("sto_1", "child", "small")
			p, done := w.atIt("sto_1")
			w.commit(p, "one")
			w.built("sto_2", "small", "two")
			w.onChild("merge", "--quiet", "--ff-only", "satelle/sto_2")
			w.carry("sto_2", engine.KindMove)
			git(t, p.dir, "merge", "--quiet", "--no-edit", "main")
			w.commit(p, "three")
			w.onChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			done()
			w.carry("sto_1", engine.KindMove)
		},
		"a release that merges two stories": func(w *trial) {
			loads(w)()
			ends(w, "tsk_1")
		},
		"a merge that a git server makes": func(w *trial) {
			w.built("sto_1", "small", "one")
			w.built("sto_2", "small", "two")
			for _, id := range []string{"sto_1", "sto_2"} {
				w.onChild("merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
				w.carry(id, engine.KindMove)
			}
		},
		"a story whose later step left a commit that does not land": func(w *trial) {
			w.built("sto_1", "queued", "one")
			w.onChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			p, err := w.made(t.Context(), "sto_1")
			must(t, err)
			git(t, p.dir, "commit", "--quiet", "--allow-empty", "-m", "Noted after it landed")
			w.recorded("sto_1")
			w.recordedAre("while the story is still open,")
			w.carry("sto_1", engine.KindMove)
			w.carry("tsk_1", engine.KindTask)
			_, done := w.atIt("tsk_1")
			done()
			w.carry("tsk_1", engine.KindMove)
			w.carry("sto_1", engine.KindMove)
		},
		"a release that was cancelled after it landed": func(w *trial) {
			loads(w)()
			must(t, w.Book.Move("tsk_1", "gone", "", "the publishing failed", ann))
			w.carry("tsk_2", engine.KindTask)
			_, done := w.atIt("tsk_2")
			done()
			ends(w, "tsk_2")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newBranched(t)
			lands(w)
			w.recordedAre("after it landed,")
			w.hands(w.child, "last", time.Now())
			w.recordedAre("after a commit by hand,", "By hand: last")
		})
	}
}

func TestOnlyWhatCameAfterTheFirstStoryOfARepositoryIsCompared(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	now := time.Now()
	w.hands(w.child, "before", now.Add(-time.Hour))
	w.hands(w.Root, "elsewhere", now.Add(time.Hour))
	w.recordedAre("without a story,")
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.recordedAre("after the first story was raised,")
	w.hands(w.child, "between", now.Add(time.Hour))
	w.recordedAre("before the first story is worked on,", "By hand: between")
	w.recorded("sto_1")
	w.recordedAre("once it is known where it began,", "By hand: between")
	w.hands(w.child, "after", now.Add(-time.Hour))
	w.recordedAre("after an older commit was brought later,", "By hand: between", "By hand: after")
}

func TestAStoryThatLandedAsOneCommitAccountsForThatCommitOnly(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	const lines = "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	write(t, filepath.Join(w.child, "lines"), lines)
	w.onChild("add", "--all")
	w.onChild("commit", "--quiet", "-m", "Lines")
	squash := func(id string) (commit string) {
		t.Helper()
		w.onChild("merge", "--quiet", "--squash", "satelle/"+id)
		w.onChild("commit", "--quiet", "-m", "Squash "+id)
		w.carry(id, engine.KindMove)
		return git(t, w.child, "rev-parse", "HEAD")
	}
	for id, change := range map[string][2]string{"sto_1": {"3\n", "three\n"}, "sto_2": {"6\n", "six\n"}} {
		p := w.raised(id, "child", "small")
		_, done := w.atIt(id)
		write(t, filepath.Join(p.dir, "lines"), strings.Replace(lines, change[0], change[1], 1))
		git(t, p.dir, "commit", "--quiet", "-am", "The first half")
		w.commit(p, "more of "+id)
		done()
	}
	first := squash("sto_1")
	squash("sto_2")
	w.recordedAre("after two stories landed as one commit each,")
	w.onChild("revert", "--no-edit", first)
	w.onChild("cherry-pick", first)
	w.recordedAre("after the change of a story was pushed again,", `Revert "Squash sto_1"`, "Squash sto_1")

	early := w.hands(w.child, "early", time.Now())
	w.onChild("revert", "--no-edit", early)
	w.raised("sto_3", "child", "small")
	p, done := w.atIt("sto_3")
	write(t, filepath.Join(p.dir, "early"), "early\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "The same as a story")
	done()
	squash("sto_3")
	w.recordedAre("after a story brought what was pushed before it began,", `Revert "Squash sto_1"`, "Squash sto_1", "By hand: early", `Revert "By hand: early"`)
}

func TestACommitWaitsUntilTheWorkThatMayHaveBroughtItHasEnded(t *testing.T) {
	t.Parallel()
	for name, passes := range map[string]bool{"the item passes": true, "the item is cancelled": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newBranched(t)
			w.built("sto_1", "queued", "one")
			w.onChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			w.recordedAre("while the story is open,")
			if !passes {
				must(t, w.Book.Move("sto_1", "gone", "", "not wanted", ann))
				w.recordedAre("after it was cancelled,", "one")
				return
			}
			w.carry("sto_1", engine.KindMove)
			w.carry("tsk_1", engine.KindTask)
			_, done := w.atIt("tsk_1")
			done()
			w.carry("tsk_1", engine.KindMove)
			w.carry("sto_1", engine.KindMove)
			w.recordedAre("after it passed,")
		})
	}
	t.Run("a command runs", func(t *testing.T) {
		t.Parallel()
		w := newBranched(t)
		w.raised("sto_1", "child", "small")
		p, done := w.atIt("sto_1")
		w.commit(p, "one")
		w.onChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.hands(w.child, "two", time.Now())
		w.recordedAre("while the command runs,")
		w.raised("sto_2", "child", "small")
		_, later := w.atIt("sto_2")
		done()
		w.recordedAre("after it ended without one of them,", "By hand: two")
		later()
	})
}
