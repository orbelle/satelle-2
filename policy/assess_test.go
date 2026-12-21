package policy

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const assessSatelle = `name = "f"
mode = "enforce"
[members.self]
default_workflow = "delivery"
commands = { test = "go test ./..." }
`

const assessAgents = `[agents.claude]
harness = "claude"
family = "anthropic"
suited_to = ["code"]
max_risk = "high"
launch = ["claude", "-p", "{prompt}"]
[agents.gemini]
harness = "agy"
family = "google"
read_only = true
launch = ["agy", "-p", "{prompt}"]
[rosters]
review = ["gemini"]
assessors = ["gemini"]
performers = ["claude"]
`

const assessRequests = `[policies.risky-approval]
mode = "approval"
role = "operator"
version = 1
[policies.ask]
mode = "decision"
role = "operator"
version = 1
`

const assessGates = `[gates]
story-shape = { kind = "check", builtin = "fields", fields = [{ field = "title", op = "present" }] }
risk = { kind = "assess", skill = "riskelle", roster = "assessors", panel = 1 }
unit = { kind = "check", command = "test" }
scope = { kind = "check", builtin = "scope" }
cold-review = { kind = "judge", skill = "code-review", roster = "review", panel = 1, combine = "all" }
approve = { kind = "approval", role = "reviewer" }
word = { kind = "word", role = "operator" }
`

const assessFlow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"
[stations]
backlog = { gates = ["story-shape", "risk"], return = "backlog", rounds = 2, next = "code" }
approval = { gates = ["cold-review", "approve"], return = "code", rounds = 3, next = "done" }
done = { terminal = true }
[stations.code]
role = "developer"
task = "code"
risk = "medium"
worktree = true
scope.write = ["**"]
commands = ["test"]
gates = ["scope", "unit"]
return = "code"
rounds = 3
next = "approval"
`

const assessLevels = `[risk.levels.normal]
at_raise = "proceed"
at_approval = "proceed"
[risk.levels.high]
at_raise = "return"
at_approval = "andon"
request = "risky-approval"
selection = "high"
`

var assessAuth = kernel.Authority{
	"claude": {Roles: []string{"developer"}},
	"gemini": {Roles: []string{"reviewer"}},
	"olive":  {Person: true, Roles: []string{"operator"}},
}

func assessPolicy(t *testing.T, edit func(files map[string]string)) kernel.Diagnostics {
	t.Helper()
	files := map[string]string{"satelle.toml": assessSatelle, "agents.toml": assessAgents, "gates.toml": assessGates,
		"requests.toml": assessRequests, "workflows/delivery.toml": assessFlow + assessLevels}
	if edit != nil {
		edit(files)
	}
	raw := map[string][]byte{}
	for k, v := range files {
		raw[k] = []byte(v)
	}
	p, err := LoadFiles(raw, "r1")
	if err != nil {
		t.Fatal(err)
	}
	return p.Diagnose(assessAuth)
}

func TestAssessAC1AC2AGateAtStartWithAnIndependentRosterValidates(t *testing.T) {
	if errs := assessPolicy(t, nil).Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestAssessAC2ARosterOfOnlyPerformerFamiliesIsAValidateErrorNamingGateAndRoster(t *testing.T) {
	errs := assessPolicy(t, func(f map[string]string) {
		f["gates.toml"] = strings.Replace(f["gates.toml"], `roster = "assessors"`, `roster = "performers"`, 1)
	}).Errors()
	if len(errs) != 1 || !strings.Contains(errs.Error(), `assess gate "risk"`) || !strings.Contains(errs.Error(), `roster "performers"`) {
		t.Fatalf("errors: %v", errs)
	}
}

func TestAssessAC1AnAssessGateAwayFromTheStartIsAnError(t *testing.T) {
	errs := assessPolicy(t, func(f map[string]string) {
		f["workflows/delivery.toml"] = strings.Replace(f["workflows/delivery.toml"], `gates = ["cold-review", "approve"]`, `gates = ["cold-review", "approve", "risk"]`, 1)
	}).Errors()
	if !strings.Contains(errs.Error(), "not at the start station backlog") {
		t.Fatalf("errors: %v", errs)
	}
}

func TestAssessAC9AndonNeedsARequestPolicyOfModeApproval(t *testing.T) {
	errs := assessPolicy(t, func(f map[string]string) {
		f["workflows/delivery.toml"] = strings.Replace(f["workflows/delivery.toml"], `request = "risky-approval"`, `request = "ask"`, 1)
	}).Errors()
	if len(errs) != 1 || !strings.Contains(errs.Error(), "risk.levels.high.request") {
		t.Fatalf("errors: %v", errs)
	}
	errs = assessPolicy(t, func(f map[string]string) {
		f["workflows/delivery.toml"] = strings.Replace(f["workflows/delivery.toml"], `at_raise = "return"`, `at_raise = "redo"`, 1)
	}).Errors()
	if len(errs) != 1 || !strings.Contains(errs.Error(), `unknown at_raise "redo"`) {
		t.Fatalf("errors: %v", errs)
	}
}

func TestAssessAC10APolicyWithoutAssessmentOrLevelsValidatesUnchanged(t *testing.T) {
	errs := assessPolicy(t, func(f map[string]string) {
		f["workflows/delivery.toml"] = strings.Replace(assessFlow, `gates = ["story-shape", "risk"]`, `gates = ["story-shape"]`, 1)
	}).Errors()
	if len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestAssessAC10ThreeLevelsAndAPersonsWordAtApprovalValidate(t *testing.T) {
	errs := assessPolicy(t, func(f map[string]string) {
		f["workflows/delivery.toml"] = strings.Replace(assessFlow, `gates = ["cold-review", "approve"]`, `gates = ["cold-review", "approve", "word"]`, 1) + `[risk.levels.low]
