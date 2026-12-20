package replica

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func scheduledDrivenLedger(t *testing.T) *drivenLedger {
	t.Helper()
	x := newDrivenLedger(t)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{
		"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}},
		"nightly": {Name: "nightly", Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "run",
			Stations: map[string]kernel.Station{"run": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}},
	}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Schedules = map[string]kernel.Schedule{"daily": {Workflow: "nightly", Every: "1d"}}
	_, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("c", 40), nil
	})
	check(t, err)
	return x
}

func TestAC2AC3AJoinedDriverLeaseHolderCreatesTheScheduledRunAtTheHubOnce(t *testing.T) {
	x := scheduledDrivenLedger(t)
	url := x.serve(t)
	primary, standby := join(t, x.f, url, "driver"), join(t, x.f, url, "driver2")
	check(t, primary.Sync(t.Context(), false))
	lease, err := primary.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	due := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	it, err := primary.AtDriverEpoch(lease.Epoch).RunTask("satelle", factory.TaskDue{Task: "daily", Due: due.UnixMilli()})
	if err != nil || it == nil || it.ID != factory.TaskRunID("tsk", "daily", due) {
		t.Fatalf("AC2: the joined lease holder's run: %+v %v", it, err)
	}
	from := head(t, x.f)
	if _, err := primary.AtDriverEpoch(lease.Epoch).RunTask("satelle", factory.TaskDue{Task: "daily", Due: due.UnixMilli()}); !factory.TaskRunExists(err) {
		t.Fatalf("AC3: a second create for the same due time: %v", err)
	}
	if _, err := standby.RunTask("satelle", factory.TaskDue{Task: "daily", Due: due.UnixMilli()}); status(err) != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC3: a standby driver's create without a driver epoch: %d %v", status(err), err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC3: a refused create recorded an event")
	}
	s, err := x.f.Snapshot()
	check(t, err)
	if runs := s.TaskRuns("daily"); len(runs) != 1 {
		t.Fatalf("AC3: runs %+v", runs)
	}
}
