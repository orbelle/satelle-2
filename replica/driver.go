package replica

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

var (
	ErrAssessAtHub = errors.New("a risk assessment is recorded by the hub host's driver; no hub command records it, so a joined driver leaves it to the hub")
)

func (s *Store) Now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	if s.remote != nil {
		return time.Now().Add(time.Duration(s.remote.skew.Load()))
	}
	return time.Now()
}

func (s *Store) Blob(sum string) ([]byte, error) {
	if s.Local != nil {
		return s.Local.Blob(sum)
	}
	c, err := s.remote.client()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	defer cancel()
	return c.Blob(ctx, sum)
}

// itemEpoch is the epoch a driver act on id names. A finished story is held
// as its stub, which carries no epoch, so its epoch is read from the hub; a
// failed read is returned rather than naming 0, which the hub would refuse.
func (s *Store) itemEpoch(id string) (uint64, error) {
	st, err := s.Snapshot()
	if err != nil {
		return 0, nil // the act goes on; the hub fences it
	}
	it := st.Items[id]
	if it == nil {
		return 0, nil
	}
	if !it.Stubbed() || s.remote == nil {
		return it.Epoch, nil
	}
	c, err := s.remote.client()
	if err != nil {
		return 0, fmt.Errorf("the epoch of finished %s: %w", id, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(s.Timeout, time.Minute))
	defer cancel()
	n, err := c.ItemEpoch(ctx, id, st.Sequence)
	if err != nil {
		return 0, fmt.Errorf("the epoch of finished %s: %w", id, err)
	}
	return n, nil
}

func (s *Store) drive(op, id string, epoch uint64, a hub.Act) (hub.Result, error) {
	return s.send(hub.Command{Op: op, Item: id, Epoch: epoch, Act: &a})
}

func (s *Store) send(c hub.Command) (hub.Result, error) {
	d := *s
	d.Origin.Host = cmp.Or(d.Origin.Host, hostname())
	return d.run("", c)
}

func (s *Store) driveItem(op, id string, a hub.Act) (hub.Result, error) {
	if hub.ImprovementOp(op) {
		// The hub does not fence an improvement record on the story's
		// epoch, only on the driver's: nothing to read.
		return s.drive(op, id, 0, a)
	}
	n, err := s.itemEpoch(id)
	if err != nil {
		return hub.Result{}, err
	}
	return s.drive(op, id, n, a)
}

func (s *Store) drivePre(op string, before *factory.State, id string, a hub.Act) (hub.Result, error) {
	pre := factory.PreconditionOf(before, id)
	a.Pre = &pre
	return s.drive(op, id, pre.Epoch, a)
}

func (s *Store) asDispatcher(actor string) string {
	if s.Local != nil || actor == "" {
		return actor
	}
	return s.Principal
}

func (s *Store) DriverHold(id, station, cause string) (bool, error) {
	r, err := s.driveItem(hub.OpDriverHold, id, hub.Act{Station: station, Cause: cause})
	return r.Wrote, err
}

func (s *Store) InfrastructureHold(id, station, why string, agents []string) (bool, error) {
	r, err := s.driveItem(hub.OpInfrastructureHold, id, hub.Act{Station: station, Cause: why, Agents: agents})
	return r.Wrote, err
}

func (s *Store) DriverWait(id, station, cause string) (bool, error) {
	r, err := s.driveItem(hub.OpDriverWait, id, hub.Act{Station: station, Cause: cause})
	return r.Wrote, err
}

func (s *Store) DriverWaitQuota(id, station, why, reset string) (bool, error) {
	r, err := s.driveItem(hub.OpDriverWaitQuota, id, hub.Act{Station: station, Cause: why, Reset: reset})
	return r.Wrote, err
}

func (s *Store) Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error) {
	r, err := s.drive(hub.OpLapse, id, epoch, hub.Act{Cause: cause, Redispatch: redispatch, Detail: evidence})
	return r.Wrote, err
}

func (s *Store) LapseUnavailable(id string, epoch uint64, u factory.Unavailable, decl kernel.Unavailability, evidence map[string]any) (factory.Unavailable, error) {
	r, err := s.drive(hub.OpLapseUnavailable, id, epoch, hub.Act{Unavailable: &u, Declared: &decl, Detail: evidence})
	if r.Unavailable != nil {
		u = *r.Unavailable
	}
	return u, err
}

