package kernel

import (
	"strings"
	"testing"
)

func TestValidateReachabilityAndUnusedRoutes(t *testing.T) {
	flow := Flow{
		Start:    "intake",
		Required: []string{"hold"},
		Stations: map[string]Station{
			"intake":    {Next: "plan"},
			"plan":      {Next: "done", Failure: "hold"},
			"done":      {},
			"hold":      {},
			"spare":     {Next: "spareDone"},
			"spareDone": {},
		},
	}
	diags := Diagnose("workflow.json", flow)
	if errors := diags.Errors(); len(errors) != 0 {
		t.Fatalf("reachable required station rejected: %v", errors)
	}
	if warnings := diags.Warnings(); len(warnings) != 2 {
		t.Fatalf("expected unused route warnings, got %d: %v", len(warnings), warnings)
	}
	if err := Validate("workflow.json", flow); err != nil {
		t.Fatalf("Validate should ignore warnings: %v", err)
	}

	flow.Stations["plan"] = Station{Next: "done"}
	err := Validate("workflow.json", flow)
	if err == nil {
		t.Fatal("unreachable required hold accepted")
	}
	text := err.Error()
	for _, want := range []string{"workflow.json:flow.required[0]", "required station \"hold\" is not reachable", "consequence:", "repair:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostic missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "spare") {
		t.Fatalf("unused optional route was returned as blocking error:\n%s", text)
	}
}

func TestValidateMalformedRoutesAndChecks(t *testing.T) {
	flow := Flow{
		Start: "intake",
		Stations: map[string]Station{
			"intake": {
				Next:    "missing",
				Failure: "hold",
				Checks: []Check{
					{Field: "", Op: "present"},
					{Field: "intent", Op: "contains", Value: "work"},
					{Field: "ticket", Op: "matches", Value: "["},
				},
			},
			"hold": {},
		},
	}
	err := Validate("bad.json", flow)
	if err == nil {
		t.Fatal("malformed flow accepted")
	}
	text := err.Error()
	for _, want := range []string{
		`bad.json:flow.stations["intake"].next`,
		`bad.json:flow.stations["intake"].checks[0].field`,
		`bad.json:flow.stations["intake"].checks[1].op`,
		`bad.json:flow.stations["intake"].checks[2].value`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostic missing %q:\n%s", want, text)
		}
	}
}

func TestCheckFields(t *testing.T) {
	for _, empty := range []string{"", " \t\n", "\u2003"} {
		if CheckFields([]Check{{Field: "intent", Op: "present"}}, map[string]string{"intent": empty}) == nil {
			t.Fatalf("blank intent %q counted as present", empty)
		}
	}
	checks := []Check{
		{Field: "intent", Op: "present"},
		{Field: "result", Op: "equal", Value: "pass"},
		{Field: "ticket", Op: "matches", Value: `^SAT-[0-9]+$`},
	}
	if err := CheckFields(checks, map[string]string{"intent": "ship", "result": "pass", "ticket": "SAT-42"}); err != nil {
		t.Fatalf("valid fields rejected: %v", err)
	}
	err := CheckFields(checks, map[string]string{"intent": "ship", "result": "fail", "ticket": "oops"})
	if err == nil {
		t.Fatal("invalid fields accepted")
	}
	text := err.Error()
	for _, want := range []string{`checks[1]`, `must equal "pass"`, `checks[2]`, `must match`} {
		if !strings.Contains(text, want) {
			t.Fatalf("field diagnostic missing %q:\n%s", want, text)
		}
	}
	if err := CheckFields([]Check{{Field: "ticket", Op: "matches", Value: "["}}, nil); err == nil || !strings.Contains(err.Error(), "checks[0].value") {
		t.Fatalf("malformed check was not diagnosed precisely: %v", err)
	}
}

