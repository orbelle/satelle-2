package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const CommandSet = 8

const (
	OpDriverHold         = "driver.hold"
	OpInfrastructureHold = "driver.hold-infrastructure"
	OpDriverWait         = "driver.wait"
	OpDriverWaitQuota    = "driver.wait-quota"
	OpLapse              = factory.OpLapse
	OpLapseUnavailable   = "lease.lapse-unavailable"
	OpProbeUnavailable   = factory.OpUnavailable
	OpRecovered          = factory.OpRecovered
	OpLaunchHold         = "launch.hold"
	OpLaunchRelease      = "launch.release"
	OpVerdict            = "judge.verdict"
	OpGateResults        = "gate.results"
	OpGateAdvance        = "gate.advance"
	OpGateReviews        = "gate.reviews"
	OpRebase             = factory.OpRebase
	OpRebaseConflict     = "driver.rebase-conflict"
	OpStationLand        = factory.OpStationLand
	OpAdopt              = "session.adopt"
	OpReconcile          = "item.reconcile"
	OpApplyOverdue       = "policy.apply-overdue"
	OpApplyDrop          = "policy.apply-drop"
	OpApplyPending       = "policy.apply-pending"
	OpApplyStalled       = "policy.apply-stalled"
	OpApplyTip           = "policy.apply-tip"
	OpStoryFileRemoved   = factory.OpStoryFileRemoved
	OpSessionLogStored   = factory.OpSessionLogStored
	OpDriverUpdated      = factory.OpDriverUpdated
	OpDriverUpdateFailed = factory.OpDriverUpdateFailed
	OpHooksRepinned      = factory.OpHooksRepinned
	OpImprovementFinding = factory.OpImprovementFinding
	OpImprovementWait    = factory.OpImprovementWait
	OpImprovementFailed  = factory.OpImprovementFailed
	OpDispatchedLaunch   = factory.OpLaunch
	OpDispatchedRunState = factory.OpRunState
	OpPullRequest        = factory.OpPullRequest
	OpFlowLimit          = factory.OpFlowLimit
	OpFactoryStopped     = "andon.factory-stopped"
	OpFactorySpell       = factory.OpFactoryStopped
	OpCheckRun           = factory.OpCheckRun
	OpDependencies       = "driver.dependencies"
	OpRequestMoot        = "request.moot"
)

var DriverOps = []string{OpDriverHold, OpInfrastructureHold, OpDriverWait, OpDriverWaitQuota, OpLapse, OpLapseUnavailable,
	OpProbeUnavailable, OpRecovered, OpLaunchHold, OpLaunchRelease, OpVerdict, OpGateResults, OpGateAdvance, OpGateReviews,
	OpRebase, OpRebaseConflict, OpStationLand, OpAdopt, OpReconcile, OpApplyOverdue, OpApplyDrop, OpApplyPending, OpApplyStalled, OpApplyTip, OpStoryFileRemoved, OpSessionLogStored,
	OpDriverUpdated, OpDriverUpdateFailed, OpHooksRepinned, OpImprovementFinding, OpImprovementWait, OpImprovementFailed, OpPullRequest, OpFlowLimit, OpCheckRun,
	OpFactoryStopped, OpFactorySpell, OpDependencies, OpRequestMoot}

