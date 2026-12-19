//go:build !race

package factory

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

func measureReads(t *testing.T, v *LedgerView, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	for range n {
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func measureCommitsRead(t *testing.T, f *Factory, v *LedgerView, ids []string, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	for i := range n {
		id := ids[i%len(ids)]
		if err := f.update(func(s *State) error {
			s.Items[id].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func TestAReadCostsTheSameOnALedgerTenTimesLarger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, smallStore, smallIDs := flatLedgerIn(t, 10_000)
	large, largeStore, largeIDs := flatLedgerIn(t, 100_000)
	smallSeal, smallHeader := sealInputs(t, small)
	largeSeal, largeHeader := sealInputs(t, large)
	smallView, largeView := View(small), View(large)
	for _, warm := range []struct {
		f   *Factory
		v   *LedgerView
		ids []string
	}{{small, smallView, smallIDs}, {large, largeView, largeIDs}} {
		if _, err := warm.v.Current(); err != nil {
			t.Fatal(err)
		}
		measureCommitsRead(t, warm.f, warm.v, warm.ids, 1)
	}
	smallLoads, largeLoads := smallStore.loads, largeStore.loads
	first := []commandCost{measureReads(t, smallView, 10), measureReads(t, largeView, 10), measureCommitsRead(t, small, smallView, smallIDs, 10), measureCommitsRead(t, large, largeView, largeIDs, 10)}
	if smallStore.loads != smallLoads || largeStore.loads != largeLoads {
		t.Fatalf("reads loaded the state from the store %d and %d times in 20 reads at an unchanged head and 10 after a command; a read at an unchanged head costs %v and %d bytes at 10,000 events, %v and %d bytes at 100,000; a one-event command and the read after it %v and %d bytes, %v and %d bytes",
			smallStore.loads-smallLoads, largeStore.loads-largeLoads, first[0].cpu, first[0].bytes, first[1].cpu, first[1].bytes, first[2].cpu, first[2].bytes, first[3].cpu, first[3].bytes)
	}
	const rounds, reads, commits, seals = 15, 2000, 200, 400
	best := func(a, b commandCost) commandCost {
		return commandCost{cpu: min(a.cpu, b.cpu), bytes: min(a.bytes, b.bytes)}
	}
	var rs, rl, cs, cl, ss, sl commandCost
	for r := range rounds {
		ars, arl := measureReads(t, smallView, reads), measureReads(t, largeView, reads)
		acs, acl := measureCommitsRead(t, small, smallView, smallIDs, commits), measureCommitsRead(t, large, largeView, largeIDs, commits)
		ass, asl := measureSeal(t, smallSeal, smallHeader, seals), measureSeal(t, largeSeal, largeHeader, seals)
		if r == 0 {
			rs, rl, cs, cl, ss, sl = ars, arl, acs, acl, ass, asl
			continue
		}
		rs, rl, cs, cl, ss, sl = best(rs, ars), best(rl, arl), best(cs, acs), best(cl, acl), best(ss, ass), best(sl, asl)
	}
	t.Logf("seal 2's manifest hash: %v at 10,000 events, %v at 100,000", ss.cpu, sl.cpu)
	cs, cl = cs.less(ss), cl.less(sl)
	t.Logf("read at an unchanged head: %v and %d bytes at 10,000 events, %v and %d bytes at 100,000", rs.cpu, rs.bytes, rl.cpu, rl.bytes)
	t.Logf("one-event command and the read after it, without the manifest hash: %v and %d bytes at 10,000 events (%d items), %v and %d bytes at 100,000 (%d items); the view's clone of the item and manifest maps adds %d bytes per added item", cs.cpu, cs.bytes, len(smallSeal), cl.cpu, cl.bytes, len(largeSeal), (cl.bytes-min(cs.bytes, cl.bytes))/uint64(len(largeSeal)-len(smallSeal)))
	if smallStore.loads != smallLoads || largeStore.loads != largeLoads {
		t.Errorf("reads loaded the state from the store %d and %d times", smallStore.loads-smallLoads, largeStore.loads-largeLoads)
	}
	for _, c := range []struct {
		what string
		s, l commandCost
	}{{"a read at an unchanged head", rs, rl}, {"a one-event command and the read after it", cs, cl}} {
		if c.l.cpu >= 3*c.s.cpu {
			t.Errorf("CPU of %s grows with the ledger: %v at 100,000 events, 3x or more the %v at 10,000", c.what, c.l.cpu, c.s.cpu)
		}
	}
	if rl.bytes > rs.bytes+rs.bytes/10 {
		t.Errorf("allocation of a read at an unchanged head grows with the ledger: %d bytes at 100,000 events, %d at 10,000", rl.bytes, rs.bytes)
	}
	added := uint64(len(largeSeal) - len(smallSeal))
	if bound := cs.bytes + 256*added; cl.bytes > bound {
		t.Errorf("allocation of a one-event command and the read after it grows by more than the view's O(items) clone of the item and manifest maps allows: %d bytes at 100,000 events (%d items), %d at 10,000 (%d items), more than 256 bytes for each of the %d added items",
			cl.bytes, len(largeSeal), cs.bytes, len(smallSeal), added)
	}
}
