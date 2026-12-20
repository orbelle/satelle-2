package factory

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpGateResult = "gate.result"
	// OpAdvance moves an item along its normal edge, OpReturn along its
	// return route (rework), and OpHold stops it (SPEC 12.3).
	OpAdvance = "item.advance"
	OpReturn  = "item.return"
	OpHold    = "hold"
)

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
	Resolves   string            `json:"resolves,omitempty"`
	// Members are the item revisions a release candidate's revision merged
	// (story -> approved revision): its evidence binds both.
	Members map[string]string `json:"members,omitempty"`
	// Slots is, on a queue wait, the resource the check waited on and how
	// many of its slots were busy when it gave up.
	Slots    *Slots            `json:"slots,omitempty"`
	Digests  map[string]string `json:"digests,omitempty"`
	Fallback string            `json:"fallback,omitempty"`
	Run      *ActionsRun       `json:"run,omitempty"`
	Workers  []WorkerVersion   `json:"workers,omitempty"`
}

// Slots names a check resource and how many of its slots are busy.
type Slots struct {
	Resource string `json:"resource,omitempty"`
	Busy     int    `json:"busy"`
	Capacity int    `json:"capacity"`
}

// String says it in plain words, such as "go-test, 3 of 4 slots busy"; the
// default host check slot is "the default slot".
func (s Slots) String() string {
	return fmt.Sprintf("%s, %d of %d slots busy", cmp.Or(s.Resource, "the default slot"), s.Busy, s.Capacity)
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
	Test         string   `json:"test,omitempty"`
	Flake        bool     `json:"flake,omitempty"`
	Quarantined  bool     `json:"quarantined,omitempty"`
	Fix          string   `json:"fix,omitempty"`
}

// CheckWait is the retry state for a presentation, not a hold. A later
// revision or policy starts a different wait window.
type CheckWait struct {
	Gate, Cause, Reset, Revision, Base, Policy string
	Since                                      time.Time
	// Slots is the resource a queue wait waits on and its busy slots, as
	// the wait's first result recorded them.
	Slots    *Slots   `json:",omitempty"`
	WaitsFor []string `json:",omitempty"`
}

// Reason says why the item waits: the gate (none for a driver wait), the
// cause, the resource and its busy slots for a queue wait, and when it
// resets.
func (w *CheckWait) Reason() string {
	reason := w.Cause
	if w.Gate != "" {
		reason = w.Gate + ": " + w.Cause
	}
	if w.Slots != nil {
		reason += " on " + w.Slots.String()
	}
	if w.Reset != "" {
		reason += " until " + w.Reset
	}
	return reason
}

// RecordChecks commits one station presentation from the local runner only.
// A failed obligation in observe mode is recorded as would_refuse and the
// item takes its normal edge (SPEC 10.1); in enforce mode the item returns
// to the station's return route within its rounds, else it is held.
// Never expose this as a Do command: the performer cannot supply a verdict.
// As in runChecks, the expensive work happens outside the transaction.
func (f *Factory) RecordChecks(before *State, id string, results []CheckResult) error {
	return f.RecordChecksAt(PreconditionOf(before, id), id, results)
}

func (f *Factory) RecordChecksAt(pre Precondition, id string, results []CheckResult) error {
	return f.recordGates(pre, id, results, false)
}

// AdvanceUngated moves a presented worktree station that declares no gates
// onto its next station. The driver will do this; until it runs, the gate
// runner does, so a presented change is not stuck before the checks that
// follow. The presentation stays on the present event.
func (f *Factory) AdvanceUngated(before *State, id string) error {
	return f.AdvanceUngatedAt(PreconditionOf(before, id), id)
}

func (f *Factory) AdvanceUngatedAt(pre Precondition, id string) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || !s.Blank || s.Policy == nil {
			return errChanged
		}
		if err := pre.Check(s, id); err != nil {
			return err
		}
		flow := s.Policy.Workflows[it.Workflow]
		st := flow.Stations[it.Station]
		if len(st.Gates) != 0 || !st.Worktree && !st.PresentsRecords() || st.Command != "" || st.Action != "" || st.Wait != "" || st.Next == "" {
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
		s.storyDone(it)
		return nil
	})
}

