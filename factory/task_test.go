package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func taskLedger(t *testing.T) *leaseFixture {
	t.Helper()
	x := &leaseFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	for name, roles := range map[string][]string{"claude": {"developer"}, "gemini": {"developer"}} {
		if err := x.f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	run := kernel.Station{Role: "developer", Task: "code", Worktree: true, Next: "done"}
	checked := run
	checked.Gates, checked.Failure, checked.Rounds = []string{"unit"}, "run", 3
	proc := kernel.Process{Workflows: map[string]kernel.Flow{
		"nightly": {Name: "nightly", Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "run",
			Stations: map[string]kernel.Station{"run": run, "done": {Terminal: true}}},
		"audit": {Name: "audit", Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "run",
			Stations: map[string]kernel.Station{"run": checked, "done": {Terminal: true}}},
	}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	proc.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test", Mode: kernel.Enforce}}
	proc.Schedules = map[string]kernel.Schedule{
		"daily": {Workflow: "nightly", Every: "1d", Offset: "2h"},
		"audit": {Workflow: "audit", Every: "1d", Offset: "3h"},
	}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *leaseFixture) due(task string) time.Time {
	x.t.Helper()
	due, err := x.state().Policy.Schedules[task].Latest(x.clock)
	if err != nil {
		x.t.Fatal(err)
	}
	return due
}

func (x *leaseFixture) runTask(task string) *Item {
	x.t.Helper()
	it, err := x.f.RunTask("satelle", TaskDue{Task: task, Due: x.due(task).UnixMilli()})
	if err != nil {
		x.t.Fatal(err)
	}
	return it
}

func (x *leaseFixture) presentTask(actor, id string) uint64 {
	x.t.Helper()
	it, err := x.f.Claim(actor, Claim{Item: id})
	if err != nil {
		x.t.Fatal(err)
	}
	e := it.Lease.Epoch
	if err := x.f.RecordWorktree(actor, id, e, "story/"+id, polA); err != nil {
		x.t.Fatal(err)
	}
	if err := x.f.Push(actor, id, e, "", tipB); err != nil {
		x.t.Fatal(err)
	}
	if err := x.f.PushConfirmed(actor, id, e, tipB); err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.f.Present(actor, id, e, tipB); err != nil {
		x.t.Fatal(err)
	}
	return e
}

func (x *leaseFixture) count(id, op string) int {
	n := 0
	for _, e := range x.state().Events {
		if e.Subject == id && e.Operation == op {
			n++
		}
	}
	return n
}

func TestAC2ADueScheduleCreatesOneTaskItemOnItsWorkflowWithAnIDFromTheTaskAndDueTime(t *testing.T) {
	x := taskLedger(t)
	due := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	if got := x.due("daily"); !got.Equal(due) {
		t.Fatalf("AC2: daily at offset 2h falls due at %s at 09:30, want %s", got, due)
	}
	if _, err := x.f.RunTask("bob", TaskDue{Task: "daily", Due: due.UnixMilli()}); err == nil || !strings.Contains(err.Error(), "driver") {
		t.Fatalf("AC2: a person created a run: %v", err)
	}
	it := x.runTask("daily")
	want := TaskRunID("tsk", "daily", due)
	if it.ID != want || it.Kind != kernel.TaskKind || it.Workflow != "nightly" || it.Station != "run" || it.Member != "self" ||
		it.Task == nil || it.Task.Name != "daily" || it.Task.Due != due.UnixMilli() {
		t.Fatalf("AC2: the run is %+v, want %s of kind task at nightly/run", it, want)
	}
	if want == TaskRunID("tsk", "daily", due.Add(24*time.Hour)) || want == TaskRunID("tsk", "audit", due) {
		t.Fatal("AC2: the run id does not derive from both the task and the due time")
	}
	if got := x.ops(it.ID); strings.Join(got, ",") != OpTaskDue+",item.place" {
		t.Fatalf("AC2: the run's history is %v", got)
	}
	if _, err := x.f.RunTask("satelle", TaskDue{Task: "weekly", Due: due.UnixMilli()}); err == nil {
		t.Fatal("AC2: a run of an undeclared schedule was created")
	}
}

func TestAC3ASecondCreateForTheSameTaskAndDueTimeIsRefusedAndOneItemExists(t *testing.T) {
	x := taskLedger(t)
	it := x.runTask("daily")
	_, err := x.f.RunTask("satelle", TaskDue{Task: "daily", Due: x.due("daily").UnixMilli()})
	if !errors.Is(err, ErrTaskRun) || !TaskRunExists(err) {
		t.Fatalf("AC3: the second create: %v", err)
	}
	if runs := x.state().TaskRuns("daily"); len(runs) != 1 || runs[0].ID != it.ID || x.count(it.ID, OpTaskDue) != 1 {
		t.Fatalf("AC3: runs %+v", runs)
	}
}

func TestAC4ARunWhoseWorkerStopsIsFinishedByAnotherWorkerAndRecordedDoneOnce(t *testing.T) {
	x := taskLedger(t)
	id := x.runTask("daily").ID
	first, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Claim("gemini", Claim{Item: id}); !errors.Is(err, ErrLeased) {
		t.Fatalf("AC4: a second worker claimed a live run: %v", err)
	}
	x.clock = x.clock.Add(LeaseSeconds*time.Second + time.Second)
	if _, err := x.f.Lapse(id, first.Lease.Epoch, LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	e := x.presentTask("gemini", id)
	if _, err := x.f.Present("claude", id, first.Lease.Epoch, tipB); !errors.Is(err, ErrFenced) {
		t.Fatalf("AC4: the stopped worker presented: %v", err)
	}
	s := x.state()
	if err := x.f.AdvanceUngated(s, id); err != nil {
		t.Fatal(err)
	}
	if err := x.f.AdvanceUngated(x.state(), id); err == nil {
		t.Fatal("AC4: a finished run advanced again")
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil || !strings.Contains(err.Error(), "is done") {
		t.Fatalf("AC4: a finished run was claimed: %v", err)
	}
	it := x.state().Items[id]
	if !it.Done || it.Station != "done" || x.count(id, "item.advance") != 1 || x.count(id, OpPresent) != 1 || e != 2 {
		t.Fatalf("AC4: the run %+v at epoch %d, %d advances, %d presents", it, e, x.count(id, "item.advance"), x.count(id, OpPresent))
	}
}

func TestAC5OnlyTheLatestDueTimeIsCreatedAfterDueTimesPassedWithoutADriver(t *testing.T) {
	x := taskLedger(t)
	before := x.due("daily")
	x.clock = x.clock.Add(3 * 24 * time.Hour)
	latest := x.due("daily")
	if !latest.Equal(before.Add(3 * 24 * time.Hour)) {
		t.Fatalf("AC5: latest due %s", latest)
	}
	for _, missed := range []time.Time{before, before.Add(24 * time.Hour), before.Add(48 * time.Hour)} {
		if _, err := x.f.RunTask("satelle", TaskDue{Task: "daily", Due: missed.UnixMilli()}); err == nil || !strings.Contains(err.Error(), "falls due at "+latest.Format(time.RFC3339)) {
			t.Fatalf("AC5: a run for the passed due time %s: %v", missed, err)
		}
	}
	it := x.runTask("daily")
	if runs := x.state().TaskRuns("daily"); len(runs) != 1 || runs[0].ID != it.ID || runs[0].Task.Due != latest.UnixMilli() {
		t.Fatalf("AC5: runs %+v", runs)
	}
}

func TestAC6ARunThatFailedAGateIsHeldWithEvidenceWhenTheNextDueTimeArrives(t *testing.T) {
	x := taskLedger(t)
	failed := x.runTask("audit").ID
	x.presentTask("claude", failed)
	reject := CheckResult{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "reject", Revision: tipB, Base: polA, Policy: polA,
		GateDigest: BlobDigest([]byte("g")), Output: BlobDigest([]byte("unit failed")), Findings: []Finding{{ID: "unit", Text: "TestX failed"}}}
	if err := x.f.RecordChecks(x.state(), failed, []CheckResult{reject}); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[failed]; it.Station != "run" || it.Rejections["run"] != 1 || it.Hold != nil {
		t.Fatalf("AC6: the failed run is %+v", it)
	}
	x.clock = x.clock.Add(24 * time.Hour)
	next := x.runTask("audit")
	s := x.state()
	it := s.Items[failed]
	if it.Hold == nil || it.Hold.Obligation != TaskSuperseded || it.Hold.Station != "run" {
		t.Fatalf("AC6: the failed run was not held: %+v", it)
	}
	var ev struct {
		Cause, Next string
		Failed      []struct {
			Gate   string
			Event  uint64
			Output string
		}
		Rejections map[string]int
	}
	if err := json.Unmarshal([]byte(it.Hold.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Cause != TaskSuperseded || ev.Next != next.ID || len(ev.Failed) != 1 || ev.Failed[0].Gate != "unit" ||
		ev.Failed[0].Output != reject.Output || ev.Failed[0].Event == 0 || ev.Rejections["run"] != 1 {
		t.Fatalf("AC6: the hold's evidence %s", it.Hold.Evidence)
	}
	if e := s.Events[ev.Failed[0].Event-1]; e.Operation != OpGateResult || e.Subject != failed {
		t.Fatalf("AC6: the evidence cites %+v", e)
	}
	if next.ID == failed || next.Station != "run" || next.Hold != nil || len(s.TaskRuns("audit")) != 2 {
		t.Fatalf("AC6: the new run %+v", next)
	}
	if _, err := x.f.Claim("claude", Claim{Item: failed}); err == nil || !strings.Contains(err.Error(), "held") {
		t.Fatalf("AC6: the held run was claimed: %v", err)
	}
}