func (s *Store) RecordProbeUnavailable(subject, station string, u factory.Unavailable, decl kernel.Unavailability) (factory.Unavailable, bool, error) {
	r, err := s.driveItem(hub.OpProbeUnavailable, subject, hub.Act{Station: station, Unavailable: &u, Declared: &decl})
	if r.Unavailable != nil {
		u = *r.Unavailable
	}
	return u, r.Wrote, err
}

func (s *Store) RecordRecovered(subject, station string, rec factory.Recovered) (bool, error) {
	r, err := s.driveItem(hub.OpRecovered, subject, hub.Act{Station: station, Recovered: &rec})
	return r.Wrote, err
}

func (s *Store) LaunchHold(id, station, why string, detail map[string]any) (bool, error) {
	r, err := s.driveItem(hub.OpLaunchHold, id, hub.Act{Station: station, Cause: why, Detail: detail})
	return r.Wrote, err
}

func (s *Store) ReleaseLaunchHold(id, why string) (bool, error) {
	r, err := s.driveItem(hub.OpLaunchRelease, id, hub.Act{Cause: why})
	return r.Wrote, err
}

func (s *Store) RecordVerdict(id, station string, v factory.Verdict) (bool, error) {
	r, err := s.driveItem(hub.OpVerdict, id, hub.Act{Station: station, Verdict: &v})
	return r.Wrote, err
}

func (s *Store) RecordChecks(before *factory.State, id string, results []factory.CheckResult) error {
	_, err := s.drivePre(hub.OpGateResults, before, id, hub.Act{Results: results})
	return err
}

func (s *Store) RecordReviews(before *factory.State, id string, results []factory.CheckResult) error {
	declared := hub.Declarations(results)
	r, err := s.drivePre(hub.OpGateReviews, before, id, hub.Act{Results: results, Declarations: declared})
	if len(r.Results) == len(results) {
		copy(results, r.Results)
		hub.Declare(results, declared)
	}
	return err
}

func (s *Store) RecordAssessment(before *factory.State, id string, a factory.Assessment, attempts []factory.ReviewAttempt) error {
	if s.Local != nil {
		return s.local().RecordAssessment(before, id, a, attempts)
	}
	return ErrAssessAtHub
}

func (s *Store) AdvanceUngated(before *factory.State, id string) error {
	_, err := s.drivePre(hub.OpGateAdvance, before, id, hub.Act{})
	return err
}

func (s *Store) RecordRebase(before *factory.State, id string, rb factory.Rebase) error {
	_, err := s.drivePre(hub.OpRebase, before, id, hub.Act{Rebase: &rb})
	return err
}

func (s *Store) RecordRebaseConflict(before *factory.State, id string, c factory.RebaseConflict) error {
	_, err := s.drivePre(hub.OpRebaseConflict, before, id, hub.Act{Conflict: &c})
	return err
}

func (s *Store) RecordReconcile(before *factory.State, rc factory.Reconcile) error {
	_, err := s.drivePre(hub.OpReconcile, before, rc.Item, hub.Act{Reconcile: &rc})
	return err
}

func (s *Store) AdoptRun(id string, epoch uint64, driver, why string) error {
	_, err := s.drive(hub.OpAdopt, id, epoch, hub.Act{Driver: driver, Cause: why})
	return err
}

func (s *Store) RecordOrphan(actor, id string, epoch uint64, rev, branch string) error {
	_, err := s.run(s.asDispatcher(actor), hub.Command{Op: "lease.orphan", Item: id, Epoch: epoch, Revision: rev, Branch: branch})
	return err
}

func (s *Store) RecordLaunch(id string, epoch uint64, run factory.Run, evidence any) error {
	b, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	_, err = s.dispatched(hub.OpDispatchedLaunch, id, epoch, hub.Act{Run: &run, Launch: b})
	return err
}

func (s *Store) SetRunState(id string, epoch uint64, state string, group int, why string) (bool, error) {
	r, err := s.dispatched(hub.OpDispatchedRunState, id, epoch, hub.Act{State: state, Group: group, Cause: why})
	return r.Wrote, err
}

func (s *Store) EndRun(id string, epoch uint64, why string, end factory.RunEnd) (bool, error) {
	r, err := s.dispatched(hub.OpDispatchedRunState, id, epoch, hub.Act{State: factory.RunStopped, Cause: why, Usage: end.Usage, Ended: end.Ended})
	return r.Wrote, err
}

func (s *Store) dispatched(op, id string, epoch uint64, a hub.Act) (hub.Result, error) {
	return s.send(hub.Command{Op: op, Item: id, Epoch: epoch, Dispatched: true, Act: &a})
}

