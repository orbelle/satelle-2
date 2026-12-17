package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

var orchestratorCommands = []string{"satelle status", "satelle show *", "satelle story list", "satelle story new *", "satelle sync",
	"satelle validate", "satelle park *", "satelle unpark *", "satelle service status", "satelle service restart",
	"satelle serve --drain", "hc run *", "hc read *", "hc wait *", "hc kill *", "hc rm *", "git switch -c *", "git checkout -b *",
	"git push -u origin *", "gh pr create *", "gh pr view *", "gh pr merge *"}

func writeHarness(t *testing.T, root string, p *policy.Policy, harness string) []byte {
	t.Helper()
	path, err := OrchestratorSettingsFor(root, p, harness)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, ".satelle", "runtime", "harness", p.Revision, harness+"-orchestrator.json"); path != want {
		t.Fatalf("%s orchestrator file %s, want %s", harness, path, want)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type agyFile struct {
	Permissions struct {
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	} `json:"permissions"`
}

func readAgy(t *testing.T, b []byte) agyFile {
	t.Helper()
	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 1 || doc["permissions"] == nil || len(doc["permissions"]) != 2 || doc["permissions"]["allow"] == nil || doc["permissions"]["deny"] == nil {
		t.Fatalf("AC1: the agy file holds more than permissions.allow and permissions.deny:\n%s", b)
	}
	var f agyFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func readGrok(t *testing.T, b []byte) GrokOrchestrator {
	t.Helper()
	var g GrokOrchestrator
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestAC1AgyOrchestratorFileHoldsOnlyPermissionsInAgysActionRuleSyntax(t *testing.T) {
	p := orchestratorPolicy(t, "")
	b := writeHarness(t, testutil.TempDir(t), p, "agy")
	f := readAgy(t, b)
	if !slices.Equal(f.Permissions.Deny, kernel.AgySyntax.NeverDeny()) {
		t.Fatalf("deny is not the never-list in agy syntax: %q", f.Permissions.Deny)
	}
	for _, want := range []string{"command(git push --force*)", "command(git push * main)", "command(gh pr merge --admin*)", "read_file(./.env)", "read_file(./.env.*)"} {
		if !slices.Contains(f.Permissions.Deny, want) {
			t.Fatalf("deny lacks %s: %q", want, f.Permissions.Deny)
		}
	}
	for _, cmd := range orchestratorCommands {
		if !slices.Contains(f.Permissions.Allow, "command("+cmd+")") {
			t.Fatalf("allow lacks command(%s): %q", cmd, f.Permissions.Allow)
		}
	}
	text := string(b)
	for _, banned := range []string{"unsandboxed", "hooks", "Bash(", "Read("} {
		if strings.Contains(text, banned) {
			t.Fatalf("the agy file holds %q:\n%s", banned, text)
		}
	}
}

func TestAC3GrokOrchestratorFileListsTheNeverListDenyTheAllowRulesAndTheRulesText(t *testing.T) {
	p := orchestratorPolicy(t, "")
	root := testutil.TempDir(t)
	g := readGrok(t, writeHarness(t, root, p, "grok"))
	if !slices.Equal(g.Deny, kernel.NeverDeny) {
		t.Fatalf("deny is not the kernel never-list's identical strings: %q", g.Deny)
	}
	for _, cmd := range orchestratorCommands {
		if !slices.Contains(g.Allow, "Bash("+cmd+")") {
			t.Fatalf("allow lacks Bash(%s): %q", cmd, g.Allow)
		}
	}
	ctx := OrchestratorSession{Harness: "grok", Revision: p.Revision}.Context()
	if !strings.HasPrefix(g.Rules, ctx) {
		t.Fatalf("the rules text does not open with the orchestrator context %q:\n%s", ctx, g.Rules)
	}
	for _, want := range append(slices.Clone(kernel.NeverProse), `Factory "press"`, "Control repository: the checkout at "+root, "Never start `satelle serve` in a terminal") {
		if !strings.Contains(g.Rules, want) {
			t.Fatalf("the rules text lacks %q:\n%s", want, g.Rules)
		}
	}
}

func TestAC6HarnessAllowEntriesFromSatelleTomlFollowTheGeneratedOnes(t *testing.T) {
	p := orchestratorPolicy(t, "[orchestrator.agy]\nallow = [\"command(make a)\", \"command(make b)\"]\n[orchestrator.grok]\nallow = [\"Bash(make c)\"]\n")
	root := testutil.TempDir(t)
	agy := readAgy(t, writeHarness(t, root, p, "agy")).Permissions.Allow
	grok := readGrok(t, writeHarness(t, root, p, "grok")).Allow
	base := orchestratorPolicy(t, "")
	if want := append(base.OrchestratorAllowRules("agy"), "command(make a)", "command(make b)"); !slices.Equal(agy, want) {
		t.Fatalf("agy allow %q, want %q", agy, want)
	}
	if want := append(base.OrchestratorAllowRules("grok"), "Bash(make c)"); !slices.Equal(grok, want) {
		t.Fatalf("grok allow %q, want %q", grok, want)
	}
	for _, bad := range []struct{ toml, loc string }{
		{"[orchestrator.agy]\nallow = [\"unsandboxed(*)\"]\n", "orchestrator.agy.allow[0]"},
		{"[orchestrator.grok]\nallow = [\"Bash(make c)\", \"Bash(git push --force origin x)\"]\n", "orchestrator.grok.allow[1]"},
	} {
		if _, err := OrchestratorSettingsFor(testutil.TempDir(t), orchestratorPolicy(t, bad.toml), "grok"); err == nil || !strings.Contains(err.Error(), bad.loc) {
			t.Fatalf("a refused entry is written: %v", err)
		}
	}
}

func TestAC7EachNeverListEntryIsARuleInEachOrchestratorFileOrLeftToThePreActionHook(t *testing.T) {
	p := orchestratorPolicy(t, "")
	root := testutil.TempDir(t)
	claude := readSettingsFile(t, func() string {
		path, err := OrchestratorSettings(root, p)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}())
	agy := readAgy(t, writeHarness(t, root, p, "agy"))
	grok := readGrok(t, writeHarness(t, root, p, "grok"))
	var agySide UnenforcedList
	b, err := os.ReadFile(filepath.Join(RuntimeHarnessDir(root, p.Revision), AgyUnenforcedFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &agySide); err != nil {
		t.Fatal(err)
	}
	left := func(list []kernel.NeverEntry, prose string) bool {
		return slices.ContainsFunc(list, func(e kernel.NeverEntry) bool { return e.Prose == prose && e.Gap != "" })
	}
	for _, e := range kernel.NeverEntries() {
		if !slices.Contains(claude.AutoMode.HardDeny, e.Prose) {
			t.Fatalf("claude: %q is not a hard_deny rule", e.Prose)
		}
		for _, r := range e.Rules {
			if !slices.Contains(claude.Permissions.Deny, r) || !slices.Contains(grok.Deny, r) || !slices.Contains(agy.Permissions.Deny, kernel.AgySyntax.Render(r)) {
				t.Fatalf("never-list rule %s is missing from a file's deny", r)
			}
		}
		complete := len(e.Rules) > 0 && e.Gap == ""
		if !complete && (!left(agySide.Unenforced, e.Prose) || !left(grok.Unenforced, e.Prose)) {
			t.Fatalf("%q is neither a rule nor left to the pre-action hook in the agy or grok file", e.Prose)
		}
		if complete && (left(agySide.Unenforced, e.Prose) || left(grok.Unenforced, e.Prose)) {
			t.Fatalf("%q is a whole rule yet listed as unenforced", e.Prose)
		}
	}
	for _, r := range agy.Permissions.Allow {
		if deny := kernel.AgySyntax.NeverMatch(r); deny != "" {
			t.Fatalf("agy allow %s matches never-list rule %s", r, deny)
		}
	}
	for _, r := range grok.Allow {
		if deny := kernel.ClaudeSyntax.NeverMatch(r); deny != "" {
			t.Fatalf("grok allow %s matches never-list rule %s", r, deny)
		}
	}
	for _, e := range claude.AutoMode.Allow[1:] {
		if deny := kernel.NeverListMatch(e); deny != "" {
			t.Fatalf("claude allow %q matches never-list rule %s", e, deny)
		}
	}
}

func TestAC10AgyAndGrokOrchestratorFilesAreCurrentStaleOrMissing(t *testing.T) {
	p := orchestratorPolicy(t, "")
	for _, harness := range []string{"agy", "grok"} {
		root := testutil.TempDir(t)
		if state, _ := OrchestratorStateFor(root, p, harness); state != SettingsMissing {
			t.Fatalf("%s with no file: %s", harness, state)
		}
		writeHarness(t, root, p, harness)
		if state, path := OrchestratorStateFor(root, p, harness); state != SettingsCurrent || path != OrchestratorPathFor(root, p.Revision, harness) {
			t.Fatalf("%s fresh file: %s %s", harness, state, path)
		}
		changed := orchestratorPolicy(t, "[orchestrator."+harness+"]\nallow = [\""+map[string]string{"agy": "command(make x)", "grok": "Bash(make x)"}[harness]+"\"]\n")
		if state, _ := OrchestratorStateFor(root, changed, harness); state != SettingsStale {
			t.Fatalf("%s against another policy: %s", harness, state)
		}
	}
	root := testutil.TempDir(t)
	writeHarness(t, root, p, "agy")
	if err := os.WriteFile(filepath.Join(RuntimeHarnessDir(root, p.Revision), AgyUnenforcedFile), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if state, _ := OrchestratorStateFor(root, p, "agy"); state != SettingsStale {
		t.Fatalf("agy with an edited unenforced list: %s", state)
	}
}

func TestAC5GrokUserModeThatMayOverrideAutoIsWarnedOfUntilTheFlagIsRecordedToWin(t *testing.T) {
	t.Setenv("GROK_HOME", "")
	root, home := testutil.TempDir(t), testutil.TempDir(t)
	config := filepath.Join(home, ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	for mode, warned := range map[string]bool{"always-approve": true, "bypassPermissions": true, "auto": false, "ask": false} {
		text := "[ui]\npermission_mode = \"" + mode + "\"\n"
		if err := os.WriteFile(config, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		got := GrokModeWarnings(root, home, "grok 2.0.21")
		if !warned {
			if len(got) != 0 {
				t.Fatalf("%s warned: %q", mode, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0], config) || !strings.Contains(got[0], "[ui] permission_mode = \""+mode+"\"") || !strings.Contains(got[0], "--permission-mode auto") || !strings.Contains(got[0], "grok 2.0.21") {
			t.Fatalf("%s: %q", mode, got)
		}
		if b, _ := os.ReadFile(config); string(b) != text {
			t.Fatalf("the user-level config was edited: %s", b)
		}
	}
	if err := os.MkdirAll(filepath.Dir(GrokModeRecordPath(root)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[ui]\npermission_mode = \"always-approve\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(GrokModeRecordPath(root), []byte(`{"flag_wins":["grok 2.0.21"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := GrokModeWarnings(root, home, "grok 2.0.21"); len(got) != 0 {
		t.Fatalf("warned after the flag was recorded to win: %q", got)
	}
	if got := GrokModeWarnings(root, home, "grok 2.0.22"); len(got) != 1 {
		t.Fatalf("a record for another version silences the warning: %q", got)
	}
}

func TestAC9ProjectAndWorkspaceSettingsThatWidenTheOrchestratorAreReportedByPathAndKey(t *testing.T) {
	root := testutil.TempDir(t)
	write := func(rel, text string) string {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if got := WideningSettings(root, "agy"); len(got) != 0 {
		t.Fatalf("a clean checkout widens agy: %v", got)
	}
	agy := write(".antigravity/settings.json", `{"permissions":{"allow":["command(rm)"],"deny":["command(x)"]},"toolPermission":"always","agentMode":"auto","hooks":{"a":{}}}`)
	var keys []string
	for _, w := range WideningSettings(root, "agy") {
		if w.Path != agy {
			t.Fatalf("widening at %s, want %s", w.Path, agy)
		}
		keys = append(keys, w.Key)
		if !strings.Contains(w.String(), agy) || !strings.Contains(w.String(), w.Key) {
			t.Fatalf("report %q names no path or key", w)
		}
	}
	if !slices.Equal(keys, []string{"permissions.allow", "toolPermission", "agentMode", "hooks"}) {
		t.Fatalf("agy keys %q", keys)
	}
	grok := write(".grok/config.toml", "[permission]\nallow = [\"Bash(rm *)\"]\ndeny = [\"Bash(x)\"]\n")
	if got := WideningSettings(root, "grok"); len(got) != 1 || got[0].Path != grok || got[0].Key != "[permission] allow" {
		t.Fatalf("grok widening %v", got)
	}
	write(".grok/config.toml", "[permission]\ndeny = [\"Bash(x)\"]\n")
	if got := WideningSettings(root, "grok"); len(got) != 0 {
		t.Fatalf("a deny-only project config widens grok: %v", got)
	}
}