type Act struct {
	Station      string                           `json:"station,omitempty"`
	Cause        string                           `json:"cause,omitempty"`
	Reset        string                           `json:"reset,omitempty"`
	Redispatch   int                              `json:"redispatch,omitempty"`
	Detail       map[string]any                   `json:"detail,omitempty"`
	Agents       []string                         `json:"agents,omitempty"`
	Verdict      *factory.Verdict                 `json:"verdict,omitempty"`
	Unavailable  *factory.Unavailable             `json:"unavailable,omitempty"`
	Declared     *kernel.Unavailability           `json:"declared,omitempty"`
	Recovered    *factory.Recovered               `json:"recovered,omitempty"`
	Rebase       *factory.Rebase                  `json:"rebase,omitempty"`
	Conflict     *factory.RebaseConflict          `json:"conflict,omitempty"`
	Land         *factory.StationLand             `json:"land,omitempty"`
	Results      []factory.CheckResult            `json:"results,omitempty"`
	Reconcile    *factory.Reconcile               `json:"reconcile,omitempty"`
	Run          *factory.Run                     `json:"run,omitempty"`
	Launch       json.RawMessage                  `json:"launch,omitempty"`
	State        string                           `json:"state,omitempty"`
	Group        int                              `json:"group,omitempty"`
	Driver       string                           `json:"driver,omitempty"`
	Seq          uint64                           `json:"seq,omitempty"`
	Limit        time.Duration                    `json:"limit,omitempty"`
	Pre          *factory.Precondition            `json:"pre,omitempty"`
	Path         string                           `json:"path,omitempty"`
	Declarations map[string]kernel.Unavailability `json:"declarations,omitempty"`
	Updated      *factory.DriverUpdated           `json:"updated,omitempty"`
	UpdateFailed *factory.DriverUpdateFailed      `json:"update_failed,omitempty"`
	Repinned     *factory.HooksRepinned           `json:"repinned,omitempty"`
	Reason       string                           `json:"reason,omitempty"`
	Improvement  *factory.ImprovementReport       `json:"improvement,omitempty"`
	Failure      *factory.ImprovementFailure      `json:"failure,omitempty"`
	PullRequest  *factory.PullRequest             `json:"pull_request,omitempty"`
	Usage        *factory.Usage                   `json:"usage,omitempty"`
	Items        []string                         `json:"items,omitempty"`
	Ended        *factory.Ended                   `json:"ended,omitempty"`
	Spell        *factory.StoppedSpell            `json:"spell,omitempty"`
	Stalled      *factory.StalledApply            `json:"stalled,omitempty"`
	CheckRun     *factory.CheckRun                `json:"check_run,omitempty"`
	SessionLog   *factory.SessionLog              `json:"session_log,omitempty"`
}

type PendingRefusal struct {
	Why       string `json:"why"`
	Unchanged bool   `json:"unchanged,omitempty"`
	Gone      bool   `json:"gone,omitempty"`
}

func refusedPending(err error) *PendingRefusal {
	switch {
	case errors.Is(err, factory.ErrNoPendingApply):
		return &PendingRefusal{Why: err.Error(), Gone: true}
	case errors.Is(err, factory.ErrPendingRefused):
		return &PendingRefusal{Why: err.Error(), Unchanged: errors.Is(err, factory.ErrPolicyUnchanged)}
	}
	return nil
}

func (c Command) applyPending(f factory.Factory) (r Result, err error) {
	if c.Tree == "" {
		return r, fmt.Errorf("%s: a pending policy apply from a joined driver needs the policy tree it uploaded", c.Op)
	}
	report, err := f.ApplyPendingTree(c.Tree, uploadedPolicy(f, c.checkout, c))
	if r.Refused = refusedPending(err); r.Refused != nil {
		return r, nil
	}
	r.Applied = &report
	return r, err
}

func (c Command) applyTip(f factory.Factory, a Act) (r Result, err error) {
	if c.Tree == "" {
		return r, fmt.Errorf("%s: the apply of main's tip from a joined driver needs the policy tree it uploaded", c.Op)
	}
	report, err := f.RecordTipApplyTree(a.Items, c.Tree, uploadedPolicy(f, c.checkout, c))
	r.Applied = &report
	return r, err
}

func (r *PendingRefusal) Err() error {
	switch {
	case r.Gone:
		return factory.ErrNoPendingApply
	case r.Unchanged:
		return factory.RefusedPending(factory.ErrPolicyUnchanged)
	}
	return factory.RefusedPending(errors.New(r.Why))
}

func (c Command) DriverCommand() bool {
	return slices.Contains(DriverOps, c.Op) || c.Dispatched && (c.Op == OpDispatchedLaunch || c.Op == OpDispatchedRunState)
}

func (c Command) Dispatches() bool {
	return c.Op == factory.OpClaim && (c.Selection != "" || c.For != "")
}

func Declarations(results []factory.CheckResult) map[string]kernel.Unavailability {
	var out map[string]kernel.Unavailability
	for _, r := range results {
		for _, a := range r.Reviews {
			if a.Unavailable.Cooldown == "" && len(a.Unavailable.Output) == 0 {
				continue
			}
			if out == nil {
				out = map[string]kernel.Unavailability{}
			}
			out[a.Agent] = a.Unavailable
		}
	}
	return out
}

func Declare(results []factory.CheckResult, declared map[string]kernel.Unavailability) {
	for i := range results {
		for j := range results[i].Reviews {
			a := &results[i].Reviews[j]
			if d, ok := declared[a.Agent]; ok {
				a.Unavailable = d
			}
		}
	}
}

