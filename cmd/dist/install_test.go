package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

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

func stubRelease(t *testing.T) builtRelease {
	t.Helper()
	b := builtRelease{dir: t.TempDir(), version: "2.9.1", line: "satelle 2.9.1 commit 0123abcd release"}
	asset := release.Asset(fixturePlatform(t))
	program := "#!/bin/sh\ntest \"$1\" = version && echo '" + b.line + "'\n"
	for name, text := range map[string]string{
		asset:        program,
		release.Sums: strings.TrimPrefix(digest([]byte(program)), "sha256:") + "  " + asset + "\n",
		"install.sh": string(readBytes(t, filepath.Join("..", "..", "scripts", "install.sh"))),
	} {
		if err := os.WriteFile(filepath.Join(b.dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func saysVersion(t *testing.T, program, want string) {
	t.Helper()
	if got, err := exec.Command(program, "version").Output(); err != nil || strings.TrimSpace(string(got)) != want {
		t.Errorf("%s says that it is %q, %v, and not %q", program, got, err, want)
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

func (h *installHost) fake(dir, name, script string) string {
	h.t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		h.t.Fatal(err)
	}
	return path
}

func (h *installHost) install(assets builtRelease, env ...string) (string, error) {
	h.t.Helper()
	cmd := exec.Command("/bin/sh")
	cmd.Stdin = bytes.NewReader(readBytes(h.t, filepath.Join(assets.dir, "install.sh")))
	cmd.Env = append([]string{"HOME=" + h.home, "PATH=" + h.bin + string(os.PathListSeparator) + h.tool, "TMPDIR=" + h.t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

const fakeSatelle1 = "echo 'satelle 1.0.332 (commit b7dd43140273, built 2026-12-14T23:44:22Z)'\n"

func TestInstallLeavesSatelle1AloneAndPutsSatelle2BesideIt(t *testing.T) {
	assets := stubRelease(t)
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
	for _, want := range []string{"verified " + release.Asset(fixturePlatform(t)) + " against SHA256SUMS",
		"installed " + target, version, "left " + v1 + " untouched", "use Satelle 2 with: satelle-2"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3/AC4: output lacks %q:\n%s", want, out)
		}
	}
	saysVersion(t, target, version)
	if _, err := os.Stat(target + ".prev"); !os.IsNotExist(err) {
		t.Errorf("AC4: a fresh satelle-2 kept a .prev")
	}
	if asked := srv.asked(); !strings.Contains(strings.Join(asked, " "), "/releases/latest/download/SHA256SUMS") {
		t.Errorf("AC3: the latest release was not asked for: %v", asked)
	}
	other := filepath.Join(testutil.TempDir(t), "opt", "bin")
	out, err = h.install(assets, "SATELLE_RELEASE_BASE="+srv.URL+"/releases",
		"SATELLE_INSTALL_NAME=sat2", "SATELLE_INSTALL_DIR="+other, "SATELLE_VERSION=v"+assets.version)
	if err != nil {
		t.Fatalf("AC4: install with overrides: %v\n%s", err, out)
	}
	saysVersion(t, filepath.Join(other, "sat2"), version)
	if !strings.Contains(strings.Join(srv.asked(), " "), "/releases/download/v"+assets.version+"/SHA256SUMS") {
		t.Errorf("AC4: SATELLE_VERSION did not select the release: %v", srv.asked())
	}
	if !bytes.Equal(readBytes(t, v1), v1Before) {
		t.Fatal("AC4: the 1.x satelle was changed")
	}
}

func TestInstallThatFailsItsCheckChangesNothing(t *testing.T) {
	assets := stubRelease(t)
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
