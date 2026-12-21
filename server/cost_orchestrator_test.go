package server_test

import (
	"encoding/json"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (r *costRun) orchestratorOps() {
	r.t.Helper()
	parallel := 12
	why, err := json.Marshal(map[string]string{"why": "measured", "harness": "claude", "rule": "no-lease"})
	if err != nil {
		r.t.Fatal(err)
	}
	r.command(r.driver, hub.Command{Op: hub.OpHostBatch, Batch: []hub.BatchEntry{
		{Report: &factory.DriverClaim{Host: "nuc-driver", Version: "test", Ready: true, MaxParallel: &parallel, Seq: 1}},
		{Observation: &factory.Observation{ID: "obs-batch", Op: factory.OpWouldRefuse, Item: "sess-1", At: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC), Evidence: why}},
	}})

	_, rep := r.command(r.driver, hub.Command{Op: factory.OpOrchestratorSweep})
	if s := r.driverState(); s.OrchestratorAllocation == nil {
		r.t.Errorf("AC1: orchestrator.sweep allocated no orchestrator role: %s", rep.Error)
	}

	args, err := json.Marshal(hub.OrchestratorArgs{Host: "nuc-orchestrator", Session: "measured"})
	if err != nil {
		r.t.Fatal(err)
	}
	_, rep = r.command(r.person, hub.Command{Op: factory.OpOrchestratorOpen, Args: args})
	if rep.Result == nil {
		r.t.Fatalf("AC1: orchestrator.open answered no result: %s", rep.Error)
	}
	grant, err := hub.ParseOrchestratorGrant(*rep.Result)
	if err != nil {
		r.t.Fatalf("AC1: %v", err)
	}
	r.command(grant.Token, hub.Command{Op: factory.OpOrchestratorRenew})
	r.command(grant.Token, hub.Command{Op: factory.OpOrchestratorClose})
	if s := r.driverState(); s.Orchestrators[grant.Principal] != nil {
		r.t.Errorf("AC1: orchestrator.close left session %s open", grant.Principal)
	}
}
