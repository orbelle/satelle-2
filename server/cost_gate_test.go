package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

var _ = shapeCostProcess(func(p *kernel.Process) {
	if p.Gates == nil {
		p.Gates = map[string]kernel.Gate{}
	}
	p.Gates["gate-check"] = kernel.Gate{Kind: "check", Mode: kernel.Enforce, Command: "gate-test"}
	p.Gates["gate-judge"] = kernel.Gate{Kind: "judge", Mode: kernel.Enforce, Skill: "gate-review", Roster: "gate-judges", Panel: 1}
	self := p.Members["self"]
	if self.Commands == nil {
		self.Commands = map[string]string{}
	}
	self.Commands["gate-test"] = "go test ./..."
	p.Members["self"] = self
	if p.Agents == nil {
		p.Agents = map[string]kernel.Agent{}
	}
	p.Agents["gate-gemini"] = kernel.Agent{Harness: "gemini", Family: "gate-google", Launch: []string{"gemini", "-p", "{prompt}"}}
	if p.Rosters == nil {
		p.Rosters = map[string][]string{}
	}
	p.Rosters["gate-judges"] = []string{"gate-gemini"}
	code := kernel.Station{Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"src/**"}}}
	checked := code
	checked.Gates, checked.Failure, checked.Rounds, checked.Next = []string{"gate-check"}, "gate-code", 3, "gate-review"
	p.Workflows["gate-review"] = kernel.Flow{Name: "gate-review", Kind: "story", Prefix: "sto", Version: 1, Start: "gate-code", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{
			"gate-code":   checked,
			"gate-review": {Gates: []string{"gate-judge"}, Failure: "gate-code", Rounds: 3, Next: "gate-done"},
			"gate-done":   {Terminal: true},
		}}
	ungated := code
	ungated.Next = "gate-rebase"
	p.Workflows["gate-rebase"] = kernel.Flow{Name: "gate-rebase", Kind: "story", Prefix: "sto", Version: 1, Start: "gate-code", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{
			"gate-code":   ungated,
			"gate-rebase": {Action: "rebase", Failure: "gate-code", Rounds: 3, Next: "gate-done"},
			"gate-done":   {Terminal: true},
		}}
})

const (
	gateBase     = "1111111111111111111111111111111111111111"
	gateTip      = "2222222222222222222222222222222222222222"
	gateMain     = "3333333333333333333333333333333333333333"
	gateMerge    = "4444444444444444444444444444444444444444"
	gateRevision = "5555555555555555555555555555555555555555"
)

func (r *costRun) gateBlob(content string) string {
	r.t.Helper()
	sum := sha256.Sum256([]byte(content))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if status, raw := r.send("PUT", "/v1/blobs/"+digest, r.person, []byte(content)); status/100 != 2 {
		r.t.Fatalf("blob %s: %d %s", digest, status, raw)
	}
	return digest
}

func (r *costRun) gateState() *factory.State {
	r.t.Helper()
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *costRun) gateClaim(id string) (uint64, string) {
	r.t.Helper()
	rep := r.setup(r.driver, hub.Command{Op: factory.OpClaim, Item: id, For: "claude", DriverEpoch: r.driverEpoch})
	epoch := rep.Result.Item.Lease.Epoch
	return epoch, r.mint("claude", id, epoch)
}

func (r *costRun) gatePresent(id string) {
	r.t.Helper()
	epoch, agent := r.gateClaim(id)
	r.setup(r.driver, hub.Command{Op: factory.OpWorktree, Item: id, Epoch: epoch, DriverEpoch: r.driverEpoch, Branch: "story/" + id, Revision: gateBase})
	r.setup(agent, hub.Command{Op: factory.OpPush, Item: id, Epoch: epoch, To: gateTip})
	r.setup(agent, hub.Command{Op: factory.OpPushed, Item: id, Epoch: epoch, To: gateTip})
	r.setup(agent, hub.Command{Op: factory.OpPresent, Item: id, Epoch: epoch, Revision: gateTip})
}

func (r *costRun) gateAct(op, id string, act hub.Act) hub.Command {
	r.t.Helper()
	s := r.gateState()
	if act.Pre == nil && op != hub.OpVerdict && op != hub.OpAdopt {
		pre := factory.PreconditionOf(s, id)
		act.Pre = &pre
	}
	return hub.Command{Op: op, Item: id, Epoch: s.Items[id].Epoch, DriverEpoch: r.driverEpoch, Act: &act}
}

