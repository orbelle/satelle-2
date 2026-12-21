package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

const (
	trainMember      = "train-member"
	trainShip        = "train-ship"
	trainProcessFlow = "train-process"
	trainScope       = "train-scope"
	trainRunning     = "1111111111111111111111111111111111111111111111111111111111111111"
)

func trainRevision(n int) string { return fmt.Sprintf("%040x", 0x7a10000+n) }

func trainDigest(n int) string { return fmt.Sprintf("%064x", 0x7a20000+n) }

func (r *costRun) trainApplied() kernel.Process {
	r.t.Helper()
	p := *costProcess
	p.Workflows = map[string]kernel.Flow{}
	for name, flow := range costProcess.Workflows {
		flow.Stations = maps.Clone(flow.Stations)
		p.Workflows[name] = flow
	}
	p.Members, p.Gates, p.Schedules, p.Hooks = maps.Clone(p.Members), maps.Clone(p.Gates), maps.Clone(p.Schedules), maps.Clone(p.Hooks)
	p.RequestDeclarations.Policies = maps.Clone(p.RequestDeclarations.Policies)
	p.Agents, p.Rosters = maps.Clone(p.Agents), maps.Clone(p.Rosters)
	if p.Agents == nil {
		p.Agents = map[string]kernel.Agent{}
	}
	if p.Schedules == nil {
		p.Schedules = map[string]kernel.Schedule{}
	}
	for _, shape := range costLateShapes {
		shape(&p)
	}
	return p
}

func trainShape(p *kernel.Process) {
	if p.Gates == nil {
		p.Gates = map[string]kernel.Gate{}
	}
	p.Gates[trainScope] = kernel.Gate{Kind: "check", Builtin: "scope"}
	p.Gates["train-validate"] = kernel.Gate{Kind: "check", Builtin: "policy-validate"}
	p.Gates["train-approval"] = kernel.Gate{Kind: "approval", Role: "developer", Roster: "train-reviewers"}
	p.Agents["codex"] = kernel.Agent{Harness: "agy", Family: "google", ReadOnly: true, Launch: []string{"agy", "-p", "{prompt}"}}
	if p.Rosters == nil {
		p.Rosters = map[string][]string{}
	}
	p.Rosters["train-reviewers"] = []string{"codex"}
	for name, flow := range p.Workflows {
		for at, st := range flow.Stations {
			if st.Worktree && !slices.ContainsFunc(st.Gates, func(g string) bool { return p.Gates[g].Builtin == "scope" }) {
				st.Gates = append(slices.Clone(st.Gates), trainScope)
				flow.Stations[at] = st
			}
			if _, ok := p.Agents[st.Agent]; st.Agent != "" && !ok {
				p.Agents[st.Agent] = kernel.Agent{Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}}
			}
		}
		flow.Version++
		p.Workflows[name] = flow
	}
	for name, schedule := range p.Schedules {
		if schedule.Member == "" {
			schedule.Member = "self"
			p.Schedules[name] = schedule
		}
	}
	p.Members[trainMember] = kernel.Member{Commands: map[string]string{"train-land": "true", "train-install": "true", "train-release": "true"}}
	p.Workflows[trainShip] = kernel.Flow{Name: trainShip, Kind: "train-candidate", Prefix: "trc", Version: 1, Start: "train-gather",
		Stations: map[string]kernel.Station{
			"train-gather":  {Action: "select", Select: kernel.Selection{Kind: factory.StoryKind, Workflow: "delivery", Station: "code"}, Next: "train-merge"},
			"train-merge":   {Action: "merge", Extract: "code", Next: "train-land"},
			"train-land":    {Action: "land", Command: "train-land", Failure: "train-merge", Rounds: 1, Next: "train-install"},
			"train-install": {Action: "run", Command: "train-install", Settle: kernel.SettleUpgrade, Rounds: 2, Next: "train-done"},
			"train-done":    {Terminal: true},
		}}
	p.Workflows[trainProcessFlow] = kernel.Flow{Name: trainProcessFlow, Kind: factory.StoryKind, Prefix: "sto", Version: 1, Start: "train-release",
		Stations: map[string]kernel.Station{
			"train-release": {Command: "train-release", Gates: []string{"train-validate", "train-approval"}, Next: "train-apply"},
			"train-apply":   {Action: "apply", Next: "train-done"},
			"train-done":    {Terminal: true},
		}}
	p.Driver.Reload = []string{kernel.ReloadBinary}
	if p.RequestDeclarations.Policies == nil {
		p.RequestDeclarations.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{}
	}
	p.RequestDeclarations.Policies["train-owner"] = struct {
		Mode, Role string
		Version    int
	}{Mode: factory.FactoryStoppedPerson, Role: factory.OwnerRole, Version: 1}
}

func trainFiles(t *testing.T, p kernel.Process) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	put := func(name string, v any) {
		b, err := toml.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files[name] = b
	}
	put("satelle.toml", p.Repository)
	put("agents.toml", p.AgentDeclarations)
	put("gates.toml", p.GateDeclarations)
	put("requests.toml", p.RequestDeclarations)
	for name, flow := range p.Workflows {
		put(path.Join("workflows", name+".toml"), flow)
	}
	for kind, shape := range p.Shapes {
		put(path.Join("kinds", kind+".toml"), shape)
	}
	return files
}

