package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	storyLandFlow   = "story-land"
	storyUpdateFlow = "story-update"
	storyDecide     = "story-decide"
	storyAct        = "story-act"
)

var (
	storyRecovered = strings.Repeat("1", 40)
	storyMerged    = strings.Repeat("2", 40)
	storyLanded    = strings.Repeat("3", 40)
	storyPublished = strings.Repeat("4", 40)
)

var _ = shapeCostProcess(func(p *kernel.Process) {
	p.Workflows[storyUpdateFlow] = kernel.Flow{Name: storyUpdateFlow, Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "update",
		Stations: map[string]kernel.Station{
			"update": {Action: "update", Next: "done"},
			"done":   {Terminal: true},
		}}
	if p.Schedules == nil {
		p.Schedules = map[string]kernel.Schedule{}
	}
	p.Schedules[storyUpdateFlow] = kernel.Schedule{Workflow: storyUpdateFlow, Every: "1d", Moved: true}
	if p.Policies == nil {
		p.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{}
	}
	p.Policies[storyDecide] = struct {
		Mode, Role string
		Version    int
	}{Mode: "decision", Role: factory.OwnerRole, Version: 1}
	p.Policies[storyAct] = struct {
		Mode, Role string
		Version    int
	}{Mode: "person", Role: factory.OwnerRole, Version: 1}
	if p.Flow == nil {
		p.Flow = &kernel.FlowSettings{}
	}
	p.Flow.StaleAfter = "1m"
})

var _ = shapeLateCostProcess(func(p *kernel.Process) {
	p.Workflows[storyLandFlow] = kernel.Flow{Name: storyLandFlow, Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "land",
		Stations: map[string]kernel.Station{
			"land":  {Command: "land", Gates: []string{"story-validate", "story-approval"}, Next: "apply", Mode: kernel.Enforce},
			"apply": {Action: "apply", Next: "done", Failure: "land"},
			"done":  {Terminal: true},
		}}
	p.Schedules[storyLandFlow] = kernel.Schedule{Workflow: storyLandFlow, Every: "1d"}
	if p.Gates == nil {
		p.Gates = map[string]kernel.Gate{}
	}
	p.Gates["story-validate"] = kernel.Gate{Kind: "check", Builtin: "policy-validate"}
	p.Gates["story-approval"] = kernel.Gate{Kind: "approval", Role: "developer", Roster: "story-reviewers"}
	p.Agents["codex"] = kernel.Agent{Harness: "agy", Family: "google", ReadOnly: true, Launch: []string{"agy", "-p", "{prompt}"}}
	if p.Rosters == nil {
		p.Rosters = map[string][]string{}
	}
	p.Rosters["story-reviewers"] = []string{"codex"}
	self := p.Members["self"]
	self.Commands = maps.Clone(self.Commands)
	if self.Commands == nil {
		self.Commands = map[string]string{}
	}
	self.Commands["land"] = "true"
	p.Members["self"] = self
})

func (r *costRun) storyOps() {
	r.storyPeopleOps()
	r.storyLifecycleOps()
	r.storyRequestOps()
	r.storyLeaseOps()
	r.storyTaskOps()
}

func (r *costRun) storyRaised(title string, story factory.StoryFile) string {
	r.t.Helper()
	story.Title, story.Body = title, "## Intent\nA story the cost scenario drives."
	return r.setup(r.person, hub.Command{Op: "story.new", Story: &story}).Result.ID
}

func (r *costRun) storyBlob(body string) (string, int64) {
	r.t.Helper()
	sum := sha256.Sum256([]byte(body))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if status, raw := r.send("PUT", "/v1/blobs/"+digest, r.person, []byte(body)); status/100 != 2 {
		r.t.Fatalf("put blob %s: %d %s", digest, status, raw)
	}
	return digest, int64(len(body))
}

func (r *costRun) storyArgs(v any) json.RawMessage {
	r.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		r.t.Fatal(err)
	}
	return raw
}

func (r *costRun) storyPeopleOps() {
	r.command(r.person, hub.Command{Op: "principal.add", Item: "story-agent", Grant: &kernel.Principal{Roles: []string{"developer"}}})
	_, rep := r.command(r.person, hub.Command{Op: "token.add", Item: "story-agent"})
	if rep.Result == nil || rep.Result.Token == "" {
		r.t.Fatalf("token.add returned no token: %s", rep.Error)
	}
	sum := sha256.Sum256([]byte(rep.Result.Token))
	r.command(r.person, hub.Command{Op: "token.ls"})
	r.command(r.person, hub.Command{Op: "token.rm", Item: hex.EncodeToString(sum[:])})
}

