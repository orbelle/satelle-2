package satelle

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDocumented(t *testing.T) {
	text := strings.Join(strings.Fields(string(readBytes(t, filepath.Join(repoRoot(t), "docs", "RUN.md")))), " ")
	for _, want := range []string{
		"curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh",
		"SHA256SUMS", "installs nothing",
		"1.x", "satelle-2", "untouched", "satelle.prev",
		"SATELLE_VERSION=2.2.0", "SATELLE_INSTALL_NAME", "SATELLE_INSTALL_DIR",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("AC8: docs/RUN.md lacks %q", want)
		}
	}
}
