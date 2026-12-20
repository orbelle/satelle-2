package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

type orchestration struct {
	t         *testing.T
	f         *Factory
	candidate kernel.Process
}

func orchestrationFlows(version int) kernel.Process {
	delivery := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":   {Role: "developer", Task: "code", Worktree: true, Next: "review"},
		"review": {Failure: "code", Rounds: 1, Next: "done"},
		"done":   {Terminal: true}}}
	substrate := kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: version, Start: "code", Stations: map[string]kernel.Station{
		"code":  {Role: "developer", Task: "code", Worktree: true, Next: "check"},
		"check": {Gates: []string{"unit", "lint"}, Failure: "code", Rounds: 3, Mode: kernel.Observe, Next: "land"},
		"land":  {Command: "land", Next: "apply"},
		"apply": {Action: "apply", Next: "done"},
		"done":  {Terminal: true}}}
	p := process(delivery, substrate)
	p.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true", "test": "true", "lint": "true"}}
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test"}, "lint": {Kind: "check", Command: "lint"}}
	return p
}

func newOrchestration(t *testing.T) *orchestration {
	t.Helper()
	x := &orchestration{t: t, f: ownedLedger(t), candidate: orchestrationFlows(2)}
	for name, p := range map[string]kernel.Principal{
		"orc":   {Roles: []string{OrchestratorRole}},
		"orc2":  {Roles: []string{OrchestratorRole, "developer"}},
		"dev":   {Roles: []string{"developer"}},
		"olive": {Person: true, Roles: []string{OrchestratorRole}},
		"ann":   {Person: true, Roles: []string{"operator"}},
	} {
		if err := x.f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.f.ApplyPolicy("bob", "", source(orchestrationFlows(1), revA, nil)); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *orchestration) raise(actor, title, workflow string) string {
	x.t.Helper()
	r, err := raiseConfirmed(x.f, actor, StoryFile{Title: title, Workflow: workflow, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		x.t.Fatal(err)
	}
	return r.ID
}

func (x *orchestration) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *orchestration) perform(actor, id string) {
	x.t.Helper()
	it, err := x.f.Claim(actor, Claim{Item: id})
	if err != nil {
		x.t.Fatal(err)
	}
	e := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return x.f.RecordWorktree(actor, id, e, "story/"+id, revB) },
		func() error { return x.f.Push(actor, id, e, "", revC) },
		func() error { return x.f.PushConfirmed(actor, id, e, revC) },
		func() error { _, err := x.f.Present(actor, id, e, revC); return err },
		func() error { return x.f.AdvanceUngated(x.state(), id) },
	} {
		if err := step(); err != nil {
			x.t.Fatal(err)
		}
	}
}

func (x *orchestration) abandon(id string) {
	x.t.Helper()
	err := x.f.update(func(s *State) error {
		it := s.Items[id]
		s.touch(id)
		it.Lease = nil
		it.Hold = &Hold{Station: it.Station, Obligation: ResumeAbandoned, Evidence: "{}"}
		return nil
	})
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *orchestration) check(id string, results ...string) {
	x.t.Helper()
	s := x.state()
	it := s.Items[id]
	var given []CheckResult
	for i, g := range []string{"unit", "lint"} {
		r := passing(g, it.Git.Pushed, it.Git.Base)
		r.Mode = kernel.Observe
		if i < len(results) {
			r.Result = results[i]
		}
		given = append(given, r)
	}
	if err := x.f.RecordChecks(s, id, given); err != nil {
		x.t.Fatal(err)
	}
}

func (x *orchestration) recordedBy(op, subject, actor string) {
	x.t.Helper()
	s := x.state()
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == op && e.Subject == subject {
			if e.Actor != actor || e.ActorKind != "agent" {
				x.t.Fatalf("%s on %s recorded by %s (%s), want agent %s", op, subject, e.Actor, e.ActorKind, actor)
			}
			return
		}
	}
	x.t.Fatalf("no %s on %s", op, subject)
}

