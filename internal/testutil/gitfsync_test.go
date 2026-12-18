package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAC2FixtureGitCommitsAndPacksWithCoreFsyncNoneFromTheEnvironment(t *testing.T) {
	home := TempDir(t)
	global := filepath.Join(home, "gitconfig")
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "Fixture")
	t.Setenv("GIT_CONFIG_KEY_1", "")
	t.Setenv("GIT_CONFIG_VALUE_1", "")
	t.Setenv("GIT_CONFIG_KEY_2", "")
	t.Setenv("GIT_CONFIG_VALUE_2", "")
	for range 2 {
		if err := DisableGitFsync(); err != nil {
			t.Fatal(err)
		}
	}
	if got := os.Getenv("GIT_CONFIG_COUNT"); got != "2" {
		t.Fatalf("AC2: GIT_CONFIG_COUNT is %q after two calls, want 2: the entry is added once, after the one already there", got)
	}
	if k, v := os.Getenv("GIT_CONFIG_KEY_1"), os.Getenv("GIT_CONFIG_VALUE_1"); k != "core.fsync" || v != "none" {
		t.Fatalf("AC2: entry 1 is %s=%s, want core.fsync=none", k, v)
	}

	repo := filepath.Join(home, "repo")
	gitIn(t, home, "init", "-q", "-b", "main", repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "-c", "user.email=fixture@example.com", "commit", "-q", "-m", "a")
	gitIn(t, repo, "gc", "-q")
	clone := filepath.Join(home, "clone")
	gitIn(t, home, "clone", "-q", repo, clone)
	gitIn(t, clone, "worktree", "add", "-q", "-b", "side", filepath.Join(home, "side"))
	for _, dir := range []string{repo, clone, filepath.Join(home, "side")} {
		if got := gitIn(t, dir, "config", "--show-scope", "--get-all", "core.fsync"); got != "command\tnone" {
			t.Fatalf("AC2: git in %s takes core.fsync as %q, want none from the environment only", dir, got)
		}
		if got := gitIn(t, dir, "config", "--get", "user.name"); got != "Fixture" {
			t.Fatalf("AC2: the entry already in the environment is lost: user.name %q", got)
		}
	}
	if _, err := os.Stat(global); !os.IsNotExist(err) {
		t.Fatalf("AC2: the user's Git configuration was written: %v", err)
	}
}

func TestAC2MalformedGitConfigCountIsRefused(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "many")
	if err := DisableGitFsync(); err == nil {
		t.Fatal("AC2: a malformed GIT_CONFIG_COUNT was taken")
	}
}
