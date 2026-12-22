package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const serverBuildStep = "RUN sh scripts/build-satelle-server.sh /satelle-server\n"

func serverFixture(t *testing.T) string {
	t.Helper()
	dockerfile := readBytes(t, filepath.Join(repoRoot(t), "satelle-server.Dockerfile"))
	if !bytes.Contains(dockerfile, []byte(serverBuildStep)) {
		t.Fatalf("satelle-server.Dockerfile does not build the server with %q", serverBuildStep)
	}
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(repoRoot(t), src); err != nil {
		t.Fatal(err)
	}
	return src
}

func land(t *testing.T, src, message string) string {
	t.Helper()
	git(t, src, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "--allow-empty", "-m", message)
	return strings.TrimSpace(git(t, src, "rev-parse", "HEAD"))
}

func buildServerAsTheDockerfileDoes(t *testing.T, src string, named ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "satelle-server")
	build := toolchainCommand("sh", "scripts/build-satelle-server.sh", bin)
	build.Dir = src
	build.Env = toolchainEnv(append([]string{"GOFLAGS=", "COMMIT=", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(src)}, named...)...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("sh scripts/build-satelle-server.sh: %v\n%s", err, out)
	}
	out, err := fixtureCommand(t, bin, "version").Output()
	if err != nil {
		t.Fatalf("satelle-server version: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestAC4ServerOffMainReportsTheSameDevVersionAsTheSatelleCLI(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	git(t, src, "tag", "v"+publishedLine+".0")
	land(t, src, "landing 1")
	git(t, src, "checkout", "-q", "-b", "story/fixture")
	commit := land(t, src, "unlanded change")

	cli := toolchainCommand("go", "run", "./cmd/dist", "-version")
	cli.Dir = src
	cli.Env = toolchainEnv("GOFLAGS=")
	raw, err := cli.Output()
	if err != nil {
		t.Fatalf("AC4: go run ./cmd/dist -version (the satelle CLI's version): %v", err)
	}
	cliVersion := strings.TrimSpace(string(raw))
	if cliVersion != publishedLine+".1-dev" {
		t.Fatalf("AC4: the satelle CLI's version off main is %q, want %s.1-dev", cliVersion, publishedLine)
	}
	if server := buildServerAsTheDockerfileDoes(t, src); server != "satelle-server version "+cliVersion+" commit "+commit {
		t.Errorf("AC4: satelle-server off main reports %q, the satelle CLI %s commit %s", server, cliVersion, commit)
	}
}

func TestAC3ServerBuiltWithoutReleaseInformationReportsADevVersionNamingTheCommit(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	head := strings.TrimSpace(git(t, src, "rev-parse", "HEAD"))
	dev := publishedLine + ".0-dev"
	if got := buildServerAsTheDockerfileDoes(t, src); got != "satelle-server version "+dev+" commit "+head {
		t.Errorf("AC3: a clone without the line tag builds satelle-server reporting %q, want %s commit %s", got, dev, head)
	}
	if err := os.RemoveAll(filepath.Join(src, ".git")); err != nil {
		t.Fatal(err)
	}
	const given = "d542f57c0ffee0123456789abcdef0123456789a"
	if got := buildServerAsTheDockerfileDoes(t, src, "COMMIT="+given); got != "satelle-server version "+dev+" commit "+given {
		t.Errorf("AC3: a build with no history and COMMIT=%s reports %q, want %s commit %s", given, got, dev, given)
	}
	if got := buildServerAsTheDockerfileDoes(t, src); got != "satelle-server version "+dev {
		t.Errorf("AC3: a build with no history and no commit reports %q, want %s", got, dev)
	}
}

func TestAC1ReleaseBuildStampsThePassedVersionWhenTheBuildContextHasNoReadableHistory(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	commit := strings.TrimSpace(git(t, src, "rev-parse", "HEAD"))
	if err := os.RemoveAll(filepath.Join(src, ".git")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, ".git"), "gitdir: "+filepath.Join(t.TempDir(), "gone", ".git", "worktrees", "src")+"\n")
	got := buildServerAsTheDockerfileDoes(t, src, "VERSION=9.8.7", "COMMIT="+commit)
	if want := "satelle-server version 9.8.7 commit " + commit; got != want {
		t.Errorf("AC1: satelle-server built from a release worktree's context reports %q, want %q", got, want)
	}
}
