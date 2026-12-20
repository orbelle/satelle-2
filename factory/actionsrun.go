package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpRunDispatched = "run.dispatched"
	OpRunRequested  = "run.requested"
	OpRunConcluded  = "run.concluded"
	OpUpdateSettled = "fleet.updated"
	RunGateKind     = "run"
	UpdateGateKind  = "update"
	HoldRunFailed   = "run-failed"
	RunSuccess      = "success"
)

var ErrWorkersBehind = errors.New("not every joined worker reports the published version")

type ActionsRun struct {
	Item        string  `json:"item"`
	Workflow    string  `json:"workflow"`
	Repo        string  `json:"repo,omitempty"`
	Commit      string  `json:"commit"`
	Run         int64   `json:"run"`
	URL         string  `json:"url,omitempty"`
	Conclusion  string  `json:"conclusion,omitempty"`
	FailingStep string  `json:"failing_step,omitempty"`
	Before      []int64 `json:"before,omitempty"`
	Requested   int64   `json:"requested,omitempty"`
}

func (r ActionsRun) Passed() bool { return r.Conclusion == RunSuccess }

type UpdateSettle struct {
	Item string `json:"item"`
}

type WorkerVersion struct {
	Host    string `json:"host"`
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

func ItemCommit(it *Item) string {
	if it == nil {
		return ""
	}
	if it.Revision != "" {
		return it.Revision
	}
	if it.Git != nil {
		return it.Git.Pushed
	}
	return ""
}

func (s *State) actionStation(id, action string) (*Item, kernel.Flow, kernel.Station, error) {
	it := s.Items[id]
	if it == nil {
		return nil, kernel.Flow{}, kernel.Station{}, fmt.Errorf("no item %s", id)
	}
	if !active(it) || it.Hold != nil || s.Policy == nil {
		return nil, kernel.Flow{}, kernel.Station{}, fmt.Errorf("%w: %s is not open", errChanged, id)
	}
	flow := s.Policy.Workflows[it.Workflow]
	st, ok := flow.Stations[it.Station]
	if !ok || st.Action != action || action == "run" && st.Actions == "" {
		return nil, kernel.Flow{}, kernel.Station{}, fmt.Errorf("%w: %s stands at %s, which is not a %s station", errChanged, id, it.Station, action)
	}
	return it, flow, st, nil
}

func (f *Factory) RecordDispatch(actor string, r ActionsRun) error {
	return f.update(func(s *State) error {
		if err := s.MayHoldDriverLease(actor); err != nil {
			return fmt.Errorf("a GitHub Actions run is dispatched by the driver: %w", err)
		}
		it, _, st, err := s.actionStation(r.Item, "run")
		if err != nil {
			return err
		}
		if r.Run < 0 || r.Workflow != st.Actions || r.Commit == "" || r.Commit != ItemCommit(it) {
			return fmt.Errorf("the dispatch for %s at %s names run %d of %q on %q, not a run of %s on the item's commit %q",
				r.Item, it.Station, r.Run, r.Workflow, r.Commit, st.Actions, ItemCommit(it))
		}
		d := it.Dispatched
		if d != nil && (it.DispatchedAt != it.Station || d.Commit != r.Commit || d.Workflow != r.Workflow) {
			d = nil
		}
		switch {
		case d != nil && d.Run > 0 && d.Run == r.Run:
			return errUnchanged
		case d != nil && d.Run > 0:
			return fmt.Errorf("%s already dispatched run %d of %s at %s", r.Item, d.Run, d.Workflow, it.Station)
		case r.Run == 0:
			r.Requested = f.now().UnixMilli()
		case d != nil:
			r.Before, r.Requested = d.Before, d.Requested
		}
		r.Conclusion, r.FailingStep = "", ""
		it.Dispatched, it.DispatchedAt = &r, it.Station
		op := OpRunDispatched
		if r.Run == 0 {
			op = OpRunRequested
		}
		s.record(actor, op, it.ID, it.Station, mustJSON(r))
		return nil
	})
}

func (f *Factory) RecordRunConcluded(actor string, r ActionsRun) error {
	return f.update(func(s *State) error {
		if err := s.MayHoldDriverLease(actor); err != nil {
			return fmt.Errorf("a GitHub Actions run's conclusion is recorded by the driver: %w", err)
		}
		it, flow, st, err := s.actionStation(r.Item, "run")
		if err != nil {
			return err
		}
		d := it.Dispatched
		if d == nil || it.DispatchedAt != it.Station || d.Run <= 0 || d.Run != r.Run || d.Commit != r.Commit || d.Workflow != r.Workflow || r.Conclusion == "" {
			return fmt.Errorf("%s has not dispatched run %d at %s, or the run has no conclusion", r.Item, r.Run, it.Station)
		}
		r.Before, r.Requested = nil, 0
		s.record(actor, OpRunConcluded, it.ID, it.Station, mustJSON(r))
		result := "reject"
		if r.Passed() {
			result = "pass"
		}
		gate := CheckResult{Gate: st.Actions, Kind: RunGateKind, Mode: kernel.Enforce, Result: result, Revision: r.Commit,
			Policy: s.Policy.Revision, Run: &r}
		if !r.Passed() {
			gate.Findings = []Finding{{ID: "F1", Text: runFailure(r)}}
		}
		s.record(actor, OpGateResult, it.ID, it.Station, mustJSON(gate))
		it.Dispatched, it.DispatchedAt = nil, ""
		if !r.Passed() {
			evidence := mustJSON(map[string]any{"cause": HoldRunFailed, "workflow": r.Workflow, "run": r.Run, "url": r.URL,
				"conclusion": r.Conclusion, "failing_step": r.FailingStep, "commit": r.Commit})
			it.Hold = &Hold{Station: it.Station, Obligation: HoldRunFailed, Evidence: evidence, Role: st.Role,
				Recovery: "fix what " + runFailure(r) + " names, then unpark the item to run " + r.Workflow + " again"}
			it.CheckWait = nil
			s.record(actor, OpHold, it.ID, it.Station, evidence)
			return nil
		}
		return s.advanceAction(actor, it, flow, map[string]any{"workflow": r.Workflow, "run": r.Run, "url": r.URL, "commit": r.Commit})
	})
}

func runFailure(r ActionsRun) string {
	out := fmt.Sprintf("%s run %d concluded %s", r.Workflow, r.Run, r.Conclusion)
	if r.FailingStep != "" {
		out += " at step " + r.FailingStep
	}
	if r.URL != "" {
		out += " (" + r.URL + ")"
	}
	return out
}

func (s *State) advanceAction(actor string, it *Item, flow kernel.Flow, evidence map[string]any) error {
	next, err := kernel.NextStation(it.Workflow, flow, it.Station, kernel.RouteNormal)
	if err != nil {
		return err
	}
	it.Completed = append(it.Completed, it.Station)
	it.Station = next
	if flow.Stations[next].Terminal {
		it.Done = true
		it.Route = Route(flow)
	}
	s.record(actor, OpAdvance, it.ID, next, mustJSON(evidence))
	return nil
}

func (s *State) Workers(now int64) []WorkerVersion {
	var out []WorkerVersion
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		if r := s.Drivers[host]; r.live(now) {
			out = append(out, WorkerVersion{Host: host, Version: r.Version, Commit: r.Commit})
		}
	}
	return out
}

