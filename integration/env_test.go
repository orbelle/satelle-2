package integration

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// TestMain clears inherited SATELLE_* variables (D6: the suite may run inside
// a driver session) and isolates the integration suite from the user's per-host
// gate lock (D1).
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "SATELLE_") {
			os.Unsetenv(k)
		}
	}
	lockDir, err := os.MkdirTemp("", "satelle-integration-lock-")
	if err != nil {
		panic(err)
	}
	os.Setenv(gate.LockDirEnv, lockDir)
	buildEnv = os.Environ()
	code := m.Run()
	os.RemoveAll(lockDir)
	if built.dir != "" {
		os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

// buildEnv is the environment the suite started with: the satelle binary is
// built under it, so the Go build cache is the host's even when a fixture
// has pointed XDG_CACHE_HOME at a fresh directory.
var buildEnv []string

var built struct {
	once sync.Once
	dir  string
	bin  string
	err  error
}

// withoutRace returns env with -race removed from GOFLAGS (other flags kept).
func withoutRace(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GOFLAGS="); ok {
			var keep []string
			for _, f := range strings.Fields(v) {
				if f != "-race" && f != "-race=true" {
					keep = append(keep, f)
				}
			}
			kv = "GOFLAGS=" + strings.Join(keep, " ")
		}
		out = append(out, kv)
	}
	return out
}

// buildSatelle writes the satelle binary to bin. It is linked once per run of
// the suite and copied, rather than rebuilt by every test: a rebuild per test
// put the suite near go test's default timeout.
//
// The binary is built without the race detector even when the suite runs
// with GOFLAGS=-race (the release train's integration gate): every fixture
// spawns it many times, and race-built children made the package take over
// 25 minutes (about 3 without). The suite's own processes, the in-process
// driver included, and every package's unit tests still run raced.
func buildSatelle(t *testing.T, bin string) {
	t.Helper()
	built.once.Do(func() {
		if built.dir, built.err = os.MkdirTemp("", "satelle-integration-bin-"); built.err != nil {
			return
		}
		built.bin = testutil.Executable(built.dir, "satelle")
		cmd := exec.Command("go", "build", "-o", built.bin, "../cmd/satelle")
		cmd.Env = withoutRace(buildEnv)
		if out, err := cmd.CombinedOutput(); err != nil {
			built.err = fmt.Errorf("%v %s", err, out)
		}
	})
	if built.err != nil {
		t.Fatalf("build: %v", built.err)
	}
	src, err := os.Open(built.bin)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(bin, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
}

// clearSatelleEnv removes every SATELLE_* variable (except the test's isolated
// SATELLE_GATE_LOCK) from the test process environment, as gate.Command does,
// so fixtures succeed even when invoked from inside a driver session.
func clearSatelleEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "SATELLE_") && k != gate.LockDirEnv {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
}

// cleanEnv returns os.Environ() with SATELLE_* variables stripped (preserving
// SATELLE_GATE_LOCK for slot isolation), followed by extra.
func cleanEnv(extra ...string) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+len(extra))
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "SATELLE_") && k != gate.LockDirEnv {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

// D6: fixtures clear SATELLE_* from the environment so principal add and other
// CLI tests pass even when go test runs inside a driver session.
func TestFixturesClearSatelleEnv(t *testing.T) {
	for k, v := range map[string]string{
		"SATELLE_ITEM":    "sto_deadbeef",
		"SATELLE_EPOCH":   "9",
		"SATELLE_SESSION": "outer-session",
		"SATELLE_BIN":     "/nonexistent/satelle",
	} {
		t.Setenv(k, v)
	}
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer")
	if got := os.Getenv("SATELLE_ITEM"); got != "" {
		t.Fatalf("SATELLE_ITEM leaked into test env: %q", got)
	}
}
