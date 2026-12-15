package factory

import (
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpGateResult = "gate.result"

// CheckResult is the JSON evidence on a gate.result event. The event envelope
// supplies item, station and attribution (appendix D); output is a blob ID.
type CheckResult struct {
	Gate       string            `json:"gate"`
	Kind       string            `json:"kind"`
	Mode       kernel.Mode       `json:"mode"` // Resolved policy mode, not enforcement.
	Result     string            `json:"result"`
	Findings   []Finding         `json:"findings,omitempty"`
	Revision   string            `json:"revision"`
	Base       string            `json:"base"`
	Policy     string            `json:"policy"`
	GateDigest string            `json:"gate_digest"`
	Command    string            `json:"command"`
	Exit       int               `json:"exit"`
	Output     string            `json:"output"`
	QueuedMS   int64             `json:"queued_ms"`
	MS         int64             `json:"ms"`
	Cause      string            `json:"cause,omitempty"`
	Reset      string            `json:"reset,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
	Presented  uint64            `json:"presented,omitempty"`
	Round      int               `json:"round,omitempty"`
	Roster     string            `json:"roster,omitempty"`
	Candidates []string          `json:"candidates,omitempty"`
	Excluded   map[string]string `json:"excluded,omitempty"`
	Reviews    []ReviewAttempt   `json:"reviews,omitempty"`
	Deferred   []Finding         `json:"deferred,omitempty"`
	FollowUp   string            `json:"follow_up,omitempty"`
}

// Finding is one reason a gate rejected. Criteria cites the acceptance
// criteria (AC1, AC2, ...) of the item it concerns, when it names any.
type Finding struct {
	ID           string   `json:"id"`
	Text         string   `json:"text"`
	Location     string   `json:"location,omitempty"`
	Criteria     []string `json:"criteria,omitempty"`
	Scope        string   `json:"scope,omitempty"`
	Unclassified bool     `json:"unclassified,omitempty"`
}

// CheckWait is the retry state for a presentation, not a hold. A later
// revision or policy starts a different wait window.
type CheckWait struct {
	Gate, Cause, Reset, Revision, Base, Policy string
	Since                                      time.Time
}

// RecordChecks commits one station presentation from the local runner only.
// Never expose this as a Do command: the performer cannot supply a verdict.
// As in runChecks, the expensive work happens outside the transaction.
func (f *Factory) RecordChecks(before *State, id string, results []CheckResult) error {
	return f.recordGates(before, id, results, false)
}

// AdvanceUngated moves a presented worktree station that declares no gates
// onto its next station. The driver will do this; until it runs, the gate
// runner does, so a presented change is not stuck before the checks that
// follow. The presentation stays on the present event.
func (f *Factory) AdvanceUngated(before *State, id string) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || !s.Blank ||
			s.Policy == nil || before.Policy == nil || s.Policy.Revision != before.Policy.Revision ||
			s.HubID != before.HubID || !reflect.DeepEqual(it, before.Items[id]) {
			return errChanged
		}
		flow := s.Policy.Workflows[it.Workflow]
		st := flow.Stations[it.Station]
		if len(st.Gates) != 0 || !st.Worktree || st.Command != "" || st.Action != "" || st.Wait != "" || st.Next == "" {
			return fmt.Errorf("%s is not a presented station with no gates", it.Station)
		}
		p, ok := s.PresentedRevision(id)
		if !ok {
			return fmt.Errorf("%s has nothing presented at %s", id, it.Station)
		}
		if it.Git != nil {
			it.Git.Presented = nil
		}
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
		s.record("satelle", "item.advance", id, next, mustJSON(map[string]string{"revision": p.Revision, "policy": p.Policy}))
		return nil
	})
}

func (f *Factory) recordGates(before *State, id string, results []CheckResult, reviews bool) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || !s.Blank ||
			s.Policy == nil || before.Policy == nil || s.Policy.Revision != before.Policy.Revision ||
			s.HubID != before.HubID || !reflect.DeepEqual(it, before.Items[id]) {
			return errChanged
		}
		flow := s.Policy.Workflows[it.Workflow]
		st := flow.Stations[it.Station]
		if len(results) == 0 || len(results) != len(st.Gates) {
			return errors.New("incomplete station checks")
		}
		first := results[0]
		if it.Revision != "" && first.Revision != it.Revision {
			return errChanged
		}
		if st.Worktree {
			// The suite must be of the presentation satelle done recorded.
			p, ok := s.PresentedRevision(id)
			if !ok || first.Revision != p.Revision || first.Base != p.Base || first.Policy != p.Policy {
				return errChanged
			}
		}
		if reviews {
			p, ok := s.ReviewPresentation(id)
			if !ok || p.Base != first.Base || p.Revision != first.Revision || !reflect.DeepEqual(before.Authority, s.Authority) {
				return errChanged
			}
		}
		var wait *CheckWait
		var blocking *CheckResult
		rejected := false
		for i, r := range results {
			validKind := r.Kind == "check" || reviews && (r.Kind == "judge" || r.Kind == "approval")
			if !validKind || r.Gate != st.Gates[i] || r.Policy != s.Policy.Revision ||
				r.Revision != first.Revision || r.Base != first.Base ||
				!blobName.MatchString(r.GateDigest) || !blobName.MatchString(r.Output) {
				return fmt.Errorf("invalid evidence for gate %q", r.Gate)
			}
			switch r.Result {
			case "wait":
				if wait == nil {
					wait = &CheckWait{Gate: r.Gate, Cause: r.Cause, Reset: r.Reset, Revision: r.Revision, Base: r.Base, Policy: r.Policy}
					if w := it.CheckWait; w != nil && w.Policy == r.Policy && w.Base == r.Base && w.Revision == r.Revision {
						wait.Since = w.Since
					}
				}
			case "reject":
				rejected = true
				if reviews && r.Kind != "check" && r.Mode == kernel.Enforce && blocking == nil {
					blocking = &results[i]
				}
			case "pass":
			default:
				return errors.New("unknown check result")
			}
		}
		// A suite rejects once, even when several obligations fail. An outstanding
		// infrastructure wait gets retried as a suite and cannot spend a round.
		expired := wait != nil && !wait.Since.IsZero() && time.Since(wait.Since) >= 6*time.Hour
		pending := wait != nil && !expired
		round := it.Rejections[it.Station] + 1
		if rejected && !pending && !(reviews && expired) {
			if it.Rejections == nil {
				it.Rejections = map[string]int{}
			}
			it.Rejections[it.Station] = round
		}
		for i := range results {
			r := &results[i]
			if reviews && r.Kind != "check" {
				if err := s.recordReview(it, r, !pending); err != nil {
					return err
				}
			} else {
				s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
			}
			if pending {
				// Use the first wait event's clock so a replica can fold the same bound.
				if r.Result == "wait" && wait.Since.IsZero() {
					at, err := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
					if err != nil {
						return err
					}
					wait.Since = at
				}
				continue
			}
			if r.Result != "reject" && !(expired && r.Result == "wait") {
				continue
			}
			if reviews && r.Kind != "check" && r.Mode == kernel.Enforce {
				if expired && r.Result == "wait" {
					blocking = r
				}
				continue
			}
			action, target := "hold", ""
			if r.Result == "reject" && st.Failure != "" && round < st.Rounds {
				var err error
				target, err = kernel.NextStation(it.Workflow, flow, it.Station, kernel.RouteFailure)
				if err != nil {
					return err
				}
				action = "return"
			}
			observation := map[string]any{
				"gate": r.Gate, "obligation": r.Gate, "result_event": s.Sequence,
				"output": r.Output, "policy": r.Policy, "revision": r.Revision,
				"action": action, "return": target, "round": round,
				"mode": r.Mode, "applied_mode": kernel.Observe,
			}
			if r.Result == "wait" {
				observation["cause"] = "infrastructure"
				delete(observation, "round")
			}
			s.record("satelle", OpWouldRefuse, id, it.Station, mustJSON(observation))
		}
		if pending {
			it.CheckWait = wait
			return nil
		}
		it.CheckWait = nil
		if blocking != nil {
			return s.rejectReview(it, flow, blocking, round)
		}
		if it.Git != nil {
			// The station's gates took the presentation; a later visit presents anew.
			it.Git.Presented = nil
		}
		// Observe takes the normal edge, never the hypothetical rejection edge.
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
		s.record("satelle", "item.advance", id, next, mustJSON(map[string]string{"revision": first.Revision, "policy": first.Policy}))
		return nil
	})
}
