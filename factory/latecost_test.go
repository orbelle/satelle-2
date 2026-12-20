package factory

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

type loggedFlat struct {
	*flatStore
	obsMu sync.Mutex
	lines []ObsLine
	ids   map[string]bool
}

func (l *loggedFlat) AppendObservation(line ObsLine, m ObsMatch, dup func(ObsLine) bool) (bool, error) {
	l.obsMu.Lock()
	defer l.obsMu.Unlock()
	if l.ids[line.ID] {
		return false, nil
	}
	if dup != nil && m.ID == "" {
		for _, o := range l.lines {
			if m.Matches(o) && dup(o) {
				return false, nil
			}
		}
	}
	var n uint64
	var hash string
	if k := len(l.lines); k > 0 {
		n, hash = l.lines[k-1].N, l.lines[k-1].Hash
	}
	next, _, err := NextObsLine(line, n, hash)
	if err != nil {
		return false, err
	}
	if l.ids == nil {
		l.ids = map[string]bool{}
	}
	l.lines, l.ids[next.ID] = append(l.lines, next), true
	return true, nil
}

func (l *loggedFlat) ScanObservations(m ObsMatch, fn func(ObsLine) bool) error {
	l.obsMu.Lock()
	lines := slices.Clone(l.lines)
	l.obsMu.Unlock()
	for _, o := range lines {
		if m.Matches(o) && !fn(o) {
			return nil
		}
	}
	return nil
}

func (l *loggedFlat) ObservationTail() (uint64, string, error) {
	l.obsMu.Lock()
	defer l.obsMu.Unlock()
	if len(l.lines) == 0 {
		return 0, "", nil
	}
	last := l.lines[len(l.lines)-1]
	return last.N, last.Hash, nil
}

type observedFlat struct {
	f     *Factory
	items int
	next  int
}

func observedFlatLedger(t *testing.T, events, every int) *observedFlat {
	t.Helper()
	_, store, _ := flatLedgerEvery(t, events, every)
	store.movingHead = true
	return &observedFlat{f: &Factory{Store: NewCachedLedger(&loggedFlat{flatStore: store})}, items: len(store.items)}
}

func (o *observedFlat) logged() *loggedFlat { return o.f.Store.(*CachedLedger).Store.(*loggedFlat) }

func (o *observedFlat) record(t *testing.T) {
	t.Helper()
	o.next++
	late := Observation{ID: fmt.Sprintf("obs_late_%d", o.next), Op: OpHookGap, Item: "sess-nuc", At: time.Now(),
		Evidence: json.RawMessage(`{"harness":"claude","gap":"tripwire"}`)}
	if err := o.f.RecordLate("bob", late); err != nil {
		t.Fatal(err)
	}
}

func TestAC1ObservationsAtAnUnchangedHeadLoadTheHeadOnce(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := observedFlatLedger(t, 10_000, 50), observedFlatLedger(t, 100_000, 50)
	if large.items < 5*small.items {
		t.Fatalf("the ledgers hold %d and %d items, not a tenfold difference", small.items, large.items)
	}
	for _, o := range []*observedFlat{small, large} {
		store := o.logged()
		head, loads := HeadOf(store.events), store.loads
		for range 1000 {
			o.record(t)
		}
		if store.loads > loads+1 {
			t.Errorf("AC1: 1,000 observations at an unchanged head loaded the head %d times at %d items, more than once", store.loads-loads, o.items)
		}
		if HeadOf(store.events) != head || len(store.lines) != 1000 {
			t.Errorf("AC1: 1,000 observations moved the head to %v from %v and left %d lines in the log", HeadOf(store.events), head, len(store.lines))
		}
	}
}
