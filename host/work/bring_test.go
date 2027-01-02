package work_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAWorktreeThatIsBehindFollowsTheLedgerAndWorkDoneHereCounts(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	commit := func(name string) string {
		hosttest.Write(t, filepath.Join(p.Dir, name), "x\n")
		hosttest.Git(t, p.Dir, "add", "--all")
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", name)
		return hosttest.Git(t, p.Dir, "rev-parse", "HEAD")
	}
	old := w.RevisionOf("sto_1")
	hosttest.Must(t, w.Book.Revise("sto_1", old, hosttest.Ann))
	w.RevisionOf("sto_1")
	here := commit("here")
	if r := w.RevisionOf("sto_1"); r.ID != here || r.Base != old.ID {
		t.Fatalf("what is done here does not count: %+v", r)
	}
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	w.RevisionOf("sto_1")
	there := commit("there")
	hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", here)
	hosttest.Write(t, filepath.Join(p.Dir, "left"), "x\n")
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: there, Base: old.ID}, hosttest.Ann))
	if r := w.RevisionOf("sto_1"); r.ID != there || !factory.Exists(filepath.Join(p.Dir, "there")) || factory.Exists(filepath.Join(p.Dir, "left")) {
		t.Errorf("a worktree that is behind is taken for new work: %+v, and the ledger is at %s", r, there)
	}
}

func TestAWorktreeIsResetOnlyWhenItIsNotAheadOrAnotherHostWorkedSince(t *testing.T) {
	testutil.Beside(t)
	for what, c := range map[string]struct {
		do    func(h *hosttest.Ahead) string
		stays bool
	}{
		"ahead of a revision that it was not seen at": {func(h *hosttest.Ahead) string {
			h.StoppedAs("host 1")
			return h.Commit(h.Place, "last")
		}, true},
		"ahead, and another host finished since": {func(h *hosttest.Ahead) string {
			h.RevisionOf("sto_1")
			h.StoppedAs("host 1")
			last := h.Commit(h.Place, "last")
			h.FinishedAs("host 2")
			return last
		}, false},
		"ahead, and another host finished since, and a gate was started here": {func(h *hosttest.Ahead) string {
			h.RevisionOf("sto_1")
			h.StoppedAs("host 1")
			last := h.Commit(h.Place, "last")
			h.FinishedAs("host 2")
			if a := h.BeginsAs("host 1"); a.Gate != "seen" {
				h.T.Fatalf("%+v was started", a)
			}
			return last
		}, false},
		"ahead by what was done after another host finished": {func(h *hosttest.Ahead) string {
			h.RevisionOf("sto_1")
			h.FinishedAs("host 2")
			h.RevisionOf("sto_1")
			return h.Commit(h.Place, "last")
		}, true},
		"on another line": {func(h *hosttest.Ahead) string {
			hosttest.Git(h.T, h.Dir, "reset", "--quiet", "--hard", h.Old.ID)
			return h.Commit(h.Place, "last")
		}, false},
	} {
		for _, reopened := range []bool{false, true} {
			for _, given := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, reopened %v, given %v", what, reopened, given), func(t *testing.T) {
					testutil.Beside(t)
					h := hosttest.NewAhead(t)
					last := c.do(h)
					if reopened {
						h.OpensAgain()
					}
					want := h.Now.ID
					if c.stays {
						want = last
					}
					if given {
						hosttest.Must(t, h.Bring(t.Context(), h.Place, engine.Action{Item: "sto_1", Revision: h.Now}))
					} else if got := h.RevisionOf("sto_1").ID; got != want {
						t.Errorf("the revision is %s and not %s", got, want)
					}
					if got := h.Tip(); got != want {
						t.Errorf("the worktree is at %s and not at %s", got, want)
					}
				})
			}
		}
	}
}

func TestALateCommitOfALostAttemptDoesNotCount(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewAhead(t)
	h.RevisionOf("sto_1")
	h.StoppedAs("host 1")
	found, _ := h.Turns.LoadOrStore("sto_1", &work.Turn{})
	held := found.(*work.Turn)
	held.Work.Lock()
	h.FinishedAs("host 2")
	if got := h.RevisionOf("sto_1").ID; got != h.Now.ID {
		t.Fatalf("the revision is %s", got)
	}
	late := h.Commit(h.Place, "late")
	held.Work.Unlock()
	if got := h.RevisionOf("sto_1").ID; got != h.Now.ID {
		t.Errorf("the late commit %s counts: the revision is %s", late, got)
	}
	if got := hosttest.Git(t, h.Child, "for-each-ref", "--format=%(objectname)", "refs/satelle/left/sto_1/"); got != late {
		t.Errorf("%q is kept and not the late commit %s", got, late)
	}
}

