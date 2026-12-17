package integration

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC1AC4AMissingProgramFailsDoctorAndStopsSetup(t *testing.T) {
	f := newHostFixture(t)
	f.gates = "\n[needs]\nunit = [\"satelle-test-no-such-program\"]\n"
	repo := f.hubHost()

	r := f.doctorJSON(repo, 1)
	c := r.find("program", "satelle-test-no-such-program")
	if len(c) != 1 || c[0].Status != "fail" || !strings.Contains(c[0].Detail, "gate unit") || !strings.Contains(c[0].Fix, "install satelle-test-no-such-program") {
		t.Fatalf("AC1 program check: %+v", r.find("program", ""))
	}
	code, text := f.satelle(repo, "factory", "doctor")
	if code != 1 {
		t.Fatalf("AC1 doctor: exit %d, want 1\n%s", code, text)
	}
	var finding string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "fail  program   satelle-test-no-such-program: ") {
			finding = line
		}
	}
	if finding == "" || !strings.Contains(finding, "gate unit") {
		t.Fatalf("AC1 text form lacks the finding:\n%s", text)
	}

	code, out := f.satelle(repo, "factory", "setup")
	if code != 1 {
		t.Fatalf("AC4 setup: exit %d, want 1\n%s", code, out)
	}
	if !strings.HasPrefix(out, "programs: failed: ") || !strings.Contains(out, "\n  "+finding+"\n") {
		t.Fatalf("AC4 setup does not stop with the doctor's finding %q:\n%s", finding, out)
	}
	for _, later := range []string{"ledger:", "member ", "harness ", "doctor:", "satelle service install"} {
		if strings.Contains(out, later) {
			t.Errorf("AC4 setup went on to %q after a missing program:\n%s", later, out)
		}
	}
}

func TestAC2EveryDeclaredProgramFoundPasses(t *testing.T) {
	f := newHostFixture(t)
	f.gates = "\n[needs]\nunit = [\"git\", \"sh\"]\nvet = [\"git\"]\n"
	repo := f.hubHost()
	f.expect(0, repo, "factory", "setup")
	r := f.doctorJSON(repo, 0)
	want := map[string]string{"git": "needed by gate unit, gate vet", "sh": "needed by gate unit"}
	got := r.find("program", "")
	if len(got) != len(want) {
		t.Fatalf("program checks: %+v", got)
	}
	for _, c := range got {
		if c.Status != "pass" || !strings.HasPrefix(c.Detail, "found at /") || !strings.HasSuffix(c.Detail, want[c.Subject]) || c.Fix != "" {
			t.Errorf("program %s: %+v", c.Subject, c)
		}
	}
}

func TestAC3ValidateReadsTheScriptSafetyDeclarationAndRefusesAnUndeclaredGate(t *testing.T) {
	f := newHostFixture(t)
	gate := "script-safety = { kind = \"check\", command = \"script-safety\", timeout = \"5m\", mode = \"enforce\", resource = \"script-safety\" }\n"
	f.gates = gate + "\n[needs]\nscript-safety = [\"shellcheck\"]\n"
	f.commands = "script-safety = \"true\"\n"
	repo := f.hubHost()
	if out := f.expect(0, repo, "validate"); !strings.Contains(out, "valid: ") {
		t.Fatalf("validate: %s", out)
	}
	_, doctor := f.satelle(repo, "factory", "doctor", "--json")
	var r doctorJSON
	if err := json.Unmarshal([]byte(doctor), &r); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, doctor)
	}
	if c := r.find("program", "shellcheck"); len(c) != 1 || !strings.Contains(c[0].Detail, "gate script-safety") {
		t.Fatalf("doctor does not read shellcheck for script-safety: %+v", r.find("program", ""))
	}

	gatesFile := filepath.Join(repo, ".satelle", "gates.toml")
	writeFile(t, gatesFile, strings.Replace(read(t, gatesFile), "\nscript-safety = [\"shellcheck\"]", "\nscript-safty = [\"shellcheck\"]", 1))
	code, out := f.satelle(repo, "validate")
	if code == 0 || !strings.Contains(out, `needs names undeclared gate "script-safty"`) || !strings.Contains(out, ".satelle/gates.toml") {
		t.Fatalf("validate accepted a needs entry naming an undeclared gate: exit %d\n%s", code, out)
	}
}

func TestAC4SetupStopsWhenThePolicyItAppliesNeedsAMissingProgram(t *testing.T) {
	f := newHostFixture(t)
	f.substrateOnly()
	checkout := f.freshHost("second")
	gatesFile := filepath.Join(checkout, ".satelle", "gates.toml")
	writeFile(t, gatesFile, read(t, gatesFile)+"\n[needs]\nunit = [\"satelle-test-no-such-program\"]\n")
	f.git(checkout, "commit", "-q", "-am", "unit needs a program")
	f.git(checkout, "checkout", "-q", "-b", "before-needs", "HEAD~1")

	code, out := f.satelle(checkout, "factory", "setup")
	if code != 1 {
		t.Fatalf("AC4 setup: exit %d, want 1\n%s", code, out)
	}
	if !strings.Contains(out, "\nprograms: failed: ") || !strings.Contains(out, "\n  fail  program   satelle-test-no-such-program: ") || !strings.Contains(out, "gate unit") {
		t.Fatalf("AC4 setup does not stop on the applied policy's missing program:\n%s", out)
	}
	if !strings.Contains(out, "policy: done: ") {
		t.Fatalf("AC4 setup did not apply control branch main first:\n%s", out)
	}
	for _, later := range []string{"member ", "harness ", "doctor:", "satelle service install"} {
		if strings.Contains(out, later) {
			t.Errorf("AC4 setup went on to %q after the applied policy's missing program:\n%s", later, out)
		}
	}
}
