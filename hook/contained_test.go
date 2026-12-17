package hook

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func launchSettingsOf(t *testing.T, command string) (map[string]any, string) {
	t.Helper()
	r := newRepo(t)
	r.declareMembers(filepath.Join(filepath.Dir(r.root), "scratch"))
	p := testPolicy(map[string]string{"test": command}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	o := opts(r)
	o.Policy = p
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, res.AutoSettings)), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg, res.AutoSettings
}

func TestAC5LaunchSettingsGrantNoEgressNorCredentialAndLeaveThePushToTheDriver(t *testing.T) {
	home := testutil.TempDir(t)
	t.Setenv("HOME", home)
	cfg, _ := launchSettingsOf(t, "go test ./...")
	env, _ := cfg["env"].(map[string]any)
	if !maps.Equal(env, map[string]any{PushEnv: PushByDriver}) {
		t.Fatalf("launch env: %v", cfg["env"])
	}
	sb := cfg["sandbox"].(map[string]any)
	if keys := slices.Sorted(maps.Keys(sb)); !slices.Equal(keys, []string{"allowUnsandboxedCommands", "enabled", "filesystem"}) {
		t.Fatalf("the sandbox carries more than confinement (network, sockets, reads): %v", keys)
	}
	fs := sb["filesystem"].(map[string]any)
	if keys := slices.Sorted(maps.Keys(fs)); !slices.Equal(keys, []string{"allowWrite", "denyRead"}) {
		t.Fatalf("filesystem keys: %v", keys)
	}
	for _, w := range strs(fs["allowWrite"]) {
		for _, secret := range []string{".ssh", ".gnupg", ".git-credentials", ".config/gh"} {
			if strings.Contains(w, secret) {
				t.Errorf("allowWrite grants a credential store: %s", w)
			}
		}
	}
	if perms, _ := cfg["permissions"].(map[string]any); perms["allow"] != nil {
		t.Fatalf("the launch settings allow tools: %v", perms["allow"])
	}
	for name := range env {
		if strings.Contains(name, "SSH") || strings.Contains(name, "GIT_") || strings.Contains(name, "TOKEN") {
			t.Fatalf("the launch env hands the session a credential: %s", name)
		}
	}
}

func TestAC5DriverPushesOnlyUnderTheLaunchSettingsMarker(t *testing.T) {
	t.Setenv(PushEnv, "")
	if DriverPushes() {
		t.Fatal("a session without the launch settings leaves its push to the driver")
	}
	t.Setenv(PushEnv, PushByDriver)
	if !DriverPushes() {
		t.Fatal("a contained session pushes itself")
	}
}

func TestAC7SandboxPlaceholdersAreTheEmptyProtectedNamesAndDeviceNodes(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".bashrc"), "")
	write(t, filepath.Join(root, "sub", ".mcp.json"), "")
	write(t, filepath.Join(root, ".claude", "settings.json"), "")
	write(t, filepath.Join(root, ".zshrc"), "export PATH=x\n")
	write(t, filepath.Join(root, "notes.txt"), "")
	write(t, filepath.Join(root, "work.go"), "package app\n")
	if err := os.Mkdir(filepath.Join(root, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".idea", "workspace.xml"), "<x/>")
	for _, p := range []string{".bashrc", "sub/.mcp.json", ".claude/settings.json", ".vscode"} {
		if !SandboxPlaceholder(root, p) {
			t.Errorf("%s is a placeholder", p)
		}
	}
	for _, p := range []string{".zshrc", "notes.txt", "work.go", ".idea", "missing"} {
		if SandboxPlaceholder(root, p) {
			t.Errorf("%s is the session's, not a placeholder", p)
		}
	}
	if !SandboxPlaceholder("/", "dev/null") {
		t.Error("a device node is a placeholder")
	}
}

func TestAC8BuildCachesFollowTheEnvironmentAndTheCommandsOwnAssignments(t *testing.T) {
	env := map[string]string{"HOME": "/home/u"}
	getenv := func(k string) string { return env[k] }
	if got := BuildCaches(getenv, nil); !slices.Equal(got, []string{"/home/u/.cache/go-build"}) {
		t.Fatalf("defaults: %v", got)
	}
	env["XDG_CACHE_HOME"] = "/x"
	if got := BuildCaches(getenv, nil); !slices.Equal(got, []string{"/x", "/x/go-build"}) {
		t.Fatalf("xdg: %v", got)
	}
	env["GOCACHE"] = "/g"
	got := BuildCaches(getenv, []string{"env XDG_CACHE_HOME=/var/tmp/f/xdg go test -race ./...", "GOCACHE=/c go vet ./...", "go build ./...", "env -i X=1 go test"})
	if !slices.Equal(got, []string{"/c", "/g", "/var/tmp/f/xdg", "/x"}) {
		t.Fatalf("commands: %v", got)
	}
	env["GOCACHE"] = ""
	got = BuildCaches(getenv, []string{"env XDG_CACHE_HOME=/var/tmp/f/xdg go test ./...", "XDG_CACHE_HOME=relative go test"})
	if !slices.Equal(got, []string{"/var/tmp/f/xdg", "/var/tmp/f/xdg/go-build", "/x", "/x/go-build"}) {
		t.Fatalf("a command's XDG_CACHE_HOME: %v", got)
	}
}

func TestAC8LaunchSettingsMakeTheTestCommandsCachesWritable(t *testing.T) {
	base := testutil.TempDir(t)
	gocache, xdg := filepath.Join(base, "gocache"), filepath.Join(base, "xdg")
	t.Setenv("GOCACHE", gocache)
	t.Setenv("XDG_CACHE_HOME", "")
	cfg, _ := launchSettingsOf(t, "env XDG_CACHE_HOME="+xdg+" go test -race -count=1 ./...")
	allow := strs(cfg["sandbox"].(map[string]any)["filesystem"].(map[string]any)["allowWrite"])
	for _, want := range []string{gocache, xdg} {
		if !slices.Contains(allow, "/"+want) {
			t.Errorf("%s is not writable to the sandboxed test command: %v", want, allow)
		}
		if fi, err := os.Stat(want); err != nil || !fi.IsDir() {
			t.Errorf("the cache %s is not prepared for the sandbox to bind: %v", want, err)
		}
	}
}
