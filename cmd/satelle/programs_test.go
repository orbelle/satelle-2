package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func programsHost(t *testing.T, needs map[string][]string) (*factoryHost, string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"shellcheck", "jq"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	p := &policy.Policy{}
	p.Gates = map[string]kernel.Gate{"script-safety": {Kind: "check", Command: "script-safety"}, "lint": {Kind: "check", Command: "lint"}}
	p.Needs = needs
	return &factoryHost{decl: p}, bin
}

func TestAC1ProgramCheckFailsNamingTheProgramAndItsGate(t *testing.T) {
	h, _ := programsHost(t, map[string][]string{"script-safety": {"shellcheck", "satelle-test-no-such-program"}})
	var missing *hostCheck
	checks := h.programChecks()
	for i, c := range checks {
		if c.Subject == "satelle-test-no-such-program" {
			missing = &checks[i]
		}
	}
	if missing == nil || missing.Check != "program" || missing.Status != statusFail || !strings.Contains(missing.Detail, "gate script-safety") || !strings.Contains(missing.Fix, "install satelle-test-no-such-program") {
		t.Fatalf("missing program: %+v", checks)
	}
	if !failed(checks) {
		t.Fatal("a missing program does not fail the doctor")
	}
	if line := checkLine(*missing); !strings.HasPrefix(line, "fail  program   satelle-test-no-such-program: ") || !strings.Contains(line, "script-safety") {
		t.Fatalf("line: %q", line)
	}
}

func TestAC2ProgramCheckPassesNamingEachProgramFound(t *testing.T) {
	h, bin := programsHost(t, map[string][]string{"script-safety": {"shellcheck"}, "lint": {"shellcheck", "jq"}})
	checks := h.programChecks()
	if len(checks) != 2 || failed(checks) {
		t.Fatalf("checks: %+v", checks)
	}
	want := map[string]string{
		"jq":         "found at " + filepath.Join(bin, "jq") + "; needed by gate lint",
		"shellcheck": "found at " + filepath.Join(bin, "shellcheck") + "; needed by gate lint, gate script-safety",
	}
	for _, c := range checks {
		if c.Check != "program" || c.Status != statusPass || c.Detail != want[c.Subject] {
			t.Errorf("check: %+v, want detail %q", c, want[c.Subject])
		}
	}
}

func TestProgramChecksWithoutNeedsReportNothing(t *testing.T) {
	h, _ := programsHost(t, nil)
	if checks := h.programChecks(); len(checks) != 0 {
		t.Fatalf("checks: %+v", checks)
	}
	if checks := (&factoryHost{}).programChecks(); len(checks) != 0 {
		t.Fatalf("checks without a policy: %+v", checks)
	}
}
