package judge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

type Evidence interface {
	gate.Blobs
	Blob(sum string) ([]byte, error)
}

type RecoveryReview struct {
	Control        string
	Policy         *policy.Policy
	Item           *factory.Item
	Authority      kernel.Authority
	Gate           string
	Performers     map[string]bool
	Base, Revision string
	Checks         []factory.CheckResult
}

var errRecoveryRecord = errors.New("a recovery review records nothing in a ledger; the recovery journal keeps its result")

type recoveryEvidence struct{ Evidence }

func (recoveryEvidence) Snapshot() (*factory.State, error) { return nil, errRecoveryRecord }

func (recoveryEvidence) RecordReviews(*factory.State, string, []factory.CheckResult) error {
	return errRecoveryRecord
}

func (recoveryEvidence) RecordAssessment(*factory.State, string, factory.Assessment, []factory.ReviewAttempt) error {
	return errRecoveryRecord
}

func (runner Runner) Recover(ctx context.Context, f Evidence, rr RecoveryReview) (factory.CheckResult, error) {
	if runner.Launcher == nil {
		runner.Launcher = Headless{}
	}
	if runner.Sessions == nil {
		runner.Sessions = &Sessions{}
	}
	p, it := rr.Policy, rr.Item
	flow, ok := p.Workflows[it.Workflow]
	if !ok || !flow.Recovery {
		return factory.CheckResult{}, fmt.Errorf("%s is not a recovery workflow", it.Workflow)
	}
	st := flow.Stations[it.Station]
	g, ok := p.Gates[rr.Gate]
	if !ok || g.Kind != "judge" {
		return factory.CheckResult{}, fmt.Errorf("%s is not a judge gate", rr.Gate)
	}
	state := &factory.State{Items: map[string]*factory.Item{it.ID: it}, Authority: rr.Authority}
	x := &suite{Runner: runner, f: recoveryEvidence{f}, control: rr.Control, p: p, state: state, item: it,
		presentation: factory.Presentation{Station: it.Station, Revision: rr.Revision, Base: rr.Base, Policy: p.Revision},
		reset:        map[string]time.Time{}}
	r, err := x.prepare(rr.Gate, g, flow, st, rr.Performers)
	if err != nil {
		return factory.CheckResult{}, err
	}
	start := time.Now()
	err = x.panel(ctx, &r, rr.Checks)
	r.result.MS = time.Since(start).Milliseconds()
	return r.result, err
}
