package gate

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestAC2CommandKeepsCoreFsyncNoneAndDropsOtherGitAndSatelleVariables(t *testing.T) {
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("SATELLE_ITEM", "sto_x")
	cmd := Command(context.Background(), t.TempDir(), "git", "config", "--show-scope", "--get-all", "core.fsync")
	out, err := cmd.Output()
	Finish(cmd)
	if err != nil {
		t.Fatalf("AC2: git under gate.Command does not take core.fsync from the fixture environment: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "command\tnone" {
		t.Fatalf("AC2: git under gate.Command takes core.fsync as %q, want none from the environment", got)
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "SATELLE_") {
			t.Fatalf("gate.Command passed %s", kv)
		}
	}
	if !slices.Contains(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1") {
		t.Fatal("gate.Command dropped GIT_NO_REPLACE_OBJECTS")
	}
}
