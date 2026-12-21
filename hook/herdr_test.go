package hook

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

type herdrFactory struct {
	t          *testing.T
	hub        *factory.Factory
	root       string
	project    string
	rev        string
	now        time.Time
	orchToken  string
	tokenPath  string
	envFiles   map[string]string
	extraFiles map[string]string
}

func newHerdrFactory(t *testing.T) *herdrFactory {
	t.Helper()
	t.Setenv(TokenFileEnv, "")
	r := newRepo(t)
	f, err := factory.Open(filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "orchestrator", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "drv", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	slots := 3
	for _, host := range []string{"omarchy-home", "omarchy-agents"} {
		if err := f.ReportDriver("drv", factory.DriverClaim{Host: host, MaxParallel: &slots}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	bobToken, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	orchToken, err := hub.AddToken(f, "bob", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	root := testutil.TempDir(t)
	gitRun(t, root, "init", "-q", "-b", "main")
	write(t, filepath.Join(root, ".gitignore"), ".satelle/runtime/\n.satelle/hub.local.toml\n")
	x := &herdrFactory{t: t, hub: f, root: root, project: filepath.Join(root, ".satelle"), now: r.now, orchToken: orchToken, envFiles: map[string]string{}}
	x.commitPolicy(nil)
	runtime := filepath.Join(x.project, "runtime")
	if err := replica.Join(t.Context(), runtime, srv.URL, bobToken); err != nil {
		t.Fatal(err)
	}
	x.tokenPath = OrchestratorTokenPath(runtime, "orchestrator")
	if err := os.MkdirAll(filepath.Dir(x.tokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.tokenPath, []byte(orchToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *herdrFactory) commitPolicy(change func(files map[string][]byte)) {
	x.t.Helper()
	files, err := policy.PackFiles("release-train")
	if err != nil {
		x.t.Fatal(err)
	}
	if change != nil {
		change(files)
	}
	for name, body := range files {
		write(x.t, filepath.Join(x.project, name), string(body))
	}
	gitRun(x.t, x.root, "add", "-f", ".gitignore", ".satelle")
	gitRun(x.t, x.root, "commit", "-q", "--allow-empty", "-m", "policy")
	x.rev = gitRun(x.t, x.root, "rev-parse", "HEAD")
	if _, err := policy.Load(x.root, x.rev); err != nil {
		x.t.Fatalf("the fixture policy does not load: %v", err)
	}
}

func (x *herdrFactory) env(terminal string, inherited map[string]string) Env {
	envFile := filepath.Join(testutil.TempDir(x.t), "claude-env")
	x.envFiles[terminal] = envFile
	vars := map[string]string{HerdrTerminalEnv: terminal, ClaudeEnvFileEnv: envFile}
	for k, v := range inherited {
		vars[k] = v
	}
	return Env{Root: x.root, Project: x.project, Control: x.root, Host: "omarchy-home",
		Applied: func() (string, error) { return x.rev, nil }, Now: func() time.Time { return x.now },
		Principal: vars[PrincipalEnv], Getenv: func(k string) string { return vars[k] }}
}

func (x *herdrFactory) handle(env Env, event, session string, extra map[string]any) []byte {
	x.t.Helper()
	m := map[string]any{"session_id": session, "cwd": x.root, "hook_event_name": event}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	out, err := Handle(env, event, b)
	if err != nil {
		x.t.Fatalf("%s: %v", event, err)
	}
	return out
}

func (x *herdrFactory) start(env Env, session string) string {
	x.t.Helper()
	return context(x.t, x.handle(env, "SessionStart", session, map[string]any{"source": "startup"}), "SessionStart")
}

func (x *herdrFactory) exports(terminal string) map[string]string {
	x.t.Helper()
	b, err := os.ReadFile(x.envFiles[terminal])
	if err != nil {
		x.t.Fatalf("terminal %s: no exports: %v", terminal, err)
	}
	out := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		k, v, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
		if !ok {
			x.t.Fatalf("not an export: %q", l)
		}
		out[k] = strings.Trim(v, "'")
	}
	return out
}

func (x *herdrFactory) decision(env Env, session, command string) string {
	x.t.Helper()
	out := x.handle(env, "PreToolUse", session, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
	if len(out) == 0 {
		return ""
	}
	var v struct {
		HookSpecificOutput struct{ PermissionDecision string }
	}
	if err := json.Unmarshal(out, &v); err != nil {
		x.t.Fatalf("PreToolUse output %s: %v", out, err)
	}
	return v.HookSpecificOutput.PermissionDecision
}

func replaced(t *testing.T, body []byte, old, new string) []byte {
	t.Helper()
	if !strings.Contains(string(body), old) {
		t.Fatalf("the fixture policy holds no %q:\n%s", old, body)
	}
	return []byte(strings.Replace(string(body), old, new, 1))
}

func allowedLine(t *testing.T, ctx string) []string {
	t.Helper()
	for _, l := range strings.Split(ctx, "\n") {
		if rest, ok := strings.CutPrefix(l, "Allowed without asking: "); ok {
			return strings.Split(strings.TrimSuffix(rest, "."), ", ")
		}
	}
	t.Fatalf("the brief names no allow list:\n%s", ctx)
	return nil
}

func TestAC1AnOrchestratorLaunchedInHerdrStartsWithTheOrchestratorPrincipalAndToken(t *testing.T) {
	x := newHerdrFactory(t)
	ctx := x.start(x.env("t1vm", nil), "orch-1")
	for _, want := range []string{"started in herdr terminal t1vm", "no satelle orchestrate", "agent principal orchestrator", x.tokenPath,
		"Outside a lease this session acts as agent principal orchestrator"} {
		if !strings.Contains(ctx, want) {
			t.Fatalf("AC1: the brief lacks %q:\n%s", want, ctx)
		}
	}
	got := x.exports("t1vm")
	want := map[string]string{RoleEnv: OrchestratorRole, PrincipalEnv: "orchestrator", OrchestratorRevisionEnv: x.rev, TokenFileEnv: x.tokenPath}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("AC1: export %s = %q, want %q (%v)", k, got[k], v, got)
		}
	}
	t.Setenv(TokenFileEnv, got[TokenFileEnv])
	store, err := replica.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	store.ActAs(got[PrincipalEnv])
	if err := store.Sync(t.Context(), false); err != nil {
		t.Fatalf("AC1: the exported token is not the orchestrator principal's at the hub: %v", err)
	}
	t.Setenv(TokenFileEnv, "")

	plain := x.env("t1vn", nil)
	plain.Getenv = func(k string) string {
		if k == ClaudeEnvFileEnv {
			return x.envFiles["t1vn"]
		}
		return ""
	}
	if ctx := x.start(plain, "outside-herdr"); strings.Contains(ctx, "herdr terminal") {
		t.Fatalf("AC1: a session outside herdr was made an orchestrator:\n%s", ctx)
	}
	if _, err := os.Stat(x.envFiles["t1vn"]); err == nil {
		t.Fatal("AC1: a session outside herdr was given the orchestrator's exports")
	}

	bare := x.env("t1vq", nil)
	bareVars := map[string]string{HerdrTerminalEnv: "t1vq"}
	bare.Getenv = func(k string) string { return bareVars[k] }
	bareCtx := x.start(bare, "orch-no-env-file")
	prefix := "SATELLE_ROLE='orchestrator' SATELLE_PRINCIPAL='orchestrator' SATELLE_ORCHESTRATOR_REVISION='" + x.rev + "' SATELLE_TOKEN_FILE='" + x.tokenPath + "'"
	if !strings.Contains(bareCtx, "prefix each satelle command with "+prefix+",") {
		t.Fatalf("AC1: with no %s the brief does not name the whole orchestrator prefix %s:\n%s", ClaudeEnvFileEnv, prefix, bareCtx)
	}
	if d := x.decision(bare, "orch-no-env-file", prefix+" satelle land cnd_1"); d != "allow" {
		t.Fatalf("AC1: the prefixed land decided %q, not allow", d)
	}
	if d := x.decision(bare, "orch-no-env-file", "SATELLE_ROLE=orchestrator SATELLE_PRINCIPAL=bob satelle land cnd_1"); d != "" {
		t.Fatalf("AC1: a prefix other than the session's decided %q", d)
	}

	if err := os.Remove(x.tokenPath); err != nil {
		t.Fatal(err)
	}
	missing := x.start(x.env("t1vp", nil), "orch-no-token")
	if !strings.Contains(missing, "satelle hub token add orchestrator") || !strings.Contains(missing, x.tokenPath) {
		t.Fatalf("AC1: with no token on the host the brief does not name the owner's act:\n%s", missing)
	}
	if _, ok := x.exports("t1vp")[TokenFileEnv]; ok {
		t.Fatal("AC1: a missing token file was exported")
	}
}

func TestAC2AHerdrSubAgentHasTheSamePrincipalAndAllowList(t *testing.T) {
	x := newHerdrFactory(t)
	orch := x.env("t1vm", nil)
	parent := x.start(orch, "orch-1")
	inherited := x.exports("t1vm")
	for _, sub := range []struct {
		terminal string
		env      map[string]string
	}{{"t1w2", nil}, {"t1w3", inherited}} {
		env := x.env(sub.terminal, sub.env)
		child := x.start(env, "sub-"+sub.terminal)
		if !slices.Equal(allowedLine(t, child), allowedLine(t, parent)) {
			t.Fatalf("AC2: sub-agent %s's allow list differs:\n%v\n%v", sub.terminal, allowedLine(t, child), allowedLine(t, parent))
		}
		got := x.exports(sub.terminal)
		for _, k := range []string{RoleEnv, PrincipalEnv, OrchestratorRevisionEnv, TokenFileEnv} {
			if got[k] != inherited[k] {
				t.Fatalf("AC2: sub-agent %s exports %s = %q, the orchestrator %q", sub.terminal, k, got[k], inherited[k])
			}
		}
		for _, cmd := range []string{"satelle land cnd_1", "satelle story confirm sto_1", "hc exec --on omarchy-agents satelle status"} {
			if d := x.decision(env, "sub-"+sub.terminal, cmd); d != "allow" {
				t.Fatalf("AC2: sub-agent %s: %q decided %q, not allow", sub.terminal, cmd, d)
			}
		}
	}
}

func TestAC3TheAllowListHoldsOrchestratorCommandsReleaseStepsJoinedHostsAndUpkeep(t *testing.T) {
	x := newHerdrFactory(t)
	allow := allowedLine(t, x.start(x.env("t1vm", nil), "orch-1"))
	p, err := policy.Load(x.root, x.rev)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range p.GuardsOf(kernel.RoleOrchestrator) {
		for _, pattern := range g.Patterns() {
			if !slices.Contains(allow, pattern) {
				t.Errorf("AC3: least role orchestrator command %s is not on the allow list", pattern)
			}
		}
	}
	for _, want := range []string{"satelle land *", "satelle resume *", "satelle return *", "satelle story confirm *", "SATELLE_ITEM=* satelle policy apply *", "satelle update *",
		"satelle story cancel * --superseded-by *", "satelle story cancel * --landed-at *",
		"sh */publish.sh * *",
		"hc send omarchy-agents/orchestrator *", "hc exec --on omarchy-agents *",
		"claude --version", "claude update"} {
		if !slices.Contains(allow, want) {
			t.Errorf("AC3: the allow list lacks %q: %v", want, allow)
		}
	}
	if slices.ContainsFunc(allow, func(c string) bool { return strings.Contains(c, "omarchy-home") }) {
		t.Errorf("AC3: the allow list reaches this host itself through hc: %v", allow)
	}
	env := x.env("t1vm", nil)
	for cmd, want := range map[string]string{
		"SATELLE_ITEM=sto_1 satelle policy apply 0123abc": "allow",
		"satelle update": "allow",
		"satelle story cancel sto_1 --why dup --superseded-by sto_2":           "allow",
		"sh /x/scripts/publish.sh abc main":                                    "allow",
		"hc send omarchy-agents/orchestrator 'land cnd_2'":                     "allow",
		"hc send omarchy-agents/t13g 'land cnd_2'":                             "",
		"hc exec --on omarchy-agents satelle status":                           "allow",
		"hc exec --on omarchy-agents 'satelle land cnd_1'":                     "allow",
		"hc exec --on omarchy-agents satelle story close sto_1":                "",
		"hc exec --on omarchy-agents git push --force origin x":                "",
		"hc exec --on omarchy-agents rm -rf /":                                 "",
		"hc exec --on omarchy-agents hc exec --on omarchy-home satelle status": "",
		"hc exec --on omarchy-agents hc send omarchy-home/orchestrator hi":     "",
		"hc exec --on stranger satelle status":                                 "",
		"SATELLE_ITEM=sto_1 LD_PRELOAD=/x.so satelle policy apply 0123abc":     "",
		"satelle land $(cat x)":                                                "",
		"satelle land cnd_1 && rm -rf /":                                       "",
		"satelle land cnd_1 > /etc/passwd":                                     "",
		"git push origin main":                                                 "",
		"gh pr merge 12 --admin":                                               "",
		"satelle story confirm sto_1; satelle principal add x y z":             "",
	} {
		if got := x.decision(env, "orch-1", cmd); got != want {
			t.Errorf("AC3: %q decided %q, want %q", cmd, got, want)
		}
	}
	path, err := OrchestratorSettings(x.root, p)
	if err != nil {
		t.Fatal(err)
	}
	prose := strings.Join(readSettingsFile(t, path).AutoMode.Allow, "\n")
	for _, want := range []string{"least role is orchestrator", "`satelle story confirm *`", "release workflow's steps", "`sh */publish.sh * *`", "`claude update`"} {
		if !strings.Contains(prose, want) {
			t.Errorf("AC3: the auto-mode allow lacks %q:\n%s", want, prose)
		}
	}
}

func TestAC4APolicyApplyChangesTheNextOrchestratorSessionsAllowList(t *testing.T) {
	x := newHerdrFactory(t)
	before := allowedLine(t, x.start(x.env("t1vm", nil), "orch-1"))
	if !slices.Contains(before, "sh */publish.sh * *") {
		t.Fatalf("AC4: the first revision's release step is missing: %v", before)
	}
	x.commitPolicy(func(files map[string][]byte) {
		files["satelle.toml"] = replaced(t, files["satelle.toml"], "publish = 'sh {scripts}/publish.sh {sha} {main}'",
			"publish = 'sh {scripts}/publish.sh {sha} {main}'\nannounce = 'sh {scripts}/announce.sh {sha}'")
		files["workflows/release.toml"] = replaced(t, files["workflows/release.toml"],
			`publish = { action = "run", command = "publish", rounds = 2, next = "done", category = "release" }`,
			`publish = { action = "run", command = "announce", rounds = 2, next = "done", category = "release" }`)
		files["satelle.toml"] = append(files["satelle.toml"], []byte("\n[orchestrator.least_roles]\n\"story confirm\" = \"owner\"\nland = \"owner\"\npark = \"owner\"\nunpark = \"owner\"\n\"story new\" = \"owner\"\n")...)
	})
	if !slices.Contains(before, "satelle story confirm *") {
		t.Fatalf("AC4: the first revision's least role orchestrator command is missing: %v", before)
	}
	env := x.env("t1w9", nil)
	ctx := x.start(env, "orch-2")
	after := allowedLine(t, ctx)
	if !slices.Contains(after, "sh */announce.sh *") || slices.Contains(after, "sh */publish.sh * *") {
		t.Fatalf("AC4: the next session's allow list does not match the changed release workflow: %v", after)
	}
	for _, raised := range []string{"satelle story confirm *", "satelle land *", "satelle park *", "satelle unpark *", "satelle story new *"} {
		if !slices.Contains(before, raised) {
			t.Fatalf("AC4: the first revision's allow list lacks %s: %v", raised, before)
		}
		if slices.Contains(after, raised) {
			t.Errorf("AC4: the next session's allow list keeps %s, which the applied policy raised to owner: %v", raised, after)
		}
	}
	p, err := policy.Load(x.root, x.rev)
	if err != nil {
		t.Fatal(err)
	}
	settingsPath, err := OrchestratorSettings(x.root, p)
	if err != nil {
		t.Fatal(err)
	}
	settingsAllow := strings.Join(readSettingsFile(t, settingsPath).AutoMode.Allow, "\n")
	for _, raised := range []string{"`satelle land *`", "`satelle park *`", "`satelle unpark *`", "`satelle story new *`", "`satelle story confirm *`"} {
		if strings.Contains(settingsAllow, raised) {
			t.Errorf("AC4: the auto-mode allow keeps %s, which the applied policy raised to owner:\n%s", raised, settingsAllow)
		}
	}
	for _, cmd := range []string{"satelle land cnd_1", "satelle park sto_1 --why x", "satelle unpark sto_1", "satelle story new --title x"} {
		if d := x.decision(env, "orch-2", cmd); d != "" {
			t.Errorf("AC4: %q, raised to owner by the applied policy, decided %q", cmd, d)
		}
	}
	if d := x.decision(env, "orch-2", "satelle story confirm sto_1"); d != "" {
		t.Fatalf("AC4: story confirm, raised to owner by the applied policy, decided %q", d)
	}
	if !strings.Contains(ctx, "satelle story confirm") {
		t.Fatalf("AC4: the brief does not name story confirm for the owner once its least role is owner:\n%s", ctx)
	}
	if got := x.exports("t1w9")[OrchestratorRevisionEnv]; got != x.rev {
		t.Fatalf("AC4: the next session names revision %s, not the applied %s", got, x.rev)
	}
	if state, _ := OrchestratorState(x.root, p); state != SettingsCurrent {
		t.Fatalf("AC4: the regenerated settings are %s", state)
	}
}

func TestAC5APersonsCommandIsNotOnTheAllowListAndIsNamedForTheOwner(t *testing.T) {
	x := newHerdrFactory(t)
	ctx := x.start(x.env("t1vm", nil), "orch-1")
	allow := allowedLine(t, ctx)
	env := x.env("t1vm", nil)
	p, err := policy.Load(x.root, x.rev)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range p.GuardsOf(kernel.RoleOwner) {
		cmd := "satelle " + g.Command
		if slices.Contains(allow, cmd+" *") || slices.Contains(allow, cmd) {
			t.Errorf("AC5: person's command %s is on the allow list", cmd)
		}
		if d := x.decision(env, "orch-1", cmd+" ARG --why because"); d != "" {
			t.Errorf("AC5: person's command %s decided %q", cmd, d)
		}
		if !strings.Contains(ctx, cmd) {
			t.Errorf("AC5: the brief does not name %s for the owner", cmd)
		}
	}
	for _, cmd := range []string{
		"satelle policy apply --why stale --cancel",
		"satelle policy apply -cancel",
		"satelle policy apply '--cancel'",
		`satelle policy apply "--cancel"`,
		`satelle policy apply --can""cel`,
		"satelle policy apply --cancel=true",
		"satelle policy apply 0123abc",
		"SATELLE_ITEM=sto_1 satelle policy apply --cancel",
		"satelle policy apply --{cancel,x}",
		"satelle story cancel sto_1 --why dup",
		"satelle story cancel sto_1 --why 'a --superseded-by b'",
		"satelle story cancel sto_1 --why dup --superseded-by",
		"satelle story cancel sto_1 --why dup --superseded-by '   '",
		"satelle story cancel sto_1 --why dup --superseded-by='   '",
		"satelle story cancel sto_1 --why dup --landed-at '   '",
		"hc exec --on omarchy-agents satelle story cancel sto_1 --why dup --superseded-by '   '",
		"satelle story cancel sto_1 --why dup # --superseded-by sto_2",
		"satelle story cancel sto_1 --why dup --superseded-by sto_2 --superseded-by ''",
		"hc exec --on omarchy-agents satelle story cancel sto_1 --why dup --superseded-by sto_2 --superseded-by='   '",
		`satelle sto""ry close sto_1`,
		"satelle story stale keep --why old sto_1",
		"satelle story import-1x export.jsonl --member m",
		"satelle hub grants ls",
		"hc exec --on omarchy-agents satelle policy apply -cancel",
	} {
		if d := x.decision(env, "orch-1", cmd); d != "" {
			t.Errorf("AC5: %q, a person's command, decided %q", cmd, d)
		}
	}
	for _, want := range []string{"satelle story stale", "satelle story import-1x", "satelle hub grants",
		"satelle story cancel (without --superseded-by or --landed-at)", "satelle policy apply (without SATELLE_ITEM=)"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("AC5: the brief does not name %s for the owner", want)
		}
	}
	if !strings.Contains(ctx, "names for the owner to run") {
		t.Fatalf("AC5: the brief does not say the person's commands are named for the owner:\n%s", ctx)
	}
	path, err := OrchestratorSettings(x.root, p)
	if err != nil {
		t.Fatal(err)
	}
	soft := strings.Join(readSettingsFile(t, path).AutoMode.SoftDeny, "\n")
	if !strings.Contains(soft, "least role is a person") || !strings.Contains(soft, "`satelle story close`") || !strings.Contains(soft, "name it for the owner to run") {
		t.Fatalf("AC5: the auto-mode soft deny does not keep a person's commands for the owner:\n%s", soft)
	}
}

func TestAC1TheHerdrPrincipalAndRoleComeFromThePolicyNotTheKernel(t *testing.T) {
	s := &factory.State{Authority: kernel.Authority{
		"aaa":          {Roles: []string{factory.OrchestratorRole}},
		"orchestrator": {Roles: []string{factory.OrchestratorRole}},
		"zed":          {Roles: []string{factory.OrchestratorRole}},
		"bob":          {Person: true, Roles: []string{factory.OrchestratorRole}},
	}}
	if got := OrchestratorPrincipal(s, "", ""); got != "aaa" {
		t.Fatalf("AC1: with no policy principal the kernel chose %q, not the first orchestrator agent", got)
	}
	if got := OrchestratorPrincipal(s, "", "zed"); got != "zed" {
		t.Fatalf("AC1: [orchestrator] principal zed gave %q", got)
	}
	if got := OrchestratorPrincipal(s, "orchestrator", "zed"); got != "orchestrator" {
		t.Fatalf("AC1: %s gave %q over the policy", PrincipalEnv, got)
	}
	if got := OrchestratorPrincipal(s, "bob", "nobody"); got != "aaa" {
		t.Fatalf("AC1: a person or undeclared principal was chosen: %q", got)
	}

	x := newHerdrFactory(t)
	if ctx := x.start(x.env("t1vm", nil), "orch-1"); strings.Contains(ctx, "raises and routes work") {
		t.Fatalf("AC1: the kernel wrote a role description the policy did not declare:\n%s", ctx)
	}
	x.commitPolicy(func(files map[string][]byte) {
		files["satelle.toml"] = append(files["satelle.toml"], []byte("\n[orchestrator]\nprincipal = \"orchestrator\"\nrole = \"It routes this factory's work.\"\n")...)
	})
	ctx := x.start(x.env("t1vn", nil), "orch-2")
	if !strings.Contains(ctx, "\nIt routes this factory's work.\n") || !strings.Contains(ctx, "agent principal orchestrator") {
		t.Fatalf("AC1: [orchestrator] role and principal are not in the brief:\n%s", ctx)
	}
}

func TestAC3TheAllowListHoldsMemberNeedsAndTheSchedulingCommands(t *testing.T) {
	x := newHerdrFactory(t)
	x.commitPolicy(func(files map[string][]byte) {
		files["satelle.toml"] = replaced(t, files["satelle.toml"], "main = 'main'\n", "main = 'main'\nneeds = ['flyctl']\n")
	})
	allow := allowedLine(t, x.start(x.env("t1vm", nil), "orch-1"))
	for _, want := range []string{"flyctl --version", "command -v flyctl",
		"satelle story tag *", "satelle priority set *", "satelle priority clear *"} {
		if !slices.Contains(allow, want) {
			t.Errorf("AC3: the allow list lacks %q: %v", want, allow)
		}
	}
	env := x.env("t1vm", nil)
	for _, cmd := range []string{"flyctl --version", "satelle story tag sto_1 --add ui", "satelle priority set --tag ui high", "satelle priority clear --story sto_1"} {
		if d := x.decision(env, "orch-1", cmd); d != "allow" {
			t.Errorf("AC3: %q decided %q, not allow", cmd, d)
		}
	}
	p, err := policy.Load(x.root, x.rev)
	if err != nil {
		t.Fatal(err)
	}
	path, err := OrchestratorSettings(x.root, p)
	if err != nil {
		t.Fatal(err)
	}
	prose := strings.Join(readSettingsFile(t, path).AutoMode.Allow, "\n")
	for _, want := range []string{"agents, gates and members declare", "`flyctl --version`", "`satelle priority set *`"} {
		if !strings.Contains(prose, want) {
			t.Errorf("AC3: the auto-mode allow lacks %q:\n%s", want, prose)
		}
	}
}

func TestAC5PersonOnlyActsAreNamedForTheOwnerAndNeverAllowed(t *testing.T) {
	x := newHerdrFactory(t)
	x.commitPolicy(func(files map[string][]byte) {
		files["satelle.toml"] = append(files["satelle.toml"], []byte("\n[orchestrator]\nallow = [\"Run `satelle answer *`, `satelle hub *`, `satelle pull *` and `satelle serve *` as needed.\"]\n")...)
	})
	ctx := x.start(x.env("t1vm", nil), "orch-1")
	for _, want := range []string{"satelle answer", "satelle hub init", "satelle pull --reset", "satelle serve --recovery"} {
		if !strings.Contains(ctx[strings.Index(ctx, "Commands whose least role is a person"):], want) {
			t.Errorf("AC5: the brief does not name %s for the owner:\n%s", want, ctx)
		}
	}
	env := x.env("t1vm", nil)
	for _, cmd := range []string{"satelle answer req_1 approve", "satelle hub init https://hub.example", "satelle pull --reset",
		"satelle serve --recovery sto_1", "hc exec --on omarchy-agents satelle pull --reset"} {
		if d := x.decision(env, "orch-1", cmd); d != "" {
			t.Errorf("AC5: %q, a person's act, decided %q", cmd, d)
		}
	}
	for _, cmd := range []string{"satelle pull", "satelle serve --drain"} {
		if d := x.decision(env, "orch-1", cmd); d != "allow" {
			t.Errorf("AC5: %q, not a person's act, decided %q", cmd, d)
		}
	}
}

func TestAC2AC3AC5AHerdrOrchestratorReceivesTheScratchRuleTheLedgersWaitingListAndItsCut(t *testing.T) {
	x := newHerdrFactory(t)
	var ids []string
	for i := range 30 {
		st, err := x.hub.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("raised and not confirmed %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, st.ID)
	}
	slices.Sort(ids)
	compact := func(session string) string {
		return context(t, x.handle(x.env("t1vm", nil), "SessionStart", session, map[string]any{"source": "compact"}), "SessionStart")
	}
	whole := compact("orch-1")
	if !strings.Contains(whole, ScratchAuthority) {
		t.Fatalf("AC2: the herdr orchestrator's brief lacks the scratch rule:\n%s", whole)
	}
	for _, id := range ids {
		if !strings.Contains(whole, "- "+id+" at the inbox: waits unconfirmed for an orchestrator's satelle story confirm "+id) {
			t.Fatalf("AC3: the herdr orchestrator's brief does not list %s from the ledger:\n%s", id, whole)
		}
	}
	limit := len(whole) - 400
	x.commitPolicy(func(files map[string][]byte) {
		files["satelle.toml"] = replaced(t, files["satelle.toml"], "[hooks.claude]\n", fmt.Sprintf("[hooks.claude]\ncontext_limit_bytes = %d\n", limit))
	})
	text := compact("orch-2")
	if len(text) > limit {
		t.Fatalf("AC5: the context is %d bytes, above the %d byte limit:\n%s", len(text), limit, text)
	}
	listed := 0
	for _, id := range ids {
		if strings.Contains(text, "- "+id+" at") {
			listed++
		}
	}
	if listed == 0 || listed == len(ids) {
		t.Fatalf("AC5: %d of %d stories listed; the list is not cut:\n%s", listed, len(ids), text)
	}
	for i, id := range ids {
		if strings.Contains(text, "- "+id+" at") != (i < listed) {
			t.Fatalf("AC5: the list is not cut from its end at %s:\n%s", id, text)
		}
	}
	assertOrder(t, text, ScratchAuthority, "- "+ids[0]+" at", fmt.Sprintf("%d of the %d stories are not listed here", len(ids)-listed, len(ids)), WaitingStoriesCommand+" print them")
}
