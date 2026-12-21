package server_test

import (
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	driverReview = "driver-review"
	driverCheck  = "driver-check"
	driverFields = "driver-fields"
	driverAgent  = "driver-agent"
	driverFlow   = "driver-flow"
	driverQueue  = "driver-queue"
	driverEntry  = "driver-entry"
)

var _ = shapeCostProcess(func(p *kernel.Process) {
	p.Workflows[driverReview] = kernel.Flow{Name: driverReview, Kind: "story", Prefix: "sto", Version: 1, Start: driverCheck,
		Stations: map[string]kernel.Station{
			driverCheck:   {Gates: []string{driverFields}, Next: "driver-done"},
			"driver-done": {Terminal: true},
		}}
	p.Workflows[driverFlow] = kernel.Flow{Name: driverFlow, Kind: "story", Prefix: "sto", Version: 1, Start: driverEntry,
		Stations: map[string]kernel.Station{
			driverEntry:     {Gates: []string{driverFields}, Next: driverQueue},
			driverQueue:     {Role: "developer", Agent: "claude", Worktree: true, Next: "driver-flowed", Failure: driverEntry, Rounds: 3, Scope: kernel.Scope{Write: []string{"src/**"}}},
			"driver-flowed": {Terminal: true},
		}}
	if p.Gates == nil {
		p.Gates = map[string]kernel.Gate{}
	}
	p.Gates[driverFields] = kernel.Gate{Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}
	if p.Kaizen == nil {
		repeat := 2
		p.Kaizen = &kernel.KaizenSettings{Skill: "driver-kaizen", Roster: "driver-kaizen", Repeat: &repeat, Workflow: driverReview}
	}
	if p.Agents == nil {
		p.Agents = map[string]kernel.Agent{}
	}
	p.Agents["driver-kaizen-agent"] = kernel.Agent{Harness: "grok", Family: "driver-family", Launch: []string{"grok", "-p", "{prompt}"}}
	if p.Rosters == nil {
		p.Rosters = map[string][]string{}
	}
	p.Rosters["driver-kaizen"] = []string{"driver-kaizen-agent"}
	if p.Flow == nil {
		p.Flow = &kernel.FlowSettings{}
	}
	if p.Flow.Limits == nil {
		p.Flow.Limits = &kernel.FlowLimits{}
	}
	if p.Flow.Limits.Rounds == nil {
		p.Flow.Limits.Rounds = map[string]int{}
	}
	p.Flow.Limits.Rounds[driverEntry] = 1
	if p.Policies == nil {
		p.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{}
	}
	p.Policies["driver-stopped"] = struct {
		Mode, Role string
		Version    int
	}{Mode: factory.FactoryStoppedPerson, Role: factory.OwnerRole, Version: 1}
})

func (r *costRun) driverNow() time.Time { return time.UnixMilli(r.clock.Load()).UTC() }

func (r *costRun) driverState() *factory.State {
	r.t.Helper()
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *costRun) driverEpochOf(id string) uint64 {
	r.t.Helper()
	it := r.driverState().Items[id]
	if it == nil {
		r.t.Fatalf("no item %s", id)
	}
	return it.Epoch
}

func (r *costRun) driverBlob(text string) string {
	r.t.Helper()
	body := []byte(text)
	sum := factory.BlobDigest(body)
	if status, raw := r.send("PUT", "/v1/blobs/"+sum, r.person, body); status/100 != 2 {
		r.t.Fatalf("PUT blob %s: %d %s", sum, status, raw)
	}
	return sum
}

func (r *costRun) driverClaim(id string) uint64 {
	r.t.Helper()
	rep := r.setup(r.driver, hub.Command{Op: factory.OpClaim, Item: id, For: "claude", DriverEpoch: r.driverEpoch})
	if rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Lease == nil {
		r.t.Fatalf("claim %s: no lease", id)
	}
	return rep.Result.Item.Lease.Epoch
}