func (r *costRun) storyLifecycleOps() {
	draft := r.storyRaised("story-draft", factory.StoryFile{})
	r.command(r.person, hub.Command{Op: factory.OpStoryRevise, Evidence: "a clearer title",
		Story: &factory.StoryFile{ID: draft, Title: "story-draft, revised", Body: "## Intent\nA story the cost scenario revises."}})
	r.command(r.person, hub.Command{Op: factory.OpStoryConfirm, Item: draft})

	bootstrap := r.storyRaised("story-bootstrap", factory.StoryFile{Origin: factory.OriginBootstrap})
	r.command(r.person, hub.Command{Op: "story.done", Item: bootstrap, Revision: storyLanded})

	unplaced := r.storyRaised("story-unplaced", factory.StoryFile{})
	r.command(r.person, hub.Command{Op: factory.OpStoryClose, Item: unplaced, Revision: storyLanded, Evidence: "it landed outside the factory"})

	recovered := r.story("story-recovered")
	r.command(r.person, hub.Command{Op: factory.OpStoryRecovered, Item: recovered, Recovery: &factory.Recovery{
		Story: recovered, Member: "self", Workflow: "delivery", Step: "present",
		Request:  factory.RecoveryRequest{ID: "rcv_0a1b2c3d", Kind: "approval", Approver: "bob"},
		Revision: storyRecovered,
		Sessions: []factory.RecoverySession{{Agent: "claude", Family: "anthropic", Epoch: 1, Revision: storyRecovered}},
		Checks:   []factory.CheckResult{{Gate: "unit", Kind: "check", Result: "pass", Mode: kernel.Enforce, Revision: storyRecovered}},
		Reviews: []factory.CheckResult{{Gate: "review", Kind: "judge", Result: "pass", Mode: kernel.Enforce, Revision: storyRecovered,
			Reviews: []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Result: "pass"}}}},
		PullRequest: &factory.PullRequest{Action: "open", Revision: storyRecovered, Branch: "recovery/" + recovered},
		Merged:      storyMerged}})

	history, _ := r.storyBlob("the 1.x history of story-imported")
	r.command(r.person, hub.Command{Op: factory.OpStoryImport, Imports: []factory.Import{{V1ID: "story-imported", Title: "story-imported",
		Member: "self", Status: factory.StateDone, History: history}}})

	queued := r.story("story-queued")
	r.command(r.person, hub.Command{Op: factory.OpStoryStale, Args: r.storyArgs(factory.StaleSettle{Answer: factory.StaleKeep, IDs: []string{queued}, Why: "still wanted"})})

	r.command(r.person, hub.Command{Op: "advisory.accept", Item: "story-advisory@.satelle/workflows/delivery.toml:1", Evidence: "the cost scenario accepts it"})
}

func (r *costRun) storyRequestOps() {
	_, rep := r.command(r.person, hub.Command{Op: "request.ask", Ask: &factory.AskFile{Kind: "decision", Policy: storyDecide,
		Question: "keep or drop story-decided?", Options: []factory.AndonOption{{ID: "keep"}, {ID: "drop"}}}})
	if rep.Result == nil || rep.Result.ID == "" {
		r.t.Fatalf("request.ask returned no request: %s", rep.Error)
	}
	r.command(r.person, hub.Command{Op: "request.answer", Item: rep.Result.ID, Answer: "keep"})

	cancelled := r.story("story-cancelled")
	why := "the cost scenario cancels it"
	act := r.setup(r.person, hub.Command{Op: "request.ask", Ask: &factory.AskFile{Kind: "action", Policy: storyAct,
		Question: "cancel " + cancelled + "?", Why: why, Act: []string{"story", "cancel", cancelled, "--why", why}}}).Result.ID
	r.command(r.person, hub.Command{Op: factory.OpRequestAct, Item: act, Answer: factory.Approved})
	r.command(r.person, hub.Command{Op: factory.OpStoryCancel, Item: cancelled, Evidence: why})
	r.command(r.person, hub.Command{Op: factory.OpRequestActed, Item: act, Evidence: string(r.storyArgs(factory.ActOutcome{Output: cancelled + " cancelled"}))})
}

