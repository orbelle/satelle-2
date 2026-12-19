package kernel

import (
	"strings"
	"testing"
)

func recoveryProcess() Process {
	p := Process{
		Workflows: map[string]Flow{"recovery": {Name: "recovery", Kind: "story", Prefix: "sto", Version: 1, Recovery: true, Start: "code",
			Stations: map[string]Station{
				"code":    {Task: "code", Worktree: true, Gates: []string{"scope"}, Next: "verify"},
				"verify":  {Gates: []string{"unit"}, Next: "review"},
				"review":  {Gates: []string{"review"}, Next: "present"},
				"present": {Terminal: true},
			}}},
	}
	p.Gates = map[string]Gate{"scope": {Kind: "check"}, "unit": {Kind: "check"}, "review": {Kind: "judge"}, "approve": {Kind: "approval"}}
	return p
}

func TestAC1ARecoveryWorkflowRunsOneAgentStationThenChecksAndReviewsToATerminalStation(t *testing.T) {
	p := recoveryProcess()
	if d := p.diagnoseRecovery("recovery.toml", p.Workflows["recovery"]); len(d) != 0 {
		t.Fatalf("AC1: a valid recovery workflow is diagnosed: %v", d)
	}
	cases := map[string]struct {
		change func(*Flow)
		want   string
	}{
		"an approval gate":       {func(f *Flow) { f.Stations["review"] = Station{Gates: []string{"approve"}, Next: "present"} }, "cannot run in a recovery"},
		"a second agent station": {func(f *Flow) { f.Stations["verify"] = Station{Task: "code", Next: "review"} }, "one agent station"},
		"a start with no tree":   {func(f *Flow) { f.Stations["code"] = Station{Task: "code", Next: "verify"} }, "starts at an agent station"},
		"a wait":                 {func(f *Flow) { f.Stations["verify"] = Station{Wait: "candidate", Next: "review"} }, "waits, acts"},
		"no terminal station":    {func(f *Flow) { f.Stations["review"] = Station{Gates: []string{"review"}} }, "end at a terminal station"},
		"no review":              {func(f *Flow) { f.Stations["review"] = Station{Gates: []string{"unit"}, Next: "present"} }, "no judge gate"},
	}
	for name, c := range cases {
		p := recoveryProcess()
		f := p.Workflows["recovery"]
		c.change(&f)
		d := p.diagnoseRecovery("recovery.toml", f)
		if len(d.Errors()) == 0 || !strings.Contains(d.Errors().Error(), c.want) {
			t.Errorf("AC1: %s: %v, want an error naming %q", name, d, c.want)
		}
	}
}

func TestAC1AProcessDeclaringTwoRecoveryWorkflowsIsRefused(t *testing.T) {
	p := recoveryProcess()
	if d := p.diagnoseRecoveryCount(); len(d) != 0 {
		t.Fatalf("AC1: one recovery workflow is diagnosed: %v", d)
	}
	second := p.Workflows["recovery"]
	second.Name = "recovery-b"
	p.Workflows["recovery-b"] = second
	d := p.Diagnose(nil)
	if len(d.Errors()) == 0 || !strings.Contains(d.Errors().Error(), "a factory declares at most one") || !strings.Contains(d.Errors().Error(), "recovery, recovery-b") {
		t.Fatalf("AC1: a process with two recovery workflows validates: %v", d)
	}
}
