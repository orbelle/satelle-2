package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

const recordArgs = `{ printf '%s\0' "$@"; printf 'ROLE=%s\0' "$SATELLE_ROLE"; printf 'PWD=%s\0' "$(pwd)"; } > "$FAKE_OUT"
`

const recordingAgy = "#!/bin/sh\ncase \"$1\" in --version) echo 1.5.32; exit 0;; --help) echo 'Usage of agy:'; exit 0;; esac\n" + recordArgs

const recordingGrok = "#!/bin/sh\ncase \"$1\" in --version) echo 'grok 2.0.21'; exit 0;; esac\n" + recordArgs

func newAgyGrokFactory(t *testing.T) *orchFactory {
	t.Helper()
	f := newOrchFactory(t, agyAgent+grokAgent+rosters)
	f.cli("agy", recordingAgy)
	f.cli("grok", recordingGrok)
	t.Setenv("HOME", testutil.TempDir(t))
	t.Setenv("GROK_HOME", "")
	return f
}

func (f *orchFactory) launched(harness string, args ...string) (argv []string, report string) {
	f.t.Helper()
	var w bytes.Buffer
	cmd, err := orchestrator(f.repo, append([]string{"--harness", harness}, args...), &w)
	if err != nil {
		f.t.Fatalf("orchestrate --harness %s: %v\n%s", harness, err, w.String())
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("orchestrate --harness %s: %v\n%s", harness, err, out)
	}
	b, err := os.ReadFile(os.Getenv("FAKE_OUT"))
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"), w.String()
}

func unenforcedLines(t *testing.T, harness, out string) {
	t.Helper()
	h, _ := kernel.LookupHarness(harness)
	if len(h.Unenforced()) == 0 {
		t.Fatalf("%s leaves nothing to its pre-action hook", harness)
	}
	for _, e := range h.Unenforced() {
		if want := "harness " + harness + ": unenforced until its pre-action hook exists: " + e.Gap; !strings.Contains(out, want) {
			t.Fatalf("AC8: output lacks %q:\n%s", want, out)
		}
	}
}

func TestAC1AC3InstallAndPolicyApplyWriteTheAgyAndGrokOrchestratorRules(t *testing.T) {
	f := newAgyGrokFactory(t)
	agyPath := func() string { return hook.OrchestratorPathFor(f.repo, f.rev, "agy") }
	grokPath := func() string { return hook.OrchestratorPathFor(f.repo, f.rev, "grok") }
	out, err := f.install("--harness", "agy")
	if err != nil {
		t.Fatalf("install --harness agy: %v\n%s", err, out)
	}
	if _, err := os.Stat(agyPath()); err != nil {
		t.Fatalf("AC1: install --harness agy wrote no %s:\n%s", agyPath(), out)
	}
	if _, err := os.Stat(grokPath()); err == nil {
		t.Fatal("install --harness agy wrote the grok file")
	}
	if !strings.Contains(out, "satelle orchestrate --harness agy") || !strings.Contains(out, "agy --settings "+agyPath()+" --mode auto") {
		t.Fatalf("install does not say how the agy orchestrator starts:\n%s", out)
	}
	unenforcedLines(t, "agy", out)
	if out, err = f.install("--harness", "grok"); err != nil {
		t.Fatalf("install --harness grok: %v\n%s", err, out)
	}
	if _, err := os.Stat(grokPath()); err != nil {
		t.Fatalf("AC3: install --harness grok wrote no %s:\n%s", grokPath(), out)
	}
	unenforcedLines(t, "grok", out)
	if f.exists(".claude") || f.exists(".grok") || f.exists(".antigravity") || f.exists(hook.ManifestFile) {
		t.Fatal("install wrote repository configuration for agy or grok")
	}
	f.reapply(agyAgent+grokAgent+rosters, "[orchestrator.agy]\nallow = ['command(make report)']\n[orchestrator.grok]\nallow = ['Bash(make report)']\n")
	var w bytes.Buffer
	harnessApplied(f.repo, f.rev, false, &w)
	for _, want := range []string{"wrote the agy orchestrator rules " + agyPath(), "wrote the grok orchestrator rules " + grokPath()} {
		if !strings.Contains(w.String(), want) {
			t.Fatalf("policy apply output lacks %q:\n%s", want, w.String())
		}
	}
	for _, harness := range []string{"agy", "grok"} {
		if state, _ := hook.OrchestratorStateFor(f.repo, f.policy(), harness); state != hook.SettingsCurrent {
			t.Fatalf("after apply the %s file is %s", harness, state)
		}
	}
	b, _ := os.ReadFile(agyPath())
	if !strings.Contains(string(b), "command(make report)") {
		t.Fatalf("AC6: the applied agy entry is missing:\n%s", b)
	}
}

