package driver

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type TaskLedger interface {
	RunTask(actor string, d factory.TaskDue) (*factory.Item, error)
}

var _ = registerSweepPass(sweepPass{Name: "tasks", New: func(d *Driver) func(context.Context, sweepStep) {
	return func(_ context.Context, step sweepStep) {
		if step.Primary {
			d.sweepTasks(step.State)
		}
	}
}})

func (d *Driver) sweepTasks(s *factory.State) {
	if s == nil || s.Policy == nil || len(s.Policy.Schedules) == 0 {
		return
	}
	l, ok := d.primaryLedger().(TaskLedger)
	if !ok {
		return
	}
	now := d.Factory.Now()
	for _, task := range slices.Sorted(maps.Keys(s.Policy.Schedules)) {
		sch := s.Policy.Schedules[task]
		flow, declared := s.Policy.Workflow(sch.Workflow)
		due, err := sch.Latest(now)
		if !declared || err != nil {
			continue
		}
		if s.Items[factory.TaskRunID(s.Prefix(flow.Kind), task, due)] != nil {
			continue
		}
		it, err := l.RunTask(driverActor, factory.TaskDue{Task: task, Due: due.UnixMilli()})
		switch {
		case factory.TaskRunExists(err):
			continue
		case factory.DriverFenced(err):
			return
		case d.noteHub(err):
			return
		case err != nil:
			d.logf("task %s due %s: %v", task, due.Format(time.RFC3339), err)
		default:
			d.logf("task %s due %s: run %s created on %s", task, due.Format(time.RFC3339), it.ID, sch.Workflow)
		}
	}
}
