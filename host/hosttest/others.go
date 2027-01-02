package hosttest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) ToldOthers(session string, but ...string) (facts string) {
	w.T.Helper()
	if len(but) == 0 {
		facts = "- checkout: " + filepath.Join(w.SessionDir(session), "checkout") + "\n"
	}
	for _, r := range [][2]string{{"child", w.Child}, {"factory", w.Root}} {
		if slices.Contains(but, r[0]) {
			continue
		}
		facts += "- repository " + r[0] + ": " + filepath.Join(w.SessionDir(session), "repositories", r[0]) + " at " + Git(w.T, r[1], "rev-parse", "refs/heads/main") + "\n"
	}
	return facts
}

func (w *Trial) ToldToFind(id string) string {
	w.T.Helper()
	program, err := os.Executable()
	Must(w.T, err)
	dir := w.SessionDir(id)
	told := factory.Grok.Told(factory.AgentSession{Reader: true, File: filepath.Join(dir, "prompt.md")})
	for _, how := range []string{"list FOLDER\n", "search 'EXPRESSION' FOLDER (", "read FILE,", "read FILE FIRST LAST ("} {
		if !strings.Contains(told, ": "+program+" find "+dir+" do "+how) {
			w.T.Errorf("a reader on grok is not told %q:\n%s", how, told)
		}
	}
	return told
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
