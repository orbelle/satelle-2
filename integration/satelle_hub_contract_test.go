package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func buildHubAsTheDockerfileDoes(t *testing.T, src string, named ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "satelle-hub")
	build := toolchainCommand("sh", "scripts/build-satelle-hub.sh", bin)
	build.Dir = src
	build.Env = toolchainEnv(append([]string{"GOFLAGS=", "COMMIT=", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(src)}, named...)...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("sh scripts/build-satelle-hub.sh: %v\n%s", err, out)
	}
	out, err := fixtureCommand(t, bin, "version").Output()
	if err != nil {
		t.Fatalf("satelle-hub version: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestAC1SatelleHubIsItsOwnBinary(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "satelle-hub")
	build := toolchainCommand("go", "build", "-o", bin, "./cmd/satelle-hub")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC1: go build ./cmd/satelle-hub: %v\n%s", err, out)
	}
	out, err := fixtureCommand(t, bin, "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "satelle-hub version ") {
		t.Errorf("AC1: satelle-hub version printed %q (%v)", out, err)
	}
}

func TestAC3HubAndServerBuiltByTheirDockerfileStepsFromOneCommitReportTheSameReleaseVersionAndCommit(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	land(t, src, "landing 1")
	land(t, src, "landing 2")
	commit := land(t, src, "landing 3")
	want := publishedLine + ".3"

	hubLine := buildHubAsTheDockerfileDoes(t, src)
	serverLine := buildServerAsTheDockerfileDoes(t, src)
	if hubLine != "satelle-hub version "+want+" commit "+commit {
		t.Errorf("AC3: satelle-hub built by its Dockerfile's step reports %q, want version %s commit %s", hubLine, want, commit)
	}
	if serverLine != "satelle-server version "+want+" commit "+commit {
		t.Errorf("AC3: satelle-server built by its Dockerfile's step reports %q, want version %s commit %s", serverLine, want, commit)
	}

	const given = "d542f57c0ffee0123456789abcdef0123456789a"
	hubLine = buildHubAsTheDockerfileDoes(t, src, "COMMIT="+given)
	serverLine = buildServerAsTheDockerfileDoes(t, src, "COMMIT="+given)
	if strings.TrimPrefix(hubLine, "satelle-hub ") != strings.TrimPrefix(serverLine, "satelle-server ") || !strings.HasSuffix(hubLine, " commit "+given) {
		t.Errorf("AC3: from COMMIT=%s satelle-hub reports %q and satelle-server %q", given, hubLine, serverLine)
	}
}
