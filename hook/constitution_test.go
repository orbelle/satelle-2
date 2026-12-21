package hook

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/worktree"
)

func (r *repo) applyConstitution(limit int, factoryText string) {
	r.t.Helper()
	hooks := ""
	if limit > 0 {
		hooks = fmt.Sprintf("\n[hooks.claude]\ncontext_limit_bytes = %d\n", limit)
	}
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), `name = "demo"
mode = "observe"
[members.self]
origin = ""
[members.self.commands]
test = "go test ./..."
[members.satelle-2]
origin = "git@example.com:satelle-2.git"
[members.satelle-2-infra]
origin = "git@example.com:satelle-2-infra.git"
`+hooks)
	write(r.t, filepath.Join(r.root, ".satelle", "workflows", "delivery.toml"), `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"
[stations.code]
role = "developer"
agent = "claude"
worktree = true
scope.write = ["src/**", "*.md"]
commands = ["test"]
next = "done"
[stations.done]
terminal = true
`)
	write(r.t, filepath.Join(r.root, ".satelle", "agents.toml"), orchestratorAgents+`[agents.grok]
harness = "grok"
family = "google"
launch = ["grok", "-p", "{prompt}"]
`)
	write(r.t, filepath.Join(r.root, ".satelle", "constitution.md"), "+++\ntitle = \"Demo\"\nsummary = \"The factory.\"\n+++\n"+factoryText+"\n")
	write(r.t, filepath.Join(r.root, ".satelle", "members", "satelle-2", "constitution.md"), "# satelle-2\n\n"+testutil.MemberConstitution+"\n")
	write(r.t, filepath.Join(r.root, ".satelle", "members", "satelle-2-infra", "constitution.md"), "# satelle-2-infra\n\n"+testutil.InfraConstitution+"\n")
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml", ".satelle/agents.toml", ".satelle/workflows", ".satelle/constitution.md", ".satelle/members")
	gitRun(r.t, r.root, "commit", "-q", "-m", "policy with constitutions")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
	write(r.t, filepath.Join(r.root, ".satelle", "constitution.md"), "# Edited\n\n"+testutil.UnappliedEdit+"\n")
	write(r.t, filepath.Join(r.root, ".satelle", "members", "satelle-2", "constitution.md"), "# Edited\n\n"+testutil.UnappliedEdit+"\n")
}

func (r *repo) memberLease(member string) worktree.Lease {
	r.t.Helper()
	l := r.lease()
	if err := worktree.Update(filepath.Join(r.project, "runtime"), l.Item, l.Epoch, func(x *worktree.Lease) { x.Member = member }); err != nil {
		r.t.Fatal(err)
	}
	return l
}

func (r *repo) memberCheckout(member string) Env {
	r.t.Helper()
	dir := testutil.TempDir(r.t)
	gitRun(r.t, dir, "init", "-q", "-b", "main")
	write(r.t, filepath.Join(dir, "go.mod"), "module example.com/m\n")
	gitRun(r.t, dir, "add", ".")
	gitRun(r.t, dir, "commit", "-q", "-m", "init")
	env := r.env
	env.Root, env.Control, env.Member = dir, r.root, member
	return env
}

func (r *repo) handle(env Env, event, session string, extra map[string]any) []byte {
	r.t.Helper()
	in := r.in(event, session, extra)
	out, err := Handle(env, event, in)
	if err != nil {
		r.t.Fatalf("%s: %v", event, err)
	}
	return out
}

func assertOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	at := -1
	for _, p := range parts {
		i := strings.Index(text, p)
		if i < 0 {
			t.Fatalf("context lacks %q:\n%s", p, text)
		}
		if i <= at {
			t.Fatalf("%q is out of order in:\n%s", p, text)
		}
		at = i
	}
}

func assertAbsent(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(text, p) {
			t.Fatalf("context carries %q:\n%s", p, text)
		}
	}
}

func TestAC1SessionStartInControlCheckoutGivesSatelleLinesThenFactoryConstitution(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, "Satelle governs this repository", "Policy: revision", "## Constitution", "### .satelle/constitution.md", testutil.FactoryConstitution)
	assertAbsent(t, text, testutil.MemberConstitution, testutil.InfraConstitution, testutil.UnappliedEdit)
}