func TestRouteGuards(t *testing.T) {
	flow := Flow{
		Start: "plan",
		Stations: map[string]Station{
			"plan": {Next: "code", Failure: "hold"},
			"code": {},
			"hold": {},
		},
	}
	next, err := NextStation("workflow.json", flow, "plan", RouteNormal)
	if err != nil || next != "code" {
		t.Fatalf("normal route = %q, %v", next, err)
	}
	if err := GuardRoute("workflow.json", flow, "plan", "hold", RouteFailure); err != nil {
		t.Fatalf("failure route rejected: %v", err)
	}
	if err := GuardRoute("workflow.json", flow, "plan", "hold", RouteNormal); err == nil || !strings.Contains(err.Error(), "illegal normal route") {
		t.Fatalf("illegal normal route not rejected precisely: %v", err)
	}
	if _, err := NextStation("workflow.json", flow, "code", RouteNormal); err == nil || !strings.Contains(err.Error(), `flow.stations["code"].next`) {
		t.Fatalf("terminal route not diagnosed: %v", err)
	}
}

func TestRequire(t *testing.T) {
	auth := Authority{
		"worker":   {Roles: []string{"worker"}},
		"reviewer": {Roles: []string{"reviewer"}, Person: true},
	}
	if err := Require(auth, "worker", "worker"); err != nil {
		t.Fatalf("declared role rejected: %v", err)
	}
	for _, tc := range []struct {
		name, actor, role, want string
	}{
		{"unknown actor", "ghost", "worker", `authority["ghost"]`},
		{"unknown role", "worker", "admin", "role \"admin\" is not declared"},
		{"missing role", "worker", "reviewer", `authority["worker"].roles`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Require(auth, tc.actor, tc.role)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// AC5: resource belongs only on command checks and must be a usable slot name;
// satelle validate points at gates.<name>.resource otherwise.
func TestGateResourceValidation(t *testing.T) {
	p := Process{}
	p.Members = map[string]Member{"self": {Commands: map[string]string{"test": "go test ./..."}}}
	p.Rosters = map[string][]string{"review": {"judge"}}
	resourceErrors := func(g Gate) []Diagnostic {
		var out []Diagnostic
		for _, d := range p.diagnoseGate("gates.g", g) {
			if d.Severity == SeverityError && d.Location == "gates.g.resource" {
				out = append(out, d)
			}
		}
		return out
	}
	for _, g := range []Gate{
		{Kind: "check", Builtin: "fields", Fields: []Check{{Field: "intent", Op: "matches", Value: "x"}}, Resource: "r"},
		{Kind: "check", Builtin: "fields", Shape: true, Resource: "r"},
		{Kind: "check", Builtin: "scope", Resource: "r"},
		{Kind: "judge", Skill: "review", Roster: "review", Resource: "r"},
		{Kind: "approval", Role: "reviewer", Resource: "r"},
		{Kind: "word", Role: "owner", Resource: "r"},
		{Kind: "check", Command: "test", Resource: "   "},
		{Kind: "check", Command: "test", Resource: "go/test"},
		{Kind: "check", Command: "test", Resource: `go\test`},
		{Kind: "check", Command: "test", Resource: ".."},
	} {
		if len(resourceErrors(g)) != 1 {
			t.Errorf("AC5: %+v: want one error at gates.g.resource, got %+v", g, p.diagnoseGate("gates.g", g))
		}
	}
	for _, g := range []Gate{
		{Kind: "check", Command: "test"},
		{Kind: "check", Command: "test", Resource: "go-test"},
		{Kind: "check", Command: "test", Resource: "pr"},
	} {
		if ds := resourceErrors(g); len(ds) != 0 {
			t.Errorf("AC5: %+v: unexpected %+v", g, ds)
		}
	}
}

// AC3: [driver] max_reviewers defaults to a positive bound and satelle
// validate rejects a negative one.
func TestDriverMaxReviewers(t *testing.T) {
	if got := (Driver{}).ReviewLimit(); got != DefaultMaxReviewers || got < 1 {
		t.Fatalf("AC3: default review limit %d", got)
	}
	if got := (Driver{MaxReviewers: 3}).ReviewLimit(); got != 3 {
		t.Fatalf("AC3: declared review limit %d", got)
	}
	for _, n := range []int{-1, 0, 4} {
		p := Process{}
		p.Name = "x"
		p.Driver.MaxReviewers = n
		found := false
		for _, d := range p.Diagnose(Authority{}) {
			if d.Severity == SeverityError && d.Location == "driver.max_reviewers" {
				found = true
			}
		}
		if found != (n < 0) {
			t.Errorf("AC3: max_reviewers = %d: diagnosed %v", n, found)
		}
	}
}