func (s *Store) RecordApplyOverdue(seq uint64, limit time.Duration, stalled string) (bool, error) {
	r, err := s.drive(hub.OpApplyOverdue, "", 0, hub.Act{Seq: seq, Limit: limit, Cause: stalled})
	return r.Wrote, err
}

func (s *Store) RecordDependencies(id string) (factory.DependencyBlock, error) {
	r, err := s.driveItem(hub.OpDependencies, id, hub.Act{})
	if r.Dependencies == nil {
		return factory.DependencyBlock{}, err
	}
	return *r.Dependencies, err
}

func (s *Store) RecordFlowLimits(id string) ([]factory.FlowBreach, error) {
	r, err := s.driveItem(hub.OpFlowLimit, id, hub.Act{})
	return r.FlowLimits, err
}

func (s *Store) DropPendingApply(seq uint64, why string) error {
	_, err := s.drive(hub.OpApplyDrop, "", 0, hub.Act{Seq: seq, Cause: why})
	return err
}

func (s *Store) RecordStoryFileRemoved(id, path string) error {
	_, err := s.driveItem(hub.OpStoryFileRemoved, id, hub.Act{Path: path})
	return err
}

func (s *Store) RecordSessionLog(id string, l factory.SessionLog) error {
	_, err := s.driveItem(hub.OpSessionLogStored, id, hub.Act{SessionLog: &l})
	return err
}

func (s *Store) RecordPullRequest(id string, pr factory.PullRequest) error {
	_, err := s.driveItem(hub.OpPullRequest, id, hub.Act{PullRequest: &pr})
	return err
}

func (s *Store) RecordDriverUpdated(u factory.DriverUpdated) error {
	_, err := s.drive(hub.OpDriverUpdated, "", 0, hub.Act{Updated: &u})
	return err
}

func (s *Store) RecordCheckRun(r factory.CheckRun) (bool, error) {
	res, err := s.drive(hub.OpCheckRun, "", 0, hub.Act{CheckRun: &r})
	return res.Wrote, err
}

func (s *Store) RecordImprovement(id string, rep factory.ImprovementReport) (factory.ImprovementOutcome, error) {
	r, err := s.driveItem(hub.OpImprovementFinding, id, hub.Act{Improvement: &rep})
	if r.Improvement != nil {
		return *r.Improvement, err
	}
	return factory.ImprovementOutcome{}, err
}

func (s *Store) RecordImprovementWait(id, cause, reason string) (bool, error) {
	r, err := s.driveItem(hub.OpImprovementWait, id, hub.Act{Cause: cause, Reason: reason})
	return r.Wrote, err
}

func (s *Store) RecordImprovementFailure(id string, in factory.ImprovementFailure) error {
	_, err := s.driveItem(hub.OpImprovementFailed, id, hub.Act{Failure: &in})
	return err
}

func (s *Store) ApplyPending(load factory.PolicySource) (factory.ApplyReport, error) {
	if s.Local != nil {
		return s.local().ApplyPending(load)
	}
	var report factory.ApplyReport
	state, err := s.Snapshot()
	if err != nil {
		return report, err
	}
	if state.Pending == nil {
		return report, factory.ErrNoPendingApply
	}
	control, rev, err := loadControl(state, load)
	if err != nil {
		return report, err
	}
	if rev != state.Pending.Revision {
		return report, fmt.Errorf("the pending policy apply names %s, but its source resolved %s", state.Pending.Revision, rev)
	}
	r, err := s.sendPolicy(hub.OpApplyPending, control, rev, hub.Act{})
	switch {
	case err != nil:
		return report, err
	case r.Refused != nil:
		return report, r.Refused.Err()
	case r.Applied == nil:
		return report, errors.New("missing apply report")
	}
	return *r.Applied, nil
}

func (s *Store) RecordTipApply(items []string, load factory.PolicySource) (factory.ApplyReport, error) {
	if s.Local != nil {
		return s.local().RecordTipApply(items, load)
	}
	var report factory.ApplyReport
	state, err := s.Snapshot()
	if err != nil {
		return report, err
	}
	control, rev, err := loadControl(state, load)
	if err != nil {
		return report, err
	}
	r, err := s.sendPolicy(hub.OpApplyTip, control, rev, hub.Act{Items: items})
	if r.Applied != nil {
		report = *r.Applied
	}
	return report, err
}

func loadControl(state *factory.State, load factory.PolicySource) (string, string, error) {
	control := factory.DefaultBranch
	if state.Policy != nil && state.Policy.Branch != "" {
		control = state.Policy.Branch
	}
	_, rev, err := load(state.Authority, control)
	return control, rev, err
}

