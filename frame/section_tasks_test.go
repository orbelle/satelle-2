package frame

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC7TheTasksSectionListsEachScheduleWithItsLastRunResultAndNextDue(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	older, latest := now.Add(-31*time.Hour).Truncate(time.Hour), time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	s := &factory.State{Blank: true, Items: map[string]*factory.Item{
		"tsk_00000001": {ID: "tsk_00000001", Kind: kernel.TaskKind, Station: "done", Done: true, Task: &factory.Task{Name: "daily", Due: older.UnixMilli()}},
		"tsk_00000002": {ID: "tsk_00000002", Kind: kernel.TaskKind, Station: "run", Task: &factory.Task{Name: "daily", Due: latest.UnixMilli()},
			Hold: &factory.Hold{Station: "run", Obligation: factory.TaskSuperseded}},
	}, Policy: &factory.AppliedPolicy{Schedules: map[string]kernel.Schedule{
		"daily":  {Workflow: "nightly", Every: "1d", Offset: "2h"},
		"hourly": {Workflow: "nightly", Every: "1h"},
	}}}
	rows := Tasks(s, now)
	if len(rows) != 2 {
		t.Fatalf("AC7: rows %+v", rows)
	}
	want := TaskRow{Task: "daily", Workflow: "nightly", Every: "1d", LastRun: "tsk_00000002", LastDue: "2026-12-20T02:00:00Z",
		Result: "held", Station: "run", NextDue: "2026-12-21T02:00:00Z"}
	if rows[0] != want {
		t.Fatalf("AC7: daily is %+v, want %+v", rows[0], want)
	}
	if rows[1] != (TaskRow{Task: "hourly", Workflow: "nightly", Every: "1h", NextDue: "2026-12-20T10:00:00Z"}) {
		t.Fatalf("AC7: hourly is %+v", rows[1])
	}
	for it, want := range map[*factory.Item]string{
		{Done: true}: "done", {Cancelled: true}: "cancelled", {Lease: &factory.Lease{}}: "running", {}: "waiting",
	} {
		if got := TaskResult(it); got != want {
			t.Errorf("AC7: result %q, want %q", got, want)
		}
	}
}
