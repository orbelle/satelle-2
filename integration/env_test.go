package integration

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "SATELLE_") {
			os.Unsetenv(k)
		}
	}
	for _, marker := range []string{"CLAUDECODE", "GEMINI_CLI", "GROK_SESSION_ID", "AI_AGENT"} {
		os.Unsetenv(marker)
	}
	buildEnv = testutil.ToolchainEnv()
	var err error
	if shelf, err = os.MkdirTemp("", "satelle-paths-"); err != nil {
		panic(err)
	}
	code := testutil.Main(suite{m})
	os.RemoveAll(shelf)
	os.Exit(code)
}

type suite struct{ m *testing.M }

func (s suite) Run() int { return pgtest.Main(s.m) }

var fixtureSettings = map[string]string{
	"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.com",
	"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.com",
	"GIT_CONFIG_COUNT": "3",
	"GIT_CONFIG_KEY_0": "core.fsync", "GIT_CONFIG_VALUE_0": "none",
	"GIT_CONFIG_KEY_1": "maintenance.auto", "GIT_CONFIG_VALUE_1": "false",
	"GIT_CONFIG_KEY_2": "gc.auto", "GIT_CONFIG_VALUE_2": "0"}

var (
	buildEnv     []string
	shelf        string
	commandRoots sync.Map
)

func commandRoot(t *testing.T) string {
	t.Helper()
	if root, ok := commandRoots.Load(t); ok {
		return root.(string)
	}
	root := testutil.TempDir(t)
	commandRoots.Store(t, root)
	t.Cleanup(func() { commandRoots.Delete(t) })
	return root
}

func isolatedEnv(t *testing.T, root string) []string {
	t.Helper()
	home, tmp := homeIn(root), filepath.Join(root, "env", "tmp")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + tmp, "GOTMPDIR=" + tmp}
	for name, dir := range map[string]string{"XDG_CONFIG_HOME": ".config", "XDG_STATE_HOME": ".local/state", "XDG_DATA_HOME": ".local/share", "XDG_CACHE_HOME": ".cache"} {
		env = append(env, name+"="+filepath.Join(home, dir))
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	return slices.Concat(env, handedOn(), fixtureNamed())
}

func homeIn(root string) string { return filepath.Join(root, "env", "home") }

func handedOn() (named []string) {
	for _, name := range []string{testutil.ReapEnv, testutil.CoverEnv} {
		if v, ok := os.LookupEnv(name); ok {
			named = append(named, name+"="+v)
		}
	}
	return named
}

func fixtureNamed() (named []string) {
	for _, k := range slices.Sorted(maps.Keys(fixtureSettings)) {
		named = append(named, k+"="+fixtureSettings[k])
	}
	return named
}

func commandEnv(t *testing.T, named ...string) []string {
	t.Helper()
	return append(isolatedEnv(t, commandRoot(t)), named...)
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

func toolchainEnv(named ...string) []string {
	return slices.Concat(buildEnv, handedOn(), named)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := fixtureCommand(t, "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	perm := os.FileMode(0o600)
	if strings.HasPrefix(content, "#!") {
		perm = 0o700
	}
	if err := writeLocked(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

func writeLocked(name string, data []byte, perm os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(name, data, perm)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}
