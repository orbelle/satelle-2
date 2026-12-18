//go:build !windows

package agentcheck

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// fakeCLI writes an executable shell script: it prints version for
// --version and help for --help; any other call (a model call) leaves a
// marker beside it.
func fakeCLI(t *testing.T, dir, name, version, help string) {
	t.Helper()
	script := "#!/bin/sh\ncase \"$1\" in\n--version) printf '%s\\n' '" + version + "'; exit 0;;\n--help) printf '%s\\n' '" + help + "'; exit 0;;\nesac\n: > \"" + filepath.Join(dir, "called-"+name) + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func line(out, agent string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "agent "+agent+" ") {
			return l
		}
	}
	return ""
}

// AC1, AC2, AC3, AC7 (non-live): one line per agent with harness, role,
// uses, program, resolved path or "not found", --version's first line and
// pass or fail; identity, missing programs and unregistered harnesses; the
// expanded argv; no model is called.
func TestCheckWithFakeCLIs(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "Usage: claude [options]")
	fakeCLI(t, bin, "agy", "1.5.32", "Usage of agy:")
	fakeCLI(t, bin, "grok", "grok 2.0.21 (x) [unified]", "Grok Build TUI")
	fakeCLI(t, bin, "cursor-agent", "grok 2.0.21", "Grok Build TUI")
	fakeCLI(t, bin, "mystery", "mystery 0.1", "mystery help")
	settings := filepath.Join(testutil.TempDir(t), "claude-settings.json")
	if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := factoryProcess()
	p.Agents["cursor"] = kernel.Agent{Harness: "cursor", Family: "x", Launch: []string{"cursor-agent", "-p", "{prompt}"}}
	p.Agents["mystery"] = kernel.Agent{Harness: "mystery", Family: "y", Launch: []string{"mystery", "{prompt}"}}
	p.Agents["piagent"] = kernel.Agent{Harness: "pi", Family: "z", Launch: []string{"pi", "-p", "{prompt}"}}
	p.Rosters["screener"] = []string{"cursor", "mystery", "piagent"}

	var w bytes.Buffer
	reports, err := Check(context.Background(), &w, Options{Process: p, Revision: "rev1", Settings: settings})
	out := w.String()
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("AC7: cursor and piagent are used and fail: %v\n%s", err, out)
	}
	if len(reports) != len(p.Agents) {
		t.Fatalf("AC1: %d reports for %d agents", len(reports), len(p.Agents))
	}
	claude := line(out, "claude")
	for _, want := range []string{"harness=claude", "role=performer", "uses=delivery/code", "program=claude",
		"path=" + filepath.Join(bin, "claude"), `version="2.1.348 (Claude Code)"`} {
		if !strings.Contains(claude, want) {
			t.Errorf("AC1: claude line lacks %q: %s", want, claude)
		}
	}
	if !strings.HasSuffix(claude, " pass") || !strings.HasSuffix(line(out, "gemini"), " pass") || !strings.HasSuffix(line(out, "grok"), " pass") {
		t.Errorf("AC1: claude, gemini (agy by --help) and grok pass:\n%s", out)
	}
	if !strings.Contains(line(out, "gemini"), "role=reviewer uses=roster:code-review") {
		t.Errorf("AC1: gemini: %s", line(out, "gemini"))
	}
	if !strings.Contains(line(out, "spare"), "uses=unused") || !strings.Contains(line(out, "spare"), "path=not found") {
		t.Errorf("AC1/AC7: spare: %s", line(out, "spare"))
	}
	// AC2: a program that resolves but is another CLI.
	if !strings.HasSuffix(line(out, "cursor"), " fail") ||
		!strings.Contains(out, "found cursor-agent at "+filepath.Join(bin, "cursor-agent")+", which is not cursor") ||
		!strings.Contains(out, "install cursor: curl https://cursor.com/install") {
		t.Errorf("AC2: cursor-agent printing grok:\n%s", out)
	}
	// AC2: not found, with the install route and the process-item alternative.
	if !strings.HasSuffix(line(out, "piagent"), " fail") ||
		!strings.Contains(out, "pi not found on PATH; install pi: npm install -g @mariozechner/pi-coding-agent, or otherwise change agents.piagent in agents.toml through a process item") {
		t.Errorf("AC2: pi not found:\n%s", out)
	}
	// AC2: an unregistered harness is reported, not failed.
	if m := line(out, "mystery"); !strings.HasSuffix(m, " pass") || !strings.Contains(m, `version="mystery 0.1"`) ||
		!strings.Contains(out, `note: harness not registered: identity unverified ("mystery")`) {
		t.Errorf("AC2: unregistered harness:\n%s", out)
	}
	// AC3: the expanded argv, with the applied revision's settings file.
	if !strings.Contains(out, `performer argv: ["claude" "-p" "Reply with exactly this line and nothing else: SATELLE-PROBE NONCE" "--model" "opus" "--settings" "`+settings+`" "--permission-mode" "auto"]`) {
		t.Errorf("AC3: claude argv:\n%s", out)
	}
	// AC1: no model was called, nothing installed.
	if called, _ := filepath.Glob(filepath.Join(bin, "called-*")); len(called) > 0 {
		t.Errorf("AC1: a CLI was called beyond --version/--help: %v", called)
	}
	if !strings.Contains(out, "summary: 4 pass, 2 fail, 0 unavailable, 1 unused") ||
		!strings.Contains(out, "fail: cursor (other agents still serve roster:screener)") {
		t.Errorf("AC7: summary:\n%s", out)
	}
}