func (r *costRun) storyLeaseOps() {
	leased := r.story("story-leased")
	rep := r.setup(r.driver, hub.Command{Op: factory.OpClaim, Item: leased, For: "claude", DriverEpoch: r.driverEpoch})
	epoch := rep.Result.Item.Lease.Epoch
	agent := r.mint("claude", leased, epoch)

	notes, size := r.storyBlob("the session's notes on story-leased")
	r.command(agent, hub.Command{Op: hub.OpRecordAttach, Item: leased, Epoch: epoch, Args: r.storyArgs(hub.RecordArgs{Name: "story-notes", SHA256: notes, Size: size})})

	r.setup(agent, hub.Command{Op: "observe", Item: leased, Epoch: epoch, Observation: &factory.Observation{ID: "story-obs-1", Op: factory.OpWouldRefuse,
		Item: leased, Epoch: epoch, At: time.UnixMilli(r.clock.Load()), Evidence: json.RawMessage(`{"rule":"outside"}`)}})
	r.setup(r.driver, hub.Command{Op: factory.OpRelease, Item: leased, Epoch: epoch, DriverEpoch: r.driverEpoch})
	r.command(r.person, hub.Command{Op: factory.OpClassify, Event: r.storyLastEvent(factory.OpWouldRefuse, leased), Evidence: "tp"})
}

func (r *costRun) storyLastEvent(op, subject string) uint64 {
	r.t.Helper()
	s, err := r.srv.Factory.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == op && e.Subject == subject {
			return e.Sequence
		}
	}
	r.t.Fatalf("no %s event on %s", op, subject)
	return 0
}

func (r *costRun) storyDue(task, revision string) hub.Command {
	r.t.Helper()
	due, err := kernel.Schedule{Every: "1d"}.Latest(time.UnixMilli(r.clock.Load()))
	if err != nil {
		r.t.Fatal(err)
	}
	return hub.Command{Op: factory.OpTaskDue, DriverEpoch: r.driverEpoch, Args: r.storyArgs(factory.TaskDue{Task: task, Due: due.UnixMilli(), Revision: revision})}
}

func (r *costRun) storyTaskOps() {
	_, rep := r.command(r.driver, r.storyDue(storyLandFlow, ""))
	if rep.Result == nil || rep.Result.ID == "" {
		r.t.Fatalf("task.due returned no run: %s", rep.Error)
	}
	run := rep.Result.ID
	r.command(r.person, hub.Command{Op: "item.land", Item: run, Revision: storyLanded})
	r.command(r.person, hub.Command{Op: factory.OpReturn, Item: run, Evidence: "land it again"})
	r.command(r.person, hub.Command{Op: "fault.record", Item: run, Gate: "story-gate", Cause: "reported", Findings: []string{"story-finding"}})
	r.command(r.person, hub.Command{Op: factory.OpResume, Item: run, Evidence: "the fault is fixed"})

	update := r.setup(r.driver, r.storyDue(storyUpdateFlow, storyPublished)).Result.ID
	parallel := 20
	report := factory.DriverClaim{Host: "nuc-driver", Version: "test", Ready: true, MaxParallel: &parallel}
	published := report
	published.Commit = storyPublished
	r.setup(r.driver, hub.Command{Op: factory.OpDriverReport, Epoch: r.driverEpoch, Driver: &published})
	r.command(r.driver, hub.Command{Op: factory.OpUpdateSettled, DriverEpoch: r.driverEpoch, Args: r.storyArgs(factory.UpdateSettle{Item: update})})
	r.setup(r.driver, hub.Command{Op: factory.OpDriverReport, Epoch: r.driverEpoch, Driver: &report})

	r.advance(2 * time.Minute)
	r.setup(r.agent, hub.Command{Op: factory.OpRenew, Item: r.x, Epoch: r.epoch})
	r.setup(r.driver, hub.Command{Op: factory.OpDriverRenew, Epoch: r.driverEpoch, Driver: &report})
	_, rep = r.command(r.driver, hub.Command{Op: factory.OpStaleBacklog, DriverEpoch: r.driverEpoch})
	if rep.Result == nil || !rep.Result.Wrote {
		r.t.Errorf("AC1: %s raised no request for the stories queued longer than stale_after", factory.OpStaleBacklog)
	}
}
