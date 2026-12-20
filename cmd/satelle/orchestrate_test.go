package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const orchSatelle = "name = 'press'\n[members.self]\norigin = 'git@example.com:o/press.git'\n[members.engine]\norigin = 'git@example.com:o/engine.git'\n"

const (
	claudeAgent = "[agents.claude]\nharness = 'claude'\nfamily = 'anthropic'\nlaunch = ['claude', '-p', '{prompt}']\n"
	agyAgent    = "[agents.gemini]\nharness = 'agy'\nfamily = 'google'\nlaunch = ['agy', '-p', '{prompt}']\nread_only = true\n"
	grokAgent   = "[agents.grok]\nharness = 'grok'\nfamily = 'google'\nlaunch = ['grok', '-p', '{prompt}']\nread_only = true\n"
	rosters     = "[rosters]\ncode-review = ['grok', 'gemini']\n"
)

const fakeClaude = `#!/bin/sh
case "$1" in --version) echo "2.1.348 (Claude Code)"; exit 0;; esac
{ for a; do printf 'ARG %s\n' "$a"; done; echo "ROLE=$SATELLE_ROLE"; echo "REV=$SATELLE_ORCHESTRATOR_REVISION"; echo "ITEM=$SATELLE_ITEM"; echo "PWD=$(pwd)"; echo "SETTINGS=$SATELLE_SETTINGS"; } > "$FAKE_OUT"
`

const fakeAgy = `#!/bin/sh
case "$1" in --version) echo 1.5.32;; --help) echo "Usage of agy:";; esac
`

const fakeGrok = `#!/bin/sh
echo "grok 2.0.21"
`

type orchFactory struct {
	t                  *testing.T
	repo, runtime, rev string
	bin                string
}

func newOrchFactory(t *testing.T, agents string) *orchFactory {
	t.Helper()
	repo, runtime, rev := constitutionFactory(t, map[string]string{"satelle.toml": orchSatelle, "agents.toml": agents})
	f := &orchFactory{t: t, repo: repo, runtime: runtime, rev: rev, bin: testutil.TempDir(t)}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitPath, filepath.Join(f.bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", f.bin)
	t.Setenv("FAKE_OUT", filepath.Join(testutil.TempDir(t), "claude.out"))
	t.Setenv(hook.RoleEnv, "")
	t.Chdir(repo)
	return f
}

func (f *orchFactory) cli(name, script string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.bin, name), []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *orchFactory) reapply(agents, extraSatelle string) {
	f.t.Helper()
	for name, text := range map[string]string{"agents.toml": agents, "satelle.toml": orchSatelle + extraSatelle} {
		if err := os.WriteFile(filepath.Join(f.repo, ".satelle", name), []byte(text), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		f.t.Helper()
		cmd := gitCmd(f.repo, args...)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			f.t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("add", ".satelle/agents.toml", ".satelle/satelle.toml")
	git("commit", "-q", "-m", "policy change")
	f.rev = git("rev-parse", "HEAD")
	fac, err := factory.Open(f.runtime)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := fac.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(f.repo, f.rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, f.rev, nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *orchFactory) install(args ...string) (string, error) {
	f.t.Helper()
	var b bytes.Buffer
	err := harnessCommandTo(&b, "install", args)
	return b.String(), err
}

func (f *orchFactory) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(f.repo, filepath.FromSlash(rel)))
	return err == nil
}

func (f *orchFactory) orchestratorFile() string { return hook.OrchestratorPath(f.repo, f.rev) }

func TestAC2InstallConfiguresOnlyTheRequiredHarnessesAndListsThoseNotBuiltYet(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent+grokAgent+rosters)
	f.cli("claude", fakeClaude)
	f.cli("agy", fakeAgy)
	f.cli("grok", fakeGrok)
	out, err := f.install()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, want := range []string{"Registered claude hooks", "Orchestrator rules for agy: " + hook.OrchestratorPathFor(f.repo, f.rev, "agy"),
		"Orchestrator rules for grok: " + hook.OrchestratorPathFor(f.repo, f.rev, "grok")} {
		if !strings.Contains(out, want) {
			t.Fatalf("install output lacks %q:\n%s", want, out)
		}
	}
	for _, rel := range []string{".claude/settings.json", hook.ManifestFile} {
		if !f.exists(rel) {
			t.Fatalf("install did not write %s", rel)
		}
	}
	for _, rel := range []string{".pi", ".cursor", ".grok", ".gemini"} {
		if f.exists(rel) {
			t.Fatalf("install wrote %s for a harness it cannot or need not configure", rel)
		}
	}
	if strings.Contains(out, "pi") && strings.Contains(out, "harness pi") || strings.Contains(out, "harness cursor") {
		t.Fatalf("install speaks of a harness outside the set:\n%s", out)
	}
	out, err = f.install("--harness", "pi")
	if err == nil || !strings.Contains(err.Error(), "harness pi is not required by this factory (required: agy, claude, grok)") ||
		!strings.Contains(err.Error(), `declare an agent with harness = "pi" in agents.toml`) || !strings.Contains(err.Error(), `[orchestrator] harness = "pi"`) ||
		!strings.Contains(err.Error(), "process item") {
		t.Fatalf("install --harness pi: %v\n%s", err, out)
	}
	if _, err := f.install("--harness", "codex"); err == nil || !strings.Contains(err.Error(), "unknown harness") {
		t.Fatalf("install --harness codex: %v", err)
	}
}

