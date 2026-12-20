package driver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var _ TaskLedger = (*factory.Factory)(nil)

func scheduledFactory(t *testing.T, clock *time.Time) *factory.Factory {
	t.Helper()
	return factoryWithSchedules(t, clock, map[string]kernel.Schedule{"daily": {Workflow: "nightly", Every: "1d", Offset: "6h"}})
}

func factoryWithSchedules(t *testing.T, clock *time.Time, schedules map[string]kernel.Schedule) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return *clock }
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"nightly": {Name: "nightly", Kind: kernel.TaskKind, Prefix: "tsk", Version: 1, Start: "run",
		Stations: map[string]kernel.Station{"run": {Role: "developer", Task: "code", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	proc.Schedules = schedules
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func sweepTasksOnce(t *testing.T, d *Driver, f *factory.Factory, primary bool) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.runSweepPasses(context.Background(), sweepStep{State: s, Primary: primary})
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAC2AC5TheDriverLeaseHolderCreatesOneRunForTheLatestDueTimeOnly(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)
	f := scheduledFactory(t, &clock)
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	if s := sweepTasksOnce(t, d, f, false); len(s.TaskRuns("daily")) != 0 {
		t.Fatal("AC2: a serve without the driver lease created a run")
	}
	s := sweepTasksOnce(t, d, f, true)
	due := time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)
	runs := s.TaskRuns("daily")
	if len(runs) != 1 || runs[0].ID != factory.TaskRunID("tsk", "daily", due) || runs[0].Kind != kernel.TaskKind || runs[0].Workflow != "nightly" {
		t.Fatalf("AC2: runs after the first sweep %+v", runs)
	}
	if s = sweepTasksOnce(t, d, f, true); len(s.TaskRuns("daily")) != 1 {
		t.Fatalf("AC2: a second sweep before the next due time created a run: %+v", s.TaskRuns("daily"))
	}
	clock = clock.Add(4 * 24 * time.Hour)
	s = sweepTasksOnce(t, d, f, true)
	runs = s.TaskRuns("daily")
	latest := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	if len(runs) != 2 || runs[1].ID != factory.TaskRunID("tsk", "daily", latest) {
		t.Fatalf("AC5: runs after four missed days %+v", runs)
	}
	for _, missed := range []time.Time{due.Add(24 * time.Hour), due.Add(48 * time.Hour), due.Add(72 * time.Hour)} {
		if s.Items[factory.TaskRunID("tsk", "daily", missed)] != nil {
			t.Fatalf("AC5: a run for the passed due time %s", missed)
		}
	}
	if !strings.Contains(log.String(), "task daily due 2026-12-23T06:00:00Z: run "+runs[1].ID+" created on nightly") {
		t.Fatalf("AC2: the driver's log:\n%s", log.String())
	}
}

func TestAC2ARunThatAlreadyExistsAtTheHubDoesNotStopTheSweepOfLaterSchedules(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)
	f := factoryWithSchedules(t, &clock, map[string]kernel.Schedule{"daily": {Workflow: "nightly", Every: "1d", Offset: "6h"}, "hourly": {Workflow: "nightly", Every: "1h"}})
	stale, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	daily := time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)
	if _, err := f.RunTask("satelle", factory.TaskDue{Task: "daily", Due: daily.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	d.runSweepPasses(context.Background(), sweepStep{State: stale, Primary: true})
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if runs := s.TaskRuns("daily"); len(runs) != 1 {
		t.Fatalf("AC2: daily runs %+v", runs)
	}
	if runs := s.TaskRuns("hourly"); len(runs) != 1 || runs[0].ID != factory.TaskRunID("tsk", "hourly", time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("AC2: a daily run already at the hub stopped the hourly schedule's sweep: %+v\n%s", runs, log.String())
	}
}
