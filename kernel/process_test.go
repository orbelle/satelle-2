package kernel

import (
	"strings"
	"testing"
	"time"
)

func requireDiagnostics(t *testing.T, ds Diagnostics, wants ...string) {
	t.Helper()
	for _, d := range ds {
		if d.File == "" || d.Location == "" || d.Consequence == "" || d.Suggestion == "" {
			t.Fatalf("incomplete diagnostic: %+v", d)
		}
	}
	for _, want := range wants {
		if !strings.Contains(ds.Error(), want) {
			t.Fatalf("missing %q in %v", want, ds)
		}
	}
}

func TestAdvisoryKeyAndAcceptance(t *testing.T) {
	d := warning("a.toml", "stations.x.return", "no-return-path: gated station has no return", "c", "s")
	if d.Code() != "no-return-path" || d.Key() != "no-return-path@a.toml:stations.x.return" {
		t.Fatalf("%q %q", d.Code(), d.Key())
	}
	if c := warning("f", "l", "plain message here", "c", "s").Code(); c != "advisory" {
		t.Fatalf("code %q", c)
	}
	ds := Diagnostics{d, warning("b", "l", "no-andon: x", "c", "s"), diagnostic("a.toml", "l", "no-return-path: an error", "c", "s")}
	rest, n := ds.Unaccepted(func(key string) bool { return key == d.Key() })
	if n != 1 || len(rest) != 2 {
		t.Fatalf("accepted %d, left %v", n, rest)
	}
	// An error is never accepted away.
	if _, n := ds.Unaccepted(func(string) bool { return true }); n != 2 {
		t.Fatalf("accepted %d, want only the two advisories", n)
	}
}

func TestWorkflowNeedsARunnerWithTheFullCommandSet(t *testing.T) {
	delivery := Flow{Name: "delivery", Kind: "story", Stations: map[string]Station{"code": {Commands: []string{"test", "vet"}}}}
	p := Process{Repository: Repository{Name: "f", Members: map[string]Member{
		"self": {},
		"app":  {DefaultWorkflow: "delivery", Commands: map[string]string{"vet": "go vet ./..."}},
		"lib":  {Commands: map[string]string{"test": "go test ./..."}},
	}}, Workflows: map[string]Flow{"delivery": delivery}}
	// Every command is declared somewhere, but no member declares them all.
	requireDiagnostics(t, p.diagnoseRunners("w.toml", delivery), "no member declares every command workflow \"delivery\" needs", "app lacks test", "lib lacks vet")
	if got := p.Runners(delivery); len(got) != 0 {
		t.Fatalf("runners %v", got)
	}
	// A member with the full set runs it, whether or not it is a default, and
	// the old self fallback does not matter.
	p.Members["lib"] = Member{Commands: map[string]string{"test": "go test ./...", "vet": "go vet ./..."}}
	if got := strings.Join(p.Runners(delivery), ","); got != "lib" || len(p.diagnoseRunners("w.toml", delivery)) != 0 {
		t.Fatalf("runners %q", got)
	}
}

func TestReturnAndRounds(t *testing.T) {
	f := Flow{Start: "write", Stations: map[string]Station{
		"write":  {Next: "review"},
		"review": {Gates: []string{"decision"}, Failure: "write"},
	}}
	requireDiagnostics(t, Diagnose("work.toml", f).Errors(), `stations["review"].rounds`)
	st := f.Stations["review"]
	st.Rounds = 1
	f.Stations["review"] = st
	if err := Validate("work.toml", f); err != nil {
		t.Fatal(err)
	}
	if err := GuardRoute("work.toml", f, "review", "write", RouteFailure); err != nil {
		t.Fatal(err)
	}
	st.Failure = "unknown"
	f.Stations["review"] = st
	requireDiagnostics(t, Diagnose("work.toml", f).Errors(), `stations["review"].return`)
}

