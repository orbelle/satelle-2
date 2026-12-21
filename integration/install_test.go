package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	fixtureLine    = "2.9"
	fixtureVersion = "2.9.2"
	olderVersion   = "2.9.0"
)

var hubVersion = regexp.MustCompile(`(?m)^satelle-hub\.version:.*$`)

var (
	releaseOnce    sync.Once
	releaseErr     error
	releaseAssets  string
	releaseSrc     string
	releaseCommit  string
	releaseFixture string
	olderOnce      sync.Once
	olderErr       error
	olderAssets    string
	olderCommit    string
)

func fixturePlatform(t *testing.T) release.Platform {
	t.Helper()
	p := release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	supported := false
	for _, q := range release.Platforms {
		supported = supported || q == p
	}
	if !supported {
		t.Skipf("no release asset for %s", p)
	}
	return p
}

func fixtureRelease(t *testing.T) string {
	t.Helper()
	p := fixturePlatform(t)
	releaseOnce.Do(func() { releaseErr = buildFixtureRelease(t, p) })
	if releaseErr != nil {
		t.Fatalf("fixture release: %v", releaseErr)
	}
	return releaseAssets
}

func olderRelease(t *testing.T) string {
	t.Helper()
	fixtureRelease(t)
	p := fixturePlatform(t)
	olderOnce.Do(func() {
		old := filepath.Join(releaseFixture, "older")
		cmd := toolchainCommand("git", "-C", releaseSrc, "worktree", "add", "-q", "--detach", old, "v"+olderVersion)
		if out, err := cmd.CombinedOutput(); err != nil {
			olderErr = fmt.Errorf("git worktree add: %v %s", err, out)
			return
		}
		head, err := toolchainCommand("git", "-C", old, "rev-parse", "HEAD").Output()
		if err != nil {
			olderErr = err
			return
		}
		olderCommit = strings.TrimSpace(string(head))
		olderAssets = filepath.Join(releaseFixture, "older-assets")
		olderErr = distRelease(old, olderAssets, p, olderVersion)
	})
	if olderErr != nil {
		t.Fatalf("older fixture release: %v", olderErr)
	}
	return olderAssets
}

func distRelease(src, out string, p release.Platform, want string) error {
	cmd := exec.Command("go", "run", "./cmd/dist", "-release", "-out", out, "-only", p.String())
	cmd.Dir = src
	cmd.Env = append(append([]string{}, buildEnv...), "GOFLAGS=")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("dist -release: %v\n%s", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "v"+want {
		return fmt.Errorf("dist -release printed tag %q, want v%s", got, want)
	}
	return nil
}

func buildFixtureRelease(t *testing.T, p release.Platform) error {
	root := repoRoot(t)
	var err error
	if releaseFixture, err = os.MkdirTemp("", "satelle-release-fixture-"); err != nil {
		return err
	}
	releaseSrc = filepath.Join(releaseFixture, "src")
	if err := copyRepoTree(root, releaseSrc, func(data []byte) []byte {
		return hubVersion.ReplaceAll(data, []byte("satelle-hub.version: "+fixtureLine))
	}); err != nil {
		return err
	}
	gitEnv := toolchainEnv("GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	for _, args := range [][]string{{"tag", "v" + olderVersion}, {"commit", "-q", "--allow-empty", "-m", "landing 1"}, {"commit", "-q", "--allow-empty", "-m", "landing 2"}} {
		cmd := exec.Command("git", append([]string{"-C", releaseSrc}, args...)...)
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %v %s", args, err, out)
		}
	}
	head, err := toolchainCommand("git", "-C", releaseSrc, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	releaseCommit = strings.TrimSpace(string(head))
	releaseAssets = filepath.Join(releaseFixture, "assets")
	return distRelease(releaseSrc, releaseAssets, p, fixtureVersion)
}

func copyRepoTree(root, dst string, editVersion func([]byte) []byte) error {
	files, err := toolchainCommand("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return err
	}
	for _, name := range strings.Split(strings.TrimRight(string(files), "\x00"), "\x00") {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if name == ".version" && editVersion != nil {
			data = editVersion(data)
		}
		to := filepath.Join(dst, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, data, info.Mode().Perm()); err != nil {
			return err
		}
	}
	gitEnv := toolchainEnv("GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-qm", "release fixture"}} {
		cmd := exec.Command("git", append([]string{"-C", dst}, args...)...)
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %v %s", args, err, out)
		}
	}
	return nil
}

