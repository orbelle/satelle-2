//go:build !race

package factory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type flatStore struct {
	mu     sync.Mutex
	events []Event
	state  []byte
}

func (m *flatStore) LoadHead() (Head, *State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dec := json.NewDecoder(bytes.NewReader(m.state))
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return Head{}, nil, err
	}
	return HeadOf(m.events), &s, nil
}

func (m *flatStore) ReadEvents(after uint64, limit int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if after > uint64(len(m.events)) {
		return nil, fmt.Errorf("no events after %d: the head is at %d", after, len(m.events))
	}
	out := m.events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return slices.Clone(out), nil
}

func (m *flatStore) Commit(expected Head, events []Event, state *State) error {
	if err := CheckCommit(expected, events, state); err != nil {
		return err
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if HeadOf(m.events) != expected {
		return ErrStaleHead
	}
	m.events = append(m.events, events...)
	m.state = b
	return nil
}

func flatLedger(t *testing.T, events int) (*Factory, []string) {
	t.Helper()
	s, err := ownedState("flat", Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("the acceptance criteria of a story as its file states them. ", 30)
	var ids []string
	for len(s.Events) < events {
		if len(ids) == 0 || len(s.Events)%50 == 0 {
			id, err := s.newID(s.Prefix("story"))
			if err != nil {
				t.Fatal(err)
			}
			s.Items[id] = &Item{ID: id, Kind: "story", Fields: map[string]string{"title": "story " + id, "body": body}}
			ids = append(ids, id)
			s.record("bob", "story.new", id, "", mustJSON(map[string]any{"title": "story " + id}))
			continue
		}
		id := ids[len(s.Events)%len(ids)]
		s.record("bob", "story.note", id, "", mustJSON(map[string]any{"note": body[:200]}))
	}
	store := &flatStore{}
	if err := createIn(store, s); err != nil {
		t.Fatal(err)
	}
	f := &Factory{Store: NewCachedLedger(store)}
	if _, err := f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	return f, ids[:10]
}

type commandCost struct {
	cpu   time.Duration
	bytes uint64
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		panic(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func measureCommand(t *testing.T, f *Factory, ids []string, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	for i := range n {
		id := ids[i%len(ids)]
		err := f.update(func(s *State) error {
			s.Items[id].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func TestCommandCostDoesNotGrowWithTheLedger(t *testing.T) {
	small, smallIDs := flatLedger(t, 10_000)
	large, largeIDs := flatLedger(t, 100_000)
	const rounds, n = 5, 40
	best := func(a, b commandCost) commandCost {
		return commandCost{cpu: min(a.cpu, b.cpu), bytes: min(a.bytes, b.bytes)}
	}
	var s, l commandCost
	for r := range rounds {
		cs, cl := measureCommand(t, small, smallIDs, n), measureCommand(t, large, largeIDs, n)
		if r == 0 {
			s, l = cs, cl
			continue
		}
		s, l = best(s, cs), best(l, cl)
	}
	t.Logf("one-event command at 10,000 events: %v CPU, %d bytes allocated", s.cpu, s.bytes)
	t.Logf("one-event command at 100,000 events: %v CPU, %d bytes allocated", l.cpu, l.bytes)
	if float64(l.cpu) > 1.1*float64(s.cpu) {
		t.Errorf("CPU per command grows with the ledger: %v at 100,000 events, %v at 10,000", l.cpu, s.cpu)
	}
	if float64(l.bytes) > 1.1*float64(s.bytes) {
		t.Errorf("allocation per command grows with the ledger: %d bytes at 100,000 events, %d at 10,000", l.bytes, s.bytes)
	}
}
