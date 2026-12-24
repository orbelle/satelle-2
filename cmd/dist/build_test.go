package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/web/assets"
)

func fixtureEnv(named ...string) []string {
	return slices.Concat(testutil.ToolchainEnv(), []string{"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com", "GIT_CONFIG_COUNT=3", "GIT_CONFIG_KEY_0=core.fsync", "GIT_CONFIG_VALUE_0=none",
		"GIT_CONFIG_KEY_1=maintenance.auto", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_KEY_2=gc.auto", "GIT_CONFIG_VALUE_2=0"}, named)
}

func ran(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func copyRepoTree(t *testing.T) (src string) {
	t.Helper()
	src = filepath.Join(t.TempDir(), "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	ran(t, filepath.Join("..", ".."), fixtureEnv(), "sh", "-euc", `git ls-files -z --cached --others --exclude-standard | tar --null --ignore-failed-read -T - -cf - | tar -xf - -C "$0"`, src)
	git(t, src, "init", "-q", "-b", "main")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "release fixture")
	return src
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return ran(t, dir, fixtureEnv(), "git", args...)
}

func buildAsTheDockerfileDoes(t *testing.T, src, name string, named ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), name)
	env := fixtureEnv(append([]string{"GOFLAGS=", "COMMIT=", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(src)}, named...)...)
	ran(t, src, env, "sh", "scripts/build-"+name+".sh", bin)
	return ran(t, src, env, bin, "version")
}

func serverFixture(t *testing.T) string {
	t.Helper()
	dockerfile := string(readBytes(t, filepath.Join("..", "..", "satelle-server.Dockerfile")))
	if !strings.Contains(dockerfile, testutil.ServerBuildStep) {
		t.Fatalf("satelle-server.Dockerfile does not build the server with %q", testutil.ServerBuildStep)
	}
	return copyRepoTree(t)
}

func land(t *testing.T, src, message string) string {
	t.Helper()
	git(t, src, "commit", "-q", "--allow-empty", "-m", message)
	return git(t, src, "rev-parse", "HEAD")
}

func TestAC2TheReleaseIsSatelleForLinuxAndMacOS(t *testing.T) {
	src := copyRepoTree(t)
	dir := filepath.Join(t.TempDir(), "assets")
	ran(t, src, fixtureEnv(), "go", "run", "./cmd/dist", "-release", "-out", dir)
	for _, name := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
		path := filepath.Join(dir, "satelle-"+name)
		info, err := buildinfo.ReadFile(path)
		if err != nil {
			t.Errorf("AC2: %v", err)
			continue
		}
		settings := map[string]string{}
		for _, s := range info.Settings {
			settings[s.Key] = s.Value
		}
		if info.Path != "github.com/orbelle/satelle/v2/cmd/satelle" || settings["GOOS"]+"-"+settings["GOARCH"] != name {
			t.Errorf("AC2: satelle-%s is %s for %s-%s", name, info.Path, settings["GOOS"], settings["GOARCH"])
		}
	}
	saysVersion(t, filepath.Join(dir, release.Asset(fixturePlatform(t))), "satelle "+testutil.PublishedLine+".0 commit "+git(t, src, "rev-parse", "HEAD")+" release")
}

const dockerStandIn = `#!/bin/sh
set -eu
echo "$*" >>"$DOCKER_CALLS"
case $1 in
build) ;;
save)
	dir=$(mktemp -d)
	printf '{"manifests":[{"digest":"sha256:%s"}]}' "$(printf %s "$4" | sha256sum | cut -c 1-64)" >"$dir/index.json"
	tar -cf "$3" -C "$dir" index.json
	;;
*) exit 1 ;;
esac
`

