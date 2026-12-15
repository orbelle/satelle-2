package kernel

import (
	"strings"
	"testing"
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

func TestStationCommandNeedsAnEligibleMember(t *testing.T) {
	delivery := Flow{Name: "delivery", Kind: "story"}
	p := Process{Repository: Repository{Name: "f", Members: map[string]Member{
		"self": {},
		"app":  {DefaultWorkflow: "delivery", Commands: map[string]string{"vet": "go vet ./..."}},
		"lib":  {Commands: map[string]string{"test": "go test ./..."}},
	}}, Workflows: map[string]Flow{"delivery": delivery, "docs": {Name: "docs", Kind: "story"}}}
	// Declared, but only by a member whose stories run another workflow.
	requireDiagnostics(t, p.stationCommand("w.toml", "stations.code.commands[0]", "test", delivery), "declared by no member that can run workflow \"delivery\" (app)")
	if ds := p.stationCommand("w.toml", "l", "vet", delivery); len(ds) != 0 {
		t.Fatalf("an eligible member's command: %v", ds)
	}
	requireDiagnostics(t, p.stationCommand("w.toml", "l", "nobody", delivery), "undeclared command")
	if got := strings.Join(p.Eligible(delivery), ","); got != "app" {
		t.Fatalf("eligible %q", got)
	}
	// With no member default and one story workflow, every member can run it
	// (placement falls to the sole workflow of the kind, appendix A.2).
	p.Members["app"] = Member{Commands: map[string]string{"vet": "go vet ./..."}}
	p.Workflows = map[string]Flow{"delivery": delivery}
	if got := strings.Join(p.Eligible(delivery), ","); got != "app,lib,self" {
		t.Fatalf("sole workflow: %q", got)
	}
	if ds := p.stationCommand("w.toml", "l", "vet", delivery); len(ds) != 0 {
		t.Fatalf("a valid placement rejected: %v", ds)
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
			"review":  {Kind: "judge", Roster: "review", Skill: "review"},
			"approve": {Kind: "approval", Role: "reviewer"},
		}},
		Workflows: map[string]Flow{"draft": {
			Name: "draft", Kind: "draft", Prefix: "drf", Version: 1, Start: "edit",
			Stations: map[string]Station{
				"edit":   {Agent: "author", Role: "editor", Next: "review"},
				"review": {Gates: []string{"review", "approve"}, Failure: "edit", Rounds: 2},
			},
		}},
	}
	auth := Authority{"agent:author": {Roles: []string{"reviewer"}}, "person": {Person: true, Roles: []string{"editor"}}}
	ds := p.Diagnose(auth)
	requireDiagnostics(t, ds.Errors(), `lacks role "editor"`, "outside performer families", "non-performing approver")
	// Both causes are errors already; the advisory does not repeat them.
	if w := ds.Warnings(); strings.Contains(w.Error(), "no-independent-check") {
		t.Fatalf("advisory repeats an error: %v", w)
	}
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
	if errs := p.Diagnose(nil).Errors(); len(errs) > 0 {
		t.Fatal(errs)
	}
}
