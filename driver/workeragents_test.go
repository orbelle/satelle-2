package driver

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AWorkerReportsEachDeclaredAgentAndOneNotInstalledThereAsMissing(t *testing.T) {
	d, f := reportingDriver(t, false)
	d.setDeclared(map[string]kernel.Agent{"claude": {Launch: []string{"claude"}}, "gemini": {Launch: []string{"gemini"}}})
	d.Installed = func(argv []string) bool { return slices.Equal(argv, []string{"claude"}) }
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.report(s, 4, 2, true, nil, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	workers := s.WorkerAgents(f.Now().UnixMilli())
	if len(workers) != 1 || workers[0].Host != "nuc" || len(workers[0].Agents) != 2 {
		t.Fatalf("AC1: the workers' agents %+v", workers)
	}
	claude, gemini := workers[0].Agents[0], workers[0].Agents[1]
	if claude.Agent != "claude" || claude.Availability != frame.AgentAvailable {
		t.Errorf("AC1: nuc reports claude %+v", claude)
	}
	if gemini.Agent != "gemini" || gemini.Availability != frame.AgentMissing || gemini.Cause != "not installed (gemini not found)" {
		t.Errorf("AC1: nuc reports gemini, not installed there, as %+v", gemini)
	}
}
