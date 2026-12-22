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
	if err := testutil.DisableGitFsync(); err != nil {
		panic(err)
	}
	for k, v := range fixtureIdentity {
		os.Setenv(k, v)
	}
	buildEnv = hostToolchainEnv()
	os.Exit(testutil.Main(suite{m}))
}

type suite struct{ m *testing.M }

func (s suite) Run() int { return pgtest.Main(s.m) }

// fixtureIdentity is the git author and committer of every fixture commit.
var fixtureIdentity = map[string]string{"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.com",
	"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.com"}

var fixtureGitConfig = map[string]string{"GIT_CONFIG_COUNT": "3",
	"GIT_CONFIG_KEY_0": "core.fsync", "GIT_CONFIG_VALUE_0": "none",
	"GIT_CONFIG_KEY_1": "maintenance.auto", "GIT_CONFIG_VALUE_1": "false",
	"GIT_CONFIG_KEY_2": "gc.auto", "GIT_CONFIG_VALUE_2": "0"}

var buildEnv []string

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
	named := reapNamed()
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
	"GODEBUG", "GOTMPDIR", "GOCOVERDIR", "GOTELEMETRY", "CGO_ENABLED", "CC", "CXX",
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

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := fixtureCommand(t, "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func writeLocked(name string, data []byte, perm os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(name, data, perm)
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
