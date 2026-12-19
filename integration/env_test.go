package integration

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	buildEnv = hostToolchainEnv()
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

var fixtureGitConfig = map[string]string{"GIT_CONFIG_COUNT": "3",
	"GIT_CONFIG_KEY_0": "core.fsync", "GIT_CONFIG_VALUE_0": "none",
	"GIT_CONFIG_KEY_1": "maintenance.auto", "GIT_CONFIG_VALUE_1": "false",
	"GIT_CONFIG_KEY_2": "gc.auto", "GIT_CONFIG_VALUE_2": "0"}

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
		cmd := toolchainCommand("go", "build", "-tags", "satelle_testfixture", "-o", builtSatelle, "../cmd/satelle")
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

var commandRoots sync.Map

func commandRoot(t *testing.T) string {
	t.Helper()
	if root, ok := commandRoots.Load(t); ok {
		return root.(string)
	}
	root := testutil.TempDir(t)
	for _, dir := range []string{"home/.config", "home/.local/state", "home/.local/share", "home/.cache", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, "env", filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	commandRoots.Store(t, root)
	t.Cleanup(func() { commandRoots.Delete(t) })
	return root
}

func isolatedEnv(root string) []string {
	home := filepath.Join(root, "env", "home")
	tmp := filepath.Join(root, "env", "tmp")
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"TMPDIR=" + tmp,
		"GOTMPDIR=" + tmp,
	}
}

func reapNamed() []string {
	if v, ok := os.LookupEnv(testutil.ReapEnv); ok {
		return []string{testutil.ReapEnv + "=" + v}
	}
	return nil
}

func fixtureNamed() []string {
	named := append([]string{gate.LockDirEnv + "=" + os.Getenv(gate.LockDirEnv), "GORACE=" + os.Getenv("GORACE")}, reapNamed()...)
	for _, k := range slices.Sorted(maps.Keys(fixtureIdentity)) {
		named = append(named, k+"="+fixtureIdentity[k])
	}
	for _, k := range slices.Sorted(maps.Keys(fixtureGitConfig)) {
		named = append(named, k+"="+fixtureGitConfig[k])
	}
	return named
}

func commandEnv(t *testing.T, named ...string) []string {
	t.Helper()
	env := append(isolatedEnv(commandRoot(t)), fixtureNamed()...)
	return append(env, named...)
}

func fixtureCommand(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = commandEnv(t)
	return cmd
}

func toolchainCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = toolchainEnv()
	return cmd
}

var toolchainVariables = []string{"PATH", "HOME", "TMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
	"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE", "GOENV", "GOFLAGS", "GOPROXY", "GOPRIVATE", "GONOPROXY",
	"GONOSUMDB", "GOSUMDB", "GOINSECURE", "GOTOOLCHAIN", "GOWORK", "GOEXPERIMENT", "GOAMD64", "GOARM64",
	"GODEBUG", "GORACE", "GOTMPDIR", "GOCOVERDIR", "GOTELEMETRY", "CGO_ENABLED", "CC", "CXX",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}

func hostToolchainEnv() []string {
	var env []string
	for _, k := range toolchainVariables {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func toolchainEnv(named ...string) []string {
	return slices.Concat(buildEnv, reapNamed(), named)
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
