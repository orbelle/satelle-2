package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	routeOut    = "[[route]]\nfrom = [\"*\"]\nto = \"gone\"\n"
	directFlow  = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n[steps.gone]\nend = true\n" + routeOut
	queuedFlow  = "name = \"queued\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"ready\"\n[steps.ready]\nqueue = \"train\"\npass = \"last\"\nfail = \"first\"\n[steps.last]\nend = true\n[steps.gone]\nend = true\n" + routeOut
	trainFlow   = "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n[steps.gone]\nend = true\ncarried = \"queue\"\n" + routeOut
	branchRules = "[queues.train]\nworkflow = \"train\"\nstart = \"auto\"\nmin = 1\n[[workflows.rule]]\nworkflow = \"small\"\n"
)

func newBranched(t *testing.T) *hosttest.Trial {
	t.Helper()
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": directFlow, "workflows/queued.toml": queuedFlow, "workflows/train.toml": trainFlow, "workflows/rules.toml": branchRules})
	return w
}

func TestACommitThatNoStoryBroughtIsRecordedWithWhoMadeItAndWhen(t *testing.T) {
	testutil.Beside(t)
	w := newBranched(t)
	bare := w.Upstream("origin", "main")
	at := filepath.Join(t.TempDir(), "mal")
	hosttest.Git(t, filepath.Dir(at), "clone", "--quiet", bare, at)
	w.Raised("sto_1", "child", "small")
	w.Recorded("sto_1")
	w.Raised("sto_2", "factory", "small")
	w.Recorded("sto_2")
	w.RecordedAre("before anything was pushed,")

	made := time.Now().Add(time.Hour).Truncate(time.Second)
	first := w.Hands(at, "one", made)
	hosttest.Git(t, at, "push", "--quiet", "origin", "main")
	w.RecordedAre("after a push by hand,", "By hand: one")
	want := engine.Past{Repository: "child", Branch: "main", Commit: first, Author: "Mal", At: made.UTC(), Subject: "By hand: one"}
	if got := w.Strays()[0].Past; got != want {
		t.Errorf("it is recorded as %+v and not as %+v", got, want)
	}
	hosttest.Must(t, w.Close())
	again, err := host.Open(w.Root)
	hosttest.Must(t, err)
	t.Cleanup(func() { again.Close() })
	w.Factory = again
	w.RecordedAre("after another start,", "By hand: one")

	p, done := w.AtIt("sto_1")
	w.Commit(p, "two")
	hosttest.Git(t, p.Dir, "pull", "--quiet", "--no-rebase", "--no-edit", "origin", "main")
	hosttest.Git(t, p.Dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	done()
	w.CarryKinds("sto_1", engine.KindMove)
	w.RecordedAre("after a story took it in and landed,", "By hand: one")

	hosttest.Git(t, at, "pull", "--quiet", "origin", "main")
	w.Hands(at, "three", made)
	hosttest.Git(t, at, "push", "--quiet", "origin", "main")
	hosttest.Must(t, w.Book.Revise("sto_2", engine.Revision{ID: w.Hands(w.Root, "four", made)}, factory.Satelle))
	hosttest.Must(t, os.Rename(bare, bare+".gone"))
	if said := w.LooksAt(); len(said) != 1 || !strings.Contains(said[0], "what reached branch main of repository child is not known") {
		t.Errorf("of a remote that does not answer it says %q", said)
	}
	if s := w.Strays(); len(s) != 2 || s[1].Repository != "factory" || s[1].Subject != "By hand: four" {
		t.Errorf("while the remote does not answer these are recorded: %+v", s)
	}
	hosttest.Must(t, os.Rename(bare+".gone", bare))
	w.RecordedAre("when it answers again,", "By hand: one", "By hand: four", "By hand: three")
}

func TestCommitsOfAStoryAndMergesOfAReleaseBelongToThem(t *testing.T) {
	testutil.Beside(t)
	loads := func(w *hosttest.Trial) (done func()) {
		w.Built("sto_1", "queued", "one")
		w.Built("sto_2", "queued", "two")
		w.CarryKinds("sto_1", engine.KindMove)
		w.CarryKinds("sto_2", engine.KindMove)
		w.CarryKinds("tsk_1", engine.KindTask)
		p, done := w.AtIt("tsk_1")
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
		}
		w.OnChild("merge", "--quiet", "--ff-only", "satelle/tsk_1")
		return done
	}
	ends := func(w *hosttest.Trial, task string) {
		w.CarryKinds(task, engine.KindMove)
		w.CarryKinds("sto_1", engine.KindMove)
		w.CarryKinds("sto_2", engine.KindMove)
	}
	for name, lands := range map[string]func(*hosttest.Trial){
		"a story with several commits that took the branch in": func(w *hosttest.Trial) {
			w.Raised("sto_1", "child", "small")
			p, done := w.AtIt("sto_1")
			w.Commit(p, "one")
			w.Built("sto_2", "small", "two")
			w.OnChild("merge", "--quiet", "--ff-only", "satelle/sto_2")
			w.CarryKinds("sto_2", engine.KindMove)
			hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", "main")
			w.Commit(p, "three")
			w.OnChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			done()
			w.CarryKinds("sto_1", engine.KindMove)
		},
		"a release that merges two stories": func(w *hosttest.Trial) {
			loads(w)()
			ends(w, "tsk_1")
		},
		"a merge that a git server makes": func(w *hosttest.Trial) {
			w.Built("sto_1", "small", "one")
			w.Built("sto_2", "small", "two")
			for _, id := range []string{"sto_1", "sto_2"} {
				w.OnChild("merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
				w.CarryKinds(id, engine.KindMove)
			}
		},
		"a story whose later step left a commit that does not land": func(w *hosttest.Trial) {
			w.Built("sto_1", "queued", "one")
			w.OnChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			p, err := w.Made(t.Context(), "sto_1")
			hosttest.Must(t, err)
			hosttest.Git(t, p.Dir, "commit", "--quiet", "--allow-empty", "-m", "Noted after it landed")
			w.Recorded("sto_1")
			w.RecordedAre("while the story is still open,")
			w.CarryKinds("sto_1", engine.KindMove)
			w.CarryKinds("tsk_1", engine.KindTask)
			_, done := w.AtIt("tsk_1")
			done()
			w.CarryKinds("tsk_1", engine.KindMove)
			w.CarryKinds("sto_1", engine.KindMove)
		},
		"a release that was cancelled after it landed": func(w *hosttest.Trial) {
			loads(w)()
			hosttest.Must(t, w.Book.Move("tsk_1", "gone", "", "the publishing failed", hosttest.Ann))
			w.CarryKinds("tsk_2", engine.KindTask)
			_, done := w.AtIt("tsk_2")
			done()
			ends(w, "tsk_2")
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := newBranched(t)
			lands(w)
			w.RecordedAre("after it landed,")
			w.Hands(w.Child, "last", time.Now())
			w.RecordedAre("after a commit by hand,", "By hand: last")
		})
	}
}

