package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC5DoctorNamesASatelleBinOlderThanTheHooksBinaryInTheEnvironmentOrASettingsFile(t *testing.T) {
	t.Setenv("HOME", testutil.TempDir(t))
	control := testutil.TempDir(t)
	if files := satelleBinSettings(control); len(files) != 0 {
		t.Fatalf("AC5: with no harness installed doctor reads settings files %v", files)
	}
	bins := testutil.TempDir(t)
	stale := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	same := versionedSatelle(t, bins, "satelle-same", "2.2.237")
	current := versionedSatelle(t, bins, "satelle", "2.2.237")
	pinHooks(t, control, current)
	installedHarness(t, control, "claude")
	hooks := hook.ResolveBinary(control)
	if hooks.Path != current || hooks.Source != "pinned" {
		t.Fatalf("the hooks resolve %+v, not the pinned %s", hooks, current)
	}
	settings := filepath.Join(control, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, bin string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"env":{"SATELLE_BIN":"`+bin+`"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	env[satelleBinEnv] = stale
	lines := staleSatelleBinLines(control, hooks, getenv, pinVersion)
	if len(lines) != 1 {
		t.Fatalf("AC5: an older SATELLE_BIN in the environment gave %d lines: %v", len(lines), lines)
	}
	for _, want := range []string{stale, "the environment", "2.2.79", "2.2.237", current, "Repair: set SATELLE_BIN to " + current} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("AC5: the environment line lacks %q:\n%s", want, lines[0])
		}
	}

	delete(env, satelleBinEnv)
	write(settings, stale)
	lines = staleSatelleBinLines(control, hooks, getenv, pinVersion)
	if len(lines) != 1 {
		t.Fatalf("AC5: an older SATELLE_BIN in %s gave %d lines: %v", settings, len(lines), lines)
	}
	for _, want := range []string{stale, settings, "2.2.79", "2.2.237", "or remove it from " + settings} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("AC5: the settings line lacks %q:\n%s", want, lines[0])
		}
	}

	write(settings, same)
	env[satelleBinEnv] = current
	if lines := staleSatelleBinLines(control, hooks, getenv, pinVersion); len(lines) != 0 {
		t.Fatalf("AC5: a SATELLE_BIN no older than the hooks' binary was named: %v", lines)
	}

	write(settings, stale)
	t.Setenv(satelleBinEnv, "")
	var out strings.Builder
	doctorSatelleBin(&out, control)
	if !strings.Contains(out.String(), "SATELLE_BIN: "+stale+" (from "+settings+") is 2.2.79, older than 2.2.237") {
		t.Fatalf("AC5: doctor does not name the stale SATELLE_BIN:\n%s", out.String())
	}
}