func Needs(op string) int { return Command{Op: op}.needs() }

func (c Command) needs() int {
	if c.Op == OpHostBatch {
		return 8
	}
	if c.Op == OpApplyStalled || slices.Contains(ActionsOps, c.Op) {
		return 7
	}
	if c.Op == OpApplyTip {
		return 6
	}
	if c.Op == OpApplyPending {
		return 5
	}
	if c.Op == OpObserveBatch {
		return 4
	}
	if DriverLeaseOp(c.Op) || c.DriverEpoch != 0 {
		return 3
	}
	if c.DriverCommand() || c.Selection != "" {
		return 2
	}
	return 1
}

var ErrHubUpgrade = errors.New("the hub must be upgraded")

type UpgradeError struct {
	Op                        string
	Protocol, Commands, Needs int
	Refusal                   string
}

func (e UpgradeError) Error() string {
	return fmt.Sprintf("the hub speaks protocol %d with command set %d and refused %s (%s), which needs command set %d: %v",
		e.Protocol, e.Commands, e.Op, e.Refusal, e.Needs, ErrHubUpgrade)
}

func (e UpgradeError) Unwrap() error { return ErrHubUpgrade }

func (c Command) act() (Act, error) {
	if c.Act == nil {
		return Act{}, fmt.Errorf("%s: missing act", c.Op)
	}
	return *c.Act, nil
}

func (c Command) precondition(a Act) (factory.Precondition, error) {
	if a.Pre == nil {
		return factory.Precondition{}, fmt.Errorf("%s: missing precondition", c.Op)
	}
	return *a.Pre, nil
}

