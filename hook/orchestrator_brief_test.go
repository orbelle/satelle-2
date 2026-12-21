package hook

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func (r *repo) applyOrchestrator(role, allow, softDeny string, limit int) *policy.Policy {
	r.t.Helper()
	hooks := ""
	if limit > 0 {
		hooks = fmt.Sprintf("[hooks.claude]\ncontext_limit_bytes = %d\n", limit)
	}
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), fmt.Sprintf(`name = "demo"
mode = "observe"
[members.self]
origin = "git@example.com:o/demo.git"
[members.self.commands]
test = "go test ./..."
[orchestrator]
role = %q
allow = [%q]
soft_deny = [%q]
%s`, role, allow, softDeny, hooks))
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
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	gitRun(r.t, r.root, "commit", "-q", "-m", "orchestrator policy "+role)
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
	return r.policyAt()
}

func (r *repo) orchestratorContext(source string) string {
	r.t.Helper()
	return context(r.t, r.run("SessionStart", "orch", map[string]any{"source": source}), "SessionStart")
}

func (r *repo) raiseUnconfirmed(title string) string {
	r.t.Helper()
	st, err := r.ledger().NewStory("bob", factory.StoryFile{Title: title})
	if err != nil {
		r.t.Fatal(err)
	}
	return st.ID
}

func TestAC1CompactionSendsTheFullOrchestratorBriefANewSessionReceives(t *testing.T) {
	r := newRepo(t)
	p := r.applyOrchestrator("The orchestrator of demo keeps the flow moving.", "Raise stories with `satelle story new *`.", "Never edit a member checkout by hand.", 0)
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	brief := OrchestratorBrief(p, r.root, "claude")
	startup := r.orchestratorContext("startup")
	compact := r.orchestratorContext("compact")
	for name, text := range map[string]string{"startup": startup, "compact": compact} {
		if !strings.Contains(text, brief) {
			t.Fatalf("%s context lacks the full orchestrator brief:\n%s\n--- brief:\n%s", name, text, brief)
		}
	}
	if startup != compact {
		t.Fatalf("the context after compaction differs from a new session's:\n%s\n--- startup:\n%s", compact, startup)
	}
	for _, want := range []string{"applied revision " + r.rev[:12], "The orchestrator of demo keeps the flow moving.",
		"Raise stories with `satelle story new *`.", "Never edit a member checkout by hand.", "What this orchestrator does:", "What it never does:"} {
		if !strings.Contains(compact, want) {
			t.Fatalf("the brief after compaction lacks %q:\n%s", want, compact)
		}
	}
}

func TestAC2TheBriefSaysScratchFilesAreWorkingSpaceAndThePolicyConstitutionAndLedgerDecide(t *testing.T) {
	r := newRepo(t)
	p := r.applyOrchestrator("", "Raise stories with `satelle story new *`.", "Never edit a member checkout by hand.", 0)
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	for name, text := range map[string]string{
		"claude brief": OrchestratorBrief(p, r.root, "claude"),
		"grok brief":   OrchestratorBrief(p, r.root, "grok"),
		"compaction":   r.orchestratorContext("compact"),
	} {
		for _, want := range []string{"notes, drafts, deferrals and handovers", "under .satelle/runtime, in the factory's declared scratch directory or in a drafts directory",
			"are working space and never authority", "the applied policy, the constitution and the ledger decide", "where such a file disagrees with them the file is wrong"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lacks %q:\n%s", name, want, text)
			}
		}
	}
}

