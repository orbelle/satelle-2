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

const publishedLine = "2.2"

func TestDotVersionHoldsTheReleaseLineAC1(t *testing.T) {
	t.Parallel()
	l, err := release.ReadLine(readBytes(t, filepath.Join(repoRoot(t), ".version")))
	if err != nil || l.String() != publishedLine {
		t.Fatalf("AC1: satelle-hub.version is %q (%v), want the line %s", l, err, publishedLine)
	}
}

func TestReleaseFromThisTreeCountsLandingsSinceTheLineTagAC1(t *testing.T) {
	t.Parallel()
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(repoRoot(t), src, nil); err != nil {
		t.Fatal(err)
	}
	git(t, src, "tag", "v"+publishedLine+".0")
	git(t, src, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "--allow-empty", "-m", "landing 1")
	commit := strings.TrimSpace(git(t, src, "rev-parse", "HEAD"))
	want := publishedLine + ".1"
	env := append(append([]string{}, buildEnv...), "GOFLAGS=")

	out := filepath.Join(t.TempDir(), "dist")
	dist := exec.Command("go", "run", "./cmd/dist", "-release", "-out", out)
	dist.Dir = src
	dist.Env = env
	var stdout, stderr bytes.Buffer
	dist.Stdout, dist.Stderr = &stdout, &stderr
	if err := dist.Run(); err != nil {
		t.Fatalf("AC1: dist -release: %v\n%s", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "v"+want {
		t.Fatalf("AC1: dist -release printed %q, want v%s", got, want)
	}
	wantFiles := []string{release.Installer, release.Sums}
	for _, p := range release.Platforms {
		wantFiles = append(wantFiles, release.Asset(p), release.GuardAsset(p))
	}
	sort.Strings(wantFiles)
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(wantFiles, " ") {
		t.Fatalf("AC1: release holds %v, want %v", got, wantFiles)
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Fatal("AC1: sha256sum is not installed")
	}
	check := exec.Command("sha256sum", "-c", release.Sums)
	check.Dir = out
	check.Env = commandEnv(t)
	if b, err := check.CombinedOutput(); err != nil {
		t.Fatalf("AC1: sha256sum -c SHA256SUMS: %v\n%s", err, b)
	}

	if _, err := exec.LookPath("make"); err != nil {
		t.Fatal("AC1: make is not installed")
	}
	build := exec.Command("make", "build")
	build.Dir = src
	build.Env = env
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC1: make build: %v\n%s", err, b)
	}
	v, err := fixtureCommand(t, filepath.Join(src, "bin", "satelle"), "version").Output()
	if err != nil || !strings.HasPrefix(string(v), "satelle "+want+" (schema 3) commit "+commit) {
		t.Fatalf("AC1: satelle version %q (%v), want %s and commit %s", v, err, want, commit)
	}
}