func TestIndependentGatesAndAuthority(t *testing.T) {
	p := Process{
		Repository: Repository{Name: "demo"},
		AgentDeclarations: AgentDeclarations{
			Agents: map[string]Agent{
				"author": {Harness: "a", Family: "one", Launch: []string{"a"}},
				"clone":  {Harness: "b", Family: "one", Launch: []string{"b"}},
				"other":  {Harness: "c", Family: "two", Launch: []string{"c"}},
			},
			Rosters: map[string][]string{"review": {"clone"}},
		},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{
			"scope":   {Kind: "check", Builtin: "scope"},
			"review":  {Kind: "judge", Roster: "review", Skill: "review"},
			"approve": {Kind: "approval", Role: "reviewer"},
		}},
		Workflows: map[string]Flow{"draft": {
			Name: "draft", Kind: "draft", Prefix: "drf", Version: 1, Start: "edit",
			Stations: map[string]Station{
				"edit":   {Agent: "author", Role: "editor", Worktree: true, Scope: Scope{Write: []string{"**"}}, Gates: []string{"scope"}, Failure: "edit", Rounds: 2, Next: "review"},
				"review": {Gates: []string{"review", "approve"}, Failure: "edit", Rounds: 2},
			},
		}},
	}
	auth := Authority{"agent:author": {Roles: []string{"reviewer"}}, "person": {Person: true, Roles: []string{"editor"}}}
	ds := p.Diagnose(auth)
	requireDiagnostics(t, ds.Errors(), `lacks role "editor"`, "outside performer families", "non-performing approver")
	// Family exclusion is both actionable advice and a non-waivable error.
	requireDiagnostics(t, ds.Warnings(), "no-independent-check: no independent panel")
	p.Rosters["review"] = append(p.Rosters["review"], "other")
	ds = p.Diagnose(auth)
	requireDiagnostics(t, ds.Errors(), "non-performing approver")
	if w := ds.Warnings(); strings.Contains(w.Error(), "no-independent-check") {
		t.Fatalf("advisory repeats the approval error: %v", w)
	}
	// Without a judge gate the advisory stands: no error reports that cause.
	noJudge := p.Workflows["draft"]
	noJudge.Stations["review"] = Station{Gates: []string{"approve"}, Failure: "edit", Rounds: 2}
	requireDiagnostics(t, p.Diagnose(auth).Warnings(), "no-independent-check: no independent judge")
	noJudge.Stations["review"] = Station{Gates: []string{"review", "approve"}, Failure: "edit", Rounds: 2}
	auth["agent:author"] = Principal{Roles: []string{"editor"}}
	auth["other"] = Principal{Roles: []string{"reviewer"}}
	if errs := p.Diagnose(auth).Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
	if errs := p.Diagnose(nil).Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestKindPrefixes(t *testing.T) {
	flow := func(name, kind, prefix string) Flow {
		return Flow{Name: name, Kind: kind, Prefix: prefix, Version: 1, Start: "a", Stations: map[string]Station{"a": {Terminal: true}}}
	}
	p := Process{Repository: Repository{Name: "demo"}, Workflows: map[string]Flow{}}
	for name, flows := range map[string][]Flow{
		"shape":           {flow("w", "story", "st")},
		"two prefixes":    {flow("w", "story", "sto"), flow("x", "story", "stx")},
		"request prefix":  {flow("w", "request", "ask")},
		"story takes req": {flow("w", "story", "req")},
		"task takes sto":  {flow("w", "task", "sto")},
		"shared":          {flow("w", "story", "abc"), flow("x", "task", "abc")},
	} {
		clear(p.Workflows)
		for _, f := range flows {
			p.Workflows[f.Name] = f
		}
		if errs := p.Diagnose(nil).Errors(); !strings.Contains(errs.Error(), "prefix") {
			t.Errorf("%s: %v", name, errs)
		}
	}
	clear(p.Workflows)
	p.Workflows["w"] = flow("w", "story", "usr")
	p.Workflows["x"] = flow("x", "task", "sto") // story was redeclared, so sto is free
	kinds, ds := p.Kinds()
	if len(ds) != 0 || kinds["story"] != "usr" || kinds["task"] != "sto" || kinds["request"] != "req" {
		t.Fatalf("custom prefixes: %v %v", kinds, ds)
	}
}

// constituted gives a test policy the factory constitution, so only the
// advisories a test is about remain.
var constituted = map[string]Constitution{FactoryConstitution: {File: ".satelle/constitution.md", Title: "Demo", Size: 7}}

func TestChecksOnNormalPath(t *testing.T) {
	p := Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"test": "true"}}}},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{
			"scope":   {Kind: "check", Builtin: "scope"},
			"test":    {Kind: "check", Command: "test"},
			"policy":  {Kind: "check", Builtin: "policy-validate"},
			"approve": {Kind: "approval", Role: "reviewer"},
		}},
		Workflows: map[string]Flow{"change": {
			Name: "change", Kind: "process", Prefix: "pro", Version: 1, Start: "write",
			Stations: map[string]Station{
				"write": {Worktree: true, Scope: Scope{Write: []string{".satelle/**"}}, Next: "check"},
				"check": {Gates: []string{"approve", "scope", "test"}, Next: "apply"},
				"apply": {Action: "apply"},
			},
		}},
	}
	p.Jidoka.Correction = "change"
	p.Constitutions = constituted
	ds := p.Diagnose(nil)
	requireDiagnostics(t, ds.Errors(), "scope gate")
	requireDiagnostics(t, ds.Warnings(), "no-stop-at-source", "no-process-route", "no-return-path", "no-andon")
	stations := p.Workflows["change"].Stations
	stations["check"] = Station{Gates: []string{"scope", "policy", "test", "approve"}, Failure: "write", Rounds: 2, Next: "apply"}
	if got := p.Diagnose(nil); len(got) != 1 || !strings.Contains(got[0].Message, "no-andon") {
		t.Fatal(got)
	}
	stations["write"] = Station{Worktree: true, Scope: Scope{Write: []string{"**"}, Deny: []string{".satelle/**"}}, Next: "check"}
	requireDiagnostics(t, p.Diagnose(nil).Warnings(), "no-process-route")
	stations["check"] = Station{Next: "check"}
	requireDiagnostics(t, p.Diagnose(nil).Errors(), "scope gate")
}