func TestAC2OrchestrateRunsAgyInAutoModeWithItsSettingsAndTheContextAsTheInitialPrompt(t *testing.T) {
	f := newAgyGrokFactory(t)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	t.Setenv("SATELLE_ITEM", "sto_00000001")
	argv, report := f.launched("agy", "--", "--resume", "abc")
	brief := hook.OrchestratorBrief(f.policy(), f.repo, "agy")
	want := []string{"--settings", hook.OrchestratorPathFor(f.repo, f.rev, "agy"), "--mode", "auto", "--prompt-interactive", brief, "--resume", "abc",
		"ROLE=orchestrator", "PWD=" + f.repo}
	if !slices.Equal(argv, want) {
		t.Fatalf("agy saw:\n%q\nwant:\n%q", argv, want)
	}
	if ctx := (hook.OrchestratorSession{Harness: "agy", Revision: f.rev}).Context(); !strings.HasPrefix(brief, ctx) {
		t.Fatalf("the initial prompt does not open with the orchestrator context:\n%s", brief)
	}
	if slices.Contains(argv, "--dangerously-skip-permissions") {
		t.Fatal("agy was given --dangerously-skip-permissions")
	}
	unenforcedLines(t, "agy", report)
}

func TestAC4OrchestrateRunsGrokInAutoModeWithOneFlagPerRuleAndTheRulesText(t *testing.T) {
	f := newAgyGrokFactory(t)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	argv, report := f.launched("grok", "--", "--resume", "abc")
	var g hook.GrokOrchestrator
	b, err := os.ReadFile(hook.OrchestratorPathFor(f.repo, f.rev, "grok"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	want := []string{"--permission-mode", "auto"}
	for _, r := range kernel.NeverDeny {
		want = append(want, "--deny", r)
	}
	for _, r := range f.policy().OrchestratorAllowRules("grok") {
		want = append(want, "--allow", r)
	}
	want = append(want, "--rules", g.Rules, "--resume", "abc", "ROLE=orchestrator", "PWD="+f.repo)
	if !slices.Equal(argv, want) {
		t.Fatalf("grok saw:\n%q\nwant:\n%q", argv, want)
	}
	for _, a := range argv {
		if a == "--always-approve" || a == "bypassPermissions" {
			t.Fatalf("grok was given %s", a)
		}
	}
	unenforcedLines(t, "grok", report)
}

func doctorOutput(t *testing.T) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(r)
		read <- b
	}()
	stdout := os.Stdout
	os.Stdout = w
	doctorErr := doctorCommand(nil, globals{})
	os.Stdout = stdout
	w.Close()
	out := string(<-read)
	if doctorErr != nil {
		t.Fatalf("doctor: %v\n%s", doctorErr, out)
	}
	return out
}

func TestAC5AC8AC9AC10DoctorAndOrchestrateReportTheAgyAndGrokOrchestratorRules(t *testing.T) {
	f := newAgyGrokFactory(t)
	out := doctorOutput(t)
	for _, harness := range []string{"agy", "grok"} {
		if want := "harness " + harness + ": configuration: orchestrator settings missing for " + short(f.rev); !strings.Contains(out, want) {
			t.Fatalf("AC10: doctor lacks %q:\n%s", want, out)
		}
	}
	if o, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, o)
	}
	config := filepath.Join(os.Getenv("HOME"), ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[ui]\npermission_mode = \"always-approve\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(f.repo, ".antigravity", "settings.json")
	if err := os.MkdirAll(filepath.Dir(workspace), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspace, []byte(`{"toolPermission":"always","agentMode":"auto"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(f.repo, ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, []byte("[permission]\nallow = [\"Bash(rm *)\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modeWarning := "harness grok: warning: " + config + " sets [ui] permission_mode = \"always-approve\", which may override the requested --permission-mode auto"
	widening := []string{"harness agy: " + workspace + " sets toolPermission", "harness agy: " + workspace + " sets agentMode", "harness grok: " + project + " sets [permission] allow"}
	out = doctorOutput(t)
	for _, want := range append([]string{"harness agy: configuration: orchestrator settings current for " + short(f.rev),
		"harness grok: configuration: orchestrator settings current for " + short(f.rev), modeWarning}, widening...) {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}
	unenforcedLines(t, "agy", out)
	unenforcedLines(t, "grok", out)
	_, report := f.launched("grok")
	if !strings.Contains(report, modeWarning) || !strings.Contains(report, widening[2]) {
		t.Fatalf("AC5, AC9: orchestrate --harness grok does not warn:\n%s", report)
	}
	_, report = f.launched("agy")
	if !strings.Contains(report, widening[0]) || !strings.Contains(report, widening[1]) {
		t.Fatalf("AC9: orchestrate --harness agy does not report the workspace settings:\n%s", report)
	}
	if b, _ := os.ReadFile(config); string(b) != "[ui]\npermission_mode = \"always-approve\"\n" {
		t.Fatalf("the user-level grok config was edited: %s", b)
	}
	if err := os.WriteFile(hook.GrokModeRecordPath(f.repo), []byte(`{"flag_wins":["grok 2.0.21"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := doctorOutput(t); strings.Contains(out, modeWarning) {
		t.Fatalf("AC5: the warning stays after the flag was recorded to win for the installed grok:\n%s", out)
	}
	if err := os.WriteFile(hook.OrchestratorPathFor(f.repo, f.rev, "agy"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hook.OrchestratorPathFor(f.repo, f.rev, "grok")); err != nil {
		t.Fatal(err)
	}
	out = doctorOutput(t)
	for _, want := range []string{"harness agy: configuration: orchestrator settings stale for " + short(f.rev), "harness grok: configuration: orchestrator settings missing for " + short(f.rev)} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC10: doctor lacks %q:\n%s", want, out)
		}
	}
}