func TestAC2InstallWritesNothingForClaudeWhenNoAgentUsesIt(t *testing.T) {
	f := newOrchFactory(t, agyAgent+grokAgent+rosters)
	f.cli("agy", fakeAgy)
	f.cli("grok", fakeGrok)
	out, err := f.install()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	harness := ".satelle/runtime/harness/" + f.rev + "/"
	if f.exists(".claude") || f.exists(hook.ManifestFile) || f.exists(harness+kernel.ClaudeOrchestratorFile) || f.exists(harness+"claude-settings.json") {
		t.Fatalf("install wrote claude configuration for a factory that does not use claude:\n%s", out)
	}
	if _, err := f.install("--harness", "claude"); err == nil || !strings.Contains(err.Error(), "harness claude is not required") {
		t.Fatalf("install --harness claude outside the set: %v", err)
	}
}

func TestAC3InstallAndApplyRemoveByManifestWhatAHarnessNoLongerRequiredWasGiven(t *testing.T) {
	for _, via := range []string{"install", "policy apply", "policy apply over a committed settings file"} {
		t.Run(via, func(t *testing.T) {
			f := newOrchFactory(t, claudeAgent+agyAgent)
			f.cli("claude", fakeClaude)
			f.cli("agy", fakeAgy)
			if out, err := f.install(); err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			settings := filepath.Join(f.repo, ".claude", "settings.json")
			cfg := map[string]any{}
			b, _ := os.ReadFile(settings)
			if err := json.Unmarshal(b, &cfg); err != nil {
				t.Fatal(err)
			}
			cfg["model"] = "opus"
			perms := cfg["permissions"].(map[string]any)
			allow, _ := perms["allow"].([]any)
			perms["allow"] = append(allow, "Bash(make hand)")
			b, _ = json.Marshal(cfg)
			if err := os.WriteFile(settings, b, 0o644); err != nil {
				t.Fatal(err)
			}
			committed := via == "policy apply over a committed settings file"
			if committed {
				if out, err := gitCmd(f.repo, "add", "-f", ".claude/settings.json").CombinedOutput(); err != nil {
					t.Fatalf("git add: %v\n%s", err, out)
				}
			}
			f.reapply(agyAgent, "")
			var out string
			switch {
			case via == "install":
				var err error
				if out, err = f.install(); err != nil {
					t.Fatalf("install: %v\n%s", err, out)
				}
			case committed:
				var w bytes.Buffer
				harnessApplied(f.repo, f.rev, false, &w)
				out = w.String()
				if strings.Contains(out, "are stale") || strings.Contains(out, "install --harness claude") {
					t.Fatalf("AC3: the apply reports an unrequired claude harness stale:\n%s", out)
				}
				if _, err := os.Stat(filepath.Join(hook.RuntimeHarnessDir(f.repo, f.rev), "claude-settings.json")); err == nil {
					t.Fatal("AC3: the apply wrote launch settings for an unrequired claude")
				}
			default:
				var w bytes.Buffer
				regenerateHarness(f.repo, &w)
				out = w.String()
			}
			if !strings.Contains(out, "harness claude is no longer required (required: agy): removed Satelle's claude configuration, only the entries "+hook.ManifestFile+" lists") ||
				!strings.Contains(out, "hand-written entries kept") {
				t.Fatalf("%s output:\n%s", via, out)
			}
			if f.exists(hook.ManifestFile) {
				t.Fatal("the manifest is left")
			}
			got := map[string]any{}
			b, _ = os.ReadFile(settings)
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if got["model"] != "opus" || !slices.Equal(strsOf(got["permissions"].(map[string]any)["allow"]), []string{"Bash(make hand)"}) || got["hooks"] != nil {
				t.Fatalf("settings after removal: %v", got)
			}
		})
	}
}

