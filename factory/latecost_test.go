//go:build !race

package factory

import (
	"encoding/json"
	"fmt"
	"runtime"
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

func (o *observedFlat) measure(t *testing.T, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	for range n {
		o.record(t)
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func TestAC1ObservationsAtAnUnchangedHeadLoadTheHeadOnceAndDoNotGrowWithTheItems(t *testing.T) {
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
	const rounds, n = 7, 1000
	var s, l commandCost
	for r := range rounds {
		as, al := small.measure(t, n), large.measure(t, n)
		if r == 0 {
			s, l = as, al
			continue
		}
		s, l = commandCost{cpu: min(s.cpu, as.cpu), bytes: min(s.bytes, as.bytes)}, commandCost{cpu: min(l.cpu, al.cpu), bytes: min(l.bytes, al.bytes)}
	}
	t.Logf("one observation at an unchanged head: %v and %d bytes at %d items, %v and %d bytes at %d items", s.cpu, s.bytes, small.items, l.cpu, l.bytes, large.items)
	if growsThreefold(s.cpu, l.cpu) {
		t.Errorf("AC1: CPU of an observation grows with the items: %v at %d items, 3x or more the %v at %d", l.cpu, large.items, s.cpu, small.items)
	}
	if l.bytes > s.bytes+s.bytes/10 {
		t.Errorf("AC1: allocation of an observation grows with the items: %d bytes at %d items, %d at %d", l.bytes, large.items, s.bytes, small.items)
	}
}

func TestAC2AnObservationAllocatesTheSameOnALedgerTenTimesLarger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := observedFlatLedger(t, 10_000, 50), observedFlatLedger(t, 100_000, 500)
	if small.items != large.items {
		t.Fatalf("the ledgers hold %d and %d items, not the same", small.items, large.items)
	}
	small.record(t)
	large.record(t)
	const rounds = 101
	var smalls, larges []commandCost
	for range rounds {
		smalls, larges = append(smalls, small.measure(t, 1)), append(larges, large.measure(t, 1))
	}
	s, l := medianCost(smalls), medianCost(larges)
	t.Logf("one observation, median of %d: %d bytes at 10,000 events, %d bytes at 100,000", rounds, s.bytes, l.bytes)
	if l.bytes > s.bytes+s.bytes/10 || s.bytes > l.bytes+l.bytes/10 {
		t.Errorf("AC2: an observation allocates %d bytes at 100,000 events and %d at 10,000, not the same within 10 percent", l.bytes, s.bytes)
	}
}