func TestAC3TheBriefListsHeldOrchestratorActAndDependencyWaitsFromTheLedgerAtThatMoment(t *testing.T) {
	r := newRepo(t)
	r.applyOrchestrator("", "Raise stories with `satelle story new *`.", "Never edit a member checkout by hand.", 0)
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	held := r.lease()
	f := r.ledger()
	if ok, err := f.HoldContained(held.Item, held.Epoch, "wrote /etc/x"); err != nil || !ok {
		t.Fatalf("hold: %v %v", ok, err)
	}
	dep, err := f.NewStory("bob", factory.StoryFile{Title: "waits on the held one", Sections: map[string]string{factory.DependsOnField: held.Item}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", dep.ID); err != nil {
		t.Fatal(err)
	}
	if b, err := f.RecordDependencies(dep.ID); err != nil || len(b.WaitsFor) == 0 {
		t.Fatalf("dependency wait: %+v %v", b, err)
	}
	unconfirmed := r.raiseUnconfirmed("raised and not confirmed")
	text := r.orchestratorContext("startup")
	assertOrder(t, text, "Stories held, waiting on an orchestrator's act or waiting on a dependency, read from the ledger at event",
		"- "+held.Item+" at code: held for containment",
		"- "+unconfirmed+" at the inbox: waits unconfirmed for an orchestrator's satelle story confirm "+unconfirmed,
		"- "+dep.ID+" at code: waits for the stories it depends on to be done: "+held.Item)

	later := r.raiseUnconfirmed("raised while the session ran")
	compact := r.orchestratorContext("compact")
	if !strings.Contains(compact, "- "+later+" at the inbox: waits unconfirmed") {
		t.Fatalf("the brief after compaction is not read from the ledger at that moment:\n%s", compact)
	}
	if strings.Contains(text, later) {
		t.Fatalf("the start brief names a story raised after it:\n%s", text)
	}
}

func TestAC3OnlyAStoryThePolicyApplyWouldTakeIsListedWithTheApplyCommand(t *testing.T) {
	landed, reviewed := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
	passed := func(id string) []factory.Event {
		return []factory.Event{
			{Subject: id, Operation: factory.OpGateResult, Station: "code", Evidence: `{"gate":"review","result":"pass","revision":"` + reviewed + `"}`},
			{Subject: id, Operation: "item.land", Station: "land", Evidence: `{"revision":"` + landed + `"}`},
		}
	}
	story := func(id string, wait *factory.CheckWait) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Workflow: "process", Station: "apply", CheckWait: wait}
	}
	pendingCause := "its policy apply of " + landed[:12] + " is pending; the driver applies it once no gate run it changes is in flight"
	s := &factory.State{
		Items: map[string]*factory.Item{
			"sto_00000001": story("sto_00000001", nil),
			"sto_00000002": story("sto_00000002", nil),
			"sto_00000003": story("sto_00000003", &factory.CheckWait{Cause: pendingCause}),
			"sto_00000004": story("sto_00000004", &factory.CheckWait{Gate: "review", Cause: "the reviewer's quota is spent"}),
			"sto_00000005": story("sto_00000005", nil),
			"sto_00000006": story("sto_00000006", nil),
			"sto_00000007": {ID: "sto_00000007", Kind: factory.StoryKind, Workflow: "process", Station: "land"},
		},
		Policy: &factory.AppliedPolicy{Workflows: map[string]kernel.Flow{"process": {Start: "code", Stations: map[string]kernel.Station{
			"code": {Gates: []string{"review"}, Next: "land"}, "land": {Next: "apply"},
			"apply": {Action: "apply", Next: "done"}, "done": {Terminal: true}}}}},
		Pending: &factory.PendingApply{Revision: landed, Items: []string{"sto_00000006"}},
		Events: slices.Concat(passed("sto_00000001"), passed("sto_00000003"), passed("sto_00000004"), passed("sto_00000006"),
			[]factory.Event{{Subject: "sto_00000002", Operation: factory.OpGateResult, Station: "code", Evidence: `{"gate":"review","result":"pass","revision":"` + reviewed + `"}`},
				{Subject: "sto_00000005", Operation: "item.land", Station: "land", Evidence: `{"revision":"` + landed + `"}`}}),
	}
	got := map[string]string{}
	for _, w := range WaitingStories(s) {
		if w.Station != "apply" {
			t.Fatalf("%s is listed at %s: %+v", w.ID, w.Station, w)
		}
		got[w.ID] = w.Waits
	}
	command := "SATELLE_ITEM=sto_00000001 satelle policy apply " + landed + " --when-clear"
	if w := got["sto_00000001"]; !strings.Contains(w, "waits for an orchestrator's policy apply of its landed revision "+landed[:12]) || !strings.Contains(w, command) {
		t.Fatalf("a landed story that passed its gates is not listed with its apply: %q", w)
	}
	if w := got["sto_00000003"]; w != "waits at its apply station: "+pendingCause {
		t.Fatalf("a story whose apply is pending is not listed with the driver's wait: %q", w)
	}
	if w := got["sto_00000004"]; w != "waits at its apply station: review: the reviewer's quota is spent" {
		t.Fatalf("a story waiting on a gate at its apply station is not listed with that wait: %q", w)
	}
	for id, why := range map[string]string{"sto_00000002": "no revision has landed", "sto_00000005": "it has not passed its gates",
		"sto_00000006": "the driver's pending apply carries it", "sto_00000007": "it is not at its apply station"} {
		if w, ok := got[id]; ok {
			t.Fatalf("%s is listed although %s: %q", id, why, w)
		}
	}
	for id, w := range got {
		if id != "sto_00000001" && strings.Contains(w, "satelle policy apply") {
			t.Fatalf("%s is told to run policy apply, which the kernel would refuse or the driver already does: %q", id, w)
		}
	}
}

