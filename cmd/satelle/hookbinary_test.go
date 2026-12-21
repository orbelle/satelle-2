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

func installedHarness(t *testing.T, root, harness string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(hook.ManifestFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(hook.Manifest{Harness: harness})
	if err := os.WriteFile(path, b, 0o644); err != nil {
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
	installedHarness(t, control, "fixture-harness")
	liveDriver(t, control, current, "2.2.206")

	var out strings.Builder
	doctorHookBinary(&out, control)
	line := out.String()
	for _, want := range []string{old, "2.2.79", "2.2.206", "satelle install --harness fixture-harness --binary " + current, control} {
		if !strings.Contains(line, want) {
			t.Fatalf("doctor's line lacks %q:\n%s", want, line)
		}
	}
	if strings.Count(line, "\n") != 1 {
		t.Fatalf("want one line:\n%s", line)
	}
}

func runningAs(t *testing.T, path, version string) {
	t.Helper()
	prior := selfSatelle
	selfSatelle = func() (string, string) { return path, version }
	t.Cleanup(func() { selfSatelle = prior })
}

func repointCommand(t *testing.T, line string) string {
	t.Helper()
	_, after, ok := strings.Cut(line, "satelle install --binary ")
	if !ok {
		t.Fatalf("no repoint command in %q", line)
	}
	path, _, _ := strings.Cut(after, " ")
	return path
}

func TestAC1DoctorRepointsToAnAbsolutePathWhenTheDriverRecordsNone(t *testing.T) {
	control := testutil.TempDir(t)
	bins := testutil.TempDir(t)
	old := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	current := versionedSatelle(t, bins, "satelle", "2.2.206")
	pinHooks(t, control, old)
	liveDriver(t, control, "", "2.2.206")

	runningAs(t, current, "2.2.206")
	var out strings.Builder
	doctorHookBinary(&out, control)
	target := repointCommand(t, out.String())
	if target != current {
		t.Fatalf("with no recorded driver path the repoint names this satelle, %s: %s", current, out.String())
	}
	if err := hook.CheckPin(target); err != nil {
		t.Fatalf("the repoint command is accepted by install: %v", err)
	}

	runningAs(t, old, "2.2.79")
	out.Reset()
	doctorHookBinary(&out, control)
	line := out.String()
	if !strings.Contains(line, "the absolute path of a satelle at 2.2.206 or newer") || strings.Contains(line, "--binary PATH") || strings.Contains(line, "--binary "+old) {
		t.Fatalf("an older running satelle is not offered, and no relative placeholder is printed: %s", line)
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
	if _, err := hook.RecordPolicyFault(runtimeDir, hook.PolicyFault{Binary: old, Version: "2.2.79", Harness: "fault-harness", Revision: "6f3e6ad0", Cause: "strict mode: driver.pressure unknown", At: "2026-12-20T19:55:00Z"}); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := printHostChecks(&out, control, runtimeDir); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Host check failed: hook " + old, "2.2.79", "6f3e6ad", "driver.pressure unknown", "satelle install --harness fault-harness --binary " + current} {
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
	installedHarness(t, left, "fixture-harness")

	var out strings.Builder
	reportHookPins(&out, []string{moved, left, unpinned}, resolvedPath(target), "2.2.206", pinVersion)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want a line for each pinned checkout:\n%s", out.String())
	}
	if !strings.Contains(lines[0], hook.PinFile(moved)) || !strings.Contains(lines[0], "now run 2.2.206") {
		t.Fatalf("the pin naming the installed binary runs the new build: %s", lines[0])
	}
	for _, want := range []string{"left " + hook.PinFile(left), dev, "2.2.79", "satelle install --harness fixture-harness --binary " + resolvedPath(target)} {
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

func TestAC2TheRepointCommandNamesTheHarnessTheHooksRecordedOrNone(t *testing.T) {
	control := testutil.TempDir(t)
	runtimeDir := filepath.Join(control, ".satelle", "runtime")
	bins := testutil.TempDir(t)
	old := versionedSatelle(t, bins, "satelle-dev", "2.2.79")
	current := versionedSatelle(t, bins, "satelle", "2.2.206")
	pinHooks(t, control, old)
	liveDriver(t, control, current, "2.2.206")
	if _, err := hook.RecordPolicyFault(runtimeDir, hook.PolicyFault{Binary: old, Version: "2.2.79", Revision: "6f3e6ad0", Cause: "unknown key", At: "2026-12-20T19:55:00Z"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join(hookFaultLines(control, runtimeDir), "\n")
	if !strings.Contains(lines, "satelle install --binary "+current) || strings.Contains(lines, "--harness") {
		t.Fatalf("with no harness recorded or installed the repoint names none: %s", lines)
	}
	installedHarness(t, control, "fixture-harness")
	lines = strings.Join(hookFaultLines(control, runtimeDir), "\n")
	if !strings.Contains(lines, "satelle install --harness fixture-harness --binary "+current) {
		t.Fatalf("the installed manifest's harness is named: %s", lines)
	}
}