func TestValidateCommandIsTheProcessRoute(t *testing.T) {
	p := Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{
			"validate": "satelle validate --rev",
		}}}},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{
			"scope":    {Kind: "check", Builtin: "scope"},
			"validate": {Kind: "check", Command: "validate"},
			"approve":  {Kind: "approval", Role: "reviewer"},
		}},
		Workflows: map[string]Flow{
			"substrate": {Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "propose",
				Stations: map[string]Station{
					"propose":  {Worktree: true, Scope: Scope{Write: []string{".satelle/**"}}, Next: "validate"},
					"validate": {Gates: []string{"scope", "validate", "approve"}, Failure: "propose", Rounds: 2, Next: "review"},
					"review":   {Gates: []string{"approve"}, Failure: "propose", Rounds: 2, Next: "apply"},
					"apply":    {Action: "apply", Next: "done"},
					"done":     {Terminal: true},
				}},
			"correction": {Name: "correction", Kind: "story", Prefix: "sto", Version: 1, Start: "done",
				Stations: map[string]Station{"done": {Terminal: true}}},
		},
	}
	p.Jidoka.Correction = "correction"
	p.Constitutions = constituted
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"ask": {Mode: "decision", Role: "operator", Version: 1}}
	if got := p.Diagnose(nil); len(got) != 0 {
		t.Fatal(got)
	}
	stations := p.Workflows["substrate"].Stations
	stations["validate"] = Station{Gates: []string{"scope", "validate"}, Failure: "propose", Rounds: 2, Next: "apply"}
	if errs := p.Diagnose(nil).Errors(); len(errs) == 0 || !strings.Contains(errs.Error(), "ungated-apply") {
		t.Fatalf("apply without a review gate: %v", errs)
	}
	p.Workflows["ship"] = Flow{Name: "ship", Kind: "story", Prefix: "sto", Version: 1, Start: "apply",
		Stations: map[string]Station{"apply": {Action: "apply", Next: "done"}, "done": {Terminal: true}}}
	if errs := p.Diagnose(nil).Errors(); !strings.Contains(errs.Error(), "ungated-apply") || !strings.Contains(errs.Error(), "ship") {
		t.Fatalf("apply with no gates: %v", errs)
	}
}

func TestReferencesAcrossDeclarations(t *testing.T) {
	p := Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{
			"docs":  {DefaultWorkflow: "edit"},
			"other": {Commands: map[string]string{"proofread": "check"}},
		}},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{
			"check": {Kind: "check", Command: "proofread"},
		}},
		Workflows: map[string]Flow{
			"edit": {Name: "edit", Kind: "article", Prefix: "art", Version: 1, Start: "draft",
				Stations: map[string]Station{"draft": {Gates: []string{"check"}, Next: "ready"}, "ready": {Terminal: true}}},
			"issue": {Name: "issue", Kind: "batch", Prefix: "iss", Version: 1, Start: "choose",
				Stations: map[string]Station{
					"choose": {Action: "select", Select: Selection{Kind: "article", Station: "published"}, Next: "test"},
					"test":   {Action: "isolate", Extract: "wrong"},
				}},
		},
	}
	requireDiagnostics(t, p.Diagnose(nil).Errors(), "members.docs.commands", ".select.station", ".extract")
	if got := p.MissingCommands("docs", p.Workflows["edit"]); len(got) != 1 || got[0] != "proofread" {
		t.Fatalf("missing commands: %v", got)
	}
	if got := p.MissingCommands("other", p.Workflows["edit"]); len(got) != 0 {
		t.Fatalf("other declares proofread: %v", got)
	}
	p.Members["docs"] = Member{DefaultWorkflow: "edit", Commands: map[string]string{"proofread": "lint"}}
	stations := p.Workflows["issue"].Stations
	stations["choose"] = Station{Action: "select", Select: Selection{Kind: "article", Station: "ready"}, Next: "test"}
	stations["test"] = Station{Action: "isolate", Extract: "draft"}
	// Reference errors are resolved; select and isolate are built (S22).
	if errs := p.Diagnose(nil).Errors(); len(errs) != 0 {
		t.Fatalf("expected no errors: %v", errs)
	}
}

func TestValidateRejectsUnbuiltStations(t *testing.T) {
	base := func(stations map[string]Station) Process {
		return Process{
			Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"test": "go test ./...", "pr": "sh pr.sh"}}}},
			AgentDeclarations: AgentDeclarations{
				Agents: map[string]Agent{
					"claude": {Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}},
				},
			},
			GateDeclarations: GateDeclarations{Gates: map[string]Gate{
				"scope": {Kind: "check", Builtin: "scope"},
			}},
			Workflows: map[string]Flow{"w": {Name: "w", Kind: "story", Prefix: "sto", Version: 1, Start: "s", Stations: stations}},
		}
	}
	// Declared outputs needing satelle attach -> error.
	p := base(map[string]Station{
		"s":    {Agent: "claude", Role: "dev", Worktree: true, Scope: Scope{Write: []string{"**"}}, Outputs: []string{"plan"}, Gates: []string{"scope"}, Failure: "s", Rounds: 2, Next: "done"},
		"done": {Terminal: true},
	})
	requireDiagnostics(t, p.Diagnose(nil).Errors(), `declares outputs (plan)`, "satelle attach")

	p = base(map[string]Station{
		"s":    {Agent: "claude", Role: "dev", Outputs: []string{"plan"}, Next: "done"},
		"done": {Terminal: true},
	})
	if errs := p.Diagnose(nil).Errors(); strings.Contains(errs.Error(), "worktree") || strings.Contains(errs.Error(), "outputs") {
		t.Fatalf("a tree-less agent station with outputs is reported unbuilt: %v", errs)
	}

	// An unknown action -> error naming what this build supports.
	p = base(map[string]Station{"s": {Action: "bogus", Next: "done"}, "done": {Terminal: true}})
	requireDiagnostics(t, p.Diagnose(nil).Errors(), `action "bogus" is not implemented`, "supported in this build: apply, rebase, select, merge, isolate, land")
	// The train's actions are built (S22), and the driver's rebase: satelle
	// serve performs them.
	for _, action := range []string{"apply", "rebase", "select", "merge", "isolate", "land"} {
		st := Station{Action: action, Next: "done"}
		if action == "select" {
			st.Select = Selection{Kind: "story", Station: "done"}
		}
		p = base(map[string]Station{"s": st, "done": {Terminal: true}})
		if errs := p.Diagnose(nil).Errors(); strings.Contains(errs.Error(), "not implemented") {
			t.Fatalf("built action %q reported unbuilt: %v", action, errs)
		}
	}
}

