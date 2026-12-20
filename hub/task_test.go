package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func scheduledHub(t *testing.T) *driverHub {
	t.Helper()
	x := newDriverHub(t)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{
		"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}},
		"nightly": {Name: "nightly", Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "run",
			Stations: map[string]kernel.Station{"run": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}},
	}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Schedules = map[string]kernel.Schedule{"daily": {Workflow: "nightly", Every: "1d"}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("b", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	return x
}

func taskDue(t *testing.T, epoch uint64, due time.Time) Command {
	t.Helper()
	args, err := json.Marshal(factory.TaskDue{Task: "daily", Due: due.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	return Command{Op: factory.OpTaskDue, Args: args, DriverEpoch: epoch}
}

func TestAC3ASecondCreateForTheSameDueTimeDuringADriverLeaseHandoverIsRefusedAndOneItemExists(t *testing.T) {
	x := scheduledHub(t)
	due := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("machine A's claim: %d %v", code, err)
	}
	code, rep, err := x.send("d", taskDue(t, 1, due))
	if code != 200 || rep.Result.Item == nil || rep.Result.ID != factory.TaskRunID("tsk", "daily", due) {
		t.Fatalf("AC3: the primary's create: %d %+v %v", code, rep.Result, err)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 200 {
		t.Fatalf("machine B's claim: %d %v", code, err)
	}
	from := head(t, x.f)
	if code, _, err := x.send("d", taskDue(t, 1, due)); code != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC3: the old primary's create at epoch 1: %d %v", code, err)
	}
	if code, _, err := x.send("d2", taskDue(t, 2, due)); code < 400 || !factory.TaskRunExists(err) {
		t.Fatalf("AC3: the new primary's create of the same due time: %d %v", code, err)
	}
	if code, _, err := x.send("d", taskDue(t, 0, due.Add(24*time.Hour))); code != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC3: the standby driver's create naming no driver epoch: %d %v", code, err)
	}
	if code, _, err := x.send("a", taskDue(t, 0, due)); code < 400 {
		t.Fatalf("AC3: an agent's create: %d %v", code, err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC3: a refused create recorded an event")
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if runs := s.TaskRuns("daily"); len(runs) != 1 || runs[0].ID != rep.Result.ID {
		t.Fatalf("AC3: runs %+v", runs)
	}
}