func (c Command) applyDriver(f factory.Factory) (r Result, err error) {
	if !c.DriverCommand() {
		return r, fmt.Errorf("operation %q not allowed at the hub", c.Op)
	}
	a, err := c.act()
	if err != nil {
		return r, err
	}
	id, n := c.Item, c.Epoch
	switch c.Op {
	case OpDriverHold:
		r.Wrote, err = f.DriverHold(id, a.Station, a.Cause)
	case OpInfrastructureHold:
		r.Wrote, err = f.InfrastructureHold(id, a.Station, a.Cause, a.Agents)
	case OpDriverWait:
		r.Wrote, err = f.DriverWait(id, a.Station, a.Cause)
	case OpDriverWaitQuota:
		r.Wrote, err = f.DriverWaitQuota(id, a.Station, a.Cause, a.Reset)
	case OpLapse:
		r.Wrote, err = f.Lapse(id, n, a.Cause, a.Redispatch, a.Detail)
	case OpLapseUnavailable, OpProbeUnavailable:
		if a.Unavailable == nil {
			return r, fmt.Errorf("%s: missing unavailable record", c.Op)
		}
		var decl kernel.Unavailability
		if a.Declared != nil {
			decl = *a.Declared
		}
		var u factory.Unavailable
		if c.Op == OpLapseUnavailable {
			u, err = f.LapseUnavailable(id, n, *a.Unavailable, decl, a.Detail)
		} else {
			u, r.Wrote, err = f.RecordProbeUnavailable(id, a.Station, *a.Unavailable, decl)
		}
		r.Unavailable = &u
	case OpRecovered:
		if a.Recovered == nil {
			return r, fmt.Errorf("%s: missing recovery", c.Op)
		}
		r.Wrote, err = f.RecordRecovered(id, a.Station, *a.Recovered)
	case OpLaunchHold:
		r.Wrote, err = f.LaunchHold(id, a.Station, a.Cause, a.Detail)
	case OpLaunchRelease:
		r.Wrote, err = f.ReleaseLaunchHold(id, a.Cause)
	case OpVerdict:
		if a.Verdict == nil {
			return r, fmt.Errorf("%s: missing verdict", c.Op)
		}
		r.Wrote, err = f.RecordVerdict(id, a.Station, *a.Verdict)
	case OpGateResults, OpGateAdvance, OpGateReviews, OpRebase, OpRebaseConflict, OpStationLand, OpReconcile:
		var pre factory.Precondition
		if pre, err = c.precondition(a); err != nil {
			return r, err
		}
		switch {
		case c.Op == OpGateResults:
			err = f.RecordChecksAt(pre, id, a.Results)
		case c.Op == OpGateReviews:
			Declare(a.Results, a.Declarations)
			err = f.RecordReviewsAt(pre, id, a.Results)
		case c.Op == OpGateAdvance:
			err = f.AdvanceUngatedAt(pre, id)
		case c.Op == OpRebase && a.Rebase != nil:
			err = f.RecordRebaseAt(pre, id, *a.Rebase)
		case c.Op == OpRebaseConflict && a.Conflict != nil:
			err = f.RecordRebaseConflictAt(pre, id, *a.Conflict)
		case c.Op == OpStationLand && a.Land != nil:
			err = f.RecordStationLandAt(pre, id, *a.Land)
		case c.Op == OpReconcile && a.Reconcile != nil && a.Reconcile.Item == id:
			err = f.RecordReconcileAt(pre, *a.Reconcile)
		default:
			err = fmt.Errorf("%s: missing record", c.Op)
		}
		r.Results = a.Results
	case OpAdopt:
		err = f.AdoptRun(id, n, a.Driver, a.Cause)
	case OpApplyOverdue:
		r.Wrote, err = f.RecordApplyOverdue(a.Seq, a.Limit, a.Cause)
	case OpApplyDrop:
		err = f.DropPendingApply(a.Seq, a.Cause)
	case OpApplyPending:
		return c.applyPending(f)
	case OpApplyStalled:
		if a.Stalled == nil {
			return r, fmt.Errorf("%s: missing stall", c.Op)
		}
		r.ID, r.Wrote, err = f.RaiseApplyStalled(*a.Stalled)
	case OpApplyTip:
		return c.applyTip(f, a)
	case OpRequestMoot:
		r.Closed, err = f.CloseMootRequests(a.Items)
	case OpFactoryStopped, OpFactorySpell:
		if a.Spell == nil {
			return r, fmt.Errorf("%s: missing spell", c.Op)
		}
		if c.Op == OpFactoryStopped {
			r.ID, r.Wrote, err = f.RaiseFactoryStopped(*a.Spell)
		} else {
			r.Wrote, err = f.RecordFactorySpell(*a.Spell)
		}
	case OpStoryFileRemoved:
		err = f.RecordStoryFileRemoved(id, a.Path)
	case OpSessionLogStored:
		if a.SessionLog == nil {
			return r, fmt.Errorf("%s: missing session log", c.Op)
		}
		err = f.RecordSessionLog(id, *a.SessionLog)
	case OpDriverUpdated:
		if a.Updated == nil {
			return r, fmt.Errorf("%s: missing update", c.Op)
		}
		err = f.RecordDriverUpdated(*a.Updated)
	case OpDriverUpdateFailed:
		if a.UpdateFailed == nil {
			return r, fmt.Errorf("%s: missing update failure", c.Op)
		}
		err = f.RecordDriverUpdateFailed(*a.UpdateFailed)
	case OpHooksRepinned:
		if a.Repinned == nil {
			return r, fmt.Errorf("%s: missing re-pin", c.Op)
		}
		err = f.RecordHooksRepinned(*a.Repinned)
	case OpImprovementFinding:
		if a.Improvement == nil {
			return r, fmt.Errorf("%s: missing improvement report", c.Op)
		}
		var out factory.ImprovementOutcome
		out, err = f.RecordImprovement(id, *a.Improvement)
		r.Improvement = &out
	case OpImprovementWait:
		r.Wrote, err = f.RecordImprovementWait(id, a.Cause, a.Reason)
	case OpImprovementFailed:
		if a.Failure == nil {
			return r, fmt.Errorf("%s: missing improvement failure", c.Op)
		}
		err = f.RecordImprovementFailure(id, *a.Failure)
	case OpPullRequest:
		if a.PullRequest == nil {
			return r, fmt.Errorf("%s: missing pull request", c.Op)
		}
		err = f.RecordPullRequest(id, *a.PullRequest)
	case OpCheckRun:
		if a.CheckRun == nil {
			return r, fmt.Errorf("%s: missing check run", c.Op)
		}
		r.Wrote, err = f.RecordCheckRun(*a.CheckRun)
	case OpDependencies:
		var b factory.DependencyBlock
		b, err = f.RecordDependencies(id)
		r.Dependencies, r.Wrote = &b, b.Wrote
	case OpFlowLimit:
		r.FlowLimits, err = f.RecordFlowLimits(id)
		r.Wrote = len(r.FlowLimits) > 0
	case OpDispatchedLaunch:
		if a.Run == nil {
			return r, fmt.Errorf("%s: missing run", c.Op)
		}
		err = f.RecordLaunch(id, n, *a.Run, a.Launch)
	case OpDispatchedRunState:
		if (a.Usage != nil || a.Ended != nil) && a.State == factory.RunStopped && a.Group == 0 {
			r.Wrote, err = f.EndRun(id, n, a.Cause, factory.RunEnd{Usage: a.Usage, Ended: a.Ended})
		} else {
			r.Wrote, err = f.SetRunState(id, n, a.State, a.Group, a.Cause)
		}
	default:
		err = fmt.Errorf("operation %q not allowed at the hub", c.Op)
	}
	return r, err
}

