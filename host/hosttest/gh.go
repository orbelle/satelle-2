package hosttest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func GivesGh(t *testing.T, token, from string) {
	t.Helper()
	bin := t.TempDir()
	Write(t, filepath.Join(bin, "gh"), testutil.Gh)
	Must(t, os.Chmod(filepath.Join(bin, "gh"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, name := range factory.GhTokens {
		t.Setenv(name, "")
	}
	t.Setenv("GH_CONFIG_DIR", "")
	t.Setenv(factory.GitToken, token)
	t.Setenv("SATELLE_FACTORY_URL", from)
}

func (w *Trial) ChangesVet(text string) (source string) {
	w.T.Helper()
	w.Edit("scripts/vet", "set -eu", "set -eu\n"+text+"exit 0")
	Git(w.T, w.Root, "commit", "--quiet", "-am", "Ask gh")
	w.ApplyNow()
	w.Story("sto_1", "child")
	source, err := w.Source()
	Must(w.T, err)
	return source
}