// AC1, AC7: the release build stamps the version from .version, the commit
// and "release", and writes SHA256SUMS over every asset, install.sh
// included; a make build of the same tree prints "dev".
func TestReleaseBuild(t *testing.T) {
	assets := fixtureRelease(t)
	asset := release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	sums, err := os.ReadFile(filepath.Join(assets, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		sum, name, _ := strings.Cut(line, "  ")
		listed[name] = sum
	}
	entries, _ := os.ReadDir(assets)
	for _, e := range entries {
		if e.Name() == "SHA256SUMS" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(assets, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if listed[e.Name()] != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Errorf("AC1: SHA256SUMS does not cover %s correctly (%q)", e.Name(), listed[e.Name()])
		}
		delete(listed, e.Name())
	}
	if len(listed) != 0 || len(entries) != 4 {
		t.Errorf("AC1: assets %d, unmatched sums %v", len(entries), listed)
	}
	guard := release.GuardAsset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	if !strings.Contains(string(sums), "  "+guard+"\n") {
		t.Errorf("AC1/AC5: SHA256SUMS does not list %s:\n%s", guard, sums)
	}
	if script := readBytes(t, filepath.Join(assets, guard)); !bytes.Equal(script, readBytes(t, filepath.Join(repoRoot(t), "scripts", release.GuardScript))) {
		t.Errorf("AC1/AC5: the release's %s is not scripts/%s", guard, release.GuardScript)
	}
	if script, _ := os.ReadFile(filepath.Join(assets, "install.sh")); !bytes.Equal(script, readBytes(t, filepath.Join(repoRoot(t), "scripts", "install.sh"))) {
		t.Error("AC1: the release's install.sh is not scripts/install.sh")
	}
	out, err := fixtureCommand(t, filepath.Join(assets, asset), "version").Output()
	want := fmt.Sprintf("satelle %s (schema 3) commit %s release", fixtureVersion, releaseCommit)
	if err != nil || strings.TrimSpace(string(out)) != want {
		t.Fatalf("AC7: release build version %q (%v), want %q", out, err, want)
	}

	git(t, releaseSrc, "tag", "v"+fixtureVersion, "HEAD~1")
	defer git(t, releaseSrc, "tag", "-d", "v"+fixtureVersion)
	again := exec.Command("go", "run", "./cmd/dist", "-release", "-out", filepath.Join(t.TempDir(), "out"))
	again.Dir = releaseSrc
	again.Env = append(append([]string{}, buildEnv...), "GOFLAGS=")
	if out, err := again.CombinedOutput(); err == nil || !strings.Contains(string(out), "already published") || strings.Contains(string(out), "Building") {
		t.Fatalf("AC2: dist -release with an existing tag: %v\n%s", err, out)
	}

	// AC7: make build prints "dev".
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make on this host")
	}
	build := exec.Command("make", "build")
	build.Dir = releaseSrc
	build.Env = append(append([]string{}, buildEnv...), "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build: %v\n%s", err, out)
	}
	out, err = fixtureCommand(t, filepath.Join(releaseSrc, "bin", "satelle"), "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "satelle "+fixtureVersion+" (schema 3) commit "+releaseCommit) || !strings.HasSuffix(strings.TrimSpace(string(out)), " dev") {
		t.Fatalf("AC7: make build version %q (%v)", out, err)
	}
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type releaseServer struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	latest string
	delay  time.Duration
}

func (s *releaseServer) setLatest(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = v
}

func (s *releaseServer) setDelay(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay = d
}

func serveRelease(t *testing.T, assets string) *releaseServer {
	t.Helper()
	return serveReleases(t, fixtureVersion, map[string]string{fixtureVersion: assets})
}