// AC3: a placeholder the role's launcher does not expand, and a {settings}
// file missing for the applied revision, fail and name the repair.
func TestCheckTemplateProblems(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "")
	fakeCLI(t, bin, "grok", "grok 2.0.21", "")
	p := factoryProcess()
	delete(p.Agents, "gemini")
	delete(p.Agents, "spare")
	p.Rosters["code-review"] = []string{"grok"}
	p.Agents["claude"] = kernel.Agent{Harness: "claude", Launch: []string{"claude", "-p", "{prompt}", "--settings", "{settings}", "--x", "{nonsense}"}}
	p.Agents["grok"] = kernel.Agent{Harness: "grok", Family: "google", Launch: []string{"grok", "-p", "{prompt}", "--cwd", "{dir}", "--settings", "{settings}"}}
	missing := filepath.Join(testutil.TempDir(t), "rev9", "claude-settings.json")
	var w bytes.Buffer
	_, err := Check(context.Background(), &w, Options{Process: p, Revision: "rev9", Settings: missing})
	out := w.String()
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("AC3: want a failure: %v\n%s", err, out)
	}
	for _, want := range []string{
		"{settings} names " + missing + ", which does not exist for the applied revision rev9; run satelle install --harness claude",
		"placeholder {nonsense} is left unexpanded in the performer launch",
		"placeholder {dir} is left unexpanded in the reviewer launch",
		"{settings} expands to nothing for a grok reviewer",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: missing %q in\n%s", want, out)
		}
	}
	if !strings.HasSuffix(line(out, "claude"), " fail") || !strings.HasSuffix(line(out, "grok"), " fail") {
		t.Errorf("AC3: lines must fail:\n%s", out)
	}
}

// AC3: a Claude reviewer is expanded as the judge runner runs it, with
// Satelle's review settings and setting sources.
func TestCheckClaudeReviewerExpansion(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{"judge": {Harness: "claude", Launch: []string{"claude", "-p", "{prompt}"}}}
	p.Rosters = map[string][]string{"review": {"judge"}}
	var w bytes.Buffer
	if _, err := Check(context.Background(), &w, Options{Process: p, ReviewSettings: `{"hooks":{}}`}); err != nil {
		t.Fatalf("%v\n%s", err, w.String())
	}
	if !strings.Contains(w.String(), `reviewer argv: ["claude" "--setting-sources" "user" "--settings" "{\"hooks\":{}}" "-p" "Reply with exactly`) {
		t.Errorf("AC3: claude reviewer argv:\n%s", w.String())
	}
}

// AC3: a Claude reviewer's {settings} embeds station commands verbatim, so
// text shaped like a placeholder ({title}, {id}) in that value is not a
// placeholder left unexpanded: only the template is checked. A placeholder
// in a reviewer's program is (the judge runner expands arguments only).
func TestCheckReviewSettingsValueIsNotATemplate(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{"judge": {Harness: "claude", Launch: []string{"claude", "-p", "{prompt}", "--session-id", "{session}"}}}
	p.Rosters = map[string][]string{"review": {"judge"}}
	settings := `{"permissions":{"allow":["Bash(satelle commit -m {title} --item {id})"]}}`
	var w bytes.Buffer
	if _, err := Check(context.Background(), &w, Options{Process: p, ReviewSettings: settings}); err != nil {
		t.Fatalf("AC3/AC7: a placeholder-shaped settings value failed the reviewer: %v\n%s", err, w.String())
	}
	if strings.Contains(w.String(), "left unexpanded") || !strings.HasSuffix(line(w.String(), "judge"), " pass") {
		t.Errorf("AC3: false unexpanded placeholder:\n%s", w.String())
	}
	if !strings.Contains(w.String(), `"--session-id" "probe-NONCE"`) {
		t.Errorf("AC3: {session} not expanded:\n%s", w.String())
	}
	if got := unexpanded([]string{"{dir}/claude", "-p", "{prompt}"}, true); len(got) != 1 || got[0] != "{dir}" {
		t.Errorf("AC3: a reviewer program's placeholder: %v", got)
	}
}

