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
		"review": {Next: "done"},
		"done":   {Terminal: true}}}
	substrate := kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: version, Start: "code", Stations: map[string]kernel.Station{
		"code":  {Role: "developer", Task: "code", Worktree: true, Next: "land"},
		"land":  {Command: "land", Next: "apply"},
		"apply": {Action: "apply", Next: "done"},
		"done":  {Terminal: true}}}
	p := process(delivery, substrate)
	p.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true"}}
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
	r, err := x.f.NewStory(actor, StoryFile{Title: title, Workflow: workflow, Body: "## Intent\n" + title + "\n"})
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

	if _, err := x.f.DriverHold(story, "code", "the x action is not built yet"); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Resume("orc", story, "built now"); err != nil {
		t.Fatal(err)
	}
	x.recordedBy(OpResume, story, "orc")
	if it := x.state().Items[story]; it.Hold != nil || it.Station != "code" {
		t.Fatalf("after resume: %+v", it)
	}

	x.perform("dev", story)
	if err := x.f.Return("orc", story, "code", "the review found it unfinished"); err != nil {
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
	if err := x.f.RecordLanding("orc", change, 0, revC); err != nil {
		t.Fatal(err)
	}
	x.recordedBy("item.land", change, "orc")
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
	if err := x.f.Return("ann", story, "code", "no"); err == nil {
		t.Fatal("a person without a flow role returned")
	}
}

func TestAC4OrchestratorDoesNotJudgeItsOwnWork(t *testing.T) {
	x := newOrchestration(t)
	change := x.raise("bob", "performed by orc2", "substrate")
	x.perform("orc2", change)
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
	if _, err := x.f.DriverHold(story, "review", "the review action is not built yet"); err != nil {
		t.Fatal(err)
	}
	for name, act := range map[string]func() error{
		"unpark": func() error { return x.f.Unpark("orc2", story, "mine") },
		"resume": func() error { return x.f.Resume("orc2", story, "mine") },
		"cancel": func() error { return x.f.CancelStory("orc2", story, "mine", successor) },
	} {
		if err := act(); err == nil || !strings.Contains(err.Error(), "does not judge its own work") {
			t.Errorf("%s by its performer: %v", name, err)
		}
	}
	if err := x.f.Resume("orc", story, "another orchestrator"); err != nil {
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