func TestAC2AC9AReleaseIsBuiltInOneDirectoryAndInstalledIntoANewHome(t *testing.T) {
	src := copyRepoTree(t)
	git(t, src, "checkout", "-q", "-b", "released")
	land(t, src, "landing 1")
	commit := land(t, src, "landing 2")
	version := testutil.PublishedLine + ".2"

	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(dockerStandIn), 0o755); err != nil {
		t.Fatal(err)
	}
	built := builtRelease{dir: filepath.Join(t.TempDir(), "release"), version: version, line: "satelle " + version + " commit " + commit + " release"}
	build := func() string {
		t.Helper()
		cmd := exec.Command("sh", filepath.Join(src, "scripts", "release", "build.sh"), commit)
		cmd.Env = fixtureEnv("PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "DOCKER_CALLS="+calls, "RELEASE_DIR="+built.dir, "RELEASE_BRANCH=released")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("AC2: build.sh: %v\n%s", err, out)
		}
		return string(out)
	}
	build()

	want := []string{"SHA256SUMS", "install.sh", "release.json", "satelle-darwin-amd64", "satelle-darwin-arm64", "satelle-linux-amd64", "satelle-linux-arm64"}
	var record struct {
		Commit, Version string
		Images          []struct{ Kind, Archive, SHA256, Digest string }
	}
	if err := json.Unmarshal(readBytes(t, filepath.Join(built.dir, "release.json")), &record); err != nil {
		t.Fatal(err)
	}
	if record.Commit != commit || record.Version != "v"+version || len(record.Images) != 3 {
		t.Fatalf("AC2: the record is %+v, not of v%s at %s", record, version, commit)
	}
	docker := string(readBytes(t, calls))
	for i, kind := range []string{"server", "hub", "worker"} {
		image := record.Images[i]
		sum := fmt.Sprintf("%x", sha256.Sum256(readBytes(t, filepath.Join(built.dir, image.Archive))))
		if image.Kind != kind || image.SHA256 != sum {
			t.Errorf("AC2: the record names %+v for %s, whose sha256 is %s", image, kind, sum)
		}
		if named := digest([]byte("satelle-2-" + kind + ":" + commit)); image.Digest != named {
			t.Errorf("the record names the digest %q for the image %s, whose archive names %s", image.Digest, kind, named)
		}
		want = append(want, image.Archive)
		if step := "satelle-" + kind + ".Dockerfile --build-arg COMMIT=" + commit + " --build-arg VERSION=" + version + " "; !strings.Contains(docker, step) {
			t.Errorf("AC2: docker did not build %q:\n%s", step, docker)
		}
	}
	entries, err := os.ReadDir(built.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("AC2: the directory holds %q, not %q", names, want)
	}
	if out := build(); !strings.Contains(out, "is already built") || string(readBytes(t, calls)) != docker {
		t.Errorf("AC2: a second run built again:\n%s", out)
	}

	fixturePlatform(t)
	srv := serveRelease(t, built)
	host := newInstallHost(t)
	if out, err := host.install(built, "SATELLE_RELEASE_BASE="+srv.URL+"/releases"); err != nil {
		t.Fatalf("AC9: install.sh: %v\n%s", err, out)
	}
	saysVersion(t, filepath.Join(host.home, ".local", "bin", "satelle"), built.line)
	if asset := release.Asset(fixturePlatform(t)); !slices.Contains(srv.asked(), "/releases/latest/download/"+asset) {
		t.Errorf("AC9: %s was not downloaded: %q", asset, srv.asked())
	}
}

func TestAC4ServerOffMainReportsTheSameDevVersionAsTheSatelleCLI(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	land(t, src, "landing 1")
	git(t, src, "checkout", "-q", "-b", "story/fixture")
	commit := land(t, src, "unlanded change")

	cliVersion := ran(t, src, fixtureEnv("GOFLAGS="), "go", "run", "./cmd/dist", "-version")
	if cliVersion != testutil.PublishedLine+".1-dev" {
		t.Fatalf("AC4: the satelle CLI's version off main is %q, want %s.1-dev", cliVersion, testutil.PublishedLine)
	}
	if server := buildAsTheDockerfileDoes(t, src, "satelle-server"); server != "satelle-server version "+cliVersion+" commit "+commit {
		t.Errorf("AC4: satelle-server off main reports %q, the satelle CLI %s commit %s", server, cliVersion, commit)
	}
}

func TestAC3ServerBuiltWithoutReleaseInformationReportsADevVersionNamingTheCommit(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	dev := testutil.PublishedLine + ".0-dev"
	if err := os.RemoveAll(filepath.Join(src, ".git")); err != nil {
		t.Fatal(err)
	}
	const given = "d542f57c0ffee0123456789abcdef0123456789a"
	if got := buildAsTheDockerfileDoes(t, src, "satelle-server", "COMMIT="+given); got != "satelle-server version "+dev+" commit "+given {
		t.Errorf("AC3: a build with no history and COMMIT=%s reports %q, want %s commit %s", given, got, dev, given)
	}
	if got := buildAsTheDockerfileDoes(t, src, "satelle-server"); got != "satelle-server version "+dev {
		t.Errorf("AC3: a build with no history and no commit reports %q, want %s", got, dev)
	}
}

