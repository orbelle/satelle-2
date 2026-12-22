package host

import (
	"path/filepath"
	"testing"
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