func TestAC1OrchestratorRunsTheFlowCommandsRecordedAsItself(t *testing.T) {
	x := newOrchestration(t)
	story := x.raise("orc", "raised by the orchestrator", "delivery")
	x.recordedBy("story.new", story, "orc")

	if err := x.f.Park("orc", story, "hold it"); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpPark, story, "orc")
	if err := x.f.Unpark("orc", story, "work it"); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpUnpark, story, "orc")

	x.abandon(story)
	if err := x.f.Resume("orc", story, Resume{Why: "the harness is fixed"}); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpResume, story, "orc")
	if it := x.state().Items[story]; it.Hold != nil || it.Station != "code" {
		t.Fatalf("after resume: %+v", it)
	}

	x.perform("dev", story)
	if err := x.f.Return("orc", story, "the review found it unfinished"); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpReturn, story, "orc")

	successor := x.raise("orc", "the successor", "delivery")
	if err := x.f.CancelStory("orc", story, "superseded", successor); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpStoryCancel, story, "orc")

	change := x.raise("bob", "a process change", "substrate")
	x.perform("dev", change)
	x.check(change)
	if err := x.f.RecordLanding("orc", change, 0, revC); err != nil {
		t.Fatal(err)
	}
	x.recordedBy("item.land", change, "orc")
	if err := x.state().MayApply("orc", change); err != nil {
		t.Fatalf("MayApply: %v", err)
	}
	rep, err := x.f.ApplyFromStation("orc", change, 0, "", source(x.candidate, revC, nil))
	if err != nil || rep.Via != change {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	x.recordedBy("policy.apply", revC, "orc")
	if it := x.state().Items[change]; !it.Done {
		t.Fatalf("after apply: %+v", it)
	}
}

func TestAC1OrchestratorLandsOnlyAnItemThatPassedEveryGate(t *testing.T) {
	x := newOrchestration(t)
	change := x.raise("bob", "a held change", "substrate")
	x.perform("dev", change)
	x.check(change)
	if _, err := x.f.DriverWait(change, "land", "the main checkout is busy"); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLanding("orc", change, 0, revC); err == nil || !strings.Contains(err.Error(), "passed every gate") {
		t.Fatalf("landed a waiting item: %v", err)
	}
	if _, err := x.f.DriverHold(change, "land", "the land action is not built yet"); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLanding("orc", change, 0, revC); err == nil || !strings.Contains(err.Error(), "passed every gate") {
		t.Fatalf("landed a held item: %v", err)
	}
}

func TestAC1OrchestratorLandsAndAppliesOnlyWhatEveryEarlierGatePassed(t *testing.T) {
	x := newOrchestration(t)
	failed := x.raise("bob", "failed in observe mode", "substrate")
	x.perform("dev", failed)
	x.check(failed, "pass", "reject")
	if it := x.state().Items[failed]; it.Station != "land" {
		t.Fatalf("an observe-mode failure did not take the normal edge: %+v", it)
	}
	if err := x.f.RecordLanding("orc", failed, 0, revC); err == nil || !strings.Contains(err.Error(), "has not passed gate lint at check") {
		t.Fatalf("landed past a failed observe-mode gate: %v", err)
	}
	if err := x.state().MayLand("orc", failed); err == nil || !strings.Contains(err.Error(), "gate lint at check") {
		t.Fatalf("MayLand allowed a failed gate: %v", err)
	}
	if err := x.f.RecordLanding("bob", failed, 0, revC); err != nil {
		t.Fatalf("the owner lands on their own judgement: %v", err)
	}
	if err := x.state().MayApply("orc", failed); err == nil || !strings.Contains(err.Error(), "gate lint at check") {
		t.Fatalf("MayApply allowed a failed gate: %v", err)
	}
	if _, err := x.f.ApplyFromStation("orc", failed, 0, "", source(x.candidate, revC, nil)); err == nil || !strings.Contains(err.Error(), "passed every gate") {
		t.Fatalf("applied past a failed observe-mode gate: %v", err)
	}

	stale := x.raise("bob", "passed on another revision", "substrate")
	x.perform("dev", stale)
	x.check(stale)
	s := x.state()
	s.Items[stale].Git.Pushed = revD
	if err := s.MayLand("orc", stale); err == nil || !strings.Contains(err.Error(), "not the reviewed revision "+revD) {
		t.Fatalf("landed gates of another revision: %v", err)
	}

	skipped := x.raise("bob", "moved past its gates", "substrate")
	x.perform("dev", skipped)
	s = x.state()
	s.Items[skipped].Station = "land"
	if err := s.MayLand("orc", skipped); err == nil || !strings.Contains(err.Error(), "has not passed gate unit at check") {
		t.Fatalf("landed an item no gate judged: %v", err)
	}

	ungated := &State{Policy: s.Policy, Items: map[string]*Item{"sto_x": {ID: "sto_x", Workflow: "delivery", Station: "review"}}}
	if err := ungated.passedGates(ungated.Items["sto_x"]); err == nil || !strings.Contains(err.Error(), "declares no gate") {
		t.Fatalf("an unjudged workflow passed: %v", err)
	}
}