func WorkersBehind(workers []WorkerVersion, commit string) []string {
	var out []string
	for _, w := range workers {
		if w.Commit == "" || commit == "" || !strings.HasPrefix(commit, w.Commit) && !strings.HasPrefix(w.Commit, commit) {
			out = append(out, fmt.Sprintf("%s runs %s", w.Host, reportedBuild(w.Version, w.Commit)))
		}
	}
	return out
}

func reportedBuild(version, commit string) string {
	switch {
	case version != "" && commit != "":
		return version + " (" + commit + ")"
	case version != "" || commit != "":
		return version + commit
	}
	return "no reported version"
}

func (f *Factory) RecordUpdateSettled(actor string, u UpdateSettle) error {
	return f.update(func(s *State) error {
		if err := s.MayHoldDriverLease(actor); err != nil {
			return fmt.Errorf("an update station is settled by the driver: %w", err)
		}
		it, flow, _, err := s.actionStation(u.Item, "update")
		if err != nil {
			return err
		}
		commit := ItemCommit(it)
		if commit == "" {
			return fmt.Errorf("%s names no commit, so no published version can be reported", it.ID)
		}
		workers := s.Workers(f.now().UnixMilli())
		if len(workers) == 0 {
			return fmt.Errorf("%w: no joined worker reports", ErrWorkersBehind)
		}
		if behind := WorkersBehind(workers, commit); len(behind) > 0 {
			return fmt.Errorf("%w: %s", ErrWorkersBehind, strings.Join(behind, "; "))
		}
		s.record(actor, OpUpdateSettled, it.ID, it.Station, mustJSON(map[string]any{"commit": commit, "workers": workers}))
		gate := CheckResult{Gate: it.Station, Kind: UpdateGateKind, Mode: kernel.Enforce, Result: "pass", Revision: commit,
			Policy: s.Policy.Revision, Workers: workers}
		s.record(actor, OpGateResult, it.ID, it.Station, mustJSON(gate))
		return s.advanceAction(actor, it, flow, map[string]any{"commit": commit, "workers": workers})
	})
}
