package work_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAStoryThatComesBackHasItsWorktreeAndIsPublishedAgain(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"small\"\n"})
	bare := filepath.Join(t.TempDir(), "child.git")
	hosttest.Git(t, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
	hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
	p := w.Story("sto_1", "child")
	commit := w.Commit(p, "work")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
	published := func(want bool) {
		t.Helper()
		w.Swept = time.Time{}
		w.ShareWork(t.Context(), func(s string) { t.Error(s) }, func(do func()) { do() })
		w.Exchange(t.Context(), func(s string) { t.Error(s) })
		if got := strings.Contains(hosttest.Git(t, bare, "for-each-ref", "--format=%(objectname) %(refname)"), commit+" "+factory.Shared("sto_1", commit)); got != want {
			t.Fatalf("the commit is at the remote: %t", got)
		}
	}
	published(true)
	hosttest.Must(t, w.Book.Move("sto_1", "dropped", "", "not wanted", hosttest.Ann))
	published(false)
	w.Tidy(t.Context(), func(s string) { t.Error(s) })
	if factory.Exists(p.Dir) {
		t.Fatal("the worktree stays")
	}
	hosttest.Must(t, w.Book.Move("sto_1", "first", "", "wanted", hosttest.Ann))
	if got := w.RevisionOf("sto_1").ID; got != commit {
		t.Errorf("it is at %s and not at %s", got, commit)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "work")); err != nil {
		t.Error(err)
	}
	published(true)
}
