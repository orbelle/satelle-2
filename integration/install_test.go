package integration

import (
	"bytes"
	"debug/buildinfo"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type builtRelease struct{ dir, version, line string }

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

func fixtureRelease(t *testing.T) builtRelease {
	t.Helper()
	return buildFixture(t, "-only", fixturePlatform(t).String())
}

func buildFixture(t *testing.T, args ...string) builtRelease {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(repoRoot(t), src); err != nil {
		t.Fatal(err)
	}
	line, err := release.ReadLine(readBytes(t, filepath.Join(src, ".version")))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := toolchainCommand("git", "-C", src, "tag", line.Tag()).CombinedOutput(); err != nil {
		t.Fatalf("git tag: %v\n%s", err, out)
	}
	commit, err := toolchainCommand("git", "-C", src, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	built := builtRelease{dir: filepath.Join(t.TempDir(), "assets"), version: strings.TrimPrefix(line.Tag(), "v")}
	built.line = "satelle " + built.version + " commit " + strings.TrimSpace(string(commit)) + " release"
	dist := toolchainCommand("go", append([]string{"run", "./cmd/dist", "-release", "-out", built.dir}, args...)...)
	dist.Dir = src
	if out, err := dist.CombinedOutput(); err != nil {
		t.Fatalf("cmd/dist -release: %v\n%s", err, out)
	}
	return built
}

func TestAC2TheReleaseIsSatelleForLinuxAndMacOS(t *testing.T) {
	built := buildFixture(t)
	for _, name := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
		path := filepath.Join(built.dir, "satelle-"+name)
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
	p := fixturePlatform(t)
	if got, err := fixtureCommand(t, filepath.Join(built.dir, release.Asset(p)), "version").Output(); err != nil || strings.TrimSpace(string(got)) != built.line {
		t.Errorf("AC2: satelle version says %q, %v, not %q", got, err, built.line)
	}
}

func copyRepoTree(root, dst string) error {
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
	mu    sync.Mutex
	paths []string
}

func serveRelease(t *testing.T, assets builtRelease) *releaseServer {
	t.Helper()
	s := &releaseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.mu.Unlock()
		path, tampered := strings.CutPrefix(r.URL.Path, "/tampered")
		name, ok := strings.CutPrefix(path, "/releases/latest/download/")
		if !ok {
			name, ok = strings.CutPrefix(path, "/releases/download/v"+assets.version+"/")
		}
		if !ok || name == "" || strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(assets.dir, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if tampered && strings.HasPrefix(name, "satelle-") {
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
func (h *installHost) install(assets builtRelease, env ...string) (string, error) {
	h.t.Helper()
	sh := "/bin/sh"
	cmd := exec.Command(sh)
	cmd.Stdin = bytes.NewReader(readBytes(h.t, filepath.Join(assets.dir, "install.sh")))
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
	version := assets.line
	for _, want := range []string{"verified " + release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}) + " against SHA256SUMS",
		"installed " + target, version, "left " + v1 + " untouched", "use Satelle 2 with: satelle-2"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3/AC4: output lacks %q:\n%s", want, out)
		}
	}
	if got, err := fixtureCommand(t, target, "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC3: installed binary version %q %v", got, err)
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
		"SATELLE_INSTALL_NAME=sat2", "SATELLE_INSTALL_DIR="+other, "SATELLE_VERSION=v"+assets.version)
	if err != nil {
		t.Fatalf("AC4: install with overrides: %v\n%s", err, out)
	}
	if got, err := fixtureCommand(t, filepath.Join(other, "sat2"), "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC4: SATELLE_INSTALL_NAME/DIR: %q %v\n%s", got, err, out)
	}
	if !strings.Contains(strings.Join(srv.asked(), " "), "/releases/download/v"+assets.version+"/SHA256SUMS") {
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
	version := assets.line

	fresh := newInstallHost(t)
	out, err := fresh.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	if err != nil {
		t.Fatalf("AC5: install with no satelle: %v\n%s", err, out)
	}
	installed := filepath.Join(fresh.home, ".local", "bin", "satelle")
	if got, err := fixtureCommand(t, installed, "version").Output(); err != nil || strings.TrimSpace(string(got)) != version {
		t.Fatalf("AC5: %s version %q %v\n%s", installed, got, err, out)
	}
	if !strings.Contains(out, "installed "+installed) || strings.Contains(out, "satelle-2 help") {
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

func TestReleaseWorkflow(t *testing.T) {
	root := repoRoot(t)
	lib := string(readBytes(t, filepath.Join(root, "scripts", "release", "lib.sh")))
	cli := string(readBytes(t, filepath.Join(root, ".github", "workflows", "cli-release.yml")))
	if want := `git -C "$ROOT" merge-base --is-ancestor "$COMMIT" "$MAIN"`; !strings.Contains(lib, want) {
		t.Errorf("AC1 (sto_0eb1b1ae): scripts/release/lib.sh lacks %q", want)
	}
	for _, want := range []string{
		"go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release",
		"sha256sum -c SHA256SUMS",
		`gh release create "$GITHUB_REF_NAME" --verify-tag`,
		"dist-release/*",
		"releases/latest/download/install.sh | sh",
	} {
		if !strings.Contains(cli, want) {
			t.Errorf("AC2 (sto_6eb5ac00): .github/workflows/cli-release.yml lacks %q", want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, ".github", "workflows"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == "cli-release.yml" {
			continue
		}
		if other := string(readBytes(t, filepath.Join(root, ".github", "workflows", e.Name()))); strings.Contains(other, "gh release") || strings.Contains(other, "contents: write") {
			t.Errorf("AC2 (sto_6eb5ac00): .github/workflows/%s publishes; only cli-release.yml does", e.Name())
		}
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
