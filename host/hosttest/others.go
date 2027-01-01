package hosttest

import (
	"path/filepath"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) ToldOthers(session string) (facts string) {
	w.T.Helper()
	for _, r := range [][2]string{{"child", w.Child}, {"factory", w.Root}} {
		facts += "- repository " + r[0] + ": " + filepath.Join(w.SessionDir(session), "repositories", r[0]) + " at " + Git(w.T, r[1], "rev-parse", "refs/heads/main") + "\n"
	}
	return facts
}

func (w *Trial) Neighbour(name string) (dir string) {
	w.T.Helper()
	w.Edit(factory.ConfigFile, "[repositories.child]\n", "[repositories."+name+"]\npath = \"../"+name+"\"\nbranch = \"main\"\n[repositories.child]\n")
	return filepath.Join(filepath.Dir(w.Root), name)
}

func (w *Trial) Cloned(name string) (dir, bare string) {
	w.T.Helper()
	dir, bare = w.Neighbour(name), filepath.Join(w.T.TempDir(), name+".git")
	Git(w.T, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
	Git(w.T, w.Child, "clone", "--quiet", bare, dir)
	return dir, bare
}