func (f *Factory) recordGates(pre Precondition, id string, given []CheckResult, reviews bool) error {
	var results []CheckResult
	defer func() { copy(given, results) }()
	err := f.update(func(s *State) error {
		results = slices.Clone(given)
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || !s.Blank || s.Policy == nil {
			return errChanged
		}
		if s.Policy.carries(pre.Policy, it.Workflow, it.Station) {
			pre.Policy = s.Policy.Revision
		}
		if err := pre.check(s, id, reviews); err != nil {
			return err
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
		if st.Worktree || st.PresentsRecords() {
			// The suite must be of the presentation satelle done recorded.
			p, ok := s.PresentedRevision(id)
			if !ok || first.Revision != p.Revision || first.Base != p.Base || first.Policy != p.Policy {
				return errChanged
			}
		} else if it.Git != nil && it.Git.Pushed != "" && (first.Revision != it.Git.Pushed || first.Base != it.Git.Base) {
			// Downstream of the tree, the suite must be of the recorded tip.
			return errChanged
		}
		if len(st.Outputs) > 0 && !st.PresentsRecords() {
			return errors.New("a station with declared outputs presents them as records, which only an agent station without a worktree attaches")
		}
		var reviewed uint64
		if reviews {
			p, ok := s.ReviewPresentation(id)
			if !ok || p.Base != first.Base || p.Revision != first.Revision {
				return errChanged
			}
			reviewed = p.Seq
		}
		var wait *CheckWait
		rejected := false
		for i, r := range results {
			declared := s.Policy.Gates[r.Gate].Kind
			validKind := r.Kind == declared && (r.Kind == "check" || r.Kind == kernel.AssessKind || reviews && (r.Kind == "judge" || r.Kind == "approval"))
			if !validKind || r.Gate != st.Gates[i] || !s.Policy.admits(r.Policy, it.Workflow, it.Station) ||
				r.Revision != first.Revision || r.Base != first.Base ||
				!blobName.MatchString(r.GateDigest) || !blobName.MatchString(r.Output) {
				return fmt.Errorf("invalid evidence for gate %q", r.Gate)
			}
			switch r.Result {
			case "wait":
				if wait == nil {
					wait = &CheckWait{Gate: r.Gate, Cause: r.Cause, Reset: r.Reset, Revision: r.Revision, Base: r.Base, Policy: r.Policy, Slots: r.Slots}
					if w := it.CheckWait; w != nil && w.Policy == r.Policy && w.Base == r.Base && w.Revision == r.Revision {
						wait.Since = w.Since
					}
				}
			case "reject":
				rejected = true
			case "pass":
			default:
				return errors.New("unknown check result")
			}
		}
		// A suite rejects once, even when several obligations fail. An outstanding
		// infrastructure wait gets retried as a suite and cannot spend a round.
		expired := wait != nil && !wait.Since.IsZero() && f.now().Sub(wait.Since) >= WaitBound
		pending := wait != nil && !expired
		// The same infrastructure wait again (a busy gate slot, an
		// unavailable judge) with no new verdict is a retry of the wait
		// already recorded: it is recorded once, not on every sweep, and its
		// bound runs from the first. A wait past its bound is recorded below.
		if pending && sameWait(it.CheckWait, wait) && !freshVerdict(results) {
			return errUnchanged
		}
		// An enforced obligation whose wait outlived its bound holds the item
		// (SPEC 12.2) before any rejection returns it: a return would spend a
		// round on what the infrastructure, not the work, failed.
		exhausted := false
		for _, r := range results {
			if expired && r.Result == "wait" && r.Mode == kernel.Enforce {
				exhausted = true
			}
		}
		round := it.Rejections[it.Station] + 1
		if rejected && !pending && !exhausted {
			if it.Rejections == nil {
				it.Rejections = map[string]int{}
			}
			it.Rejections[it.Station] = round
		}
		// Every failed obligation whose mode is enforce, check or review, in
		// station order: the station settles once, with all their findings.
		var enforced []map[string]any
		resultEvents := make([]uint64, len(results))
		for i := range results {
			r := &results[i]
			// The event that carries this obligation's verdict: recorded
			// now, or, for a reused review verdict, on the earlier run.
			resultEvent := uint64(0)
			if reviews && r.Kind != "check" {
				var err error
				if resultEvent, err = s.recordReview(it, r, f.now()); err != nil {
					return err
				}
			} else {
				if r.Kind == "check" {
					if err := s.quarantine(it, r); err != nil {
						return err
					}
				}
				s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
				resultEvent = s.Sequence
			}
			resultEvents[i] = resultEvent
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
				"gate": r.Gate, "obligation": r.Gate, "kind": r.Kind, "result_event": resultEvent,
				"output": r.Output, "policy": r.Policy, "revision": r.Revision,
				"action": action, "return": target, "round": round,
				"mode": r.Mode, "applied_mode": kernel.Observe,
			}
			if r.Result == "wait" {
				observation["cause"] = "infrastructure"
				delete(observation, "round")
			}
			if r.Mode == kernel.Enforce {
				// Enforce: the driver returns or holds the item for real below.
				observation["findings"], observation["applied_mode"] = r.Findings, kernel.Enforce
				enforced = append(enforced, observation)
				continue
			}
			if it.observedAtSubmission(round) {
				continue
			}
			s.record("satelle", OpWouldRefuse, id, it.Station, mustJSON(observation))
		}
		if pending {
			it.CheckWait = wait
			return nil
		}
		it.CheckWait = nil
		if it.Git != nil {
			// The station's gates took the presentation; a later visit presents anew.
			it.Git.Presented = nil
		}
		action := ""
		var rec *ApprovalRecord
		failed := false
		if reviews && len(enforced) == 0 {
			rec, failed = s.approvalFailures(it, flow, results)
		}
		if failed && len(flow.Risk.Levels) == 0 {
			s.refuseApproval(it, st, rec)
			return nil
		}
		if reviews {
			forced := ""
			if failed {
				forced = highestLevel(flow, results)
			}
			action = s.recordApprovalRisk(it, flow, results, len(enforced) > 0, forced, rec)
		}
		if len(enforced) > 0 {
			enforced = withDeferred(enforced, results, resultEvents, returns(st, rejected && !exhausted, round))
			return s.settleFailure(it, flow, st, rejected && !exhausted, round, first.Revision, first.Policy, enforced)
		}
		approver := approvedBy(results)
		if approver != "" {
			it.Revision = first.Revision
			it.ApprovedBy = approver
		}
		if rec != nil {
			if it.Assessed != nil && it.Assessed.Moment == kernel.MomentApproval {
				rec.Level, rec.Action = it.Assessed.Level, it.Assessed.Action
			}
			s.recordApproval(it, rec)
		}
		if action == ActionAndon && approver != "" {
			return s.openRiskAndon(it, flow, first.Revision, first.Policy, approver, rec)
		}
		// A check station downstream of the tree checked the recorded tip
		// under the applied policy. When the last presentation was made
		// under an earlier one (a post-apply route-back to this station),
		// the tip is re-presented under the applied policy, so the judge
		// station ahead reviews it (ReviewPresentation) instead of waiting.
		if !st.Worktree && it.Train == nil && it.Git != nil && it.Git.Pushed == first.Revision && it.Git.Base == first.Base {
			if stale, ok := s.StalePresentation(id); ok {
				s.represent(it, stale)
			}
		}
		if reviews {
			s.record("satelle", OpReviewDeferred, id, it.Station, mustJSON(map[string]any{
				"presented": reviewed, "revision": first.Revision, "follow_ups": deferredFollowUps(results)}))
		}
		// Observe takes the normal edge, never the hypothetical rejection edge.
		return s.advance(it, flow, first.Revision, first.Policy)
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

func withDeferred(failed []map[string]any, results []CheckResult, resultEvents []uint64, passingGates bool) []map[string]any {
	for i, r := range results {
		if len(r.Deferred) == 0 {
			continue
		}
		listed := false
		for _, f := range failed {
			if f["gate"] == r.Gate {
				findings, _ := f["findings"].([]Finding)
				f["findings"] = append(slices.Clone(findings), r.Deferred...)
				listed = true
			}
		}
		if !listed && passingGates {
			failed = append(failed, map[string]any{
				"gate": r.Gate, "obligation": r.Gate, "kind": r.Kind, "result": r.Result, "result_event": resultEvents[i],
				"output": r.Output, "policy": r.Policy, "revision": r.Revision, "mode": r.Mode,
				"findings": slices.Clone(r.Deferred), "deferred": true,
			})
		}
	}
	return failed
}

// Unchanged reports whether w and o are the same wait with the same start:
// a record between them added nothing (nil is no wait).
func (w *CheckWait) Unchanged(o *CheckWait) bool {
	return w != nil && sameWait(o, w) && w.Since.Equal(o.Since)
}

// sameWait reports whether an item already waits on w: the same gate,
// cause and reset on the same presentation under the same policy.
func sameWait(current, w *CheckWait) bool {
	return current != nil && current.Gate == w.Gate && current.Cause == w.Cause && current.Reset == w.Reset &&
		current.Revision == w.Revision && current.Base == w.Base && current.Policy == w.Policy
}

// freshVerdict reports whether a review result carries a vote given on
// this run (not reused from an earlier one): it must be recorded.
func freshVerdict(results []CheckResult) bool {
	for _, r := range results {
		for _, a := range r.Reviews {
			if (a.Result == "pass" || a.Result == "reject") && !a.Reused {
				return true
			}
		}
	}
	return false
}

// approvedBy returns the approving reviewer agent(s) when a station's approval
// gate passed (D7): every vote that approves in the gate's round, as the
// review panel counts it (Approves), so from round 2 a vote whose findings
// are all deferred approves. A rejected approval in observe mode returns "".
func approvedBy(results []CheckResult) string {
	var approvers []string
	for _, r := range results {
		if r.Kind != "approval" || r.Result != "pass" {
			continue
		}
		for _, a := range r.Reviews {
			if Approves(r.Round, a) && a.Agent != "" && !slices.Contains(approvers, a.Agent) {
				approvers = append(approvers, a.Agent)
			}
		}
	}
	return strings.Join(approvers, ",")
}

// WaitBound is how long an infrastructure wait may last before the
// obligation holds the item (SPEC 12.2).
const WaitBound = 6 * time.Hour

// SameItem reports whether a and b are the same item state for a gate
// transaction: everything but the driver's session record, which moves
// with the session's process and not with the work.
func SameItem(a, b *Item) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.Run, y.Run = nil, nil
	return reflect.DeepEqual(&x, &y)
}

// advance moves it along its normal edge (item.advance).
func (s *State) advance(it *Item, flow kernel.Flow, revision, policy string) error {
	next, err := kernel.NextStation(it.Workflow, flow, it.Station, kernel.RouteNormal)
	if err != nil {
		return err
	}
	it.CheckWait = nil
	it.Completed = append(it.Completed, it.Station)
	it.Station = next
	if flow.Stations[next].Terminal {
		it.Done = true
		it.Route = Route(flow)
	}
	s.record("satelle", OpAdvance, it.ID, next, mustJSON(map[string]string{"revision": revision, "policy": policy}))
	s.storyDone(it)
	return nil
}

// settleFailure is an enforced failure of a station's obligations: a
// rejection within the station's rounds returns the item along its return
// route with the findings (item.return); a rejection past its rounds, or an
// infrastructure wait past its bound, holds it (SPEC 12.3). failed lists the
// failed obligations with their findings and evidence.
func returns(st kernel.Station, rejected bool, round int) bool {
	return rejected && st.Failure != "" && round < st.Rounds
}

func (s *State) settleFailure(it *Item, flow kernel.Flow, st kernel.Station, rejected bool, round int, revision, policy string, failed []map[string]any) error {
	from := it.Station
	it.CheckWait = nil
	if it.Git != nil {
		it.Git.Presented = nil
	}
	if returns(st, rejected, round) {
		target, err := kernel.NextStation(it.Workflow, flow, from, kernel.RouteFailure)
		if err != nil {
			return err
		}
		it.Station = target
		it.Revision, it.ApprovedBy = "", ""
		var findings []any
		for _, f := range failed {
			if list, ok := f["findings"].([]Finding); ok {
				for _, x := range list {
					findings = append(findings, x)
				}
			}
		}
		// failed[] carries each obligation's evidence; gate, return and
		// findings summarise them (the first failed gate, every finding).
		s.record("satelle", OpReturn, it.ID, target, mustJSON(map[string]any{
			"from": from, "to": target, "return": target, "gate": failed[0]["gate"], "round": round, "rounds": st.Rounds,
			"revision": revision, "policy": policy, "failed": failed, "findings": findings}))
		return nil
	}
	cause := "rounds"
	if !rejected {
		cause = "infrastructure"
	}
	obligations := make([]string, 0, len(failed))
	for _, f := range failed {
		obligations = append(obligations, fmt.Sprint(f["gate"]))
	}
	evidence := mustJSON(map[string]any{"cause": cause, "round": round, "rounds": st.Rounds,
		"revision": revision, "policy": policy, "failed": failed})
	it.Hold = &Hold{Station: from, Obligation: strings.Join(obligations, ","), Evidence: evidence, Role: st.Role}
	it.Hold.Recovery = resumeRecovery(it.ID, holdCause(it.Hold))
	s.record("satelle", OpHold, it.ID, from, evidence)
	return nil
}