func (r *costRun) driverAct(op, id string, a hub.Act) {
	r.t.Helper()
	epoch := uint64(0)
	if id != "" {
		epoch = r.driverEpochOf(id)
	}
	_, rep := r.command(r.driver, hub.Command{Op: op, Item: id, Epoch: epoch, DriverEpoch: r.driverEpoch, Act: &a})
	if rep.Result != nil && !driverWrote(op, rep.Result) {
		r.t.Errorf("AC1: %s on %q answered without writing", op, id)
	}
}

func driverWrote(op string, res *hub.Result) bool {
	switch op {
	case hub.OpLapseUnavailable, hub.OpStoryFileRemoved, hub.OpSessionLogStored, hub.OpDriverUpdated, hub.OpDriverUpdateFailed, hub.OpHooksRepinned, hub.OpImprovementFailed, hub.OpPullRequest:
		return true
	case hub.OpImprovementFinding:
		return res.Improvement != nil && res.Improvement.Outcome != ""
	case hub.OpFlowLimit:
		return len(res.FlowLimits) > 0
	case hub.OpFactoryStopped:
		return res.Wrote && res.ID != ""
	}
	return res.Wrote
}

func (r *costRun) driverReviewed(title string) string {
	r.t.Helper()
	id := r.storyOn(driverReview, title)
	s := r.driverState()
	if it := s.Items[id]; !it.Done || !slices.Contains(s.ImprovementsDue(), id) {
		r.t.Fatalf("%s is not a done story due its improvement review: at %s", id, it.Station)
	}
	return id
}