func (s *Store) sendPolicy(op, control, rev string, a hub.Act) (hub.Result, error) {
	files, sha, err := policy.RevisionFiles(s.controlCheckout(), rev)
	if err != nil {
		return hub.Result{}, err
	}
	if sha != rev {
		return hub.Result{}, errors.New("policy commit changed")
	}
	upload := *s
	upload.Timeout = time.Minute
	return upload.send(hub.Command{Op: op, Branch: control, Revision: rev, Upload: files, Act: &a})
}

func (s *Store) ActAs(principal string) {
	if s.remote != nil && principal != "" {
		s.remote.acting, s.Principal = principal, principal
	}
}

func (r *remote) as(v view) string { return cmp.Or(r.acting, v.Principal) }

func (r *remote) flushes() bool { return r.acting == "" && r.hasOutbox() }

func hostname() string {
	host, _ := os.Hostname()
	return host
}

func (s *Store) AtDriverEpoch(epoch uint64) *Store {
	c := *s
	c.DriverEpoch = epoch
	return &c
}

func (s *Store) driverLease(op string, epoch uint64, c factory.DriverClaim) (factory.DriverLease, error) {
	r, err := s.send(hub.Command{Op: op, Epoch: epoch, Driver: &c})
	if err != nil || r.DriverLease == nil {
		return factory.DriverLease{}, err
	}
	return *r.DriverLease, nil
}

func (s *Store) ClaimDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	if s.Local != nil {
		return s.Local.ClaimDriver(actor, c)
	}
	return s.driverLease(factory.OpDriverClaim, 0, c)
}

func (s *Store) RenewDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	if s.Local != nil {
		return s.Local.RenewDriver(actor, c)
	}
	return s.driverLease(factory.OpDriverRenew, c.Epoch, c)
}

func (s *Store) ReleaseDriver(actor string, c factory.DriverClaim) error {
	if s.Local != nil {
		return s.Local.ReleaseDriver(actor, c)
	}
	_, err := s.driverLease(factory.OpDriverRelease, c.Epoch, c)
	return err
}

func (s *Store) ReportDriver(actor string, c factory.DriverClaim) error {
	if s.Local != nil {
		return s.Local.ReportDriver(actor, c)
	}
	_, err := s.driverLease(factory.OpDriverReport, 0, c)
	return err
}

func (s *Store) Reach() error {
	if s.remote == nil {
		return nil
	}
	if _, err := s.remote.current(); err != nil {
		return err
	}
	c, err := s.remote.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(s.Timeout, 10*time.Second))
	defer cancel()
	// The cheapest authenticated answer the hub gives: whoami reads the
	// cached head and folds, encodes and sends nothing of the ledger, where
	// fold=active built the whole active fold for a sweep that discarded it.
	_, err = c.Whoami(ctx)
	return err
}

func (s *Store) RaiseFactoryStopped(sp factory.StoppedSpell) (string, bool, error) {
	r, err := s.drive(hub.OpFactoryStopped, "", 0, hub.Act{Spell: &sp})
	return r.ID, r.Wrote, err
}

func (s *Store) RecordFactorySpell(sp factory.StoppedSpell) (bool, error) {
	r, err := s.drive(hub.OpFactorySpell, "", 0, hub.Act{Spell: &sp})
	return r.Wrote, err
}

func (s *Store) HubAccepts(op string) error {
	if s.Local != nil {
		return nil
	}
	c, err := s.remote.client()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHubUnreachable, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(s.Timeout, time.Minute))
	defer cancel()
	rep, err := c.Info(ctx)
	have, needs := max(rep.Commands, 1), hub.Needs(op)
	if errors.Is(err, hub.ErrHubUpgrade) {
		return hub.UpgradeError{Op: op, Protocol: rep.Protocol, Commands: have, Needs: needs, Refusal: fmt.Sprintf("it speaks protocol %d", rep.Protocol)}
	}
	if err != nil || rep.Protocol == 0 {
		return fmt.Errorf("%w: %v", ErrHubUnreachable, cmp.Or(err, errors.New("it names no protocol")))
	}
	if have < needs {
		return hub.UpgradeError{Op: op, Protocol: rep.Protocol, Commands: have, Needs: needs, Refusal: fmt.Sprintf("it serves command set %d", have)}
	}
	return nil
}

func (s *Store) RaiseApplyStalled(st factory.StalledApply) (string, bool, error) {
	r, err := s.drive(hub.OpApplyStalled, "", 0, hub.Act{Stalled: &st})
	return r.ID, r.Wrote, err
}