func TestAC2AC7StoryWorktreeOfSatelle2GetsFactoryThenItsOwnConstitutionOnly(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	l := r.memberLease("satelle-2")
	text := context(t, r.runIn(l.Worktree, "SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, "Policy: revision", "### .satelle/constitution.md", testutil.FactoryConstitution,
		"### .satelle/members/satelle-2/constitution.md", testutil.MemberConstitution)
	assertAbsent(t, text, testutil.InfraConstitution, "satelle-2-infra/constitution.md", testutil.UnappliedEdit)
}

func TestAC2AC7MemberCheckoutOfSatelle2GetsFactoryThenItsOwnConstitutionOnly(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	env := r.memberCheckout("satelle-2")
	text := context(t, r.handle(env, "SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, "Policy: revision", testutil.FactoryConstitution, testutil.MemberConstitution)
	assertAbsent(t, text, testutil.InfraConstitution, testutil.UnappliedEdit)
	if out := r.handle(env, "PreToolUse", "s1", map[string]any{"tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(env.Root, "go.mod")}}); len(out) != 0 {
		t.Fatalf("a member checkout's hook gives no decision: %s", out)
	}
	if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
		t.Fatalf("a member checkout's write is not judged in this build, got %d would_refuse", n)
	}
}

func TestAC2StoryWorktreeWithoutLeaseFileUsesTheItemsMember(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	h := &handler{Env: r.env}
	h.Item = "sto_00000001"
	s := &factory.State{Items: map[string]*factory.Item{"sto_00000001": {ID: "sto_00000001", Member: "satelle-2"}}}
	if got := h.member(s); got != "satelle-2" {
		t.Fatalf("member of a worktree with no lease file: %q", got)
	}
}

func TestAC3CompactionGivesTheConstitutionAgainAndAPromptDoesNotRepeatIt(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	if text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart"); !strings.Contains(text, testutil.FactoryConstitution) {
		t.Fatalf("startup: %s", text)
	}
	if out := r.run("UserPromptSubmit", "s1", map[string]any{"prompt": "go"}); len(out) != 0 {
		t.Fatalf("a prompt after a delivered SessionStart repeats context: %s", out)
	}
	text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "compact"}), "SessionStart")
	assertOrder(t, text, "Satelle governs", "## Constitution", testutil.FactoryConstitution)
	if out := r.run("UserPromptSubmit", "s1", map[string]any{"prompt": "again"}); len(out) != 0 {
		t.Fatalf("a prompt after compaction repeats context: %s", out)
	}
}

func TestAC3PromptDeliversTheConstitutionWhenSessionStartNeverDid(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	text := context(t, r.run("UserPromptSubmit", "s1", map[string]any{"prompt": "go"}), "UserPromptSubmit")
	assertOrder(t, text, "Satelle governs", testutil.FactoryConstitution)
}

func gapsNaming(r *repo, what string) int {
	n := 0
	for _, e := range r.events(factory.OpHookGap) {
		if strings.Contains(e.Evidence, what) {
			n++
		}
	}
	return n
}

func TestAC4UnreadableControlCheckoutSaysSoInOneLineAndRecordsTheGap(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	env := r.env
	env.Control = filepath.Join(testutil.TempDir(t), "gone")
	out := r.handle(env, "SessionStart", "s1", map[string]any{"source": "startup"})
	if bytes.Contains(out, []byte("permissionDecision")) || bytes.Contains(out, []byte(`"decision"`)) {
		t.Fatalf("the hook gives no decision: %s", out)
	}
	text := context(t, out, "SessionStart")
	if n := strings.Count(text, "Constitution: could not be read"); n != 1 {
		t.Fatalf("want one line saying the constitution could not be read, got %d:\n%s", n, text)
	}
	assertAbsent(t, text, testutil.FactoryConstitution, "## Constitution")
	if gapsNaming(r, "constitution not read") != 1 {
		t.Fatalf("the gap is not recorded: %+v", r.events(factory.OpHookGap))
	}
}

func TestAC4ConstitutionNotReadWithinTheBudgetSaysSoAndRecordsTheGap(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	env := r.env
	env.Budget = time.Nanosecond
	text := context(t, r.handle(env, "SessionStart", "s1", nil), "SessionStart")
	if !strings.Contains(text, "Constitution: could not be read") || !strings.Contains(text, "within the hook's budget") {
		t.Fatalf("context:\n%s", text)
	}
	if gapsNaming(r, "budget") != 1 {
		t.Fatalf("the gap is not recorded: %+v", r.events(factory.OpHookGap))
	}
}

func TestAC4GitShowFailingSaysSoAndRecordsTheGap(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	r.rev = "0123456789abcdef0123456789abcdef01234567"
	text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	if strings.Count(text, "Constitution: could not be read") != 1 {
		t.Fatalf("context:\n%s", text)
	}
	if gapsNaming(r, "constitution not read") != 1 {
		t.Fatalf("the gap is not recorded: %+v", r.events(factory.OpHookGap))
	}
}