func (r *costRun) driverOps() {
	r.t.Helper()
	output := r.driverBlob("driver cost: the session's output")

	held := r.story("driver hold")
	r.driverAct(hub.OpDriverHold, held, hub.Act{Station: "code", Cause: "the station is not built on this driver"})
	r.driverAct(hub.OpStoryFileRemoved, held, hub.Act{Path: "docs/stories/driver-hold.md"})
	r.driverAct(hub.OpPullRequest, held, hub.Act{PullRequest: &factory.PullRequest{Action: "opened", Revision: strings.Repeat("b", 40), Branch: "story/" + held, Body: output}})

	infrastructure := r.story("driver infrastructure")
	r.driverAct(hub.OpInfrastructureHold, infrastructure, hub.Act{Station: "code", Cause: "claude stayed unavailable past the bound", Agents: []string{"claude"}})

	waiting := r.story("driver wait")
	r.driverAct(hub.OpDriverWait, waiting, hub.Act{Station: "code", Cause: "no agent yet"})
	reset := r.driverNow().Add(time.Hour).Format(time.RFC3339)
	r.driverAct(hub.OpDriverWaitQuota, waiting, hub.Act{Station: "code", Cause: "claude cools until " + reset, Reset: reset})

	launch := r.story("driver launch")
	r.driverAct(hub.OpLaunchHold, launch, hub.Act{Station: "code", Cause: "the agent's executable is missing", Detail: map[string]any{"agents": "claude", "output": output}})
	r.driverAct(hub.OpLaunchRelease, launch, hub.Act{Cause: "the agent's executable is installed"})

	lapsed := r.story("driver lapse")
	epoch := r.driverClaim(lapsed)
	r.driverAct(hub.OpLapse, lapsed, hub.Act{Cause: factory.LapseEnded, Detail: map[string]any{"session": "driver-session"}})
	r.driverAct(hub.OpSessionLogStored, lapsed, hub.Act{SessionLog: &factory.SessionLog{Session: "driver-session", Epoch: epoch, Log: output, Bytes: len("driver cost: the session's output")}})

	unavailable := r.story("driver unavailable")
	r.driverClaim(unavailable)
	cooled := r.driverNow().Format(time.RFC3339)
	r.driverAct(hub.OpLapseUnavailable, unavailable, hub.Act{Unavailable: &factory.Unavailable{Agent: driverAgent, Cause: kernel.CauseQuota, Reset: cooled, Output: output, Exit: 1}})
	r.driverAct(hub.OpProbeUnavailable, unavailable, hub.Act{Station: "code", Unavailable: &factory.Unavailable{Agent: driverAgent, Cause: kernel.CauseQuota, Reset: cooled, Output: output, Exit: 1}})
	r.driverAct(hub.OpRecovered, unavailable, hub.Act{Station: "code", Recovered: &factory.Recovered{Agent: driverAgent, Probe: []string{driverAgent, "--version"}, Output: output}})

	r.driverAct(hub.OpDriverUpdated, "", hub.Act{Updated: &factory.DriverUpdated{From: "test", To: "test-next", Path: "/usr/local/bin/satelle"}})
	r.driverAct(hub.OpDriverUpdateFailed, "", hub.Act{UpdateFailed: &factory.DriverUpdateFailed{From: "test", Release: "test-next", Path: "/usr/local/bin/satelle", Error: "the self-test of test-next failed"}})
	r.driverAct(hub.OpHooksRepinned, "", hub.Act{Repinned: &factory.HooksRepinned{Checkout: "/srv/factory", Was: "/usr/local/bin/satelle-old", WasVersion: "test-old", Binary: "/usr/local/bin/satelle", Version: "test"}})

	reviewed := r.driverReviewed("driver reviewed")
	r.driverAct(hub.OpImprovementWait, reviewed, hub.Act{Cause: kernel.CauseBusy, Reason: "every agent of the roster is busy"})
	r.driverAct(hub.OpImprovementFinding, reviewed, hub.Act{Improvement: &factory.ImprovementReport{Agent: driverAgent, Output: output, Reply: factory.ImprovementReply{}}})
	failed := r.driverReviewed("driver review failed")
	r.driverAct(hub.OpImprovementFailed, failed, hub.Act{Failure: &factory.ImprovementFailure{Agent: driverAgent, Cause: "reply", Reason: "the reply is not an improvement finding", Output: output}})

	run := factory.CheckRun{Member: "self", Workflow: "driver-ci", Branch: "story/" + held, Run: 1, URL: "https://ci.example/driver-ci/1", Commit: strings.Repeat("b", 40), Conclusion: "failure", Failing: []string{"unit"}}
	r.driverAct(hub.OpCheckRun, "", hub.Act{CheckRun: &run})
	run.Run, run.Conclusion, run.Failing = 2, "success", nil
	r.setup(r.driver, hub.Command{Op: hub.OpCheckRun, DriverEpoch: r.driverEpoch, Act: &hub.Act{CheckRun: &run}})

	since := r.driverNow().Format(time.RFC3339)
	spell := factory.StoppedSpell{Since: since, Reason: "the hub stayed silent", Causes: []string{factory.StoppedHubSilent},
		Evidence: factory.StoppedEvidence{LastHubOK: since, HubMedianMS: 40, HubSamples: 3}}
	r.driverAct(hub.OpFactoryStopped, "", hub.Act{Spell: &spell})
	spell.Until = r.driverNow().Format(time.RFC3339)
	r.driverAct(hub.OpFactorySpell, "", hub.Act{Spell: &spell})

	rep := r.setup(r.person, hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "driver dependent", Workflow: "delivery",
		Body: "## Intent\nA story the cost scenario drives.\n\nDepends on: " + held + "."}})
	dependent := rep.Result.Item.ID
	r.setup(r.person, hub.Command{Op: factory.OpStoryConfirm, Item: dependent})
	r.driverAct(hub.OpDependencies, dependent, hub.Act{})

	flowing := r.storyOn(driverFlow, "driver flow")
	r.setup(r.person, hub.Command{Op: "item.return", Item: flowing, Evidence: "the entry checks run again"})
	r.driverAct(hub.OpFlowLimit, flowing, hub.Act{})
}