func TestOnlyWhatCameAfterTheFirstStoryOfARepositoryIsCompared(t *testing.T) {
	testutil.Beside(t)
	w := newBranched(t)
	now := time.Now()
	w.Hands(w.Child, "before", now.Add(-time.Hour))
	w.Hands(w.Root, "elsewhere", now.Add(time.Hour))
	w.RecordedAre("without a story,")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	w.RecordedAre("after the first story was raised,")
	w.Hands(w.Child, "between", now.Add(time.Hour))
	w.RecordedAre("before the first story is worked on,", "By hand: between")
	w.Recorded("sto_1")
	w.RecordedAre("once it is known where it began,", "By hand: between")
	w.Hands(w.Child, "after", now.Add(-time.Hour))
	w.RecordedAre("after an older commit was brought later,", "By hand: between", "By hand: after")
}

func TestAStoryThatLandedAsOneCommitAccountsForThatCommitOnly(t *testing.T) {
	testutil.Beside(t)
	w := newBranched(t)
	const lines = "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	hosttest.Write(t, filepath.Join(w.Child, "lines"), lines)
	w.OnChild("add", "--all")
	w.OnChild("commit", "--quiet", "-m", "Lines")
	squash := func(id string) (commit string) {
		t.Helper()
		w.OnChild("merge", "--quiet", "--squash", "satelle/"+id)
		w.OnChild("commit", "--quiet", "-m", "Squash "+id)
		w.CarryKinds(id, engine.KindMove)
		return hosttest.Git(t, w.Child, "rev-parse", "HEAD")
	}
	for id, change := range map[string][2]string{"sto_1": {"3\n", "three\n"}, "sto_2": {"6\n", "six\n"}} {
		p := w.Raised(id, "child", "small")
		_, done := w.AtIt(id)
		hosttest.Write(t, filepath.Join(p.Dir, "lines"), strings.Replace(lines, change[0], change[1], 1))
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-am", "The first half")
		w.Commit(p, "more of "+id)
		done()
	}
	first := squash("sto_1")
	squash("sto_2")
	w.RecordedAre("after two stories landed as one commit each,")
	w.OnChild("revert", "--no-edit", first)
	w.OnChild("cherry-pick", first)
	w.RecordedAre("after the change of a story was pushed again,", `Revert "Squash sto_1"`, "Squash sto_1")

	early := w.Hands(w.Child, "early", time.Now())
	w.OnChild("revert", "--no-edit", early)
	w.Raised("sto_3", "child", "small")
	p, done := w.AtIt("sto_3")
	hosttest.Write(t, filepath.Join(p.Dir, "early"), "early\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "The same as a story")
	done()
	squash("sto_3")
	w.RecordedAre("after a story brought what was pushed before it began,", `Revert "Squash sto_1"`, "Squash sto_1", "By hand: early", `Revert "By hand: early"`)
}

func TestACommitWaitsUntilTheWorkThatMayHaveBroughtItHasEnded(t *testing.T) {
	testutil.Beside(t)
	for name, passes := range map[string]bool{"the item passes": true, "the item is cancelled": false} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := newBranched(t)
			w.Built("sto_1", "queued", "one")
			w.OnChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
			w.RecordedAre("while the story is open,")
			if !passes {
				hosttest.Must(t, w.Book.Move("sto_1", "gone", "", "not wanted", hosttest.Ann))
				w.RecordedAre("after it was cancelled,", "one")
				return
			}
			w.CarryKinds("sto_1", engine.KindMove)
			w.CarryKinds("tsk_1", engine.KindTask)
			_, done := w.AtIt("tsk_1")
			done()
			w.CarryKinds("tsk_1", engine.KindMove)
			w.CarryKinds("sto_1", engine.KindMove)
			w.RecordedAre("after it passed,")
		})
	}
	t.Run("a command runs", func(t *testing.T) {
		testutil.Beside(t)
		w := newBranched(t)
		w.Raised("sto_1", "child", "small")
		p, done := w.AtIt("sto_1")
		w.Commit(p, "one")
		w.OnChild("merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.Hands(w.Child, "two", time.Now())
		w.RecordedAre("while the command runs,")
		w.Raised("sto_2", "child", "small")
		_, later := w.AtIt("sto_2")
		done()
		w.RecordedAre("after it ended without one of them,", "By hand: two")
		later()
	})
}
