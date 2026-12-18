package integration

import (
	"fmt"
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
	for _, marker := range []string{"CLAUDECODE", "GEMINI_CLI", "GROK_SESSION_ID", "AI_AGENT"} {
		os.Unsetenv(marker)
	}
	lockDir, err := os.MkdirTemp("", "satelle-integration-lock-")
	if err != nil {
		panic(err)
	}
	os.Setenv(gate.LockDirEnv, lockDir)
	if err := testutil.DisableGitFsync(); err != nil {
		panic(err)
	}
	// Every fixture commits as Fixture. The identity is set once for the
	// process, not per test, so tests can run in parallel (t.Setenv refuses
	// a parallel test); the driver still commits under its own identity.
	for k, v := range fixtureIdentity {
		os.Setenv(k, v)
	}
	// Under GOFLAGS=-race (the integration gate) the satelle binary is a race
	// build, which by default sleeps a second at exit for late reports. The
	// suite runs satelle hundreds of times, so its binaries exit at once; a
	// race is still reported and still fails the command (exit 66).
	if g := os.Getenv("GORACE"); !strings.Contains(g, "atexit_sleep_ms") {
		os.Setenv("GORACE", strings.TrimSpace(g+" atexit_sleep_ms=0"))
	}
	buildEnv = os.Environ()
	binDir, err := os.MkdirTemp("", "satelle-integration-bin-")
	if err != nil {
		panic(err)
	}
	builtSatelle = testutil.Executable(binDir, "satelle")
	code := testutil.Main(m)
	os.RemoveAll(lockDir)
	os.RemoveAll(binDir)
	if releaseFixture != "" {
		os.RemoveAll(releaseFixture)
	}
	os.Exit(code)
}

// fixtureIdentity is the git author and committer of every fixture commit.
var fixtureIdentity = map[string]string{"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.com",
	"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.com"}

var (
	// buildEnv is the environment the suite started with: the one build of
	// the satelle binary uses it, so a test that points XDG_CACHE_HOME at an
	// empty directory does not make that build start cold.
	buildEnv     []string
	builtSatelle string
	buildOnce    sync.Once
	buildErr     error
)

// buildSatelle puts a satelle binary built from ../cmd/satelle at bin. It is
// built once per run of the suite and copied to each test's own path, so
// every test still has its binary in a directory of its own.
func buildSatelle(t *testing.T, bin string) {
	t.Helper()
	buildOnce.Do(func() {
		cmd := exec.Command("go", "build", "-tags", "satelle_testfixture", "-o", builtSatelle, "../cmd/satelle")
		cmd.Env = buildEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("%v %s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatalf("build: %v", buildErr)
	}
	copyExecutable(t, builtSatelle, bin)
}

// clearSatelleEnv removes every SATELLE_* variable (except the test's isolated
// SATELLE_GATE_LOCK) from the test process environment, as gate.Command does,
// so fixtures succeed even when invoked from inside a driver session. TestMain
// already cleared the inherited ones, so it changes the environment only in a
// test that set one itself (which is then not parallel): a parallel test
// calls it without touching the process environment.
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
