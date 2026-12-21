package server_test

import (
	"maps"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const landFlow = "land-station"

func landProcess() kernel.Process {
	p := *costProcess
	p.Workflows, p.Members, p.Gates = maps.Clone(p.Workflows), maps.Clone(p.Members), maps.Clone(p.Gates)
	p.Agents, p.Rosters = maps.Clone(p.Agents), maps.Clone(p.Rosters)
	if p.Gates == nil {
		p.Gates = map[string]kernel.Gate{}
	}
	if p.Agents == nil {
		p.Agents = map[string]kernel.Agent{}
	}
	if p.Rosters == nil {
		p.Rosters = map[string][]string{}
	}
	self := p.Members["self"]
	self.Commands = maps.Clone(self.Commands)
	if self.Commands == nil {
		self.Commands = map[string]string{}
	}
	self.Commands["land-push"] = "git push origin HEAD:main"
	p.Members["self"] = self
	p.Gates["land-scope"] = kernel.Gate{Kind: "check", Builtin: "scope"}
	p.Gates["land-validate"] = kernel.Gate{Kind: "check", Builtin: "policy-validate"}
	p.Gates["land-approval"] = kernel.Gate{Kind: "approval", Role: "developer", Roster: "land-reviewers"}
	p.Agents["codex"] = kernel.Agent{Harness: "agy", Family: "google", ReadOnly: true, Launch: []string{"agy", "-p", "{prompt}"}}
	p.Rosters["land-reviewers"] = []string{"codex"}
	p.Workflows[landFlow] = kernel.Flow{Name: landFlow, Kind: "story", Prefix: "sto", Version: 1, Start: "land-code", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{
			"land-code": {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"src/**"}},
				Gates: []string{"land-scope", "land-validate"}, Failure: "land-code", Rounds: 3, Next: "land-review"},
			"land-review": {Gates: []string{"land-approval"}, Failure: "land-code", Rounds: 3, Next: "land-land"},
			"land-land":   {Action: "land", Command: "land-push", Failure: "land-code", Rounds: 3, Next: "land-apply"},
			"land-apply":  {Action: "apply", Next: "land-done"},
			"land-done":   {Terminal: true},
		}}
	return p
}

func stationLandCost(t *testing.T) map[string]routeCost {
	t.Helper()
	name := "POST /v1/command " + hub.OpStationLand
	r := runCostScenario(t, nil, []costGroup{(*costRun).landOps})
	c, ok := r.measured[name]
	if !ok {
		t.Fatalf("AC1: the station land scenario did not measure %s", name)
	}
	return map[string]routeCost{name: c}
}

func (r *costRun) landOps() {
	r.t.Helper()
	r.applyProcess(landProcess(), "6666666666666666666666666666666666666666")
	landed := r.storyOn(landFlow, "the primary lands a story at its land station")
	r.gatePresent(landed)
	digest, output := r.gateBlob("the land gates"), r.gateBlob("the gate passed")
	policy := r.gateState().Policy.Revision
	check := func(gate string) factory.CheckResult {
		return factory.CheckResult{Gate: gate, Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: gateTip, Base: gateBase,
			Policy: policy, GateDigest: digest, Output: output}
	}
	r.setup(r.driver, r.gateAct(hub.OpGateResults, landed, hub.Act{Results: []factory.CheckResult{check("land-scope"), check("land-validate")}}))
	if it := r.gateState().Items[landed]; it.Station != "land-review" {
		r.setup(r.driver, r.gateAct(hub.OpGateAdvance, landed, hub.Act{}))
	}
	presented, ok := r.gateState().ReviewPresentation(landed)
	if !ok {
		r.t.Fatalf("%s has no presentation to review", landed)
	}
	approval := check("land-approval")
	approval.Kind, approval.Presented, approval.Round = "approval", presented.Seq, 1
	approval.Reviews = []factory.ReviewAttempt{{Agent: "codex", Family: "google", Session: "land-review-1", Prompt: r.gateBlob("the land review prompt"),
		Context: r.gateBlob("the land review context"), Output: output, Result: "pass"}}
	r.setup(r.driver, r.gateAct(hub.OpGateReviews, landed, hub.Act{Results: []factory.CheckResult{approval}}))
	if it := r.gateState().Items[landed]; it.Station != "land-land" {
		r.t.Fatalf("%s reached %s, not its land station", landed, it.Station)
	}

	out := r.gateBlob("To origin: HEAD -> main")
	r.command(r.driver, r.gateAct(hub.OpStationLand, landed, hub.Act{Land: &factory.StationLand{Station: "land-land", Reviewed: gateTip,
		Landed: gateMerge, Output: out}}))
	if it := r.gateState().Items[landed]; it.Station != "land-apply" {
		r.t.Fatalf("AC1: the station land left %s at %s", landed, it.Station)
	}
}