func strsOf(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestAC4InstallWritesTheOrchestratorFileAndPrintsTheCommandThatStartsIt(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.cli("claude", fakeClaude)
	out, err := f.install()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !f.exists(strings.TrimPrefix(f.orchestratorFile(), f.repo+"/")) {
		t.Fatalf("no %s", f.orchestratorFile())
	}
	if !strings.Contains(out, "satelle orchestrate") || !strings.Contains(out, "claude --settings "+f.orchestratorFile()+" --permission-mode auto") {
		t.Fatalf("install does not print the command that starts the orchestrator:\n%s", out)
	}
	f.reapply(claudeAgent, "[orchestrator]\nallow = ['Run `make report`.']\n")
	var w bytes.Buffer
	regenerateHarness(f.repo, &w)
	if !strings.Contains(w.String(), "wrote the orchestrator settings "+f.orchestratorFile()) {
		t.Fatalf("policy apply does not regenerate the orchestrator settings:\n%s", w.String())
	}
	if state, _ := hook.OrchestratorState(f.repo, f.policy()); state != hook.SettingsCurrent {
		t.Fatalf("after apply the orchestrator file is %s", state)
	}
}

func (f *orchFactory) policy() *policy.Policy {
	f.t.Helper()
	p, err := policy.Load(f.repo, f.rev)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func TestAC7InstallReportsAMissingOrWrongCLIWithItsInstallRouteAndStillWritesTheFiles(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent)
	f.cli("agy", "#!/bin/sh\necho 'cursor 1.0'\n")
	out, err := f.install()
	if err != nil {
		t.Fatalf("install must exit 0 with a missing CLI: %v\n%s", err, out)
	}
	claude, _ := kernel.LookupHarness("claude")
	agy, _ := kernel.LookupHarness("agy")
	for _, want := range []string{"cli claude: claude not found on PATH; install claude: " + claude.Install, "which is not agy", "install agy: " + agy.Install, "Satelle installs no CLI"} {
		if !strings.Contains(out, want) {
			t.Fatalf("install output lacks %q:\n%s", want, out)
		}
	}
	if !f.exists(".claude/settings.json") || !f.exists(hook.ManifestFile) || !f.exists(strings.TrimPrefix(f.orchestratorFile(), f.repo+"/")) {
		t.Fatalf("install did not write the repository files:\n%s", out)
	}
	entries, _ := os.ReadDir(f.bin)
	if len(entries) != 2 {
		t.Fatalf("install changed the CLIs on PATH: %v", entries)
	}
}

func TestAC8OrchestrateRunsClaudeWithTheOrchestratorSettingsInTheControlCheckout(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.cli("claude", fakeClaude)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	t.Setenv("SATELLE_ITEM", "sto_00000001")
	cmd, err := orchestrator(f.repo, []string{"--", "--resume", "abc"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("orchestrator: %v %s", err, out)
	}
	b, err := os.ReadFile(os.Getenv("FAKE_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"ARG --settings", "ARG " + f.orchestratorFile(), "ARG --permission-mode", "ARG auto", "ARG --resume", "ARG abc",
		"ROLE=orchestrator", "REV=" + f.rev, "ITEM=", "PWD=" + f.repo, "SETTINGS=" + f.orchestratorFile()}, "\n") + "\n"
	if string(b) != want {
		t.Fatalf("claude saw:\n%s\nwant:\n%s", b, want)
	}
	for _, args := range [][]string{{"--harness", "claude"}, nil} {
		if _, err := orchestrator(filepath.Join(f.repo, ".satelle"), args, io.Discard); err != nil {
			t.Fatalf("orchestrator %v: %v", args, err)
		}
	}
}

func TestAC8OrchestrateRefusesWithoutAHarnessWhenClaudeIsNotRequired(t *testing.T) {
	f := newOrchFactory(t, agyAgent+grokAgent+rosters)
	if _, err := orchestrator(f.repo, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "claude is not required") || !strings.Contains(err.Error(), "(agy, grok)") {
		t.Fatalf("orchestrate with claude not required: %v", err)
	}
	f.reapply(agyAgent+grokAgent+rosters, "[orchestrator]\nharness = 'grok'\n")
	if _, err := orchestrator(f.repo, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "cli grok: grok not found on PATH") {
		t.Fatalf("orchestrate defaults to [orchestrator] harness: %v", err)
	}
}

func TestAC9OrchestrateRefusesBeforeLaunchingAnything(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent)
	f.cli("claude", fakeClaude)
	f.cli("agy", fakeAgy)
	refused := func(args []string, want ...string) {
		t.Helper()
		cmd, err := orchestrator(f.repo, args, io.Discard)
		if err == nil || cmd != nil {
			t.Fatalf("orchestrate %v was not refused", args)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Fatalf("orchestrate %v: %v; want %q", args, err, w)
			}
		}
		if _, statErr := os.Stat(os.Getenv("FAKE_OUT")); statErr == nil {
			t.Fatalf("orchestrate %v launched claude", args)
		}
	}
	refused(nil, "orchestrator settings", "missing", "run satelle install")
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	refused([]string{"--harness", "pi"}, "harness pi is not required", "(required: agy, claude)")
	if err := os.WriteFile(f.orchestratorFile(), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused(nil, "stale", "run satelle install")
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
		t.Fatal(err)
	}
	claude, _ := kernel.LookupHarness("claude")
	refused(nil, "claude not found on PATH", claude.Install)
	f.cli("claude", "#!/bin/sh\necho 'grok 2.0.21'\n")
	refused(nil, "which is not claude", claude.Install)
	blank := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(blank, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := orchestrator(blank, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "no policy is applied") || !strings.Contains(err.Error(), "run satelle install") {
		t.Fatalf("orchestrate without an applied policy: %v", err)
	}
}

func TestAC10OrchestrateMarksTheSessionForTheHook(t *testing.T) {
	t.Setenv(hook.RoleEnv, "")
	if orchestratorSession().Active() {
		t.Fatal("a session without SATELLE_ROLE is the orchestrator")
	}
	t.Setenv(hook.RoleEnv, hook.OrchestratorRole)
	t.Setenv(hook.OrchestratorRevisionEnv, "abc123")
	if s := orchestratorSession(); s.Harness != "claude" || s.Revision != "abc123" {
		t.Fatalf("orchestrator session: %+v", s)
	}
}

func TestAC12DoctorReportsEachRequiredHarnessAndLeftoverConfiguration(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent+grokAgent+rosters)
	f.cli("claude", fakeClaude)
	f.cli("agy", fakeAgy)
	doctor := func() string {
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
		if doctorErr != nil && !strings.Contains(doctorErr.Error(), "conflicting Claude permissions") {
			t.Fatalf("doctor: %v\n%s", doctorErr, out)
		}
		return out
	}
	out := doctor()
	for _, want := range []string{"harnesses required: agy, claude, grok", "harness claude: configuration: orchestrator settings missing", "run satelle install",
		"harness agy: configuration: orchestrator settings missing for " + short(f.rev), "harness claude: cli claude: claude at " + filepath.Join(f.bin, "claude") + " (2.1.348 (Claude Code))",
		"harness agy: cli agy: agy at", "harness grok: cli grok: grok not found on PATH; install grok:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}
	for _, outside := range []string{"pi", "cursor"} {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), outside+":") || strings.Contains(line, "harness "+outside) {
				t.Fatalf("doctor reports %s, a harness outside the set:\n%s", outside, out)
			}
		}
	}
	if !strings.Contains(out, "claude installed=") || !strings.Contains(out, "session-start context") || !strings.Contains(out, "  grok: no session-start hook in this build") {
		t.Fatalf("doctor does not report session-start context for the required harnesses:\n%s", out)
	}
	if o, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, o)
	}
	if out := doctor(); !strings.Contains(out, "harness claude: configuration: orchestrator settings current for "+short(f.rev)) {
		t.Fatalf("doctor after install:\n%s", out)
	}
	f.reapply(agyAgent+grokAgent+rosters, "")
	out = doctor()
	if !strings.Contains(out, "harness claude: not required, but Satelle's configuration for it remains ("+hook.ManifestFile+"); satelle install removes it") {
		t.Fatalf("doctor does not report the leftover claude configuration:\n%s", out)
	}
	if strings.Count(out, "harness claude") != 1 || strings.Contains(out, "  claude:") || strings.Contains(out, "claude installed=") {
		t.Fatalf("doctor says more than the leftover about a harness outside the set:\n%s", out)
	}
}