// AC4: each unbuilt-station diagnostic (outputs on a worktree station, an
// unbuilt action) states what satelle serve does: it holds the
// item once as not-built; it never claims items wait there forever.
func TestUnbuiltStationConsequenceMatchesServe(t *testing.T) {
	for name, st := range map[string]Station{
		"outputs": {Agent: "claude", Role: "dev", Worktree: true, Scope: Scope{Write: []string{"**"}}, Outputs: []string{"plan"}, Next: "done"},
		"action":  {Action: "bogus", Next: "done"},
	} {
		ds := diagnoseBuildSupport("w.toml", "s", "flow.stations[\"s\"]", st)
		if len(ds) == 0 {
			t.Fatalf("%s: no diagnostic", name)
		}
		for _, d := range ds {
			if !strings.Contains(d.Consequence, "holds each item that reaches it once as not-built") {
				t.Errorf("%s: consequence %q does not say serve holds the item once as not-built", name, d.Consequence)
			}
			if strings.Contains(d.Consequence, "forever") {
				t.Errorf("%s: consequence %q still says forever", name, d.Consequence)
			}
		}
	}
}

func TestValidateRejectsHarnessRuleFailures(t *testing.T) {
	makeProc := func(cmd string) Process {
		return Process{
			Repository: Repository{Name: "demo", Members: map[string]Member{
				"self": {Commands: map[string]string{"test": cmd}},
			}},
			AgentDeclarations: AgentDeclarations{Agents: map[string]Agent{
				"claude": {Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}},
			}},
			GateDeclarations: GateDeclarations{Gates: map[string]Gate{
				"scope": {Kind: "check", Builtin: "scope"},
				"unit":  {Kind: "check", Command: "test"},
			}},
			Workflows: map[string]Flow{"delivery": {
				Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
				Stations: map[string]Station{
					"code": {Agent: "claude", Role: "dev", Worktree: true, Scope: Scope{Write: []string{"**"}}, Commands: []string{"test"}, Gates: []string{"scope"}, Failure: "code", Rounds: 2, Next: "unit"},
					"unit": {Gates: []string{"unit"}, Failure: "code", Rounds: 2, Next: "done"},
					"done": {Terminal: true},
				},
			}},
		}
	}
	// D5: command substitution / chaining rejected on station commands.
	for _, bad := range []string{
		"XDG_CACHE_HOME=$(mktemp -d) go test ./...",
		"go vet ./... && go test ./...",
		"git push --force origin main",
	} {
		p := makeProc(bad)
		errs := p.Diagnose(nil).Errors()
		if len(errs) == 0 {
			t.Fatalf("accepted rejected station command %q", bad)
		}
		requireDiagnostics(t, errs, "members.self.commands.test")
	}
	// Clean single-argv template passes.
	if errs := makeProc("env XDG_CACHE_HOME=/var/tmp/xdg go test ./...").Diagnose(nil).Errors(); len(errs) != 0 {
		t.Fatalf("rejected valid command: %v", errs)
	}
}

func TestValidateRejectsUnexpandedLaunchPlaceholders(t *testing.T) {
	base := func(devLaunch, revLaunch []string) Process {
		return Process{
			Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"test": "go test ./..."}}}},
			AgentDeclarations: AgentDeclarations{
				Agents: map[string]Agent{
					"claude": {Harness: "claude", Family: "anthropic", Model: "opus", Launch: devLaunch},
					"gemini": {Harness: "agy", Family: "google", Model: "pro", ReadOnly: true, Launch: revLaunch},
				},
				Rosters: map[string][]string{"review": {"gemini"}},
			},
			GateDeclarations: GateDeclarations{Gates: map[string]Gate{
				"scope":  {Kind: "check", Builtin: "scope"},
				"review": {Kind: "judge", Skill: "code-review", Roster: "review", Panel: 1, Combine: "all"},
			}},
			Workflows: map[string]Flow{"delivery": {
				Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
				Stations: map[string]Station{
					"code":   {Agent: "claude", Role: "dev", Worktree: true, Scope: Scope{Write: []string{"**"}}, Gates: []string{"scope"}, Failure: "code", Rounds: 2, Next: "review"},
					"review": {Gates: []string{"review"}, Failure: "code", Rounds: 2, Next: "done"},
					"done":   {Terminal: true},
				},
			}},
		}
	}
	// Performer {model} is expanded; reviewer {prompt}/{session}/{settings} are expanded.
	p := base([]string{"claude", "-p", "{prompt}", "--model", "{model}", "--settings", "{settings}"}, []string{"agy", "-p", "{prompt}", "--session", "{session}"})
	if errs := p.Diagnose(nil).Errors(); len(errs) != 0 {
		t.Fatalf("valid placeholders rejected: %v", errs)
	}
	// D11: {model} in reviewer launch is NOT expanded by judge launcher -> error.
	p = base([]string{"claude", "-p", "{prompt}"}, []string{"agy", "--model", "{model}", "-p", "{prompt}"})
	requireDiagnostics(t, p.Diagnose(nil).Errors(), "agents.gemini.launch", "{model}", "judge launcher does not expand")

	// Unknown placeholder in performer launch -> error.
	p = base([]string{"claude", "-p", "{prompt}", "--flag", "{bogus}"}, []string{"agy", "-p", "{prompt}"})
	requireDiagnostics(t, p.Diagnose(nil).Errors(), "agents.claude.launch", "{bogus}")

	// Unknown placeholder in declared launcher -> error.
	p = base([]string{"claude", "-p", "{prompt}"}, []string{"agy", "-p", "{prompt}"})
	p.Launchers = map[string]any{"hc": []any{"hc", "run", "--name", "{unknown}", "{launch}"}}
	requireDiagnostics(t, p.Diagnose(nil).Errors(), "launchers.hc.start", "{unknown}")
}

