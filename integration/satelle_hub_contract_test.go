package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hubBuildStep = "RUN sh scripts/build-satelle-hub.sh /satelle-hub\n"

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

func TestAC1SatelleHubIsItsOwnBinaryAndImportsNoDriverPackage(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, p := range deps(t, root, "./cmd/satelle-hub") {
		rel, ok := strings.CutPrefix(p, modulePath)
		if !ok {
			continue
		}
		for _, banned := range []string{"driver", "gate", "hook", "gitx", "tui"} {
			if rel == banned || strings.HasPrefix(rel, banned+"/") {
				t.Errorf("AC1: cmd/satelle-hub imports %s", p)
			}
		}
	}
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

func TestAC3SatelleHubImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-hub.Dockerfile"))
	if err != nil {
		t.Fatalf("AC3: read satelle-hub.Dockerfile: %v", err)
	}
	dockerfile := string(raw)
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\n",
		"COPY --from=build /satelle-hub /satelle-hub\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-hub\", \"serve\"]\n",
		`CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`,
		"\nARG COMMIT=\"\"\n",
		hubBuildStep,
	} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("AC3: satelle-hub.Dockerfile missing %q", want)
		}
	}
	if i := strings.LastIndex(dockerfile, "\nFROM "); i < 0 || !strings.HasPrefix(dockerfile[i:], "\nFROM scratch\n") {
		t.Error("AC3: the final stage of satelle-hub.Dockerfile must be FROM scratch")
	}
	for _, other := range []string{"satelle-server", "cmd/satelle\n", "/satelle\""} {
		if strings.Contains(dockerfile, other) {
			t.Errorf("AC3: satelle-hub.Dockerfile builds %q: each binary has its own image", other)
		}
	}
	server, err := os.ReadFile(filepath.Join(root, "satelle-server.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(server), "/satelle-hub") || strings.Contains(string(server), "build-satelle-hub.sh") {
		t.Error("AC3: satelle-server.Dockerfile builds satelle-hub: each binary has its own image")
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "build-satelle-hub.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"go run ./cmd/dist -version", "-X main.Version=$version -X main.Commit=$commit", "./cmd/satelle-hub"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("AC3: scripts/build-satelle-hub.sh missing %q", want)
		}
	}
}

func TestAC3HubAndServerBuiltByTheirDockerfileStepsFromOneCommitReportTheSameReleaseVersionAndCommit(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	git(t, src, "tag", "v"+publishedLine+".0")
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