func TestAC2OrchestratorIsRefusedTheOwnersActs(t *testing.T) {
	x := newOrchestration(t)
	story := x.raise("bob", "a story", "delivery")
	before := len(x.state().Events)
	for name, act := range map[string]func(actor string) error{
		"principal add": func(a string) error {
			return x.f.AddPrincipal(a, "mallory", kernel.Principal{Roles: []string{OwnerRole}})
		},
		"policy apply without an item": func(a string) error {
			_, err := x.f.ApplyPolicy(a, "", source(x.candidate, revC, nil))
			return err
		},
		"policy apply off an apply station": func(a string) error {
			_, err := x.f.ApplyFromStation(a, story, 0, "", source(x.candidate, revC, nil))
			return err
		},
		"story cancel without a successor": func(a string) error { return x.f.CancelStory(a, story, "not wanted", "") },
		"advisory accept":                  func(a string) error { return x.f.AcceptAdvisory(a, "W001@x.toml:1", "fine") },
		"story close":                      func(a string) error { return x.f.CloseStory(a, story, landedSHA, "landed") },
		"remote policy apply without an item": func(a string) error {
			return x.state().MayApply(a, "")
		},
	} {
		for _, actor := range []string{"orc", "olive"} {
			if err := act(actor); err == nil || !strings.Contains(err.Error(), "role owner") {
				t.Errorf("%s by %s: %v", name, actor, err)
			}
		}
	}
	if after := len(x.state().Events); after != before {
		t.Fatalf("refusals wrote %d events", after-before)
	}
	if err := x.f.Park("dev", story, "no"); err == nil || !strings.Contains(err.Error(), "role orchestrator") {
		t.Fatalf("an agent without the role parked: %v", err)
	}
	if err := x.f.Park("ann", story, "a person may"); err != nil {
		t.Fatalf("a person parks: %v", err)
	}
	if err := x.f.Return("ann", story, "no"); err == nil {
		t.Fatal("a person without a flow role returned")
	}
}

func TestAC4OrchestratorDoesNotJudgeItsOwnWork(t *testing.T) {
	x := newOrchestration(t)
	change := x.raise("bob", "performed by orc2", "substrate")
	x.perform("orc2", change)
	x.check(change)
	if err := x.f.RecordLanding("orc2", change, 0, revC); err == nil || !strings.Contains(err.Error(), "does not judge its own work") {
		t.Fatalf("orc2 landed its own work: %v", err)
	}
	if err := x.f.RecordLanding("orc", change, 0, revC); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ApplyFromStation("orc2", change, 0, "", source(x.candidate, revC, nil)); err == nil || !strings.Contains(err.Error(), "does not judge its own work") {
		t.Fatalf("orc2 applied its own work: %v", err)
	}

	story := x.raise("bob", "also by orc2", "delivery")
	successor := x.raise("bob", "successor", "delivery")
	x.perform("orc2", story)
	x.abandon(story)
	for name, act := range map[string]func() error{
		"unpark": func() error { return x.f.Unpark("orc2", story, "mine") },
		"resume": func() error { return x.f.Resume("orc2", story, Resume{Why: "mine"}) },
		"cancel": func() error { return x.f.CancelStory("orc2", story, "mine", successor) },
		"supersede": func() error {
			_, err := x.f.NewStory("orc2", StoryFile{Title: "replaces mine", Workflow: "delivery", Body: "## Intent\nreplaces mine\n", Superseding: story})
			return err
		},
	} {
		if err := act(); err == nil || !strings.Contains(err.Error(), "does not judge its own work") {
			t.Errorf("%s by its performer: %v", name, err)
		}
	}
	if err := x.f.Resume("orc", story, Resume{Why: "another orchestrator"}); err != nil {
		t.Fatal(err)
	}
}

func TestAC4AReviewerIsJudgedByItsGateResult(t *testing.T) {
	s := &State{Items: map[string]*Item{"sto_1": {ID: "sto_1"}, "cnd_1": {ID: "cnd_1", Train: &Train{Stories: []string{"sto_1"}}}},
		Events: []Event{{Actor: "gemini", Operation: OpGateResult, Subject: "sto_1"}, {Actor: "orc", Operation: OpPark, Subject: "sto_1"}}}
	if got := s.judgedBy("gemini", "sto_1"); got != "sto_1" {
		t.Fatalf("reviewer: %q", got)
	}
	if got := s.judgedBy("gemini", "cnd_1"); got != "sto_1" {
		t.Fatalf("reviewer of a carried story: %q", got)
	}
	if got := s.judgedBy("orc", "sto_1"); got != "" {
		t.Fatalf("parking is not judging: %q", got)
	}
}