func (r *costRun) gateOps() {
	digest, output := r.gateBlob("the gate-check gate"), r.gateBlob("the gate's output")
	policy := r.gateState().Policy.Revision

	reviewed := r.storyOn("gate-review", "gate checks, a judge's wait, a reconciliation and reviews")
	r.gatePresent(reviewed)
	check := factory.CheckResult{Gate: "gate-check", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: gateTip, Base: gateBase, Policy: policy,
		GateDigest: digest, Output: output, Command: "go test ./...", MS: 1200}
	r.command(r.driver, r.gateAct(hub.OpGateResults, reviewed, hub.Act{Results: []factory.CheckResult{check}}))
	r.command(r.driver, r.gateAct(hub.OpVerdict, reviewed, hub.Act{Station: "gate-review",
		Verdict: &factory.Verdict{Gate: "gate-judge", Result: "wait", Cause: "busy", Reset: "2026-12-16T10:00:00Z", Evidence: output}}))

	prior := r.gateState().Policy.Defs()
	r.applyProcess(*costProcess, gateRevision)
	s := r.gateState()
	plan, ok, err := factory.PlanReconcile(s, reviewed, s.Policy.Defs(), func(rev string) (factory.PolicyDefs, error) { return prior, nil })
	if err != nil || !ok {
		r.t.Fatalf("plan the reconciliation of %s: %v %v", reviewed, ok, err)
	}
	r.command(r.driver, r.gateAct(hub.OpReconcile, reviewed, hub.Act{Reconcile: &plan}))

	presented, ok := r.gateState().ReviewPresentation(reviewed)
	if !ok {
		r.t.Fatalf("%s has no presentation to review after its reconciliation", reviewed)
	}
	prompt, context := r.gateBlob("the review prompt"), r.gateBlob("the review context")
	judge := factory.CheckResult{Gate: "gate-judge", Kind: "judge", Mode: kernel.Enforce, Result: "pass", Revision: gateTip, Base: gateBase, Policy: gateRevision,
		GateDigest: digest, Output: output, Presented: presented.Seq, Round: 1,
		Reviews: []factory.ReviewAttempt{{Agent: "gate-gemini", Family: "gate-google", Session: "gate-review-1", Prompt: prompt, Context: context, Output: output, Result: "pass"}}}
	r.command(r.driver, r.gateAct(hub.OpGateReviews, reviewed, hub.Act{Results: []factory.CheckResult{judge}}))
	r.applyProcess(*costProcess, policy)

	rebased := r.storyOn("gate-rebase", "gate advance and rebase")
	r.gatePresent(rebased)
	r.command(r.driver, r.gateAct(hub.OpGateAdvance, rebased, hub.Act{}))
	merge := r.gateBlob("Merge made by the 'ort' strategy.")
	r.command(r.driver, r.gateAct(hub.OpRebase, rebased, hub.Act{Rebase: &factory.Rebase{Station: "gate-rebase", From: gateTip, Main: gateMain,
		Revision: gateMerge, Base: gateMain, Output: merge, Merged: true}}))

	conflicted := r.storyOn("gate-rebase", "gate rebase conflict")
	r.gatePresent(conflicted)
	r.setup(r.driver, r.gateAct(hub.OpGateAdvance, conflicted, hub.Act{}))
	conflict := r.gateBlob("CONFLICT (content): Merge conflict in src/main.go")
	r.command(r.driver, r.gateAct(hub.OpRebaseConflict, conflicted, hub.Act{Conflict: &factory.RebaseConflict{Station: "gate-rebase", From: gateTip,
		MainBranch: "main", Main: gateMain, Output: conflict, Paths: []string{"src/main.go"}}}))

	adopted := r.story("gate adopted session")
	epoch, _ := r.gateClaim(adopted)
	launch, _ := json.Marshal(map[string]string{"session": "gate-session-1", "launcher": "tmux"})
	r.setup(r.driver, hub.Command{Op: factory.OpLaunch, Dispatched: true, Item: adopted, Epoch: epoch, DriverEpoch: r.driverEpoch,
		Act: &hub.Act{Run: &factory.Run{Session: "gate-session-1", Launcher: "tmux", Driver: "nuc-driver:100:first"}, Launch: launch}})
	r.command(r.driver, r.gateAct(hub.OpAdopt, adopted, hub.Act{Driver: "nuc-driver:200:second", Cause: "the driver restarted"}))
	r.setup(r.driver, hub.Command{Op: factory.OpRunState, Dispatched: true, Item: adopted, Epoch: epoch, DriverEpoch: r.driverEpoch,
		Act: &hub.Act{State: factory.RunStopped, Cause: "the cost scenario ends the session"}})
	r.setup(r.driver, hub.Command{Op: factory.OpRelease, Item: adopted, Epoch: epoch, DriverEpoch: r.driverEpoch})
}
