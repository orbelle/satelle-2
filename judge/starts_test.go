package judge

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestRiskelleAC7TheWholeReportStillReachesTheApproverAfterTheItemIsReconciledToNewerPolicies(t *testing.T) {
	body := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	result := func(policy, revision string) factory.Event {
		return factory.Event{Operation: factory.OpGateResult, Subject: "sto_1", Station: "pr",
			Evidence: body(factory.CheckResult{Gate: "riskelle", Kind: "check", Result: "pass", Revision: revision, Policy: policy, Output: "report under " + policy})}
	}
	state := &factory.State{Items: map[string]*factory.Item{}, Events: []factory.Event{
		result("polA", "rev0"),
		result("polA", "rev1"),
		{Operation: factory.OpPresent, Subject: "sto_1", Station: "approval",
			Evidence: body(map[string]any{"revision": "rev1", "policy": "polB", "reconcile": true, "previous": "polA"})},
		{Operation: factory.OpPresent, Subject: "sto_1", Station: "approval",
			Evidence: body(map[string]any{"revision": "rev1", "policy": "polC", "reconcile": true, "previous": "polB"})},
		result("polX", "rev1"),
	}}
	flow := kernel.Flow{Start: "pr", Stations: map[string]kernel.Station{
		"pr":       {Gates: []string{"riskelle"}, Next: "approval"},
		"approval": {Gates: []string{"approve"}},
	}}
	p := &policy.Policy{Process: kernel.Process{GateDeclarations: kernel.GateDeclarations{Gates: map[string]kernel.Gate{
		"riskelle": {Kind: "check", Command: "riskelle", Report: kernel.ReportWhole},
		"approve":  {Kind: "approval"},
	}}}}
	for _, at := range []string{"polA", "polB", "polC"} {
		got := reportedChecks(state, p, flow, flow.Stations["approval"], "sto_1", factory.Presentation{Revision: "rev1", Policy: at})
		if len(got) != 1 || got[0].Output != "report under polA" {
			t.Fatalf("presented under %s: %+v", at, got)
		}
	}
	if got := reportedChecks(state, p, flow, flow.Stations["approval"], "sto_1", factory.Presentation{Revision: "rev1", Policy: "polD"}); len(got) != 0 {
		t.Fatalf("a policy the item was never reconciled to took the report: %+v", got)
	}
	if got := reportedChecks(state, p, flow, flow.Stations["approval"], "sto_1", factory.Presentation{Revision: "rev1", Policy: "polX"}); len(got) != 1 || got[0].Output != "report under polX" {
		t.Fatalf("the report under the presented policy: %+v", got)
	}
}
