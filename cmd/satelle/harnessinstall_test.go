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

func TestAC2InstallConfiguresOnlyTheRequiredHarnessesAndListsThoseNotBuiltYet(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent+grokAgent+rosters)
	f.cli("claude", fakeClaude)
	f.cli("agy", fakeAgy)
	f.cli("grok", fakeGrok)
	out, err := f.install()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, want := range []string{"Registered claude hooks", "harness agy: Satelle writes no settings for it", "harness grok: Satelle writes no settings for it"} {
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
				if _, err := os.Stat(filepath.Join(f.repo, ".satelle", "runtime", "harness", f.rev, "claude-settings.json")); err == nil {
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
	if !f.exists(".claude/settings.json") || !f.exists(hook.ManifestFile) {
		t.Fatalf("install did not write the repository files:\n%s", out)
	}
	entries, _ := os.ReadDir(f.bin)
	if len(entries) != 2 {
		t.Fatalf("install changed the CLIs on PATH: %v", entries)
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
	for _, want := range []string{"harnesses required: agy, claude, grok", "harness claude: cli claude: claude at " + filepath.Join(f.bin, "claude") + " (2.1.348 (Claude Code))",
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
	if out := doctor(); strings.Contains(out, "orchestrator settings") {
		t.Fatalf("doctor after install reports orchestrator settings:\n%s", out)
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