func serveReleases(t *testing.T, latest string, byVersion map[string]string) *releaseServer {
	t.Helper()
	failing := []byte("#!/bin/sh\necho self-test broke >&2\nexit 1\n")
	s := &releaseServer{latest: latest}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		latest, delay := s.latest, s.delay
		s.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		path, tampered := strings.CutPrefix(r.URL.Path, "/tampered")
		path, broken := strings.CutPrefix(path, "/selftest-fails")
		path, guardTampered := strings.CutPrefix(path, "/guard-tampered")
		prefix := strings.TrimSuffix(r.URL.Path, path)
		if path == "/releases/latest" {
			http.Redirect(w, r, prefix+"/releases/tag/v"+latest, http.StatusFound)
			return
		}
		version, name := "", ""
		if n, ok := strings.CutPrefix(path, "/releases/latest/download/"); ok {
			version, name = latest, n
		} else if rest, ok := strings.CutPrefix(path, "/releases/download/v"); ok {
			version, name, _ = strings.Cut(rest, "/")
		}
		assets := byVersion[version]
		if name == "" || assets == "" || strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(assets, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch {
		case broken && strings.HasPrefix(name, "satelle-"):
			data = failing
		case broken && name == "SHA256SUMS":
			var sums strings.Builder
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				sum, file, _ := strings.Cut(line, "  ")
				if strings.HasPrefix(file, "satelle-") {
					sum = fmt.Sprintf("%x", sha256.Sum256(failing))
				}
				fmt.Fprintf(&sums, "%s  %s\n", sum, file)
			}
			data = []byte(sums.String())
		case tampered && strings.HasPrefix(name, "satelle-"):
			data = append(data, 0)
		case guardTampered && strings.HasPrefix(name, release.Guard+"-"):
			data = append(data, 0)
		}
		w.Write(data)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *releaseServer) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.paths...)
}

// installHost is a host for install.sh: a HOME, a bin directory first on
// PATH (where a satelle may already be), and only the system tools the
// script uses (so no satelle of the real host is ever on its PATH).
type installHost struct {
	t               *testing.T
	home, bin, tool string
}

func newInstallHost(t *testing.T) *installHost {
	t.Helper()
	h := &installHost{t: t, home: testutil.TempDir(t), bin: testutil.TempDir(t), tool: testutil.TempDir(t)}
	found := false
	for _, name := range []string{"curl", "wget", "sha256sum", "shasum", "awk", "mktemp", "uname", "tr", "cut", "head", "dirname", "mkdir", "cp", "chmod", "mv", "rm", "cat", "sed"} {
		for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin", "/opt/homebrew/bin", "/usr/bin/core_perl"} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				if err := os.Symlink(path, filepath.Join(h.tool, name)); err != nil {
					t.Fatal(err)
				}
				found = found || name == "curl" || name == "wget"
				break
			}
		}
	}
	if !found {
		t.Skip("neither curl nor wget is installed")
	}
	return h
}

