package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC1ReleaseRefusesWhatIsNotANewCommitOfTheReleasedBranch(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("satelle-hub.version: 2.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".version")
	git("commit", "-q", "-m", "version")
	git("commit", "-q", "--allow-empty", "-m", "landing 1")
	git("tag", "v2.1.1", "HEAD^")
	out := filepath.Join(dir, "dist-release")
	refused := func(want string) {
		t.Helper()
		_, err := buildRelease(releaseOptions{Root: dir, Out: out, Branch: "main"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("AC1: want %q, got %v", want, err)
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatalf("AC1: the refused release wrote %s (%v)", out, err)
		}
	}
	refused("tag v2.1.1 already exists on")
	if got := buildVersion(dir, "main"); got != "2.1.1" {
		t.Fatalf("AC1: -version on main printed %q", got)
	}
	git("checkout", "-q", "-b", "story/x")
	git("commit", "-q", "--allow-empty", "-m", "unlanded")
	refused("is not among the first parents of main")
	if got := buildVersion(dir, "main"); got != "2.1.1-dev" {
		t.Fatalf("AC1: -version off main printed %q", got)
	}
	if got := buildVersion(dir, "story/x"); got != "2.1.2" {
		t.Fatalf("AC1: -version on the branch that is given printed %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("satelle-hub.version: 2.2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused("not MAJOR.MINOR")
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("satelle-hub.version: 2.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := buildVersion(dir, "main"); got != "2.2.0-dev" {
		t.Fatalf("AC1: -version of a line no branch has begun printed %q", got)
	}
}
