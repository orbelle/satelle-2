package server

import (
	"sync/atomic"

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
	// counted is the store's audit mismatches already added to the
	// metrics' counter for its factory.
	counted atomic.Int64
}

// countMismatches adds the audit mismatches the store refused since the
// last commit to its factory's counter.
func (t *timedLedger) countMismatches() {
	n := t.Store.AuditMismatches()
	if prev := t.counted.Swap(n); n > prev {
		t.metrics.AddAuditMismatches(t.Store.ID(), n-prev)
	}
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

func (t *timedLedger) LoadItemRows(ids []string) (factory.Head, []byte, []factory.ItemRow, error) {
	stop := reqtrace.Time(reqtrace.Load)
	head, header, rows, err := t.Store.LoadItemRows(ids)
	t.metrics.ObserveLoad(stop())
	return head, header, rows, err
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
	t.countMismatches()
	return err
}

func (t *timedLedger) CommitCommand(hub string, r factory.CommandRequest, first bool, expected factory.Head, events []factory.Event, state *factory.State) error {
	stop := reqtrace.Time(reqtrace.Commit)
	err := t.Store.CommitCommand(hub, r, first, expected, events, state)
	t.metrics.ObserveCommit(stop())
	t.stateBytes()
	t.countMismatches()
	return err
}