// fake writes an executable script into dir.
func (h *installHost) fake(dir, name, script string) string {
	h.t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// install pipes the release's install.sh to sh, as the documented command
// does, with env set in front of sh.
func (h *installHost) install(assets string, env ...string) (string, error) {
	h.t.Helper()
	sh := "/bin/sh"
	cmd := exec.Command(sh)
	cmd.Stdin = bytes.NewReader(readBytes(h.t, filepath.Join(assets, "install.sh")))
	cmd.Env = append([]string{"HOME=" + h.home, "PATH=" + h.bin + string(os.PathListSeparator) + h.tool, "TMPDIR=" + h.t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

const fakeSatelle1 = "echo 'satelle 1.0.332 (commit b7dd43140273, built 2026-12-14T23:44:22Z)'\n"

// AC3, AC4: with a 1.x satelle on PATH, install.sh downloads the host's
// asset, verifies it, leaves the 1.x file untouched and installs satelle-2
// beside it, printing the version, commit and path and the command to use;
// SATELLE_INSTALL_NAME, SATELLE_INSTALL_DIR and SATELLE_VERSION override the
// name, the directory and the release.
func TestInstallBesideSatelle1(t *testing.T) {
	assets := fixtureRelease(t)
	srv := serveRelease(t, assets)
	h := newInstallHost(t)
	v1 := h.fake(h.bin, "satelle", fakeSatelle1)
	v1Before := readBytes(t, v1)

	out, err := h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("AC4: install: %v\n%s", err, out)
	}
	if !bytes.Equal(readBytes(t, v1), v1Before) {
		t.Fatal("AC4: the 1.x satelle was changed")
	}
	target := filepath.Join(h.bin, "satelle-2")
	version := fmt.Sprintf("satelle %s (schema 3) commit %s release", fixtureVersion, releaseCommit)
	for _, want := range []string{"verified " + release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}) + " against SHA256SUMS",
		"installed " + target, version, "left " + v1 + " untouched", "use Satelle 2 with: satelle-2"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3/AC4: output lacks %q:\n%s", want, out)
		}
	}
	if got, err := fixtureCommand(t, target, "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC3: installed binary version %q %v", got, err)
	}
	guardAsset := release.GuardAsset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	if !bytes.Equal(readBytes(t, filepath.Join(h.bin, release.Guard)), readBytes(t, filepath.Join(assets, guardAsset))) ||
		!strings.Contains(out, "verified "+guardAsset+" against SHA256SUMS") || !strings.Contains(out, "installed the upgrade guard "+filepath.Join(h.bin, release.Guard)) {
		t.Fatalf("AC3: install.sh did not install the guard beside %s:\n%s", target, out)
	}
	if _, err := os.Stat(target + ".prev"); !os.IsNotExist(err) {
		t.Errorf("AC4: a fresh satelle-2 kept a .prev")
	}
	if asked := srv.asked(); !strings.Contains(strings.Join(asked, " "), "/releases/latest/download/SHA256SUMS") {
		t.Errorf("AC3: the latest release was not asked for: %v", asked)
	}

	// Overrides: name, directory and a pinned release.
	other := filepath.Join(testutil.TempDir(t), "opt", "bin")
	out, err = h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases",
		"SATELLE_INSTALL_NAME=sat2", "SATELLE_INSTALL_DIR="+other, "SATELLE_VERSION=v"+fixtureVersion)
	if err != nil {
		t.Fatalf("AC4: install with overrides: %v\n%s", err, out)
	}
	if got, err := fixtureCommand(t, filepath.Join(other, "sat2"), "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC4: SATELLE_INSTALL_NAME/DIR: %q %v\n%s", got, err, out)
	}
	if !strings.Contains(strings.Join(srv.asked(), " "), "/releases/download/v"+fixtureVersion+"/SHA256SUMS") {
		t.Errorf("AC4: SATELLE_VERSION did not select the release: %v", srv.asked())
	}
	if !bytes.Equal(readBytes(t, v1), v1Before) {
		t.Fatal("AC4: the 1.x satelle was changed")
	}
}

// AC5: with no satelle on PATH, install.sh installs satelle (in
// ~/.local/bin); with a 2.x satelle on PATH it replaces it where it is and
// keeps the replaced file as satelle.prev.
func TestInstallReplacesSatelle2(t *testing.T) {
	assets := fixtureRelease(t)
	srv := serveRelease(t, assets)
	version := fmt.Sprintf("satelle %s (schema 3) commit %s release", fixtureVersion, releaseCommit)

	fresh := newInstallHost(t)
	out, err := fresh.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("AC5: install with no satelle: %v\n%s", err, out)
	}
	installed := filepath.Join(fresh.home, ".local", "bin", "satelle")
	if got, err := fixtureCommand(t, installed, "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC5: %s version %q %v\n%s", installed, got, err, out)
	}
	if !strings.Contains(out, "installed "+installed) || strings.Contains(out, "satelle-2 help start") {
		t.Errorf("AC5: output:\n%s", out)
	}

	h := newInstallHost(t)
	old := h.fake(h.bin, "satelle", "echo 'satelle 2.0.0 (schema 3) commit abc dev'\n")
	oldContent := readBytes(t, old)
	out, err = h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("AC5: install over 2.x: %v\n%s", err, out)
	}
	if got, err := fixtureCommand(t, old, "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC5: the 2.x satelle was not replaced: %q %v\n%s", got, err, out)
	}
	if !bytes.Equal(readBytes(t, old+".prev"), oldContent) {
		t.Fatal("AC5: the replaced file was not kept as satelle.prev")
	}
	if _, err := os.Stat(filepath.Join(h.bin, "satelle-2")); !os.IsNotExist(err) {
		t.Fatal("AC5: a satelle-2 was installed beside a 2.x satelle")
	}
	if !strings.Contains(out, "kept the replaced file as "+old+".prev") {
		t.Errorf("AC5: output:\n%s", out)
	}
	guard := filepath.Join(h.bin, release.Guard)
	if fi, err := os.Stat(guard); err != nil || fi.Mode().Perm()&0o111 == 0 ||
		!bytes.Equal(readBytes(t, guard), readBytes(t, filepath.Join(assets, release.GuardAsset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})))) {
		t.Fatalf("AC3: the guard is not installed beside %s: %v\n%s", old, err, out)
	}
	writeFile(t, guard, "old guard\n")
	if out, err = h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases"); err != nil {
		t.Fatalf("AC3: install again: %v\n%s", err, out)
	}
	if string(readBytes(t, guard+".prev")) != "old guard\n" {
		t.Fatalf("AC3: the replaced guard is not kept as %s.prev\n%s", guard, out)
	}
	freshGuard := filepath.Join(fresh.home, ".local", "bin", release.Guard)
	if _, err := os.Stat(freshGuard); err != nil {
		t.Fatalf("AC3: a fresh install has no guard beside satelle: %v", err)
	}
}