func (c Command) driverFence(s *factory.State, actor string, now time.Time) error {
	if err := kernel.Require(s.Authority, actor, factory.DriverRole); err != nil {
		return err
	}
	it := s.Items[c.Item]
	switch c.Op {
	case OpApplyOverdue, OpApplyDrop, OpApplyPending, OpApplyStalled, OpApplyTip, OpDriverUpdated, OpDriverUpdateFailed, OpHooksRepinned, OpCheckRun, OpFactoryStopped, OpFactorySpell, OpRequestMoot:
		return nil
	case OpRecovered, OpProbeUnavailable:
		if it == nil {
			return nil
		}
	case OpImprovementFinding, OpImprovementWait, OpImprovementFailed:
		// An improvement review reads a finished story: it holds no lease
		// and starts no session, so it is not fenced on the item's epoch.
		// A replica holds a finished story as its stub, which carries no
		// epoch, so it could not name the epoch anyway (it sent 0 and was
		// refused for every story that ever had a session). The factory
		// admits the record only while the story's review is due.
		if it != nil {
			return nil
		}
	}
	if it == nil {
		return fmt.Errorf("%w: no item %s", factory.ErrFenced, c.Item)
	}
	if c.Epoch != it.Epoch {
		if c.Op == OpDispatchedRunState && s.SupersededDispatchedBy(actor, c.Item, c.Epoch) == nil {
			return nil
		}
		return fmt.Errorf("%w: %s is at epoch %d, not %d", factory.ErrFenced, c.Item, it.Epoch, c.Epoch)
	}
	switch c.Op {
	case OpDispatchedLaunch:
		return s.LeaseDispatchedBy(actor, c.Item, c.Epoch, now)
	case OpDispatchedRunState, OpAdopt:
		return s.RunDispatchedBy(actor, c.Item, c.Epoch)
	}
	return nil
}

func (c Command) actBlobs() []string {
	if c.Act == nil {
		return nil
	}
	a := c.Act
	var out []string
	add := func(sums ...string) {
		for _, sum := range sums {
			if sum != "" && !slices.Contains(out, sum) {
				out = append(out, sum)
			}
		}
	}
	addAttempt := func(at *factory.ReviewAttempt) {
		if at != nil {
			add(at.Prompt, at.Context, at.Output)
		}
	}
	if u := a.Unavailable; u != nil {
		add(u.Output)
		addAttempt(u.Attempt)
	}
	if a.Recovered != nil {
		add(a.Recovered.Output)
	}
	if a.Rebase != nil {
		add(a.Rebase.Output)
	}
	if a.Conflict != nil {
		add(a.Conflict.Output)
	}
	if a.Land != nil {
		add(a.Land.Output)
	}
	if a.Improvement != nil {
		add(a.Improvement.Output)
	}
	if a.Failure != nil {
		add(a.Failure.Output)
	}
	if a.PullRequest != nil {
		add(a.PullRequest.Body, a.PullRequest.Output)
	}
	if a.Verdict != nil && factory.ValidBlobDigest(a.Verdict.Evidence) {
		add(a.Verdict.Evidence)
	}
	for _, r := range a.Results {
		add(r.Output)
		for i := range r.Reviews {
			addAttempt(&r.Reviews[i])
		}
	}
	for _, v := range a.Detail {
		if sum, ok := v.(string); ok && factory.ValidBlobDigest(sum) {
			add(sum)
		}
	}
	var launch map[string]any
	if json.Unmarshal(a.Launch, &launch) == nil {
		for _, v := range launch {
			if sum, ok := v.(string); ok && factory.ValidBlobDigest(sum) {
				add(sum)
			}
		}
	}
	return out
}
