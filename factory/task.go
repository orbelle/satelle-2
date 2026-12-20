package factory

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpTaskDue      = "task.due"
	TaskSuperseded = "task-superseded"
)

var (
	ErrTaskRun     = errors.New("the task already has a run for that due time")
	ErrTaskUnmoved = errors.New("main has not moved since the task's last run, or a run is open")
)

func TaskRunExists(err error) bool {
	return err != nil && (errors.Is(err, ErrTaskRun) || strings.Contains(err.Error(), ErrTaskRun.Error()) ||
		errors.Is(err, ErrTaskUnmoved) || strings.Contains(err.Error(), ErrTaskUnmoved.Error()))
}

type Task struct {
	Name string
	Due  int64
}

type TaskDue struct {
	Task     string `json:"task"`
	Due      int64  `json:"due"`
	Revision string `json:"revision,omitempty"`
}

func (s *State) MovedSince(task, revision string) error {
	if s.Policy == nil {
		return errors.New("a task runs on an applied policy")
	}
	sch := s.Policy.Schedules[task]
	runs := s.TaskRuns(task)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; active(it) && it.Workflow == sch.Workflow {
			return fmt.Errorf("%w: %s is open on %s", ErrTaskUnmoved, it.ID, sch.Workflow)
		}
	}
	if n := len(runs); n > 0 && runs[n-1].Revision == revision {
		return fmt.Errorf("%w: %s was raised for %s", ErrTaskUnmoved, runs[n-1].ID, short(revision))
	}
	return nil
}

func TaskRunID(prefix, task string, due time.Time) string {
	sum := sha256.Sum256([]byte(task + "\x00" + due.UTC().Format(time.RFC3339)))
	return prefix + "_" + hex.EncodeToString(sum[:4])
}

func (s *State) TaskRuns(task string) []*Item {
	var out []*Item
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; it.Task != nil && it.Task.Name == task {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b *Item) int { return cmp.Compare(a.Task.Due, b.Task.Due) })
	return out
}

func (s *State) taskSchedule(task string) (kernel.Schedule, kernel.Flow, string, error) {
	if s.Policy == nil {
		return kernel.Schedule{}, kernel.Flow{}, "", errors.New("a task runs on an applied policy")
	}
	sch, ok := s.Policy.Schedules[task]
	if !ok {
		return sch, kernel.Flow{}, "", fmt.Errorf("the applied policy declares no schedule %q", task)
	}
	flow, ok := s.Policy.Workflow(sch.Workflow)
	if !ok || flow.Kind != kernel.TaskKind && !sch.Moved {
		return sch, flow, "", fmt.Errorf("schedule %s names workflow %q, which the applied policy does not declare with kind %s", task, sch.Workflow, kernel.TaskKind)
	}
	member := sch.Member
	if member == "" && len(s.Policy.Members) == 1 {
		for name := range s.Policy.Members {
			member = name
		}
	}
	if _, ok := s.Policy.Members[member]; !ok {
		return sch, flow, "", fmt.Errorf("schedule %s names no declared member", task)
	}
	return sch, flow, member, nil
}

func (f *Factory) RunTask(actor string, d TaskDue) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil
		if err := s.MayHoldDriverLease(actor); err != nil {
			return fmt.Errorf("a task run is created by the driver: %w", err)
		}
		if !s.Blank {
			return errors.New("a task run needs a ledger created by satelle init")
		}
		sch, flow, member, err := s.taskSchedule(d.Task)
		if err != nil {
			return err
		}
		now := f.now()
		latest, err := sch.Latest(now)
		if err != nil {
			return fmt.Errorf("schedule %s: %w", d.Task, err)
		}
		due := time.UnixMilli(d.Due).UTC()
		if !due.Equal(latest) {
			return fmt.Errorf("task %s falls due at %s, not %s", d.Task, latest.Format(time.RFC3339), due.Format(time.RFC3339))
		}
		id := TaskRunID(s.Prefix(flow.Kind), d.Task, due)
		if it := s.Items[id]; it != nil {
			return fmt.Errorf("%w: %s is task %s's run due %s", ErrTaskRun, id, d.Task, due.Format(time.RFC3339))
		}
		if sch.Moved {
			if d.Revision == "" {
				return fmt.Errorf("schedule %s raises a run when main moves, and the due names no revision", d.Task)
			}
			if err := s.MovedSince(d.Task, d.Revision); err != nil {
				return err
			}
		}
		var superseded []string
		for _, prev := range s.TaskRuns(d.Task) {
			if active(prev) && prev.Hold == nil && !sch.Moved {
				s.holdSuperseded(prev, id, due)
				superseded = append(superseded, prev.ID)
			}
		}
		it := &Item{ID: id, Kind: flow.Kind, Member: member, Task: &Task{Name: d.Task, Due: due.UnixMilli()},
			Fields: map[string]string{"title": d.Task + " due " + due.Format(time.RFC3339)}}
		if sch.Moved {
			it.Revision = d.Revision
			it.Fields["title"] = d.Task + " of " + short(d.Revision) + " due " + due.Format(time.RFC3339)
		}
		s.Items[id] = it
		ev := map[string]any{"task": d.Task, "due": due.Format(time.RFC3339), "workflow": sch.Workflow, "member": member, "policy": s.Policy.Revision}
		if sch.Moved {
			ev["revision"] = d.Revision
		}
		if len(superseded) > 0 {
			ev["superseded"] = superseded
		}
		s.record(actor, OpTaskDue, id, "", mustJSON(ev))
		s.place(actor, it, sch.Workflow)
		out = cloneItem(it)
		return nil
	})
	return out, err
}

func (s *State) holdSuperseded(it *Item, next string, due time.Time) {
	ev := map[string]any{"cause": TaskSuperseded, "next": next, "due": due.Format(time.RFC3339), "station": it.Station}
	if len(it.Rejections) > 0 {
		ev["rejections"] = it.Rejections
	}
	if failed := s.failedGates(it.ID); len(failed) > 0 {
		ev["failed"] = failed
	}
	if it.Lease != nil {
		ev["epoch"] = it.Lease.Epoch
	}
	evidence := mustJSON(ev)
	st, _ := s.stationOf(it)
	it.Hold = &Hold{Station: it.Station, Obligation: TaskSuperseded, Evidence: evidence, Role: st.Role,
		Recovery: "the task's run " + next + " replaces it"}
	it.Lease, it.CheckWait = nil, nil
	s.record("satelle", OpHold, it.ID, it.Station, evidence)
}

func (s *State) failedGates(id string) []map[string]any {
	var out []map[string]any
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpGateResult {
			continue
		}
		var r CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Result != "reject" {
			continue
		}
		out = append(out, map[string]any{"gate": r.Gate, "event": e.Sequence, "output": r.Output, "revision": r.Revision})
	}
	return out
}