func TestAC5TheCutNamesTheListsThatHoldEveryStoryTheBriefLists(t *testing.T) {
	for _, state := range []string{"held", "waiting", "unconfirmed", "queued"} {
		if !strings.Contains(WaitingStoriesCommand, "satelle story list --state "+state) {
			t.Fatalf("the cut does not name satelle story list --state %s: %s", state, WaitingStoriesCommand)
		}
	}
}

func TestAC3WithNothingWaitingTheBriefSaysSo(t *testing.T) {
	r := newRepo(t)
	r.applyOrchestrator("", "Raise stories with `satelle story new *`.", "Never edit a member checkout by hand.", 0)
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	if text := r.orchestratorContext("compact"); !strings.Contains(text, "No story is held, waiting on an orchestrator's act or waiting on a dependency in the ledger at event") {
		t.Fatalf("an empty list is not stated:\n%s", text)
	}
}

func TestAC4AfterCompactionTheBriefCarriesTheNewlyAppliedRevisionsRoleAllowAndSoftDeny(t *testing.T) {
	r := newRepo(t)
	r.applyOrchestrator("Role of the first revision.", "Run `satelle status` from the first revision.", "Never do the first revision's forbidden thing.", 0)
	first := r.rev
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: first}
	if text := r.orchestratorContext("startup"); !strings.Contains(text, "Role of the first revision.") {
		t.Fatalf("startup lacks the first role:\n%s", text)
	}
	p := r.applyOrchestrator("Role of the second revision.", "Run `satelle sync` from the second revision.", "Never do the second revision's forbidden thing.", 0)
	text := r.orchestratorContext("compact")
	if !strings.Contains(text, OrchestratorBrief(p, r.root, "claude")) {
		t.Fatalf("the brief after compaction is not the new revision's:\n%s", text)
	}
	for _, want := range []string{"Role of the second revision.", "Run `satelle sync` from the second revision.",
		"Never do the second revision's forbidden thing.", "applied revision " + r.rev[:12],
		"started with the orchestrator settings of revision " + first[:12] + "; the policy has since been applied at revision " + r.rev[:12]} {
		if !strings.Contains(text, want) {
			t.Fatalf("the brief after compaction lacks %q:\n%s", want, text)
		}
	}
	assertAbsent(t, text, "Role of the first revision.", "from the first revision.", "the first revision's forbidden thing")
}

func TestAC5AboveTheContextLimitTheStoryListIsCutFirstAndTheRoleAndRulesAreSentWhole(t *testing.T) {
	r := newRepo(t)
	role, allow, deny := "The orchestrator of demo keeps the flow moving.", "Raise stories with `satelle story new *`.", "Never edit a member checkout by hand."
	r.applyOrchestrator(role, allow, deny, 1<<20)
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	var ids []string
	for i := range 30 {
		ids = append(ids, r.raiseUnconfirmed(fmt.Sprintf("story %d", i)))
	}
	slices.Sort(ids)
	whole := r.orchestratorContext("startup")
	for _, id := range ids {
		if !strings.Contains(whole, "- "+id+" at") {
			t.Fatalf("under the limit %s is not listed:\n%s", id, whole)
		}
	}
	limit := len(whole) - 400
	p := r.applyOrchestrator(role, allow, deny, limit)
	r.env.Orchestrator.Revision = r.rev
	text := r.orchestratorContext("compact")
	if len(text) > limit {
		t.Fatalf("the context is %d bytes, above the %d byte limit:\n%s", len(text), limit, text)
	}
	if !strings.Contains(text, OrchestratorBrief(p, r.root, "claude")) {
		t.Fatalf("the role and rules are not sent whole:\n%s", text)
	}
	listed := 0
	for _, id := range ids {
		if strings.Contains(text, "- "+id+" at") {
			listed++
		}
	}
	if listed == 0 || listed == len(ids) {
		t.Fatalf("%d of %d stories listed; the list is not cut:\n%s", listed, len(ids), text)
	}
	for i, id := range ids {
		if strings.Contains(text, "- "+id+" at") != (i < listed) {
			t.Fatalf("the list is not cut from its end: %s at position %d of %d listed:\n%s", id, i, listed, text)
		}
	}
	cut := fmt.Sprintf("%d of the %d stories are not listed here", len(ids)-listed, len(ids))
	assertOrder(t, text, role, ScratchAuthority, allow, deny, "- "+ids[0]+" at", cut, "[hooks.claude] context_limit_bytes", WaitingStoriesCommand+" print them", "## Kernel principle")
	if gapsNaming(r, "orchestrator story list cut") != 1 {
		t.Fatalf("the cut is not recorded: %+v", r.events(factory.OpHookGap))
	}
}