func TestApprovalWithoutIndependentReviewerAgentIsError(t *testing.T) {
	// D12: when a person holds the approval role (so hasApprover is true) but no
	// independent reviewer agent in the roster holds it, the consequence is
	// "the approval cannot run" — that must be a SeverityError, never an advisory
	// that can be accepted away.
	p := Process{
		Repository: Repository{Name: "demo"},
		AgentDeclarations: AgentDeclarations{
			Agents: map[string]Agent{
				"claude": {Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}},
				"gemini": {Harness: "agy", Family: "google", ReadOnly: true, Launch: []string{"agy", "-p", "{prompt}"}},
			},
			Rosters: map[string][]string{"review": {"gemini"}},
		},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{
			"scope":   {Kind: "check", Builtin: "scope"},
			"review":  {Kind: "judge", Roster: "review", Skill: "code-review"},
			"approve": {Kind: "approval", Role: "reviewer"},
		}},
		Workflows: map[string]Flow{"delivery": {
			Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]Station{
				"code":   {Agent: "claude", Role: "developer", Worktree: true, Scope: Scope{Write: []string{"**"}}, Gates: []string{"scope"}, Failure: "code", Rounds: 2, Next: "review"},
				"review": {Gates: []string{"review", "approve"}, Failure: "code", Rounds: 2, Next: "done"},
				"done":   {Terminal: true},
			},
		}},
	}
	// Person holds reviewer, gemini does not -> hasApprover is true, but no independent reviewer agent.
	auth := Authority{
		"claude": {Roles: []string{"developer"}},
		"owner":  {Person: true, Roles: []string{"owner", "reviewer"}},
	}
	ds := p.Diagnose(auth)
	requireDiagnostics(t, ds.Errors(), "approval lacks an independent reviewer agent", "the approval cannot run")
	if strings.Contains(ds.Warnings().Error(), "the approval cannot run") {
		t.Fatalf("reported as warning instead of error: %v", ds.Warnings())
	}
	// Accepting every key still leaves the error unaccepted.
	rest, _ := ds.Unaccepted(func(string) bool { return true })
	if !rest.HasErrors() || !strings.Contains(rest.Errors().Error(), "the approval cannot run") {
		t.Fatalf("error was accepted away: %v", rest)
	}
}

// selectionProcess has story workflows delivery and other, both declaring
// approved (other declares no code), an article workflow edit that
// declares approved too, and a train ship selecting stories at approved
// from workflow (none when empty) and extracting to code.
func selectionProcess(workflow string) Process {
	story := func(name string, stations ...string) Flow {
		f := Flow{Name: name, Kind: "story", Prefix: "sto", Version: 1, Start: stations[0], Stations: map[string]Station{}}
		for i, st := range stations {
			next := "done"
			if i+1 < len(stations) {
				next = stations[i+1]
			}
			f.Stations[st] = Station{Next: next}
		}
		f.Stations["done"] = Station{Terminal: true}
		return f
	}
	edit := story("edit", "approved")
	edit.Kind, edit.Prefix = "article", "art"
	return Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"self": {}}},
		Workflows: map[string]Flow{
			"delivery": story("delivery", "code", "approved"),
			"other":    story("other", "approved"),
			"edit":     edit,
			"ship": {Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather",
				Stations: map[string]Station{
					"gather": {Action: "select", Select: Selection{Kind: "story", Workflow: workflow, Station: "approved"}, Next: "merge"},
					"merge":  {Action: "merge", Extract: "code", Next: "done"},
					"done":   {Terminal: true},
				}},
		},
	}
}

func selectionErrors(p Process) Diagnostics {
	var out Diagnostics
	for _, d := range p.Diagnose(nil).Errors() {
		if strings.Contains(d.Location, ".select") || strings.Contains(d.Location, ".extract") {
			out = append(out, d)
		}
	}
	return out
}

// AC3 (sto_b609940b): select.workflow must name a declared workflow of
// select.kind that declares the select station and the extract station.
func TestSelectWorkflowMustSupplyTheTrain(t *testing.T) {
	if errs := selectionErrors(selectionProcess("delivery")); len(errs) != 0 {
		t.Fatalf("a valid select.workflow reported: %v", errs)
	}
	for _, tc := range []struct {
		name, workflow, location, message string
		change                            func(p Process)
	}{
		{"undeclared", "nowhere", `stations["gather"].select.workflow`, `undeclared workflow "nowhere"`, nil},
		{"other kind", "edit", `stations["gather"].select.workflow`, `workflow "edit" is of kind "article", not "story"`, nil},
		{"lacks the extract station", "other", `stations["merge"].extract`, `workflow "other" declares no station "code"`, nil},
		{"lacks the select station", "delivery", `stations["gather"].select.station`, `workflow "delivery" declares no station "approved"`, func(p Process) {
			delete(p.Workflows["delivery"].Stations, "approved")
			code := p.Workflows["delivery"].Stations["code"]
			code.Next = "done"
			p.Workflows["delivery"].Stations["code"] = code
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := selectionProcess(tc.workflow)
			if tc.change != nil {
				tc.change(p)
			}
			errs := selectionErrors(p)
			requireDiagnostics(t, errs, tc.location, tc.message)
			if len(errs) != 1 {
				t.Fatalf("want one selection error, got %v", errs)
			}
		})
	}
}