func TestAC4MultiLineGitDiagnosticStaysOnOneLine(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	env := r.env
	env.Applied = func() (string, error) {
		return "", errors.New("git show: fatal: bad object\nhint: run git fetch\n\thint: then retry")
	}
	text := context(t, r.handle(env, "SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	var notice []string
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "fatal: bad object") || strings.Contains(l, "hint:") {
			notice = append(notice, l)
		}
	}
	want := "(git show: fatal: bad object hint: run git fetch hint: then retry)"
	constitutionLines := 0
	for _, l := range notice {
		if !strings.Contains(l, want) {
			t.Fatalf("the git diagnostic is split across lines:\n%s", text)
		}
		if strings.HasPrefix(l, "Constitution: could not be read") {
			constitutionLines++
		}
	}
	if constitutionLines != 1 {
		t.Fatalf("want one constitution line holding the whole diagnostic, got %d:\n%s", constitutionLines, text)
	}
	if gapsNaming(r, "constitution not read: "+strings.TrimSuffix(strings.TrimPrefix(want, "("), ")")) != 1 {
		t.Fatalf("the gap is not recorded on one line: %+v", r.events(factory.OpHookGap))
	}
}

func TestAC8AboveTheDeclaredLimitTheHookGivesAnIndexAndRecordsIt(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(5000, testutil.FactoryConstitution+"\n"+strings.Repeat("A standing rule, said once. ", 200))
	l := r.memberLease("satelle-2")
	text := context(t, r.runIn(l.Worktree, "SessionStart", "s1", nil), "SessionStart")
	assertOrder(t, text, "Policy: revision", "Constitution: .satelle/constitution.md then .satelle/members/satelle-2/constitution.md",
		"5000 byte context limit", "satelle constitution --member satelle-2", "## Kernel principle: bdd")
	assertAbsent(t, text, testutil.FactoryConstitution, testutil.MemberConstitution, "## Constitution")
	if len(text) > 5000 {
		t.Fatalf("the index itself is %d bytes, above the limit", len(text))
	}
	if gapsNaming(r, "constitution index") != 1 {
		t.Fatalf("the index is not recorded: %+v", r.events(factory.OpHookGap))
	}
}

func TestAC8WithNoDeclaredLimitNoBuiltInLimitIsAssumed(t *testing.T) {
	r := newRepo(t)
	long := strings.TrimSpace(strings.Repeat("A standing rule, said once. ", 260))
	r.applyConstitution(0, testutil.FactoryConstitution+"\n"+long)
	text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	if len(text) < 7000 || !strings.Contains(text, long) {
		t.Fatalf("a %d byte context was cut without a declared limit", len(text))
	}
	if gapsNaming(r, "constitution index") != 0 {
		t.Fatal("an index was recorded with no declared limit")
	}
}

func TestAC6AC8DoctorListsEachHarnessLimitSizeAndHeadroom(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(4000, testutil.FactoryConstitution)
	p := r.policyAt()
	var out bytes.Buffer
	SessionContext(&out, p)
	text := out.String()
	factorySize, memberSize := len(p.ConstitutionPrompt("")), len(p.ConstitutionPrompt("satelle-2"))
	for _, want := range []string{
		"claude: Satelle's lines then the constitution, at session start and after compaction; context limit 4000 bytes",
		"orchestrator: its brief (role, scratch rule, allow, soft_deny, never-list) from the applied policy and the stories held or waiting from the ledger, after Satelle's lines, at session start and after compaction; above the limit the story list is cut first",
		fmt.Sprintf("factory: composed constitution %d bytes, headroom %d bytes", factorySize, 4000-factorySize),
		fmt.Sprintf("member satelle-2: composed constitution %d bytes, headroom %d bytes", memberSize, 4000-memberSize),
		"member satelle-2-infra: composed constitution",
		"grok: no session-start hook in this build",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("doctor lacks %q:\n%s", want, text)
		}
	}
	for _, outside := range []string{"pi:", "cursor:", "agy:"} {
		if strings.Contains(text, outside) {
			t.Errorf("doctor reports %s outside the required set:\n%s", outside, text)
		}
	}
	if strings.Contains(text, "member self") {
		t.Errorf("self has the factory's constitution only, listed once as the factory:\n%s", text)
	}
}

func TestAC8DoctorSaysNoLimitIsAssumedWhenNoneIsDeclared(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	var out bytes.Buffer
	SessionContext(&out, r.policyAt())
	if !strings.Contains(out.String(), "no context limit declared ([hooks.claude] context_limit_bytes), and none is assumed") {
		t.Fatal(out.String())
	}
	if strings.Contains(out.String(), "headroom") {
		t.Fatalf("headroom without a limit:\n%s", out.String())
	}
}
