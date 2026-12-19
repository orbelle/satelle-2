//go:build !race

package factory

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

var errLeaseHeldElsewhere = errors.New("item is leased elsewhere")

func runCommandMix(t *testing.T, f *Factory, ids []string, from, n, workers int) {
	t.Helper()
	next := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []error
	for range workers {
		g := *f
		wg.Go(func() {
			for i := range next {
				id := ids[i%len(ids)]
				var err error
				switch i % 4 {
				case 0, 1:
					err = g.update(func(s *State) error {
						s.Items[id].Fields["renewed"] = fmt.Sprint(i)
						s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
						return nil
					})
				case 2:
					if err = g.update(func(s *State) error {
						if s.Items[id] == nil {
							return fmt.Errorf("no item %s", id)
						}
						return fmt.Errorf("%s: %w", id, errLeaseHeldElsewhere)
					}); errors.Is(err, errLeaseHeldElsewhere) {
						err = nil
					}
				case 3:
					err = g.update(func(s *State) error {
						s.Items[id].Fields["title"] = s.Items[id].Fields["title"]
						s.touch(id)
						return nil
					})
				}
				if err != nil {
					mu.Lock()
					failed = append(failed, err)
					mu.Unlock()
				}
			}
		})
	}
	for i := from; i < from+n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
	if len(failed) > 0 {
		t.Fatalf("%d of %d commands failed: %v", len(failed), n, failed[0])
	}
}

func measureCommandMix(t *testing.T, f *Factory, ids []string, from, n, workers int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	runCommandMix(t, f, ids, from, n, workers)
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

type mixLedger struct {
	f     *Factory
	store *flatStore
	ids   []string
}

func heldMixLedger(t *testing.T, events, every int) mixLedger {
	t.Helper()
	f, store, ids := flatLedgerEvery(t, events, every)
	store.movingHead = true
	renewOne(t, f, ids, 0)
	return mixLedger{f, store, ids}
}

func TestConcurrentRefusedAndNoOpCommandsLoadTheStateOnlyOnce(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := heldMixLedger(t, 10_000, 50), heldMixLedger(t, 100_000, 500)
	const commands, workers = 100, 4
	for _, l := range []struct {
		name string
		mixLedger
	}{{"10,000", small}, {"100,000", large}} {
		was := storedState(t, l.store)
		loads := l.store.loads
		runCommandMix(t, l.f, l.ids, 0, commands, workers)
		if got := l.store.loads - loads; got != 0 {
			t.Fatalf("%d commands (half committing, a quarter refused, a quarter rewriting a field to its own value), %d at a time, on %s events, after one command had warmed the held state, loaded the whole state %d times", commands, workers, l.name, got)
		}
		now := storedState(t, l.store)
		if now.Sequence != was.Sequence+commands/2 || uint64(len(now.Events)) != now.Sequence {
			t.Fatalf("on %s events the mix moved the head from %d to %d with %d events; %d commands committed", l.name, was.Sequence, now.Sequence, len(now.Events), commands/2)
		}
		committed := map[string][]string{}
		for i := range commands {
			if id := l.ids[i%len(l.ids)]; i%4 < 2 {
				committed[id] = append(committed[id], fmt.Sprint(i))
			}
		}
		for _, id := range l.ids {
			want := committed[id]
			if want == nil {
				want = []string{was.Items[id].Fields["renewed"]}
			}
			if got := now.Items[id].Fields["renewed"]; !slices.Contains(want, got) || now.Items[id].Fields["title"] != was.Items[id].Fields["title"] {
				t.Fatalf("on %s events the mix left %s renewed %q, want one of %q", l.name, id, got, want)
			}
		}
	}
	const rounds = 7
	var smallCosts, largeCosts []commandCost
	smallLoads, largeLoads := small.store.loads, large.store.loads
	for r := range rounds {
		from := commands * (r + 1)
		smallCosts = append(smallCosts, measureCommandMix(t, small.f, small.ids, from, commands, workers))
		largeCosts = append(largeCosts, measureCommandMix(t, large.f, large.ids, from, commands, workers))
	}
	s, l := medianCost(smallCosts), medianCost(largeCosts)
	t.Logf("a command of the mix, %d at a time, 200 items, median of %d rounds: %v and %d bytes at 10,000 events, %v and %d bytes at 100,000", workers, rounds, s.cpu, s.bytes, l.cpu, l.bytes)
	if small.store.loads != smallLoads || large.store.loads != largeLoads {
		t.Errorf("%d more commands loaded the whole state %d times at 10,000 events and %d at 100,000", rounds*commands, small.store.loads-smallLoads, large.store.loads-largeLoads)
	}
	if growsThreefold(s.cpu, l.cpu) {
		t.Errorf("CPU per command grows with the ledger: %v at 100,000 events, 3x or more the %v at 10,000", l.cpu, s.cpu)
	}
	if l.bytes > s.bytes+s.bytes/10 {
		t.Errorf("allocation per command grows with the ledger: %d bytes at 100,000 events, %d at 10,000", l.bytes, s.bytes)
	}
}