// AC1: action = "rebase" is built: a rebase station placed before approval
// with return, rounds and next validates without a not-built error, and one
// that declares return without positive rounds (or a pull-request command,
// an agent or a review gate) fails validation.
func TestValidateAcceptsTheRebaseAction(t *testing.T) {
	proc := func(rebase Station) Process {
		return Process{
			Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"test": "go test ./...", "pr": "sh pr.sh"}}}},
			AgentDeclarations: AgentDeclarations{
				Agents: map[string]Agent{"claude": {Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}}},
			},
			GateDeclarations: GateDeclarations{Gates: map[string]Gate{
				"scope":  {Kind: "check", Builtin: "scope"},
				"test":   {Kind: "check", Command: "test"},
				"review": {Kind: "judge", Roster: "judges"},
			}},
			Workflows: map[string]Flow{"w": {Name: "w", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]Station{
				"code":     {Agent: "claude", Role: "dev", Worktree: true, Scope: Scope{Write: []string{"**"}}, Gates: []string{"scope"}, Failure: "code", Rounds: 2, Next: "update"},
				"update":   rebase,
				"approval": {Wait: "review", Next: "done"},
				"done":     {Terminal: true},
			}}},
		}
	}
	ok := proc(Station{Action: "rebase", Failure: "code", Rounds: 3, Next: "approval"})
	if errs := ok.Diagnose(nil).Errors(); strings.Contains(errs.Error(), "rebase") || strings.Contains(errs.Error(), "not implemented") {
		t.Fatalf("a well-formed rebase station failed validation: %v", errs)
	}
	gated := proc(Station{Action: "rebase", Gates: []string{"test"}, Failure: "code", Rounds: 3, Next: "approval"})
	if errs := gated.Diagnose(nil).Errors(); strings.Contains(errs.Error(), "rebase") {
		t.Fatalf("a rebase station with check gates failed validation: %v", errs)
	}
	for name, tc := range map[string]struct {
		st   Station
		want []string
	}{
		"no rounds":       {Station{Action: "rebase", Failure: "code", Next: "approval"}, []string{`stations["update"].rounds`, "without positive rounds"}},
		"gated no rounds": {Station{Action: "rebase", Gates: []string{"test"}, Failure: "code", Next: "approval"}, []string{"needs positive rounds"}},
		"pr command":      {Station{Action: "rebase", Command: "pr", Failure: "code", Rounds: 2, Next: "approval"}, []string{`action "rebase"`, "pull request is not built"}},
		"agent":           {Station{Action: "rebase", Task: "code", Failure: "code", Rounds: 2, Next: "approval"}, []string{"takes no agent"}},
		"review gate":     {Station{Action: "rebase", Gates: []string{"review"}, Failure: "code", Rounds: 2, Next: "approval"}, []string{"declares judge gate"}},
		"no next":         {Station{Action: "rebase", Failure: "code", Rounds: 2}, []string{"has no next station"}},
	} {
		t.Run(name, func(t *testing.T) {
			requireDiagnostics(t, proc(tc.st).Diagnose(nil).Errors(), tc.want...)
		})
	}
}

func TestAC2SelectWithoutWorkflowAcrossSourcesIsAnAdvisoryUntilItsRelease(t *testing.T) {
	ds := selectionProcess("").Diagnose(nil)
	if errs := selectionErrors(selectionProcess("")); len(errs) != 0 {
		t.Fatalf("an ambiguous selection is an error before its release: %v", errs)
	}
	var found Diagnostics
	for _, d := range ds.Warnings() {
		if d.Code() == AmbiguousSelection.Code {
			found = append(found, d)
		}
	}
	requireDiagnostics(t, found, `stations["gather"].select.workflow`, "ambiguous-selection", "delivery, other", "set select.workflow",
		"an error from release "+AmbiguousSelection.ErrorIn)
	if len(found) != 1 || found[0].ErrorIn != AmbiguousSelection.ErrorIn {
		t.Fatalf("want one ambiguous-selection advisory naming its release, got %v", found)
	}
}

// AC5 (sto_b609940b): one story workflow declaring approved needs no
// select.workflow; its extract station is checked on that workflow.
func TestSelectWithoutWorkflowFromTheOnlySource(t *testing.T) {
	p := selectionProcess("")
	delete(p.Workflows, "other")
	if errs := selectionErrors(p); len(errs) != 0 {
		t.Fatalf("a single-source train reported: %v", errs)
	}
	merge := p.Workflows["ship"].Stations["merge"]
	merge.Extract = "nowhere"
	p.Workflows["ship"].Stations["merge"] = merge
	requireDiagnostics(t, selectionErrors(p), `stations["merge"].extract`, `undeclared story station "nowhere"`)
}

