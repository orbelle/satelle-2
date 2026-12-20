package server

import (
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/metrics"
)

type timedLedger struct {
	*ledgerpg.Store
	metrics *metrics.Metrics
	// other is a factory besides the deployment's default: it shares the
	// load and commit histograms but leaves satelle_ledger_state_bytes to
	// the default factory.
	other bool
}

func (t *timedLedger) stateBytes() {
	if !t.other {
		t.metrics.SetStateBytes(t.Store.StateBytes())
	}
}

func (t *timedLedger) LoadHead() (factory.Head, *factory.State, error) {
	stop := reqtrace.Time(reqtrace.Load)
	head, s, err := t.Store.LoadHead()
	t.metrics.ObserveLoad(stop())
	t.stateBytes()
	return head, s, err
}

func (t *timedLedger) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	stop := reqtrace.Time(reqtrace.Load)
	events, err := t.Store.ReadEvents(after, limit)
	t.metrics.ObserveLoad(stop())
	return events, err
}

func (t *timedLedger) ProbeHead() (factory.Head, error) {
	defer reqtrace.Time(reqtrace.Load)()
	return t.Store.ProbeHead()
}

func (t *timedLedger) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	stop := reqtrace.Time(reqtrace.Commit)
	err := t.Store.Commit(expected, events, state)
	t.metrics.ObserveCommit(stop())
	t.stateBytes()
	return err
}

func (t *timedLedger) CommitCommand(hub string, r factory.CommandRequest, first bool, expected factory.Head, events []factory.Event, state *factory.State) error {
	stop := reqtrace.Time(reqtrace.Commit)
	err := t.Store.CommitCommand(hub, r, first, expected, events, state)
	t.metrics.ObserveCommit(stop())
	t.stateBytes()
	return err
}
