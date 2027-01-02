package factory_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func listed(t *testing.T, want ...string) {
	t.Helper()
	got, err := factory.Factories()
	hosttest.Must(t, err)
	if !slices.Equal(got, want) {
		t.Fatalf("the list holds %v and not %v", got, want)
	}
}

func TestAJoinedOrGivenFactoryIsListedOnceAndASecondCheckoutIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SATELLE_FACTORY", "")
	a := hosttest.NewSmall(t)
	a.ApplyNow()
	b := a.Clone()
	b.CopyOf(a)
	other := hosttest.NewSmall(t)
	other.ApplyNow()
	said, err := factory.Give(a.Root)
	hosttest.Must(t, err)
	if said != a.Root+" is given to the service" {
		t.Errorf("it says %q", said)
	}
	if said, err := factory.Give(a.Root); said != "" || err != nil {
		t.Errorf("given again it says %q, %v", said, err)
	}
	_, err = factory.Give(b.Root)
	hosttest.Holds(t, err, "satelle service drop "+a.Root)
	linked := filepath.Join(t.TempDir(), "linked")
	hosttest.Git(t, a.Root, "worktree", "add", "--quiet", linked)
	root, err := factory.Find(linked)
	hosttest.Must(t, err)
	if root != a.Root {
		t.Errorf("a linked worktree is taken for %s", root)
	}
	_, err = factory.Give(other.Root)
	hosttest.Must(t, err)
	listed(t, a.Root, other.Root)

	broken := hosttest.NewSmall(t)
	hosttest.Must(t, broken.Close())
	hosttest.Write(t, broken.Runtime("ledger.db"), "this is no ledger, and it is long enough to look at")
	_, err = factory.Give(broken.Root)
	hosttest.Holds(t, err, "ledger.db")
	listed(t, a.Root, other.Root)

	hosttest.Must(t, os.Rename(a.Root, a.Root+"-gone"))
	hosttest.Must(t, factory.Drop(a.Root))
	_, err = factory.Give(b.Root)
	hosttest.Must(t, err)
	listed(t, other.Root, b.Root)
	hosttest.Holds(t, factory.Drop(a.Root), "was not given")
}

func TestAFactoryWithNoEventIsListedByItsPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := hosttest.NewSmall(t)
	bare := filepath.Join(t.TempDir(), "bare")
	hosttest.Write(t, filepath.Join(bare, factory.Folder, factory.ConfigFile), "name = \"bare\"\n")
	for _, root := range []string{a.Root, bare} {
		said, err := factory.Give(root)
		hosttest.Must(t, err)
		if !strings.Contains(said, "nothing is applied yet, and the service works for it when something is") {
			t.Errorf("it says %q", said)
		}
	}
	listed(t, a.Root, bare)
	if factory.Exists(filepath.Join(bare, factory.Folder, "runtime")) {
		t.Error("a folder was made in a factory with nothing applied")
	}
}