// AC4: a member's category routing ([members.<m>.workflows]) is validated:
// an undeclared workflow, a workflow not of kind story, a workflow the member
// lacks a command for, and a category kinds/story.toml does not list are each
// reported at members.<m>.workflows.<category>.
func TestCategoryRoutingIsValidated(t *testing.T) {
	story := func(name string, cmds ...string) Flow {
		return Flow{Name: name, Kind: "story", Prefix: "sto", Version: 1, Start: "work",
			Stations: map[string]Station{"work": {Commands: cmds, Next: "done"}, "done": {Terminal: true}}}
	}
	p := Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{
			"self": {DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test ./..."}, Workflows: map[string]string{
				"feature": "delivery", "docs": "nowhere", "chore": "batch", "fix": "strict", "idea": "docs"}},
		}},
		Workflows: map[string]Flow{
			"delivery": story("delivery", "test"),
			"docs":     story("docs"),
			"strict":   story("strict", "lint"),
			"batch": {Name: "batch", Kind: "batch", Prefix: "bat", Version: 1, Start: "done",
				Stations: map[string]Station{"done": {Terminal: true}}},
		},
		Shapes: map[string]Shape{"story": {Categories: []string{"feature", "fix", "chore", "docs"}}},
	}
	errs := p.Diagnose(nil).Errors()
	requireDiagnostics(t, errs,
		`members.self.workflows.docs: undeclared workflow "nowhere"`,
		`members.self.workflows.chore: workflow "batch" carries kind "batch", not story`,
		`members.self.workflows.fix: workflow "strict" requires undeclared command "lint"`,
		`members.self.workflows.idea: category "idea" is not declared in kinds/story.toml`)
	if strings.Contains(errs.Error(), "members.self.workflows.feature") {
		t.Fatalf("a valid route was reported: %v", errs)
	}
	// With the entries corrected (and no categories declared, any is allowed), routing validates.
	p.Members["self"] = Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test ./...", "lint": "lint"},
		Workflows: map[string]string{"feature": "delivery", "docs": "docs", "fix": "strict", "idea": "docs"}}
	p.Shapes = nil
	if errs := p.Diagnose(nil).Errors(); strings.Contains(errs.Error(), "members.self.workflows") {
		t.Fatalf("valid routing reported: %v", errs)
	}
	if m := p.Members["self"]; !m.Selects("docs") || !m.Selects("delivery") || m.Selects("batch") {
		t.Fatal("Selects ignores category routes")
	}
}

// postLandProcess is a train workflow whose release station lands and
// whose rebuild station (st) runs a post-land command; member app declares
// land and rebuild.
func postLandProcess(stations map[string]Station) Process {
	all := map[string]Station{
		"gather":  {Action: "select", Select: Selection{Kind: "story", Station: "approved"}, Next: "merge"},
		"merge":   {Action: "merge", Extract: "code", Next: "release"},
		"release": {Action: "land", Command: "land", Next: "rebuild"},
		"done":    {Terminal: true},
	}
	for name, st := range stations {
		all[name] = st
	}
	return Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"app": {Commands: map[string]string{"land": "sh land.sh {sha}", "rebuild": "make build"}}}},
		Workflows: map[string]Flow{"release": {Name: "release", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: all},
			"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "approved", Stations: map[string]Station{
				"approved": {Wait: "candidate", Next: "done"}, "code": {Wait: "rework", Next: "approved"}, "done": {Terminal: true}}}},
	}
}

// AC1: a post-land station (action = "run", command, next, optional rounds)
// after land validates: run is a built action and its command is checked
// against the member's declared commands. It errors without command, before
// land, with an agent, task or worktree, with gates or a return, on a
// workflow that is not a train, or followed by a station that is neither
// terminal nor another run station; a land station's next is terminal or a
// run station.
func TestValidatePostLandCommandStation(t *testing.T) {
	if !slicesContains(BuiltActions, "run") {
		t.Fatalf("run is not in BuiltActions: %v", BuiltActions)
	}
	ok := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Rounds: 2, Next: "done"}})
	if errs := ok.Diagnose(nil).Errors(); len(errs) > 0 {
		t.Fatalf("a well-formed post-land station failed validation: %v", errs)
	}
	chained := postLandProcess(map[string]Station{
		"rebuild": {Action: "run", Command: "rebuild", Next: "notify"},
		"notify":  {Action: "run", Command: "land", Next: "done"},
	})
	if errs := chained.Diagnose(nil).Errors(); len(errs) > 0 {
		t.Fatalf("two post-land stations in a row failed validation: %v", errs)
	}
	for name, tc := range map[string]struct {
		stations map[string]Station
		want     []string
	}{
		"undeclared command": {map[string]Station{"rebuild": {Action: "run", Command: "publish", Next: "done"}},
			[]string{`stations["rebuild"].command`, `undeclared command "publish"`}},
		"no command": {map[string]Station{"rebuild": {Action: "run", Next: "done"}},
			[]string{`post-land station "rebuild" names no command`}},
		"before land": {map[string]Station{
			"merge":   {Action: "merge", Extract: "code", Next: "rebuild"},
			"rebuild": {Action: "run", Command: "rebuild", Next: "release"},
			"release": {Action: "land", Command: "land", Next: "done"}},
			[]string{`post-land station "rebuild" does not follow the land station`}},
		"agent": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Agent: "claude", Role: "dev", Next: "done"}},
			[]string{`action "run" at station "rebuild" is the driver's`}},
		"task": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Task: "code", Next: "done"}},
			[]string{`action "run" at station "rebuild" is the driver's`}},
		"worktree": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Worktree: true, Next: "done"}},
			[]string{`action "run" at station "rebuild" is the driver's`}},
		"return": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Failure: "merge", Rounds: 2, Next: "done"}},
			[]string{"declares gates, return or extract"}},
		"negative rounds": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Rounds: -1, Next: "done"}},
			[]string{"negative rounds"}},
		"back into the train": {map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "merge"}},
			[]string{`must be followed by another post-land station or the terminal station, not "merge"`}},
		"land into the train": {map[string]Station{"release": {Action: "land", Command: "land", Next: "merge"}, "rebuild": {Action: "run", Command: "rebuild", Next: "done"}},
			[]string{`land station "release" is followed by "merge"`}},
	} {
		t.Run(name, func(t *testing.T) {
			requireDiagnostics(t, postLandProcess(tc.stations).Diagnose(nil).Errors(), tc.want...)
		})
	}
	// Not a train: a story workflow cannot run a post-land command.
	p := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
	f := p.Workflows["delivery"]
	f.Stations = map[string]Station{"approved": {Action: "run", Command: "rebuild", Next: "done"}, "code": {Wait: "rework", Next: "approved"}, "done": {Terminal: true}}
	p.Workflows["delivery"] = f
	requireDiagnostics(t, p.Diagnose(nil).Errors(), `stands on a workflow that is not a train`)
	// The member that would run the workflow must declare the command.
	p = postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
	if missing := p.MissingCommands("app", p.Workflows["release"]); len(missing) != 0 {
		t.Fatalf("app declares every command, missing %v", missing)
	}
	p.Members["other"] = Member{Commands: map[string]string{"land": "sh land.sh"}}
	if missing := p.MissingCommands("other", p.Workflows["release"]); len(missing) != 1 || missing[0] != "rebuild" {
		t.Fatalf("a member without the post-land command misses %v, want [rebuild]", missing)
	}
}