func TestAC1ReleaseBuildStampsThePassedVersionWhenTheBuildContextHasNoReadableHistory(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	commit := git(t, src, "rev-parse", "HEAD")
	if err := os.RemoveAll(filepath.Join(src, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone", ".git", "worktrees", "src")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := buildAsTheDockerfileDoes(t, src, "satelle-server", "VERSION=9.8.7", "COMMIT="+commit)
	if want := "satelle-server version 9.8.7 commit " + commit; got != want {
		t.Errorf("AC1: satelle-server built from a release worktree's context reports %q, want %q", got, want)
	}
}

func TestAC3HubAndServerBuiltByTheirDockerfileStepsFromOneCommitReportTheSameReleaseVersionAndCommit(t *testing.T) {
	t.Parallel()
	src := serverFixture(t)
	land(t, src, "landing 1")
	land(t, src, "landing 2")
	commit := land(t, src, "landing 3")
	want := testutil.PublishedLine + ".3"

	hubLine := buildAsTheDockerfileDoes(t, src, "satelle-hub")
	serverLine := buildAsTheDockerfileDoes(t, src, "satelle-server")
	if hubLine != "satelle-hub version "+want+" commit "+commit {
		t.Errorf("AC3: satelle-hub built by its Dockerfile's step reports %q, want version %s commit %s", hubLine, want, commit)
	}
	if serverLine != "satelle-server version "+want+" commit "+commit {
		t.Errorf("AC3: satelle-server built by its Dockerfile's step reports %q, want version %s commit %s", serverLine, want, commit)
	}

	const given = "d542f57c0ffee0123456789abcdef0123456789a"
	hubLine = buildAsTheDockerfileDoes(t, src, "satelle-hub", "COMMIT="+given)
	serverLine = buildAsTheDockerfileDoes(t, src, "satelle-server", "COMMIT="+given)
	if strings.TrimPrefix(hubLine, "satelle-hub ") != strings.TrimPrefix(serverLine, "satelle-server ") || !strings.HasSuffix(hubLine, " commit "+given) {
		t.Errorf("AC3: from COMMIT=%s satelle-hub reports %q and satelle-server %q", given, hubLine, serverLine)
	}
}

func TestAC5TheGitTokenGoesOnlyToTheHostOfTheFactoryOverHttps(t *testing.T) {
	t.Parallel()
	set := regexp.MustCompile(`git config --system (credential\.helper '.*')`).FindStringSubmatch(string(readBytes(t, filepath.Join("..", "..", "satelle-worker.Dockerfile"))))
	if set == nil {
		t.Fatal("AC5: the image sets no credential helper")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	ran(t, ".", fixtureEnv(), "sh", "-c", `git config --file "$0" `+set[1], config)
	for _, c := range []struct {
		factory, protocol, host string
		given                   bool
	}{
		{"https://git.example.com/team/factory.git", "https", "git.example.com", true},
		{"https://git.example.com:8443/factory.git", "https", "git.example.com:8443", true},
		{"https://git.example.com/team/factory.git", "http", "git.example.com", false},
		{"https://git.example.com/team/factory.git", "https", "git.example.com:8443", false},
		{"https://git.example.com/team/factory.git", "https", "git.example", false},
		{"https://git.example.com/team/factory.git", "https", "other.example.com", false},
		{"https://git.example.com/team/factory.git", "https", "*", false},
		{"http://git.example.com/team/factory.git", "http", "git.example.com", false},
	} {
		ask := exec.Command("git", "credential", "fill")
		ask.Dir = t.TempDir()
		ask.Env = fixtureEnv("GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
			"SATELLE_FACTORY_URL="+c.factory, "SATELLE_GIT_TOKEN=the-token")
		ask.Stdin = strings.NewReader("protocol=" + c.protocol + "\nhost=" + c.host + "\n\n")
		out, err := ask.CombinedOutput()
		if given := strings.Contains(string(out), "password=the-token\n"); given != c.given || given != (err == nil) {
			t.Errorf("AC5: for the factory %s, %s://%s is given the token: %t (%v)\n%s", c.factory, c.protocol, c.host, given, err, out)
		}
	}
}

func TestTheProgramIsBuiltFromSourceAsThePageSaysAC2(t *testing.T) {
	t.Parallel()
	pages := web.New(web.Config{Base: "https://server.example"}, nil, &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(t.Output(), "", 0)}, nil, http.NotFoundHandler())
	page := httptest.NewRecorder()
	pages.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/install", nil))
	source := regexp.MustCompile(`(?s)<pre><code id="source">(.*?)</code></pre>`).FindStringSubmatch(page.Body.String())
	if source == nil {
		t.Fatalf("AC2: the page does not say how to build from source, and answers %d", page.Code)
	}
	repository := copyRepoTree(t)
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte("[url \""+repository+"\"]\n\tinsteadOf = "+assets.Repository+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ran(t, t.TempDir(), fixtureEnv("GIT_CONFIG_GLOBAL="+config), "sh", "-c", "set -e\n"+html.UnescapeString(source[1]))
	if commit := git(t, repository, "rev-parse", "HEAD"); !regexp.MustCompile(`(?m)^satelle \S+ commit ` + commit).MatchString(out) {
		t.Errorf("AC2: the program built from source at %s says\n%s", commit, out)
	}
}