// AC3: a checksum mismatch, an unsupported OS or architecture and a failed
// download each exit non-zero and install nothing.
func TestInstallRefuses(t *testing.T) {
	assets := fixtureRelease(t)
	srv := serveRelease(t, assets)
	for _, tc := range []struct {
		name, want string
		env        []string
		uname      string
	}{
		{name: "checksum mismatch", want: "checksum mismatch", env: []string{"SATELLE_RELEASE_BASE=" + srv.URL + "/tampered/releases"}},
		{name: "unsupported OS", want: "unsupported OS", uname: `case "$1" in -s) echo FreeBSD ;; *) echo x86_64 ;; esac`},
		{name: "unsupported architecture", want: "unsupported architecture", uname: `case "$1" in -s) echo Linux ;; *) echo mips ;; esac`},
		{name: "failed download", want: "could not download", env: []string{"SATELLE_VERSION=9.9.9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newInstallHost(t)
			v1 := h.fake(h.bin, "satelle", fakeSatelle1)
			before := readBytes(t, v1)
			if tc.uname != "" {
				os.Remove(filepath.Join(h.tool, "uname"))
				h.fake(h.tool, "uname", tc.uname+"\n")
			}
			out, err := h.install(assets, append([]string{"SATELLE_RELEASE_BASE=" + srv.URL + "/releases"}, tc.env...)...)
			if err == nil || !strings.Contains(out, tc.want) || !strings.Contains(out, "nothing installed") {
				t.Fatalf("AC3: %s: %v\n%s", tc.name, err, out)
			}
			entries, _ := os.ReadDir(h.bin)
			if len(entries) != 1 || !bytes.Equal(readBytes(t, v1), before) {
				t.Fatalf("AC3: %s installed or changed something: %v", tc.name, entries)
			}
			if _, err := os.Stat(filepath.Join(h.home, ".local")); !os.IsNotExist(err) {
				t.Fatalf("AC3: %s wrote under HOME", tc.name)
			}
		})
	}
}