// AC5: [driver] reload, restart and member validate cleanly when well
// formed, and are reported when not; the settings are policy substrate
// read through Driver.ReloadsOn, with no name compiled in.
func TestValidateDriverReloadSettings(t *testing.T) {
	p := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
	// AC5: restart set with reload unset raises no warning: the default
	// reload lists policy.
	for _, d := range []Driver{{}, {Restart: "2026-12-16"}, {Reload: []string{}}, {Reload: []string{"binary"}}, {Reload: []string{"binary", "policy"}, Restart: "2026-12-16", Member: "app"}} {
		p.Driver = d
		if ds := p.diagnoseDriverReload(); len(ds) > 0 {
			t.Fatalf("%+v: %v", d, ds)
		}
		if errs := p.Diagnose(nil).Errors(); len(errs) > 0 {
			t.Fatalf("%+v: %v", d, errs)
		}
	}
	if d := (Driver{Reload: []string{"binary"}}); !d.ReloadsOn(ReloadBinary) || d.ReloadsOn(ReloadPolicy) {
		t.Fatal("ReloadsOn does not follow the declared triggers")
	}
	// AC4: unset reload answers from the effective list (binary and
	// policy); reload = [] answers no for both.
	if d := (Driver{}); !d.ReloadsOn(ReloadBinary) || !d.ReloadsOn(ReloadPolicy) || d.ReloadDeclared() {
		t.Fatal("unset reload does not read as the default [binary, policy]")
	}
	if d := (Driver{Reload: []string{}}); d.ReloadsOn(ReloadBinary) || d.ReloadsOn(ReloadPolicy) || !d.ReloadDeclared() {
		t.Fatal("reload = [] does not opt out")
	}
	for _, tc := range []struct {
		d     Driver
		where string
		want  string
		sev   Severity
	}{
		{Driver{Reload: []string{"always"}}, "driver.reload[0]", `unknown reload trigger "always"`, SeverityError},
		{Driver{Reload: []string{"binary", "binary"}}, "driver.reload[1]", "listed twice", SeverityError},
		{Driver{Reload: []string{"policy"}, Restart: "a\nb"}, "driver.restart", "malformed restart", SeverityError},
		{Driver{Member: "nobody"}, "driver.member", `undeclared member "nobody"`, SeverityError},
		{Driver{Reload: []string{"binary"}, Restart: "1"}, "driver.restart", "restart is set but reload does not list policy", SeverityWarning},
		{Driver{Reload: []string{}, Restart: "1"}, "driver.restart", "restart is set but reload does not list policy", SeverityWarning},
	} {
		p.Driver = tc.d
		found := false
		for _, d := range p.Diagnose(nil) {
			if d.Location == tc.where && strings.Contains(d.Message, tc.want) && d.Severity == tc.sev {
				found = true
			}
		}
		if !found {
			t.Errorf("%+v: no %s %q at %s in %v", tc.d, tc.sev, tc.want, tc.where, p.Diagnose(nil))
		}
	}
}

// AC5: an unknown reload trigger's remedy says reload = [] turns
// re-execution off.
func TestUnknownReloadTriggerRemedyNamesTheOptOut(t *testing.T) {
	p := postLandProcess(nil)
	p.Driver = Driver{Reload: []string{"always"}}
	ds := p.diagnoseDriverReload()
	if len(ds) != 1 || !strings.Contains(ds[0].Suggestion, "reload = [] to turn re-execution off") {
		t.Fatalf("remedy: %+v", ds)
	}
}

func slicesContains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func TestAC4AMalformedApplyWaitNamesTheDefaultTenMinutes(t *testing.T) {
	ds := Driver{ApplyWait: "soon"}.diagnoseApplyWait()
	requireDiagnostics(t, ds, "driver.apply_wait", "malformed apply_wait", "after the default "+DefaultApplyWait.String())
	if DefaultApplyWait != 10*time.Minute || strings.Contains(ds.Error(), "30m") {
		t.Fatalf("AC4: the default is %s and the diagnostic reads %v", DefaultApplyWait, ds)
	}
}
