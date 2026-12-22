package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC2IntegrationFixtureRepositoriesRunGitWithCoreFsyncNone(t *testing.T) {
	t.Parallel()
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	if got := strings.TrimSpace(git(t, repo, "config", "--show-scope", "--get-all", "core.fsync")); got != "command\tnone" {
		t.Fatalf("AC2: a fixture repository takes core.fsync as %q, want none from the suite's environment and from nowhere else", got)
	}
}
