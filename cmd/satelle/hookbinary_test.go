package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func versionedSatelle(t *testing.T, dir, name, version string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\necho 'satelle " + version + " (schema 3) dev'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func pinHooks(t *testing.T, control, binary string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(hook.PinFile(control)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook.PinFile(control), []byte(binary+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func liveDriver(t *testing.T, control, binary, version string) {
	t.Helper()
	host, _ := os.Hostname()
	r := driver.Runtime{PID: os.Getpid(), Host: host, Path: binary, Build: driver.Build{Version: version}}
	b, _ := json.Marshal(r)
	if err := os.MkdirAll(filepath.Dir(driver.RuntimeFile(control)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driver.RuntimeFile(control), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAC1DoctorReportsAHookBinaryOlderThanTheDriver(t *testing.T) {
	control := testutil.TempDir(t)
	bins := testutil.TempDir(t)
	old := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	current := versionedSatelle(t, bins, "satelle", "2.2.206")
	pinHooks(t, control, old)
	liveDriver(t, control, current, "2.2.206")

	var out strings.Builder
	doctorHookBinary(&out, control)
	line := out.String()
	for _, want := range []string{old, "2.2.79", "2.2.206", "satelle install --harness claude --binary " + current, control} {
		if !strings.Contains(line, want) {
			t.Fatalf("doctor's line lacks %q:\n%s", want, line)
		}
	}
	if strings.Count(line, "\n") != 1 {
		t.Fatalf("want one line:\n%s", line)
	}
}

func TestAC1DoctorSaysNothingWhenTheHookBinaryIsNotOlder(t *testing.T) {
	control := testutil.TempDir(t)
	bins := testutil.TempDir(t)
	current := versionedSatelle(t, bins, "satelle", "2.2.206")
	pinHooks(t, control, current)
	liveDriver(t, control, current, "2.2.206")
	var out strings.Builder
	doctorHookBinary(&out, control)
	if out.Len() != 0 {
		t.Fatalf("a current hook binary is not reported: %s", out.String())
	}
	other := testutil.TempDir(t)
	pinHooks(t, other, versionedSatelle(t, bins, "satelle-old", "2.2.1"))
	doctorHookBinary(&out, other)
	if out.Len() != 0 {
		t.Fatalf("with no driver on this host there is nothing to compare with: %s", out.String())
	}
}

func TestAC2StatusShowsTheHookPolicyFault(t *testing.T) {
	control := testutil.TempDir(t)
	runtimeDir := filepath.Join(control, ".satelle", "runtime")
	bins := testutil.TempDir(t)
	old := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	current := versionedSatelle(t, bins, "satelle", "2.2.206")
	pinHooks(t, control, old)
	liveDriver(t, control, current, "2.2.206")
	if _, err := hook.RecordPolicyFault(runtimeDir, hook.PolicyFault{Binary: old, Version: "2.2.79", Revision: "6f3e6ad0", Cause: "strict mode: driver.pressure unknown", At: "2026-12-20T19:55:00Z"}); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := printHostChecks(&out, control, runtimeDir); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Host check failed: hook " + old, "2.2.79", "6f3e6ad", "driver.pressure unknown", "satelle install --harness claude --binary " + current} {
		if !strings.Contains(text, want) {
			t.Fatalf("status's host checks lack %q:\n%s", want, text)
		}
	}

	pinHooks(t, control, current)
	out.Reset()
	if err := printHostChecks(&out, control, runtimeDir); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Host check failed: hook") {
		t.Fatalf("once the hooks are repointed the fault is not shown:\n%s", out.String())
	}
}

func TestAC3UpdateReportsEveryHookPinOnTheHost(t *testing.T) {
	bins := testutil.TempDir(t)
	target := versionedSatelle(t, bins, "satelle", "2.2.206")
	dev := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	moved := testutil.TempDir(t)
	left := testutil.TempDir(t)
	unpinned := testutil.TempDir(t)
	pinHooks(t, moved, target)
	pinHooks(t, left, dev)

	var out strings.Builder
	reportHookPins(&out, []string{moved, left, unpinned}, resolvedPath(target), "2.2.206", pinVersion)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want a line for each pinned checkout:\n%s", out.String())
	}
	if !strings.Contains(lines[0], hook.PinFile(moved)) || !strings.Contains(lines[0], "now run 2.2.206") {
		t.Fatalf("the pin naming the installed binary runs the new build: %s", lines[0])
	}
	for _, want := range []string{"left " + hook.PinFile(left), dev, "2.2.79", "satelle install --harness claude --binary " + resolvedPath(target)} {
		if !strings.Contains(lines[1], want) {
			t.Fatalf("the pin it left lacks %q: %s", want, lines[1])
		}
	}
}

func TestAC3HostCheckoutsIncludeEachControlsMembers(t *testing.T) {
	control := testutil.TempDir(t)
	member := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(control, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	local := "[members.kernel]\ncheckout = \"" + member + "\"\n"
	if err := os.WriteFile(filepath.Join(control, ".satelle", "members.local.toml"), []byte(local), 0o644); err != nil {
		t.Fatal(err)
	}
	got := hostCheckouts([]string{control})
	if len(got) != 2 || got[0] != resolvedPath(control) || got[1] != resolvedPath(member) {
		t.Fatalf("checkouts: %v", got)
	}
}