at_raise = "proceed"
[risk.levels.elevated]
at_raise = "proceed"
selection = "medium"
[risk.levels.severe]
at_raise = "return"
`
	}).Errors()
	if len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestAssessAC4SkillFrontMatterDeclaresLevelsFactorsAndPaths(t *testing.T) {
	sr, err := kernel.ParseSkillRisk("+++\nrubric = [\"x\"]\nlevels = [\"normal\", \"high\"]\nfactors = [\"blast\", \"testing\"]\npaths = \"Files likely touched\"\n+++\nRate it.\n")
	if err != nil || sr.Highest() != "high" || sr.Rank("normal") != 0 || len(sr.Factors) != 2 || sr.Paths != "Files likely touched" {
		t.Fatalf("%+v %v", sr, err)
	}
	if _, err := kernel.ParseSkillRisk("+++\nlevels = [\"high\", \"high\"]\n+++\n"); err == nil {
		t.Fatal("a level declared twice parsed")
	}
}

func TestRiskelleAC7ReportWholeIsOnlyForACommandCheck(t *testing.T) {
	if errs := assessPolicy(t, func(f map[string]string) {
		f["gates.toml"] = strings.Replace(f["gates.toml"], `unit = { kind = "check", command = "test" }`, `unit = { kind = "check", command = "test", report = "whole" }`, 1)
	}).Errors(); len(errs) != 0 {
		t.Fatalf("report = whole on a command check: %v", errs)
	}
	for _, edit := range []string{
		`unit = { kind = "check", command = "test", report = "tail" }`,
		`unit = { kind = "check", command = "test" }` + "\nreported = { kind = \"check\", builtin = \"scope\", report = \"whole\" }",
	} {
		errs := assessPolicy(t, func(f map[string]string) {
			f["gates.toml"] = strings.Replace(f["gates.toml"], `unit = { kind = "check", command = "test" }`, edit, 1)
		}).Errors()
		if len(errs) != 1 || !strings.Contains(errs.Error(), ".report") {
			t.Fatalf("%s: %v", edit, errs)
		}
	}
}