func (r *costRun) trainPolicy(p kernel.Process) string {
	r.t.Helper()
	files := trainFiles(r.t, p)
	loaded, err := policy.LoadFiles(files, "")
	if err != nil {
		r.t.Fatalf("the train policy does not load: %v", err)
	}
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	if ds := loaded.Diagnose(s.Authority); ds.HasErrors() {
		r.t.Fatalf("the train policy does not validate: %v", ds.Errors())
	}
	tree, err := r.client(r.person).UploadPolicy(context.Background(), files)
	if err != nil {
		r.t.Fatal(err)
	}
	return tree
}

func (r *costRun) trainRenew() {
	r.t.Helper()
	r.setup(r.agent, hub.Command{Op: factory.OpRenew, Item: r.x, Epoch: r.epoch})
	r.setup(r.driver, hub.Command{Op: factory.OpDriverRenew, Epoch: r.driverEpoch, Driver: &factory.DriverClaim{Host: "nuc-driver", Version: "test"}})
}

func (r *costRun) trainPass(d time.Duration) {
	r.t.Helper()
	for step := 4 * time.Minute; d > 0; d -= step {
		r.advance(min(step, d))
		r.trainRenew()
	}
}

func (r *costRun) trainStory(title, workflow string, n int) string {
	r.t.Helper()
	rep := r.setup(r.person, hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: title, Member: trainMember, Workflow: workflow, Body: "## Intent\nA story the cost scenario's train carries."}})
	id := rep.Result.Item.ID
	r.setup(r.person, hub.Command{Op: factory.OpStoryConfirm, Item: id})
	if workflow != "delivery" {
		return id
	}
	rep = r.setup(r.driver, hub.Command{Op: factory.OpClaim, Item: id, For: "claude", DriverEpoch: r.driverEpoch})
	epoch := rep.Result.Item.Lease.Epoch
	agent := r.mint("claude", id, epoch)
	r.setup(r.driver, hub.Command{Op: factory.OpWorktree, Item: id, Epoch: epoch, DriverEpoch: r.driverEpoch, Branch: "story/" + id, Revision: trainRevision(0)})
	r.setup(agent, hub.Command{Op: factory.OpPush, Item: id, Epoch: epoch, To: trainRevision(n)})
	r.setup(agent, hub.Command{Op: factory.OpPushed, Item: id, Epoch: epoch, To: trainRevision(n)})
	r.setup(r.driver, hub.Command{Op: factory.OpRelease, Item: id, Epoch: epoch, DriverEpoch: r.driverEpoch})
	return id
}

func (r *costRun) trainStep(id string, epoch uint64, step factory.TrainStep) {
	r.t.Helper()
	r.setup(r.driver, hub.Command{Op: factory.OpTrainStep, Item: id, Epoch: epoch, Train: &step})
}

func (r *costRun) trainOpen(story string) string {
	r.t.Helper()
	rep := r.setup(r.driver, hub.Command{Op: factory.OpTrainOpen, Workflow: trainShip, Member: trainMember, Train: &factory.TrainStep{Step: factory.StepSelect, Stories: []string{story}}})
	return rep.Result.ID
}

func (r *costRun) trainLand(id string, epoch uint64, story string, n int) {
	r.t.Helper()
	r.trainStep(id, epoch, factory.TrainStep{Step: factory.StepMerged, Base: trainRevision(0), Revision: trainRevision(100 + n), Stories: []string{story}})
	r.trainStep(id, epoch, factory.TrainStep{Step: factory.StepLanded, Revision: trainRevision(100 + n)})
	r.trainStep(id, epoch, factory.TrainStep{Step: factory.StepRan, Revision: trainRevision(100 + n), Installed: trainDigest(n), Running: trainRunning})
}

func trainUpgrade(id string, n int, status string) string {
	b, _ := json.Marshal(factory.Upgrade{Host: "nuc-driver", From: trainRunning, To: trainDigest(n), Commit: trainRevision(100 + n), Candidate: id, Status: status})
	return string(b)
}

func (r *costRun) trainTip(rev, tree string, at *hub.Act) {
	r.t.Helper()
	r.setup(r.driver, hub.Command{Op: hub.OpApplyTip, Revision: rev, Branch: factory.DefaultBranch, Tree: tree, Act: at})
}

func (r *costRun) trainPending() *factory.PendingApply {
	r.t.Helper()
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	if s.Pending == nil {
		r.t.Fatal("no policy apply is pending")
	}
	return s.Pending
}

