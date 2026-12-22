package integration

import (
	"strings"
	"testing"
)

func TestAC3SatelleServerTakesTheDatabaseURLOnlyFromItsEnvironment(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, flag := range []string{"--database-url", "--database", "--db"} {
		cmd := toolchainCommand("go", "run", "./cmd/satelle-server", "serve", flag, "postgres://satelle:fixture-secret@127.0.0.1:1/satelle")
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "usage") || strings.Contains(string(out), "fixture-secret") {
			t.Errorf("AC3: satelle-server serve %s: %v\n%s", flag, err, out)
		}
	}
}