// AC6: a release binary installed as satelle-2 beside a 1.x satelle that is
// first on PATH: satelle-2 install --harness claude pins that file for the
// hooks, and satelle-2 serve gives its session that file as SATELLE_BIN and
// as the first satelle on the session's PATH, and runs its command gate and
// its reviewer with it first on PATH, so the session's satelle commands, its
// hooks, the gates and the reviewers never run the 1.x satelle. The command
// gate and the reviewer each run plain satelle, and the installed SessionStart
// shim runs with the 1.x satelle first on PATH and no SATELLE_BIN.
func TestReleaseBinaryBesideSatelle1(t *testing.T) {
	assets := fixtureRelease(t)
	srv := serveRelease(t, assets)
	x := driverRepo(t, false)
	x.c.env = append(x.c.env, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	host := testutil.TempDir(t)
	calls := filepath.Join(host, "v1-calls")
	writeFile(t, filepath.Join(host, "satelle"), "#!/bin/sh\necho \"$@\" >> "+calls+"\n"+fakeSatelle1)
	if err := os.Chmod(filepath.Join(host, "satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	sat2 := filepath.Join(host, "satelle-2")
	copyExecutable(t, filepath.Join(assets, release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})), sat2)
	x.c.bin = sat2
	hostPATH := host + string(os.PathListSeparator) + os.Getenv("PATH")
	x.c.env = append(x.c.env, "PATH="+hostPATH)
	gateSaw := filepath.Join(x.agentDir, "gate-satelle")
	reviewerSaw := filepath.Join(x.agentDir, "reviewer-satelle")
	for script, saw := range map[string]string{"unit.sh": gateSaw, "reviewer.sh": reviewerSaw} {
		p := filepath.Join(x.agentDir, script)
		body := mustRead(t, p)
		head, rest, _ := strings.Cut(body, "\n")
		writeFile(t, p, head+"\nsatelle version >> "+saw+" 2>&1\n"+rest)
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	settings := filepath.Join(x.project, "satelle.toml")
	writeFile(t, settings, mustRead(t, settings)+"\n[orchestrator]\nharness = \"claude\"\n")
	commit(t, x.repo, "orchestrator on claude")
	x.c.expect(0, x.repo, "policy", "apply", "main")
	git(t, x.repo, "push", "-q", "origin", "main")
	out := x.c.expect(0, x.repo, "install", "--harness", "claude")
	if pin := strings.TrimSpace(mustRead(t, hook.PinFile(x.repo))); pin != sat2 {
		t.Fatalf("AC6: the hook pin names %q, want %s\n%s", pin, sat2, out)
	}
	if !strings.Contains(out, "The hooks will run "+sat2) {
		t.Fatalf("AC6: install output:\n%s", out)
	}

	id := x.story(t, "the lease holder", "")
	x.until(t, 6, atJudge(id))
	env := mustRead(t, filepath.Join(x.agentDir, "env-"+id+"-1"))
	var path string
	for _, line := range strings.Split(env, "\n") {
		if v, ok := strings.CutPrefix(line, "PATH="); ok {
			path = v
		}
	}
	if !strings.Contains("\n"+env, "\nSATELLE_BIN="+sat2+"\n") {
		t.Fatalf("AC6: the session's SATELLE_BIN is not %s:\n%s", sat2, env)
	}
	first, _, _ := strings.Cut(path, string(os.PathListSeparator))
	if got, err := filepath.EvalSymlinks(filepath.Join(first, "satelle")); err != nil || got != sat2 {
		t.Fatalf("AC6: the first satelle on the session's PATH (%s) is %q (%v), want %s", path, got, err, sat2)
	}
	for what, saw := range map[string]string{"command gate": gateSaw, "reviewer": reviewerSaw} {
		if got := mustRead(t, saw); !strings.Contains(got, " release") || strings.Contains(got, "1.0.332") {
			t.Fatalf("AC6: the %s's satelle reported %q, want the release satelle-2", what, got)
		}
	}

	shim := exec.Command("sh", "-c", claudeShim(t, x.repo, "SessionStart"))
	shim.Dir = x.repo
	shim.Stdin = strings.NewReader(strings.ReplaceAll(mustRead(t, filepath.Join("testdata", "claude", "session_start.json")), "__CWD__", jsonEscaped(x.repo)))
	shim.Env = commandEnv(t, append(gitEnv(filepath.Dir(x.repo)), "PATH="+hostPATH, "CLAUDE_PROJECT_DIR="+x.repo, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")...)
	hookOut, err := shim.Output()
	if err != nil || !strings.Contains(string(hookOut), `"hookEventName":"SessionStart"`) {
		t.Fatalf("AC6: the SessionStart shim did not run satelle-2: %v %q", err, hookOut)
	}
	if gaps, err := os.ReadFile(filepath.Join(x.project, "runtime", "hook-gaps.log")); err == nil {
		t.Fatalf("AC6: the shim recorded a gap: %s", gaps)
	}
	if b, err := os.ReadFile(calls); err == nil {
		t.Fatalf("AC6: the 1.x satelle ran: %s", b)
	}
}

// claudeShim is the command the installed .claude/settings.json in repo runs
// for event.
func claudeShim(t *testing.T, repo, event string) string {
	t.Helper()
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(repo, ".claude", "settings.json"))), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Hooks[event]) == 0 || len(cfg.Hooks[event][0].Hooks) == 0 {
		t.Fatalf("no %s hook in settings.json", event)
	}
	return cfg.Hooks[event][0].Hooks[0].Command
}

// AC1: the release workflow runs only when dispatched (a push to main
// publishes nothing), only on a commit of main, runs no test suite, builds
// with the release build (which checks .version and its tag first, AC2) and
// publishes the tag and release with every built asset.
func TestReleaseWorkflow(t *testing.T) {
	raw := string(readBytes(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml")))
	wf := executableYAML(raw)
	var triggers []string
	inOn := false
	for _, line := range strings.Split(wf, "\n") {
		switch {
		case line == "on:":
			inOn = true
		case inOn && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "":
			if !strings.HasPrefix(line, "    ") {
				triggers = append(triggers, strings.TrimSpace(line))
			}
		case inOn && strings.TrimSpace(line) != "":
			inOn = false
		}
	}
	if strings.Join(triggers, " ") != "workflow_dispatch:" {
		t.Fatalf("AC1: the workflow triggers on %v, want workflow_dispatch only", triggers)
	}
	for _, banned := range []string{"-race", "make test", "make check", "check-goals", "push:", "pull_request", "schedule:"} {
		if strings.Contains(wf, banned) {
			t.Errorf("AC1: the workflow contains %q", banned)
		}
	}
	for _, want := range []string{
		`git merge-base --is-ancestor "$COMMIT" origin/main`,
		"go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release",
		"sha256sum -c SHA256SUMS",
		`gh release create "$TAG" --target "$COMMIT" --latest=false`,
		"dist-release/*",
		"contents: write",
		"releases/latest/download/install.sh | sh",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("AC1: the workflow lacks %q", want)
		}
	}
	// The other workflow does not publish.
	if other := string(readBytes(t, filepath.Join(repoRoot(t), ".github", "workflows", "platforms.yml"))); strings.Contains(other, "gh release") || strings.Contains(other, "contents: write") {
		t.Error("AC1: platforms.yml publishes")
	}
}

// AC8: docs/RUN.md and help start give the install command, the
// verification it performs, the coexistence rule with 1.x and how to pin a
// version. (The install.sh runs against the fixture release are
// TestInstallBesideSatelle1, TestInstallReplacesSatelle2 and
// TestInstallRefuses, for criteria 3 to 5.)
func TestInstallDocumented(t *testing.T) {
	start, ok := help.Lookup("start")
	if !ok {
		t.Fatal("no help start")
	}
	docs := map[string]string{"docs/RUN.md": string(readBytes(t, filepath.Join(repoRoot(t), "docs", "RUN.md"))), "help start": start.Body}
	for name, text := range docs {
		text = strings.Join(strings.Fields(text), " ")
		for _, want := range []string{
			"curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh", // the command
			"SHA256SUMS", "installs nothing", // the verification
			"1.x", "satelle-2", "untouched", "satelle.prev", // coexistence
			"SATELLE_VERSION=2.2.0", "SATELLE_INSTALL_NAME", "SATELLE_INSTALL_DIR", // pinning
		} {
			if !strings.Contains(text, want) {
				t.Errorf("AC8: %s lacks %q", name, want)
			}
		}
	}
}

func TestInstallBesideSatelle1PrintsMigrateHostAC8(t *testing.T) {
	assets := fixtureRelease(t)
	srv := serveRelease(t, assets)
	h := newInstallHost(t)
	v1 := h.fake(h.bin, "satelle", fakeSatelle1)
	v1Before := readBytes(t, v1)
	out, err := h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !bytes.Equal(readBytes(t, v1), v1Before) {
		t.Fatal("the 1.x satelle was changed by an install with no option")
	}
	if _, err := os.Stat(filepath.Join(h.bin, "satelle-2")); err != nil {
		t.Fatalf("not installed beside 1.x: %v", err)
	}
	for _, want := range []string{"left " + v1 + " untouched", "next: satelle-2 migrate host --plan", "then satelle-2 migrate host"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	fresh := newInstallHost(t)
	out, err = fresh.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("install on a host without 1.x: %v\n%s", err, out)
	}
	if strings.Contains(out, "migrate host") {
		t.Errorf("a host without 1.x was told to migrate:\n%s", out)
	}
}
