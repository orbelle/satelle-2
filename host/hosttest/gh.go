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