func TestAC4EveryPerformerAndReviewerIsJudgedByTheLedger(t *testing.T) {
	reviews := mustJSON(CheckResult{Gate: "approve", Result: "wait", Reviews: []ReviewAttempt{{Agent: "gemini", Result: "reject"}, {Agent: "flash", Result: "wait"}}})
	s := &State{Items: map[string]*Item{"sto_1": {ID: "sto_1"}, "sto_2": {ID: "sto_2", Performer: "agent:pat"}},
		Events: []Event{
			{Actor: "driver", Operation: OpClaim, Subject: "sto_1", Evidence: mustJSON(map[string]any{"epoch": 1, "for": "claude"})},
			{Actor: "satelle", Operation: OpGateResult, Subject: "sto_1", Evidence: reviews},
			{Actor: "kim", Operation: OpGateResult, Subject: "sto_1", Evidence: "{}"},
		}}
	for _, c := range []struct{ actor, id, want string }{
		{"claude", "sto_1", "sto_1"},
		{"agent:claude", "sto_1", "sto_1"},
		{"driver", "sto_1", ""},
		{"gemini", "sto_1", "sto_1"},
		{"flash", "sto_1", "sto_1"},
		{"agent:kim", "sto_1", "sto_1"},
		{"pat", "sto_2", "sto_2"},
		{"orc", "sto_1", ""},
	} {
		if got := s.judgedBy(c.actor, c.id); got != c.want {
			t.Errorf("judgedBy(%s, %s) = %q, want %q", c.actor, c.id, got, c.want)
		}
	}
}

func TestAC1PassedGatesFollowsTheRevisionAcrossARebaseAndAnIntakeGate(t *testing.T) {
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog":  {Gates: []string{"story-shape"}, Next: "code"},
		"code":     {Role: "developer", Worktree: true, Gates: []string{"scope"}, Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Next: "update"},
		"update":   {Action: "rebase", Gates: []string{"unit"}, Next: "approval"},
		"approval": {Gates: []string{"review"}, Next: "land"},
		"land":     {Command: "land", Next: "done"},
		"done":     {Terminal: true}}}
	gate := func(station, g, rev string) Event {
		return Event{Operation: OpGateResult, Subject: "sto_x", Station: station, Evidence: mustJSON(CheckResult{Gate: g, Result: "pass", Revision: rev})}
	}
	rebase := Event{Operation: OpRebase, Subject: "sto_x", Station: "update", Evidence: mustJSON(map[string]any{"from": revC, "revision": revD})}
	build := func(events ...Event) *State {
		return &State{
			Policy: &AppliedPolicy{Workflows: map[string]kernel.Flow{"delivery": flow}},
			Items:  map[string]*Item{"sto_x": {ID: "sto_x", Workflow: "delivery", Station: "land", Git: &StoryGit{Pushed: revD}}},
			Events: events}
	}
	passed := []Event{gate("backlog", "story-shape", ""), gate("code", "scope", revC), gate("unit", "unit", revC),
		rebase, gate("update", "unit", revD), gate("approval", "review", revD)}
	if s := build(passed...); s.passedGates(s.Items["sto_x"]) != nil {
		t.Fatalf("a rebased item with an intake gate did not pass: %v", s.passedGates(s.Items["sto_x"]))
	}
	for name, c := range map[string]struct {
		events []Event
		want   string
	}{
		"no rebase recorded": {append(append([]Event{}, passed[:3]...), passed[4:]...), "no rebase recorded at update"},
		"code judged on another revision": {[]Event{passed[0], gate("code", "scope", revB), passed[2], rebase, passed[4], passed[5]},
			"passed gate scope at code on revision " + revB},
		"rebased to another revision": {[]Event{passed[0], passed[1], passed[2],
			{Operation: OpRebase, Subject: "sto_x", Station: "update", Evidence: mustJSON(map[string]any{"from": revC, "revision": revB})},
			passed[4], passed[5]}, "rebased at update to revision " + revB},
	} {
		s := build(c.events...)
		if err := s.passedGates(s.Items["sto_x"]); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestAC2MayApplyNamesRoleOwnerForAnItemOffItsApplyStation(t *testing.T) {
	x := newOrchestration(t)
	story := x.raise("bob", "a story", "delivery")
	change := x.raise("bob", "a change", "substrate")
	for name, item := range map[string]string{"no item": "", "a missing item": "sto_00000000", "a delivery story": story, "a change at code": change} {
		err := x.state().MayApply("orc", item)
		if err == nil || !strings.Contains(err.Error(), "role owner") || !strings.Contains(err.Error(), `"orc"`) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
