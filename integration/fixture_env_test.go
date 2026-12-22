package integration

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func plantHost(t *testing.T) string {
	t.Helper()
	planted := filepath.Join(testutil.TempDir(t), "planted-host")
	home := filepath.Join(planted, "home")
	other := filepath.Join(planted, "factories", "other-factory")
	writeFile(t, filepath.Join(other, ".satelle", "satelle.toml"), "name = \"other\"\nmode = \"enforce\"\n")
	writeFile(t, filepath.Join(home, ".config", "satelle", "hubs.toml"),
		"[[hub]]\nresource = \"https://planted-host.invalid/v1\"\nprincipal = \"planted\"\nkind = \"person\"\naccess_token = \"planted-host-token\"\nexpires = 2099-01-01T00:00:00Z\n")
	writeFile(t, filepath.Join(home, ".config", "satelle", "service", "other.env"), "SATELLE_CONTROL="+other+"\n")
	writeFile(t, filepath.Join(home, ".config", "systemd", "user", "satelle-serve-other.service"),
		"[Service]\nWorkingDirectory="+other+"\nExecStart="+filepath.Join(other, "satelle")+" serve\n")
	writeFile(t, filepath.Join(home, ".satelle", "factories", "other", "config.toml"), "root = \""+other+"\"\n")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), "{\"env\":{\"SATELLE_CONTROL\":\""+other+"\"}}\n")
	for _, dir := range []string{"tmp", "run"} {
		if err := os.MkdirAll(filepath.Join(planted, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_RUNTIME_DIR": filepath.Join(planted, "run"), "DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(planted, "run", "bus"),
		"TMPDIR": filepath.Join(planted, "tmp"), "GOTMPDIR": filepath.Join(planted, "tmp"),
		"PLANTED_HOST_VARIABLE": planted,
	} {
		t.Setenv(k, v)
	}
	return planted
}

func plantSatelleVariables(t *testing.T, planted string) {
	t.Helper()
	other := filepath.Join(planted, "factories", "other-factory")
	for k, v := range map[string]string{
		"SATELLE_HOME": filepath.Join(planted, "home", ".satelle"), "SATELLE_CONTROL": other, "SATELLE_ITEM": "sto_deadbeef",
		"SATELLE_EPOCH": "7", "SATELLE_SESSION": "planted-host-session", "SATELLE_BIN": filepath.Join(other, "satelle"),
		"SATELLE_TOKEN_FILE": filepath.Join(other, "token"), "SATELLE_POLICY": other, "SATELLE_AGENT": "planted-host-agent",
		"SATELLE_HUB": "https://planted-host.invalid", "SATELLE_BASE": other,
	} {
		t.Setenv(k, v)
	}
}

func environOf(t *testing.T, out string) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("not an environment line: %q in\n%s", line, out)
		}
		env[k] = v
	}
	return env
}

func TestAC1EveryFixtureRunsItsCommandWithAnEnvironmentBuiltFromNothing(t *testing.T) {
	root := commandRoot(t)
	planted := plantHost(t)
	plantSatelleVariables(t, planted)
	raw, err := fixtureCommand(t, "env").Output()
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	env := environOf(t, out)
	isolated := []string{"PATH", "HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "GOTMPDIR"}
	want := slices.Sorted(slices.Values(slices.Concat(isolated, []string{testutil.ReapEnv},
		slices.Sorted(maps.Keys(fixtureIdentity)), slices.Sorted(maps.Keys(fixtureGitConfig)))))
	if got := slices.Sorted(maps.Keys(env)); !slices.Equal(got, want) {
		t.Errorf("AC1: fixtureCommand ran with %v, want exactly %v", got, want)
	}
	for _, k := range isolated[1:] {
		if !strings.HasPrefix(env[k], root+string(filepath.Separator)) {
			t.Errorf("AC1: fixtureCommand ran with %s=%s, outside the test's root %s", k, env[k], root)
		}
	}
	if strings.Contains(out, "planted-host") {
		t.Errorf("AC1: fixtureCommand ran with the host's environment:\n%s", out)
	}
}
