package factory_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAPrimeStartsNoGitForFilesThatItHolds(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	p := w.Story("sto_1", "")
	hosttest.Write(t, filepath.Join(p.Dir, "a.txt"), "x\n")
	made := w.RevisionOf("sto_1")
	past, err := engine.Open(w.Store, "nut", func() time.Time { return time.Now().Add(-time.Hour) })
	hosttest.Must(t, err)
	hosttest.Must(t, past.Revise("sto_1", made, factory.Satelle))
	hosttest.Must(t, w.Book.Follow())
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}})
	offers := func() factory.Offer { return w.OfferWith(t.Context(), nil).Said() }
	testutil.Until(t, factory.FileTick, "files that are there are not asked for again", func() bool {
		started()
		if o := offers(); len(o.Files) != 0 {
			t.Fatalf("the prime lacks %v", o.Files)
		}
		return !slices.ContainsFunc(started(), func(did string) bool { return strings.Contains(did, made.ID) })
	}, func() string { return "git is asked each time" })
	object := filepath.Join(p.GitDir, "objects", made.ID[:2], made.ID[2:])
	hosttest.Must(t, os.Rename(object, filepath.Join(t.TempDir(), "object")))
	before := time.Now().Add(-time.Hour)
	hosttest.Must(t, os.Chtimes(filepath.Dir(object), before, before))
	if o := offers(); !slices.Equal(o.Files, []string{"sto_1"}) {
		t.Errorf("once they are gone the prime lacks %v", o.Files)
	}
}
