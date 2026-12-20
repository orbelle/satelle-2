package frame

import (
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type TaskRow struct {
	Task     string `json:"task"`
	Workflow string `json:"workflow"`
	Every    string `json:"every"`
	LastRun  string `json:"last_run,omitempty"`
	LastDue  string `json:"last_due,omitempty"`
	Result   string `json:"result,omitempty"`
	Station  string `json:"station,omitempty"`
	NextDue  string `json:"next_due,omitempty"`
}

var _ = RegisterSection(Section{Name: "tasks", Build: func(s *factory.State, set Settings) any { return Tasks(s, set.Now) }})

func Tasks(s *factory.State, now time.Time) []TaskRow {
	if s == nil || s.Policy == nil {
		return nil
	}
	var out []TaskRow
	for _, task := range slices.Sorted(maps.Keys(s.Policy.Schedules)) {
		sch := s.Policy.Schedules[task]
		row := TaskRow{Task: task, Workflow: sch.Workflow, Every: sch.Every}
		if next, err := sch.Next(now); err == nil {
			row.NextDue = next.Format(time.RFC3339)
		}
		if runs := s.TaskRuns(task); len(runs) > 0 {
			last := runs[len(runs)-1]
			row.LastRun, row.LastDue = last.ID, time.UnixMilli(last.Task.Due).UTC().Format(time.RFC3339)
			row.Result, row.Station = TaskResult(last), last.Station
		}
		out = append(out, row)
	}
	return out
}

func TaskResult(it *factory.Item) string {
	switch {
	case it.Finished() != "":
		return it.Finished()
	case it.Hold != nil:
		return "held"
	case it.Lease != nil:
		return "running"
	}
	return "waiting"
}
