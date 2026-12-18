package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC2GitCmdKeepsCoreFsyncNoneAndDropsTheRepositoryVariables(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if out, err := gitCmd(dir, "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	t.Setenv("GIT_DIR", filepath.Join(dir, "elsewhere"))
	out, err := gitCmd(repo, "config", "--show-scope", "--get-all", "core.fsync").Output()
	if err != nil {
		t.Fatalf("AC2: git through gitCmd does not take core.fsync from the fixture environment: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "command\tnone" {
		t.Fatalf("AC2: git through gitCmd takes core.fsync as %q, want none from the environment", got)
	}
	top, err := gitLine(repo, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatalf("gitCmd took GIT_DIR from the environment: %v", err)
	}
	if want, _ := filepath.EvalSymlinks(repo); top != want {
		t.Fatalf("gitCmd ran in %s, want %s", top, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "elsewhere")); !os.IsNotExist(err) {
		t.Fatalf("gitCmd wrote the GIT_DIR from the environment: %v", err)
	}
}