func TestWorkGivenToAHostThatStandsByIsKeptWhenItsMarkIsOld(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewAhead(t)
	h.StoppedAs("host 1")
	last := h.Commit(h.Place, "last")
	h.OpensAgain()
	h.Role.Set(true, true, 1, time.Now().Add(time.Hour))
	a := h.BeginsAs("host 1")
	hosttest.Must(t, h.Bring(t.Context(), h.Place, a))
	if got := h.Tip(); got != last {
		t.Errorf("the work goes on from %s and not from %s", got, last)
	}
}

func TestASavedCommitIsPushedAgainUntilTheRemoteHasItOrTheLedgerNamesAnother(t *testing.T) {
	testutil.Beside(t)
	inPlace := func(do func()) { do() }
	begin := func(t *testing.T) (h *hosttest.Ahead, bare string, said *cloudtest.Log, tell func(string)) {
		h = hosttest.NewAhead(t)
		bare = h.Upstream("origin", "main")
		h.Role.Set(true, true, 1, time.Time{})
		said = &cloudtest.Log{}
		return h, bare, said, func(s string) { said.Write([]byte(s + "\n")) }
	}
	missing := func(h *hosttest.Ahead) []string { return h.OfferWith(h.T.Context(), nil).Said().Missing }
	at := func(h *hosttest.Ahead, bare string) string {
		return hosttest.Git(h.T, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/satelle/*.*")
	}
	refuse := func(h *hosttest.Ahead) {
		hosttest.Git(h.T, h.Child, "remote", "set-url", "--push", "origin", filepath.Join(h.T.TempDir(), "away.git"))
	}
	t.Run("the push is refused", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		refuse(h)
		h.ShareWork(t.Context(), tell, inPlace)
		until, ok := h.Factory.Paused.Load(factory.Shared("sto_1", h.Now.ID))
		if !ok || time.Until(until.(time.Time)) > time.Minute || !slices.Equal(missing(h), []string{"sto_1"}) || !strings.Contains(said.String(), "is not shared with the git remote") {
			t.Fatalf("the next try is at %v, %v is missing, and it says %q", until, missing(h), said.String())
		}
		hosttest.Git(t, h.Child, "remote", "set-url", "--push", "origin", bare)
		h.Factory.Paused.Clear()
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.Now.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q, and %v is missing", got, missing(h))
		}
	})
	t.Run("a push hangs", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		dir := t.TempDir()
		hangs, opens, slow := filepath.Join(dir, "hangs"), filepath.Join(dir, "opens"), filepath.Join(dir, "slow")
		hosttest.Write(t, slow, "#!/bin/sh\nmkdir "+hangs+" 2> /dev/null || exec git-receive-pack \"$@\"\nwhile [ ! -e "+opens+" ]; do sleep 0.1; done\nexit 1\n")
		hosttest.Must(t, os.Chmod(slow, 0o755))
		hosttest.Git(t, h.Child, "config", "remote.origin.receivepack", slow)
		var first sync.WaitGroup
		h.ShareWork(t.Context(), tell, first.Go)
		testutil.Until(t, 20*time.Millisecond, "the first push hangs", func() bool { return factory.Exists(hangs) }, said.String)
		h.Factory.Paused.Clear()
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.Now.ID {
			t.Errorf("while one push hangs the git remote has %q", got)
		}
		hosttest.Write(t, opens, "")
		first.Wait()
		if len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("after the commit was pushed %v is missing, and it says %q", missing(h), said.String())
		}
	})
	t.Run("the ledger names another", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, _, tell := begin(t)
		refuse(h)
		h.ShareWork(t.Context(), tell, inPlace)
		h.Commit(h.Place, "next")
		next := h.RevisionOf("sto_1")
		hosttest.Must(t, h.Book.Revise("sto_1", next, hosttest.Ann))
		hosttest.Git(t, h.Child, "remote", "set-url", "--push", "origin", bare)
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != next.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q and not %s, and %v is missing", got, next.ID, missing(h))
		}
	})
	t.Run("another machine holds the commit", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		there := hosttest.Lands(t, bare, "main", "there")
		hosttest.Git(t, bare, "update-ref", factory.Shared("sto_1", there), there)
		hosttest.Must(t, h.Book.Revise("sto_1", engine.Revision{ID: there, Base: h.Old.ID}, hosttest.Ann))
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != there || h.Repository.Tree().Commit(t.Context(), there) != "" || len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("the git remote has %q, %v is missing, and it says %q", got, missing(h), said.String())
		}
	})
}
