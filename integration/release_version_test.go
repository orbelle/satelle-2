package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/release"
)

const publishedVersion = "2.2.0"

func TestDotVersionNamesTheNextReleaseAC1(t *testing.T) {
	t.Parallel()
	v, err := release.Version(readBytes(t, filepath.Join(repoRoot(t), ".version")))
	if err != nil || v != publishedVersion {
		t.Fatalf("AC1: satelle-hub.version is %q (%v), want %s", v, err, publishedVersion)
	}
}

func TestReleaseFromThisTreeAfterPublishedTagsAC2AC3(t *testing.T) {
	t.Parallel()
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(repoRoot(t), src, nil); err != nil {
		t.Fatal(err)
	}
	git(t, src, "tag", "v2.0.0")
	git(t, src, "tag", "v2.1.0")
	commit := strings.TrimSpace(git(t, src, "rev-parse", "HEAD"))
	env := append(append([]string{}, buildEnv...), "GOFLAGS=")

	out := filepath.Join(t.TempDir(), "dist")
	dist := exec.Command("go", "run", "./cmd/dist", "-release", "-out", out)
	dist.Dir = src
	dist.Env = env
	var stdout, stderr bytes.Buffer
	dist.Stdout, dist.Stderr = &stdout, &stderr
	if err := dist.Run(); err != nil {
		t.Fatalf("AC2: dist -release: %v\n%s", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "v"+publishedVersion {
		t.Fatalf("AC2: dist -release printed %q, want v%s", got, publishedVersion)
	}
	want := []string{release.Installer, release.Sums}
	for _, p := range release.Platforms {
		want = append(want, release.Asset(p))
	}
	sort.Strings(want)
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("AC2: release holds %v, want %v", got, want)
	}
	for _, p := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
		if !strings.Contains(strings.Join(got, " "), "satelle-"+strings.Replace(p, "/", "-", 1)) {
			t.Errorf("AC2: no binary for %s", p)
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Fatal("AC2: sha256sum is not installed")
	}
	check := exec.Command("sha256sum", "-c", release.Sums)
	check.Dir = out
	if b, err := check.CombinedOutput(); err != nil {
		t.Fatalf("AC2: sha256sum -c SHA256SUMS: %v\n%s", err, b)
	}

	if _, err := exec.LookPath("make"); err != nil {
		t.Fatal("AC3: make is not installed")
	}
	build := exec.Command("make", "build")
	build.Dir = src
	build.Env = env
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC3: make build: %v\n%s", err, b)
	}
	v, err := exec.Command(filepath.Join(src, "bin", "satelle"), "version").Output()
	if err != nil || !strings.HasPrefix(string(v), "satelle "+publishedVersion+" (schema 3) commit "+commit) {
		t.Fatalf("AC3: satelle version %q (%v), want %s and commit %s", v, err, publishedVersion, commit)
	}
}
