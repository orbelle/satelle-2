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

const releaseMembers = `name = "press"
[members.self]
origin = "git@example.com:o/press.git"
default_workflow = "delivery"
[members.self.commands]
test = "go test ./..."
integration = "sh {scripts}/integration.sh"
land = "sh {scripts}/land.sh {sha} {main} {remote}"
[members.engine]
origin = "git@example.com:o/engine.git"
default_workflow = "other"
[members.engine.commands]
land = "sh engine-land.sh"
`

const releaseGates = `[gates.integration]
kind = "check"
command = "integration"
[needs]
integration = ["shellcheck"]
`

const releaseFlow = `name = "release"
kind = "candidate"
prefix = "cnd"
version = 1
start = "approved"
[stations.approved]
action = "select"
select = { kind = "story", workflow = "delivery", station = "approved", min = 1, max = 5 }
next = "merge"
[stations.merge]
action = "merge"
extract = "code"
next = "integration"
[stations.integration]
gates = ["integration"]
action = "isolate"
extract = "code"
next = "release"
[stations.release]
action = "land"
command = "LAND"
next = "done"
[stations.done]
terminal = true
`

const releaseDelivery = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"
[stations.code]
role = "developer"
agent = "claude"
worktree = true
commands = ["test"]
next = "approved"
[stations.approved]
next = "done"
[stations.done]
terminal = true
`

func releasePolicy(t *testing.T, land, rev string) *policy.Policy {
	t.Helper()
	p, err := policy.LoadFiles(map[string][]byte{
		"satelle.toml":            []byte(releaseMembers),
		"agents.toml":             []byte(orchestratorAgents),
		"gates.toml":              []byte(releaseGates),
		"workflows/delivery.toml": []byte(releaseDelivery),
		"workflows/release.toml":  []byte(strings.Replace(releaseFlow, "LAND", land, 1)),
	}, rev)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type localSettings struct {
	AutoMode    AutoMode          `json:"autoMode"`
	Env         map[string]string `json:"env"`
	Model       string            `json:"model"`
	Permissions struct {
		DefaultMode string   `json:"defaultMode"`
		Deny        []string `json:"deny"`
	} `json:"permissions"`
}

func readLocal(t *testing.T, root string) localSettings {
	t.Helper()
	b, err := os.ReadFile(LocalSettingsPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var s localSettings
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func joinedControl(t *testing.T, token bool) string {
	t.Helper()
	root := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(root, ".satelle", "runtime", "credentials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".satelle", "hub.local.toml"), []byte("hub = \"https://hub.example\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if token {
		if err := os.WriteFile(OrchestratorTokenFile(root), []byte("bearer\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func allowText(entries []string) string { return strings.Join(entries, "\n") }

func TestAC1ASessionStartedInTheJoinedControlCheckoutRunsWithTheOrchestratorPrincipalAndToken(t *testing.T) {
	root := joinedControl(t, true)
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	hand := `{"model": "opus", "env": {"EDITOR": "vi", "SATELLE_ROLE": "stale"}, "permissions": {"deny": ["Read(./secret)"]}}`
	if err := os.WriteFile(LocalSettingsPath(root), []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	p := releasePolicy(t, "land", "0123456789abcdef0123")
	path, err := OrchestratorSettingsFor(root, p, "claude")
	if err != nil {
		t.Fatal(err)
	}
	s := readLocal(t, root)
	want := map[string]string{
		RoleEnv: OrchestratorRole, PrincipalEnv: OrchestratorPrincipal, OrchestratorRevisionEnv: p.Revision,
		SettingsEnv: path, TokenFileEnv: OrchestratorTokenFile(root), "SATELLE_ITEM": "", "SATELLE_EPOCH": "", "EDITOR": "vi",
	}
	for k, v := range want {
		if got, ok := s.Env[k]; !ok || got != v {
			t.Errorf("AC1: env %s = %q, want %q", k, got, v)
		}
	}
	if s.Permissions.DefaultMode != "auto" || s.Model != "opus" || !slices.Contains(s.Permissions.Deny, "Read(./secret)") {
		t.Fatalf("AC1: local settings lost the hand-written keys or the auto mode: %+v", s)
	}
	for _, rule := range kernel.NeverPermissionsDeny() {
		if !slices.Contains(s.Permissions.Deny, rule) {
			t.Fatalf("AC1: never-list rule %s missing from %v", rule, s.Permissions.Deny)
		}
	}
	if !slices.Equal(s.AutoMode.Allow, p.OrchestratorAllow()) || !slices.Equal(s.AutoMode.SoftDeny, p.OrchestratorSoftDeny()) {
		t.Fatalf("AC1: auto mode is not the orchestrator's: %+v", s.AutoMode)
	}
}

func TestAC1AJoinedCheckoutWithoutAnOrchestratorTokenNamesWhereThePersonSavesIt(t *testing.T) {
	root := joinedControl(t, false)
	p := releasePolicy(t, "land", "0123456789abcdef0123")
	if _, err := OrchestratorSettingsFor(root, p, "claude"); err != nil {
		t.Fatal(err)
	}
	s := readLocal(t, root)
	if _, ok := s.Env[TokenFileEnv]; ok || s.Env[PrincipalEnv] != OrchestratorPrincipal {
		t.Fatalf("AC1: env without a token: %v", s.Env)
	}
	if path, missing := OrchestratorTokenMissing(root); !missing || path != OrchestratorTokenFile(root) {
		t.Fatalf("AC1: missing token not reported: %s %v", path, missing)
	}
}

func TestAC2AHerdrSubAgentLoadsTheSameSettingsAsItsOrchestrator(t *testing.T) {
	root := joinedControl(t, true)
	p := releasePolicy(t, "land", "0123456789abcdef0123")
	path, err := OrchestratorSettingsFor(root, p, "claude")
	if err != nil {
		t.Fatal(err)
	}
	s := readLocal(t, root)
	runtime := readSettingsFile(t, path)
	if !slices.Equal(s.AutoMode.Allow, runtime.AutoMode.Allow) {
		t.Fatalf("AC2: the control checkout's settings and the orchestrator file differ:\n%v\n%v", s.AutoMode.Allow, runtime.AutoMode.Allow)
	}
	env := OrchestratorSessionEnv(root, p, "claude")
	for k, v := range env {
		if s.Env[k] != v {
			t.Fatalf("AC2: a sub-agent started in the control checkout gets %s=%q, its orchestrator %q", k, s.Env[k], v)
		}
	}
	if !strings.Contains(allowText(s.AutoMode.Allow), "`hc run *`") {
		t.Fatalf("AC2: the orchestrator may not start herdr sub-agents: %v", s.AutoMode.Allow)
	}
}

func TestAC3TheAllowListHoldsTheOrchestratorCommandsReleaseStepsHostsAndUpkeep(t *testing.T) {
	p := releasePolicy(t, "land", "0123456789abcdef0123")
	text := allowText(p.OrchestratorAllowProse())
	for _, want := range []string{
		"`satelle land *`", "`satelle resume *`", "`satelle return *`", "`satelle story confirm *`", "`satelle policy apply`", "`satelle update *`",
		"release workflow release", "`sh */integration.sh`", "`sh */land.sh * * *`",
		"`hc send */orchestrator *`", "`hc exec --on * satelle *`",
		"`claude update`", "`shellcheck --version`", "`hc update`",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("AC3: allow list lacks %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, "engine-land.sh") {
		t.Errorf("AC3: the release workflow names a member it does not serve:\n%s", text)
	}
	rules := p.OrchestratorAllowRules("grok")
	for _, want := range []string{"Bash(satelle land *)", "Bash(sh */land.sh * * *)", "Bash(hc send */orchestrator *)", "Bash(claude update)"} {
		if !slices.Contains(rules, want) {
			t.Errorf("AC3: grok rules lack %s: %v", want, rules)
		}
	}
	if d := p.OrchestratorDiagnostics(); len(d) > 0 {
		t.Fatalf("AC3: %v", d)
	}
}

func TestAC4APolicyApplyThatChangesTheReleaseWorkflowChangesTheNextSessionsAllowList(t *testing.T) {
	root := joinedControl(t, true)
	before := releasePolicy(t, "land", "0123456789abcdef0123")
	if _, err := OrchestratorSettingsFor(root, before, "claude"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(allowText(readLocal(t, root).AutoMode.Allow), "`sh */land.sh * * *`") {
		t.Fatal("AC4: the first policy's land step is missing")
	}
	after := releasePolicy(t, "integration", "fedcba9876543210fedc")
	if _, err := OrchestratorSettingsFor(root, after, "claude"); err != nil {
		t.Fatal(err)
	}
	s := readLocal(t, root)
	text := allowText(s.AutoMode.Allow)
	if strings.Contains(text, "land.sh") || !slices.Equal(s.AutoMode.Allow, after.OrchestratorAllow()) || s.Env[OrchestratorRevisionEnv] != after.Revision {
		t.Fatalf("AC4: the next session's allow list is not the new policy's:\n%s\n%v", text, s.Env)
	}
}

func TestAC5ACommandWhoseLeastRoleIsAPersonIsNotAllowedAndIsNamedForTheOwner(t *testing.T) {
	p := releasePolicy(t, "land", "0123456789abcdef0123")
	person := kernel.LeastRole(kernel.OwnerRole)
	if !slices.Contains(person, "story close") || !slices.Contains(person, "policy apply --cancel") {
		t.Fatalf("AC5: owner commands: %v", person)
	}
	var rules []string
	for _, h := range []string{"claude", "agy", "grok"} {
		rules = append(rules, p.OrchestratorAllowRules(h)...)
	}
	for _, cmd := range person {
		argv := strings.Fields("satelle " + cmd + " ARG")
		for _, e := range p.OrchestratorAllowProse() {
			for _, rule := range kernel.ProseCommands(e) {
				if kernel.DenyMatches("Bash("+rule+")", strings.Join(argv, " ")) {
					t.Errorf("AC5: allow rule %q admits %s", rule, cmd)
				}
			}
		}
		for _, rule := range rules {
			if strings.Contains(rule, "satelle "+cmd) {
				t.Errorf("AC5: harness rule %q names %s", rule, cmd)
			}
		}
	}
	deny := allowText(p.OrchestratorSoftDenyProse())
	for _, cmd := range person {
		if !strings.Contains(deny, "`satelle "+cmd+"`") {
			t.Errorf("AC5: soft deny does not name %s", cmd)
		}
	}
	if !strings.Contains(deny, "name the exact command for the owner to run") {
		t.Fatalf("AC5: the orchestrator is not told to name it for the owner:\n%s", deny)
	}
}
