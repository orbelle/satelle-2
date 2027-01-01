package hosttest

import (
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Breaks() (mend func()) {
	w.T.Helper()
	Git(w.T, w.Child, "worktree", "add", "--quiet", "-b", "mine", filepath.Join(filepath.Dir(w.Child), "mine"))
	common := filepath.Join(w.Child, ".git", "worktrees", "mine", "commondir")
	Write(w.T, common, "")
	return func() { Write(w.T, common, "../..\n") }
}

func (m *Member) LacksNothing() {
	m.T.Helper()
	m.Until("status names no lack", func() bool {
		now, err := m.Status(m.T.Context())
		Must(m.T, err)
		return len(now.Lacks)+len(now.Unpassed) == 0
	})
}

func (w *Trial) Halts() (halted func() bool, goOn func()) {
	w.T.Helper()
	at := w.T.TempDir()
	stop, reached := filepath.Join(at, "stop"), filepath.Join(at, "reached")
	Write(w.T, stop, "")
	Write(w.T, filepath.Join(w.Child, ".git", "info", "attributes"), "check.sh filter=halts\n")
	Git(w.T, w.Child, "config", "filter.halts.smudge", "touch '"+reached+"'; while [ -e '"+stop+"' ]; do sleep 0.05; done; cat")
	return func() bool { return factory.Exists(reached) }, func() { Must(w.T, os.Remove(stop)) }
}
