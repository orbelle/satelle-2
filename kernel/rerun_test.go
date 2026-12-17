package kernel

import "testing"

func TestAC1RerunNamesADeclaredCommandOnACommandCheck(t *testing.T) {
	p := Process{}
	p.Members = map[string]Member{"self": {Commands: map[string]string{"test": "go test ./...", "test-rerun": `go test -run "$SATELLE_TEST_RUN" "$SATELLE_TEST_PACKAGE"`}}}
	p.Rosters = map[string][]string{"review": {"judge"}}
	rerunErrors := func(g Gate) int {
		n := 0
		for _, d := range p.diagnoseGate("gates.g", g) {
			if d.Severity == SeverityError && d.Location == "gates.g.rerun" {
				n++
			}
		}
		return n
	}
	for _, g := range []Gate{
		{Kind: "check", Builtin: "scope", Rerun: "test-rerun"},
		{Kind: "judge", Skill: "review", Roster: "review", Rerun: "test-rerun"},
		{Kind: "check", Command: "test", Rerun: "missing"},
	} {
		if rerunErrors(g) != 1 {
			t.Errorf("AC1: %+v: want one error at gates.g.rerun, got %+v", g, p.diagnoseGate("gates.g", g))
		}
	}
	if g := (Gate{Kind: "check", Command: "test", Rerun: "test-rerun"}); rerunErrors(g) != 0 {
		t.Errorf("AC1: %+v: %+v", g, p.diagnoseGate("gates.g", g))
	}
	p.Gates = map[string]Gate{"unit": {Kind: "check", Command: "test", Rerun: "test-rerun"}}
	flow := Flow{Stations: map[string]Station{"unit": {Gates: []string{"unit"}}}}
	p.Members["other"] = Member{Commands: map[string]string{"test": "go test ./..."}}
	if missing := p.MissingCommands("other", flow); len(missing) != 1 || missing[0] != "test-rerun" {
		t.Errorf("AC1: a member lacking the rerun command cannot run the workflow: %v", missing)
	}
}
