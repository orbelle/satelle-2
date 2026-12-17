package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// AC2: when the tag of the version in .version already exists, -release
// fails before building (the directory holds no module, so a build would
// fail differently) and writes no output.
func TestReleaseRefusesAnExistingTag(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("satelle-hub.version: 2.1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".version")
	git("commit", "-q", "-m", "version")
	git("tag", "v2.1.0")
	out := filepath.Join(dir, "dist-release")
	_, err := buildRelease(releaseOptions{Root: dir, Out: out})
	if err == nil || !strings.Contains(err.Error(), "tag v2.1.0 already exists") || !strings.Contains(err.Error(), "must be raised") {
		t.Fatalf("AC2: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("AC2: the refused release wrote %s (%v)", out, err)
	}
	// A version that is not X.Y.Z fails the same way, before building.
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("satelle-hub.version: 2.2.0-dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildRelease(releaseOptions{Root: dir, Out: out}); err == nil || !strings.Contains(err.Error(), "not a release version") {
		t.Fatalf("AC2: -dev version: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("AC2: the refused release wrote %s", out)
	}
}