const fakeClaudeCredentials = `#!/bin/sh
case "$1" in --version) echo "2.1.348 (Claude Code)"; exit 0;; esac
{ echo "TOKEN=${FLY_API_TOKEN-unset}"; echo "CONFIG=$FLY_CONFIG_DIR"; [ -d "$FLY_CONFIG_DIR" ] && echo DIR; for e in "$FLY_CONFIG_DIR"/* "$FLY_CONFIG_DIR"/.[!.]*; do [ -e "$e" ] && echo "ENTRY=$e"; done; } > "$FAKE_OUT"
exit 0
`

func TestAC5OrchestrateStartsTheOrchestratorWithoutTheDeclaredCredentialsAndAnEmptyConfigDirectory(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.reapply(claudeAgent, "[[members.engine.owns]]\nprogram = 'flyctl'\nenv = ['FLY_API_TOKEN']\nconfig = ['FLY_CONFIG_DIR']\n")
	f.cli("claude", fakeClaudeCredentials)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	t.Setenv("FLY_API_TOKEN", "secret")
	t.Setenv("FLY_CONFIG_DIR", filepath.Join(testutil.TempDir(t), "fly"))
	cmd, err := orchestrator(f.repo, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("orchestrator: %v %s", err, out)
	}
	b, err := os.ReadFile(os.Getenv("FAKE_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(b))
	if len(lines) != 3 || lines[0] != "TOKEN=unset" || !strings.HasPrefix(lines[1], "CONFIG="+filepath.Join(f.runtime, "orchestrator")+"/") || lines[2] != "DIR" {
		t.Fatalf("AC5: the orchestrator saw:\n%s", b)
	}
}