// AC3, AC7: an agent used nowhere still has its launch expanded, printed
// and checked (as a performer, as validate reads it); its failure is
// reported on its line but does not change the exit code.
func TestCheckUnusedAgentTemplate(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{"idle": {Harness: "claude", Launch: []string{"claude", "-p", "{prompt}", "--settings", "{settings}", "--x", "{nonsense}"}}}
	missing := filepath.Join(testutil.TempDir(t), "rev3", "claude-settings.json")
	var w bytes.Buffer
	if _, err := Check(context.Background(), &w, Options{Process: p, Revision: "rev3", Settings: missing}); err != nil {
		t.Fatalf("AC7: an unused agent changed the exit: %v\n%s", err, w.String())
	}
	out := w.String()
	for _, want := range []string{
		"role=none uses=unused",
		`performer argv: ["claude" "-p" "Reply with exactly this line and nothing else: SATELLE-PROBE NONCE" "--settings" "` + missing + `" "--x" "{nonsense}" "--permission-mode" "auto"]`,
		"placeholder {nonsense} is left unexpanded in the performer launch",
		"{settings} names " + missing + ", which does not exist for the applied revision rev3; run satelle install --harness claude",
		"summary: 0 pass, 0 fail, 0 unavailable, 1 unused",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: missing %q in\n%s", want, out)
		}
	}
	if !strings.HasSuffix(line(out, "idle"), " fail") {
		t.Errorf("AC3: the unused agent's line must fail:\n%s", out)
	}
}

// scriptedLive answers every live launch with the performer's or the
// reviewer's outcome, built from the probe.
type scriptedLive struct {
	performer, reviewer func(Probe) Outcome
}

func (s scriptedLive) Performer(_ context.Context, p Probe) Outcome { return s.performer(p) }
func (s scriptedLive) Reviewer(_ context.Context, p Probe) Outcome  { return s.reviewer(p) }

// AC5: a performer whose harness has no hook in this build (grok) has its
// binding reported "unverified: no hook for grok", and the nonce alone
// decides: the probe's line passes, any other answer fails.
func TestLivePerformerWithoutHook(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "grok", "grok 2.0.21 (x) [unified]", "Grok Build TUI")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{"grok": {Harness: "grok", Family: "x", Launch: []string{"grok", "-p", "{prompt}"}}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code": {Agent: "grok", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}
	run := func(answer func(Probe) string) (string, error) {
		var w bytes.Buffer
		live := scriptedLive{performer: func(pr Probe) Outcome { return Outcome{Output: []byte(answer(pr) + "\n")} }}
		_, err := Check(context.Background(), &w, Options{Process: p, Live: live})
		return w.String(), err
	}
	out, err := run(func(pr Probe) string { return ProbeLine(pr.Nonce) })
	if err != nil || !strings.Contains(out, "live performer: pass: unverified: no hook for grok") || !strings.HasSuffix(line(out, "grok"), " pass") {
		t.Errorf("AC5: the nonce answered: %v\n%s", err, out)
	}
	out, err = run(func(Probe) string { return "SATELLE-PROBE someoneelse" })
	if !errors.Is(err, ErrFailed) || !strings.Contains(out, "live performer: fail: wrong answer; fix: sign in with") {
		t.Errorf("AC5: the nonce alone decides: %v\n%s", err, out)
	}
	if called, _ := filepath.Glob(filepath.Join(bin, "called-*")); len(called) > 0 {
		t.Errorf("the scripted live launch must not run the CLI: %v", called)
	}
}

// AC1 (story sto_3074b2b2): satelle doctor --agents --live runs each used
// agent's declared probe as the driver runs it: exit 0 passes, an
// unavailable answer is unavailable, any other end fails.
func TestLiveRunsTheDeclaredProbe(t *testing.T) {
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "grok", "grok 2.0.21 (x) [unified]", "Grok Build TUI")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{"grok": {Harness: "grok", Family: "x", Launch: []string{"grok", "-p", "{prompt}"},
		Probe: []string{"grok", "-p", "Answer ok."}, Unavailable: kernel.Unavailability{Output: []string{"(?i)session expired"}}}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code": {Agent: "grok", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}
	live := scriptedLive{performer: func(pr Probe) Outcome { return Outcome{Output: []byte(ProbeLine(pr.Nonce) + "\n")} }}
	run := func(o Outcome) (string, error) {
		var w bytes.Buffer
		var ran []string
		_, err := Check(context.Background(), &w, Options{Process: p, Live: live,
			RunProbe: func(_ context.Context, argv []string, _ time.Duration) Outcome { ran = argv; return o }})
		if strings.Join(ran, " ") != "grok -p Answer ok." {
			t.Errorf("the probe run: %q", ran)
		}
		return w.String(), err
	}
	if out, err := run(Outcome{Output: []byte("ok\n")}); err != nil || !strings.Contains(out, `live probe: pass: probe "grok -p Answer ok." exited 0`) {
		t.Errorf("a passing probe: %v\n%s", err, out)
	}
	if out, _ := run(Outcome{Output: []byte("Your session expired\n"), Exit: 1}); !strings.Contains(out, "live probe: unavailable") {
		t.Errorf("an unavailable probe:\n%s", out)
	}
	if out, err := run(Outcome{Output: []byte("boom\n"), Exit: 2}); !errors.Is(err, ErrFailed) || !strings.Contains(out, `live probe: fail: probe "grok -p Answer ok." exited 2`) {
		t.Errorf("a failing probe: %v\n%s", err, out)
	}
}
