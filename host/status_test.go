package host

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyACommitThatChangesTheSubstrateAndIsAheadIsNewerAC1(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	newer := func(when, want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if s.Newer != want {
			t.Errorf("%s: the newer commit is %q, not %q", when, s.Newer, want)
		}
	}
	commit := func(message string) string {
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", message)
		return git(t, w.Root, "rev-parse", "HEAD")
	}
	newer("just applied", "")
	write(t, filepath.Join(w.Root, "notes.txt"), "a note\n")
	commit("Outside the substrate")
	newer("a commit outside .satelle", "")
	w.edit(configFile, "items = 2", "items = 3")
	newer("a change that is not committed", "")
	head := commit("More items")
	newer("a commit to .satelle", head)
	w.apply()
	newer("applied again", "")
	git(t, w.Root, "checkout", "--quiet", "HEAD~1")
	newer("a checkout that is behind", "")
}

func TestStatusReadsTheLoadThatServeLeft(t *testing.T) {
	w := newTrial(t)
	proc(t)
	w.apply()
	held, err := w.lock()
	must(t, err)
	for i := range 2 {
		stat(t, 40*i, 60*i)
		must(t, w.measure(t.Context(), time.Now().Add(time.Duration(i)*measuring)))
	}
	look := func() Status {
		t.Helper()
		f, err := Look(w.Root, t.TempDir())
		must(t, err)
		defer f.Close()
		s, err := f.Status(t.Context())
		must(t, err)
		return s
	}
	if m := look().Machine; m == nil || m.Number != 2 || m.Most != 2 || m.Measures[0].Value != 40 {
		t.Errorf("another process reads %+v", m)
	}
	must(t, held.Close())
	if m := look().Machine; m != nil {
		t.Errorf("serve is stopped, and status shows %+v", m)
	}
}
