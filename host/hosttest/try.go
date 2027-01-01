package hosttest

import (
	"path/filepath"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Allows(ends string, more string) {
	w.T.Helper()
	at := filepath.Join(w.Root, factory.Folder, factory.ConfigFile)
	Write(w.T, at, Read(w.T, filepath.Dir(at), factory.ConfigFile)+"[trial]\nends = [\""+ends+"\"]\n"+more)
	Git(w.T, w.Root, "commit", "--quiet", "--all", "-m", "Allow trials")
	w.ApplyNow()
}

func (w *Trial) Beside(change func()) (commit string) {
	w.T.Helper()
	main := Git(w.T, w.Root, "symbolic-ref", "--short", "HEAD")
	Git(w.T, w.Root, "checkout", "--quiet", "-B", "beside")
	change()
	Git(w.T, w.Root, "add", "--all")
	Git(w.T, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Try it")
	commit = Git(w.T, w.Root, "rev-parse", "HEAD")
	Git(w.T, w.Root, "checkout", "--quiet", main)
	return commit
}

func (w *Trial) Try(commit string) (string, error) {
	w.T.Helper()
	file := filepath.Join(w.T.TempDir(), "story.toml")
	Write(w.T, file, "title = \"Try\"\ntext = \"a text\"\nrepository = \"child\"\n")
	id, _, err := w.NewTrial(w.T.Context(), file, commit, factory.Caller{Actor: Ann})
	return id, err
}

func (w *Trial) Tried(commit string) string {
	w.T.Helper()
	id, err := w.Try(commit)
	Must(w.T, err)
	return id
}
