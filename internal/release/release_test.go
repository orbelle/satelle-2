package release

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// AC1: a release ships linux and darwin, amd64 and arm64, under the names
// install.sh asks for, and stamps version, commit and "release".
func TestPlatformsAndStamps(t *testing.T) {
	var got []string
	for _, p := range Platforms {
		got = append(got, Asset(p))
	}
	want := []string{"satelle-linux-amd64", "satelle-linux-arm64", "satelle-darwin-amd64", "satelle-darwin-arm64"}
	if !slices.Equal(got, want) {
		t.Fatalf("AC1: assets %v, want %v", got, want)
	}
	flags := LDFlags("2.3.4", "abc123")
	for _, w := range []string{"-X main.Version=2.3.4", "-X main.Commit=abc123", "-X main.Build=release"} {
		if !strings.Contains(flags, w) {
			t.Errorf("AC1: ldflags %q lack %q", flags, w)
		}
	}
	if Tag("2.3.4") != "v2.3.4" {
		t.Errorf("AC1: tag %q", Tag("2.3.4"))
	}
}

// AC1: the tag comes from satelle-hub.version in .version, a plain X.Y.Z.
func TestVersion(t *testing.T) {
	v, err := Version([]byte("# comment\nsatelle-hub.version: 2.3.4\nsatelle-dev.version: 0.1.0-dev\n"))
	if err != nil || v != "2.3.4" {
		t.Fatalf("AC1: got %q %v", v, err)
	}
	for _, bad := range []string{"satelle-hub.version: 2.0.0-dev\n", "satelle-dev.version: 1.0.0\n", "satelle-hub.version: 2.1.0\nsatelle-hub.version: 2.2.0\n"} {
		if _, err := Version([]byte(bad)); err == nil {
			t.Errorf("AC1: %q accepted", bad)
		}
	}
	if _, err := Version([]byte("satelle-hub.version: 2.0.0-dev\n")); err == nil || !strings.Contains(err.Error(), "raise it") {
		t.Errorf("AC1: a -dev version should ask to raise it: %v", err)
	}
}

// AC2: a tag that already exists for the version fails, saying the version
// must be raised; a new one passes.
func TestCheckTag(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("tag", "v2.1.0")
	if err := CheckTag(dir, "v2.1.0"); err == nil || !strings.Contains(err.Error(), "must be raised") {
		t.Fatalf("AC2: existing tag: %v", err)
	}
	if err := CheckTag(dir, "v2.2.0"); err != nil {
		t.Fatalf("AC2: new tag: %v", err)
	}
}
