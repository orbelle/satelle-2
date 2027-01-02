package work_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestNothingThatCarriedFilesStaysWhenAnotherGitHoldsTheRefsForLong(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Published()
	w.ApplyNow()
	p := w.Story("sto_1", "")
	hosttest.Write(t, filepath.Join(p.Dir, "paper"), "made\n")
	files := w.RevisionOf("sto_1").ID
	hosttest.Git(t, w.Root, "config", "core.packedRefsTimeout", "0")
	held := filepath.Join(w.Root, ".git", "packed-refs.lock")
	hosttest.Write(t, held, "")
	ended := make(chan error, 1)
	go func() { ended <- w.SendFiles(t.Context(), p, files) }()
	removes := func() bool {
		locks, err := filepath.Glob(filepath.Join(w.Root, ".git", "refs", "satelle", "files", "sto_1", "*.lock"))
		hosttest.Must(t, err)
		return slices.ContainsFunc(locks, func(lock string) bool { return factory.Exists(strings.TrimSuffix(lock, ".lock")) })
	}
	testutil.Until(t, time.Millisecond, "what carried the files is being removed", func() bool { return removes() || len(ended) == 1 }, nil)
	if out, err := exec.Command("git", "-C", w.Root, "-c", "core.packedRefsTimeout=1000", "pack-refs").CombinedOutput(); err == nil || !strings.Contains(string(out), "packed-refs.lock") {
		t.Fatalf("a git that waits a second for the refs did not give up: %v %s", err, out)
	}
	if len(ended) == 1 || !removes() {
		t.Error("what carried the files is not waited for while another git holds the refs")
	}
	hosttest.Must(t, os.Remove(held))
	hosttest.Must(t, <-ended)
	if left := hosttest.Git(t, w.Root, "for-each-ref", "refs/satelle/files/"); left != "" {
		t.Errorf("the factory still has %s", left)
	}
}