func (r *costRun) trainOps() {
	proc := r.trainApplied()
	trainShape(&proc)
	tree := r.trainPolicy(proc)
	r.command(r.person, hub.Command{Op: "policy.apply", Revision: trainRevision(1), Branch: factory.DefaultBranch, Tree: tree, WhenClear: true})

	a := r.trainStory("train a", "delivery", 11)
	_, rep := r.command(r.driver, hub.Command{Op: factory.OpTrainOpen, Workflow: trainShip, Member: trainMember, Train: &factory.TrainStep{Step: factory.StepSelect, Stories: []string{a}}})
	if rep.Result == nil {
		r.t.Fatalf("train.open: %s", rep.Error)
	}
	ca := rep.Result.ID
	r.setup(r.driver, hub.Command{Op: factory.OpRelease, Item: ca, Epoch: 1, DriverEpoch: r.driverEpoch})
	_, rep = r.command(r.driver, hub.Command{Op: factory.OpTrainClaim, Item: ca})
	if rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Lease == nil {
		r.t.Fatalf("train.claim: %s", rep.Error)
	}
	epoch := rep.Result.Item.Lease.Epoch
	r.command(r.driver, hub.Command{Op: factory.OpTrainStep, Item: ca, Epoch: epoch, Train: &factory.TrainStep{Step: factory.StepMerged, Base: trainRevision(0), Revision: trainRevision(111), Stories: []string{a}}})
	r.trainStep(ca, epoch, factory.TrainStep{Step: factory.StepLanded, Revision: trainRevision(111)})
	r.trainStep(ca, epoch, factory.TrainStep{Step: factory.StepRan, Revision: trainRevision(111), Installed: trainDigest(11), Running: trainRunning})
	r.command(r.driver, hub.Command{Op: factory.OpDriverUpgraded, Evidence: trainUpgrade(ca, 11, "")})
	r.command(r.driver, hub.Command{Op: factory.OpTrainCleaned, Item: ca})

	b := r.trainStory("train b", "delivery", 12)
	cb := r.trainOpen(b)
	r.trainLand(cb, 1, b, 12)
	r.command(r.driver, hub.Command{Op: factory.OpDriverRolledBack, Evidence: trainUpgrade(cb, 12, "1")})

	cd := r.setup(r.driver, hub.Command{Op: factory.OpTrainOpen, Workflow: trainShip, Member: trainMember}).Result.ID
	r.trainStep(cd, 1, factory.TrainStep{Step: factory.StepHold, Cause: "infrastructure", Why: "the cost scenario abandons this candidate"})
	r.command(r.person, hub.Command{Op: factory.OpTrainAbandon, Item: cd, Evidence: "the cost scenario abandons this candidate"})

	c := r.trainStory("train c", "delivery", 13)
	cc := r.trainOpen(c)
	r.trainLand(cc, 1, c, 13)

	p := r.trainStory("train process", trainProcessFlow, 0)
	r.setup(r.person, hub.Command{Op: "item.land", Item: p, Revision: trainRevision(20)})
	at := &hub.Act{Items: []string{p}}
	r.trainTip(trainRevision(2), tree, at)
	r.command(r.driver, hub.Command{Op: hub.OpApplyDrop, Act: &hub.Act{Seq: r.trainPending().Seq, Cause: "the cost scenario drops it"}})
	r.trainTip(trainRevision(3), tree, at)
	r.command(r.person, hub.Command{Op: factory.OpApplyCancel, Evidence: "the cost scenario cancels it"})
	r.command(r.driver, hub.Command{Op: hub.OpApplyTip, Revision: trainRevision(4), Branch: factory.DefaultBranch, Tree: tree, Act: at})
	r.command(r.driver, hub.Command{Op: hub.OpApplyStalled, Act: &hub.Act{Stalled: &factory.StalledApply{Cause: "the cost scenario stalls it", Repair: "nothing"}}})

	r.trainPass(factory.WaitBound + time.Minute)
	r.command(r.driver, hub.Command{Op: hub.OpUpgradeOverdue, Item: cc})
	r.command(r.driver, hub.Command{Op: hub.OpApplyOverdue, Act: &hub.Act{Seq: r.trainPending().Seq, Limit: time.Hour}})
	r.command(r.driver, hub.Command{Op: hub.OpApplyPending, Revision: trainRevision(4), Branch: factory.DefaultBranch, Tree: tree, Act: &hub.Act{}})
	r.command(r.person, hub.Command{Op: factory.OpCandidateClose, Item: cc, Evidence: "the cost scenario closes this landed candidate"})
	r.command(r.person, hub.Command{Op: factory.OpRequestClose, Item: r.raisedRequest(), Evidence: "the cost scenario closes this request"})
	if _, rep := r.command(r.driver, hub.Command{Op: hub.OpRequestMoot, DriverEpoch: r.driverEpoch, Act: &hub.Act{}}); rep.Result == nil || len(rep.Result.Closed) == 0 {
		r.t.Errorf("AC1: request.moot closed no request: %s", rep.Error)
	}
}

func (r *costRun) raisedRequest() string {
	r.t.Helper()
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == factory.RequestKind && it.Andon != nil && it.Andon.Asker == "satelle" && it.Andon.Status == "forwarded" && !it.Done && !it.Cancelled && !strings.HasPrefix(it.Andon.Cause, factory.FactoryStoppedCause+":") {
			return id
		}
	}
	r.t.Fatal("no open request raised by satelle other than a factory stop")
	return ""
}
