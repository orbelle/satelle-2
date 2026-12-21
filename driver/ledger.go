package driver

import (
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
)

type Ledger interface {
	TrainLedger
	gate.Ledger
	judge.Ledger
	Now() time.Time
	Claim(actor string, c factory.Claim) (*factory.Item, error)
	RecordWorktree(actor, id string, epoch uint64, branch, base string) error
	RecordCheckout(actor, id string, epoch uint64, revision string) error
	RecordLaunch(id string, epoch uint64, run factory.Run, evidence any) error
	SetRunState(id string, epoch uint64, state string, group int, why string) (bool, error)
	EndRun(id string, epoch uint64, why string, end factory.RunEnd) (bool, error)
	AdoptRun(id string, epoch uint64, driver, why string) error
	RecordOrphan(actor, id string, epoch uint64, rev, branch string) error
	Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error)
	LapseUnavailable(id string, epoch uint64, u factory.Unavailable, decl kernel.Unavailability, evidence map[string]any) (factory.Unavailable, error)
	RecordProbeUnavailable(subject, station string, u factory.Unavailable, decl kernel.Unavailability) (factory.Unavailable, bool, error)
	RecordRecovered(subject, station string, r factory.Recovered) (bool, error)
	DriverHold(id, station, cause string) (bool, error)
	InfrastructureHold(id, station, why string, agents []string) (bool, error)
	DriverWait(id, station, cause string) (bool, error)
	DriverWaitQuota(id, station, why, reset string) (bool, error)
	LaunchHold(id, station, why string, detail map[string]any) (bool, error)
	ReleaseLaunchHold(id, why string) (bool, error)
	RecordVerdict(id, station string, v factory.Verdict) (bool, error)
	RecordRebase(before *factory.State, id string, r factory.Rebase) error
	RecordRebaseConflict(before *factory.State, id string, c factory.RebaseConflict) error
	RecordStationLand(before *factory.State, id string, l factory.StationLand) error
	RecordReconcile(before *factory.State, r factory.Reconcile) error
	Upgraded(actor string, u factory.Upgrade) error
	RolledBack(actor string, u factory.Upgrade) error
	ApplyPending(load factory.PolicySource) (factory.ApplyReport, error)
	RecordTipApply(items []string, load factory.PolicySource) (factory.ApplyReport, error)
	DropPendingApply(seq uint64, why string) error
	RecordApplyOverdue(seq uint64, limit time.Duration, stalled string) (bool, error)
	RecordStoryFileRemoved(id, path string) error
	RecordSessionLog(id string, l factory.SessionLog) error
	RecordFlowLimits(id string) ([]factory.FlowBreach, error)
	RecordDependencies(id string) (factory.DependencyBlock, error)
	RecordDriverUpdated(u factory.DriverUpdated) error
	RecordDriverUpdateFailed(u factory.DriverUpdateFailed) error
	RecordHooksRepinned(r factory.HooksRepinned) error
	RecordCheckRun(r factory.CheckRun) (bool, error)
	RecordImprovement(id string, rep factory.ImprovementReport) (factory.ImprovementOutcome, error)
	RecordImprovementWait(id, cause, reason string) (bool, error)
	RecordImprovementFailure(id string, in factory.ImprovementFailure) error
	ClaimDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error)
	RenewDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error)
	ReleaseDriver(actor string, c factory.DriverClaim) error
	ReportDriver(actor string, c factory.DriverClaim) error
	RaiseFactoryStopped(sp factory.StoppedSpell) (string, bool, error)
	RecordFactorySpell(sp factory.StoppedSpell) (bool, error)
}
