package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const leaseActionsWorkflow = "lease-ci.yml"

var _ = shapeCostProcess(func(p *kernel.Process) {
	p.Workflows["lease-actions"] = kernel.Flow{Name: "lease-actions", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "ci", Scope: kernel.Scope{Write: []string{"src/**"}}},
			"ci":   {Action: "run", Actions: leaseActionsWorkflow, Next: "done"},
			"done": {Terminal: true},
		}}
	p.Workflows["lease-records"] = kernel.Flow{Name: "lease-records", Kind: "story", Prefix: "sto", Version: 1, Start: "read",
		Stations: map[string]kernel.Station{
			"read": {Role: "developer", Agent: "claude", Next: "done"},
			"done": {Terminal: true},
		}}
})

func (r *costRun) leaseClaim(id string) (uint64, string) {
	r.t.Helper()
	rep := r.setup(r.driver, hub.Command{Op: factory.OpClaim, Item: id, For: "claude", DriverEpoch: r.driverEpoch})
	epoch := rep.Result.Item.Lease.Epoch
	return epoch, r.mint("claude", id, epoch)
}

func (r *costRun) leaseWorktree(id string, epoch uint64) {
	r.t.Helper()
	r.setup(r.driver, hub.Command{Op: factory.OpWorktree, Item: id, Epoch: epoch, DriverEpoch: r.driverEpoch, Branch: "story/" + id, Revision: strings.Repeat("a", 40)})
}

func (r *costRun) leaseOps() {
	base, tip, remote := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)

	shipped := r.storyOn("lease-actions", "lease shipped")
	epoch, agent := r.leaseClaim(shipped)
	r.leaseWorktree(shipped, epoch)
	launch, err := json.Marshal(map[string]string{"agent": "claude", "station": "code"})
	if err != nil {
		r.t.Fatal(err)
	}
	run := factory.Run{Session: "lease-shipped", Launcher: "headless", Driver: "nuc-driver:4242:lease"}
	r.command(r.driver, hub.Command{Op: factory.OpLaunch, Item: shipped, Epoch: epoch, DriverEpoch: r.driverEpoch, Dispatched: true, Act: &hub.Act{Run: &run, Launch: launch}})
	r.command(r.driver, hub.Command{Op: factory.OpRunState, Item: shipped, Epoch: epoch, DriverEpoch: r.driverEpoch, Dispatched: true, Act: &hub.Act{State: factory.RunLive, Group: 4243}})
	r.command(agent, hub.Command{Op: factory.OpBind, Item: shipped, Epoch: epoch, Origin: factory.Origin{Host: "nuc-driver", Session: "lease-shipped"}})
	r.command(agent, hub.Command{Op: factory.OpPush, Item: shipped, Epoch: epoch, To: tip})
	r.command(agent, hub.Command{Op: factory.OpPushed, Item: shipped, Epoch: epoch, To: tip})
	r.command(agent, hub.Command{Op: factory.OpPresent, Item: shipped, Epoch: epoch, Revision: tip})
	r.setup(r.driver, hub.Command{Op: factory.OpRunState, Item: shipped, Epoch: epoch, DriverEpoch: r.driverEpoch, Dispatched: true, Act: &hub.Act{State: factory.RunStopped}})
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	pre := factory.PreconditionOf(s, shipped)
	r.setup(r.driver, hub.Command{Op: hub.OpGateAdvance, Item: shipped, Epoch: pre.Epoch, DriverEpoch: r.driverEpoch, Act: &hub.Act{Pre: &pre}})
	dispatched := factory.ActionsRun{Item: shipped, Workflow: leaseActionsWorkflow, Commit: tip, Run: 7001, URL: "https://github.com/orbelle/satelle/actions/runs/7001"}
	r.command(r.driver, hub.Command{Op: factory.OpRunDispatched, DriverEpoch: r.driverEpoch, Args: leaseArgs(r.t, dispatched)})
	dispatched.Conclusion = factory.RunSuccess
	r.command(r.driver, hub.Command{Op: factory.OpRunConcluded, DriverEpoch: r.driverEpoch, Args: leaseArgs(r.t, dispatched)})

	diverged := r.story("lease diverged")
	epoch, agent = r.leaseClaim(diverged)
	r.leaseWorktree(diverged, epoch)
	r.setup(agent, hub.Command{Op: factory.OpPush, Item: diverged, Epoch: epoch, To: tip})
	r.command(agent, hub.Command{Op: "push.diverged", Item: diverged, Epoch: epoch, To: remote, Branch: "orphan/" + diverged + "-" + tip[:12]})
	r.command(agent, hub.Command{Op: factory.OpCannot, Item: diverged, Epoch: epoch, Evidence: "this host has no Go toolchain to build the story"})
	r.command(r.driver, hub.Command{Op: "lease.orphan", Item: diverged, Epoch: epoch, DriverEpoch: r.driverEpoch, Revision: tip, Branch: "orphan/" + diverged + "-" + tip[:12]})
	r.command(r.person, hub.Command{Op: factory.OpRetry, Item: diverged, Evidence: "a Go toolchain is installed on every host"})

	contained := r.story("lease contained")
	epoch, agent = r.leaseClaim(contained)
	r.leaseWorktree(contained, epoch)
	r.command(agent, hub.Command{Op: factory.OpContainment, Item: contained, Epoch: epoch, Evidence: `{"hook":"pre_bash","command":"rm -rf /etc/satelle","boundary":"/srv/factory"}`})

	steered := r.story("lease steered")
	rep := r.setup(r.person, hub.Command{Op: factory.OpClaim, Item: steered, Interactive: true})
	epoch = rep.Result.Item.Lease.Epoch
	r.setup(r.person, hub.Command{Op: factory.OpBind, Item: steered, Epoch: epoch, Origin: factory.Origin{Session: "lease-steered"}})
	r.command(r.person, hub.Command{Op: "renew.bound", Item: steered, Epoch: epoch, Origin: factory.Origin{Session: "lease-steered"}})
	r.setup(r.person, hub.Command{Op: factory.OpRelease, Item: steered, Epoch: epoch})

	read := r.storyOn("lease-records", "lease read")
	epoch, _ = r.leaseClaim(read)
	r.command(r.driver, hub.Command{Op: factory.OpCheckout, Item: read, Epoch: epoch, DriverEpoch: r.driverEpoch, Revision: base})
	r.setup(r.driver, hub.Command{Op: factory.OpRelease, Item: read, Epoch: epoch, DriverEpoch: r.driverEpoch})
}

func leaseArgs(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
