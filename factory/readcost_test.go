//go:build !race

package factory

import (
	"fmt"
	"runtime"
	"slices"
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

func renewOne(t *testing.T, f *Factory, ids []string, i int) {
	t.Helper()
	id := ids[i%len(ids)]
	if err := f.update(func(s *State) error {
		s.Items[id].Fields["renewed"] = fmt.Sprint(i)
		s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func measureCommitsRead(t *testing.T, f *Factory, v *LedgerView, ids []string, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	for i := range n {
		renewOne(t, f, ids, i)
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func measureReadsAfterAnotherWriter(t *testing.T, other *Factory, v *LedgerView, ids []string, n int) commandCost {
	t.Helper()
	var cost commandCost
	var ms runtime.MemStats
	for i := range n {
		renewOne(t, other, ids, i)
		runtime.ReadMemStats(&ms)
		alloc, cpu := ms.TotalAlloc, cpuTime()
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
		cost.cpu += cpuTime() - cpu
		runtime.ReadMemStats(&ms)
		cost.bytes += ms.TotalAlloc - alloc
	}
	return commandCost{cpu: cost.cpu / time.Duration(n), bytes: cost.bytes / uint64(n)}
}

func medianCost(costs []commandCost) commandCost {
	cpus, bytes := make([]time.Duration, len(costs)), make([]uint64, len(costs))
	for i, c := range costs {
		cpus[i], bytes[i] = c.cpu, c.bytes
	}
	slices.Sort(cpus)
	slices.Sort(bytes)
	return commandCost{cpu: cpus[len(cpus)/2], bytes: bytes[len(bytes)/2]}
}

func growsThreefold(small, large time.Duration) bool {
	return large >= 3*max(small, time.Microsecond)
}

type viewedFlat struct {
	f     *Factory
	store *flatStore
	v     *LedgerView
	ids   []string
}

func viewedFlatLedger(t *testing.T, events, every int) viewedFlat {
	t.Helper()
	f, store, ids := flatLedgerEvery(t, events, every)
	store.movingHead = true
	v := View(f)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	renewOne(t, f, ids, 0)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	return viewedFlat{f, store, v, ids}
}

func TestAReadCostsTheSameOnALedgerTenTimesLarger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := viewedFlatLedger(t, 10_000, 50), viewedFlatLedger(t, 100_000, 50)
	smallSeal, smallHeader := sealInputs(t, small.f)
	largeSeal, largeHeader := sealInputs(t, large.f)
	smallLoads, largeLoads := small.store.loads, large.store.loads
	smallViewLoads, largeViewLoads := small.v.Loads(), large.v.Loads()
	smallOwn, largeOwn := small.v.Own(), large.v.Own()
	first := []commandCost{measureReads(t, small.v, 10), measureReads(t, large.v, 10), measureCommitsRead(t, small.f, small.v, small.ids, 10), measureCommitsRead(t, large.f, large.v, large.ids, 10)}
	if small.store.loads != smallLoads || large.store.loads != largeLoads {
		t.Fatalf("10 reads at an unchanged head and 10 one-event commands each with the read after it loaded the state from the store %d times at 10,000 events and %d at 100,000; a read at an unchanged head costs %v and %d bytes at 10,000 events, %v and %d bytes at 100,000; a one-event command and the read after it %v and %d bytes, %v and %d bytes",
			small.store.loads-smallLoads, large.store.loads-largeLoads, first[0].cpu, first[0].bytes, first[1].cpu, first[1].bytes, first[2].cpu, first[2].bytes, first[3].cpu, first[3].bytes)
	}
	const rounds, reads, commits, seals = 15, 2000, 200, 400
	best := func(a, b commandCost) commandCost {
		return commandCost{cpu: min(a.cpu, b.cpu), bytes: min(a.bytes, b.bytes)}
	}
	var rs, rl commandCost
	var smallCommits, largeCommits, smallSeals, largeSeals []commandCost
	for r := range rounds {
		ars, arl := measureReads(t, small.v, reads), measureReads(t, large.v, reads)
		acs, ass := measureCommitsRead(t, small.f, small.v, small.ids, commits), measureSeal(t, smallSeal, smallHeader, seals)
		acl, asl := measureCommitsRead(t, large.f, large.v, large.ids, commits), measureSeal(t, largeSeal, largeHeader, seals)
		smallCommits, largeCommits = append(smallCommits, acs.less(ass)), append(largeCommits, acl.less(asl))
		smallSeals, largeSeals = append(smallSeals, ass), append(largeSeals, asl)
		if r == 0 {
			rs, rl = ars, arl
			continue
		}
		rs, rl = best(rs, ars), best(rl, arl)
	}
	cs, cl := medianCost(smallCommits), medianCost(largeCommits)
	t.Logf("seal 2's manifest hash, median of %d rounds: %v at 10,000 events, %v at 100,000", rounds, medianCost(smallSeals).cpu, medianCost(largeSeals).cpu)
	owned := uint64(10 + rounds*commits)
	if small.store.loads != smallLoads || large.store.loads != largeLoads || small.v.Loads() != smallViewLoads || large.v.Loads() != largeViewLoads {
		t.Errorf("reads loaded the state from the store %d and %d times and read beyond the head %d and %d times", small.store.loads-smallLoads, large.store.loads-largeLoads, small.v.Loads()-smallViewLoads, large.v.Loads()-largeViewLoads)
	}
	if small.v.Own() != smallOwn+owned || large.v.Own() != largeOwn+owned {
		t.Errorf("the view took %d and %d of the %d commits this process made from the commit", small.v.Own()-smallOwn, large.v.Own()-largeOwn, owned)
	}
	added := uint64(len(largeSeal) - len(smallSeal))
	t.Logf("read at an unchanged head: %v and %d bytes at 10,000 events, %v and %d bytes at 100,000", rs.cpu, rs.bytes, rl.cpu, rl.bytes)
	t.Logf("one-event command and the read after it, without the manifest hash, median of the per-round differences: %v and %d bytes at 10,000 events (%d items), %v and %d bytes at 100,000 (%d items); the view's clone of the item and manifest maps adds %d bytes per added item",
		cs.cpu, cs.bytes, len(smallSeal), cl.cpu, cl.bytes, len(largeSeal), (cl.bytes-min(cs.bytes, cl.bytes))/added)
	for _, c := range []struct {
		what string
		s, l commandCost
	}{{"a read at an unchanged head", rs, rl}, {"a one-event command and the read after it", cs, cl}} {
		if growsThreefold(c.s.cpu, c.l.cpu) {
			t.Errorf("CPU of %s grows with the ledger: %v at 100,000 events, 3x or more the %v at 10,000", c.what, c.l.cpu, c.s.cpu)
		}
	}
	if rl.bytes > rs.bytes+rs.bytes/10 {
		t.Errorf("allocation of a read at an unchanged head grows with the ledger: %d bytes at 100,000 events, %d at 10,000", rl.bytes, rs.bytes)
	}
	if bound := cs.bytes + 256*added; cl.bytes > bound {
		t.Errorf("allocation of a one-event command and the read after it grows by more than the view's O(items) clone of the item and manifest maps allows: %d bytes at 100,000 events (%d items), %d at 10,000 (%d items), more than 256 bytes for each of the %d added items",
			cl.bytes, len(largeSeal), cs.bytes, len(smallSeal), added)
	}
}

func TestAReadAfterAnotherWritersCommitDoesNotGrowWithTheChain(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := viewedFlatLedger(t, 10_000, 50), viewedFlatLedger(t, 100_000, 500)
	smallOther, largeOther := &Factory{Store: NewCachedLedger(small.store)}, &Factory{Store: NewCachedLedger(large.store)}
	renewOne(t, smallOther, small.ids, 0)
	renewOne(t, largeOther, large.ids, 0)
	const rounds, commits = 7, 100
	var s, l commandCost
	smallLoads, largeLoads, smallOwn, largeOwn := small.v.Loads(), large.v.Loads(), small.v.Own(), large.v.Own()
	smallStored, largeStored := small.store.loads, large.store.loads
	for r := range rounds {
		as, al := measureReadsAfterAnotherWriter(t, smallOther, small.v, small.ids, commits), measureReadsAfterAnotherWriter(t, largeOther, large.v, large.ids, commits)
		if r == 0 {
			s, l = as, al
			continue
		}
		s, l = commandCost{cpu: min(s.cpu, as.cpu), bytes: min(s.bytes, as.bytes)}, commandCost{cpu: min(l.cpu, al.cpu), bytes: min(l.bytes, al.bytes)}
	}
	items := len(storedState(t, small.store).Items)
	t.Logf("read after another writer's one-event commit, %d items both: %v and %d bytes at 10,000 events, %v and %d bytes at 100,000", items, s.cpu, s.bytes, l.cpu, l.bytes)
	if other := len(storedState(t, large.store).Items); other != items {
		t.Fatalf("the ledgers hold %d and %d items, not the same", items, other)
	}
	reads := uint64(rounds * commits)
	if small.v.Loads() != smallLoads+reads || large.v.Loads() != largeLoads+reads || small.v.Own() != smallOwn || large.v.Own() != largeOwn {
		t.Errorf("%d reads after another writer's commit read beyond the head %d and %d times and took %d and %d states from a commit of this process", reads, small.v.Loads()-smallLoads, large.v.Loads()-largeLoads, small.v.Own()-smallOwn, large.v.Own()-largeOwn)
	}
	if small.store.loads != smallStored+int(reads) || large.store.loads != largeStored+int(reads) {
		t.Errorf("%d reads after another writer's commit loaded the state from the store %d and %d times, not once each", reads, small.store.loads-smallStored, large.store.loads-largeStored)
	}
	if growsThreefold(s.cpu, l.cpu) {
		t.Errorf("CPU of a read after another writer's commit grows with the chain: %v at 100,000 events, 3x or more the %v at 10,000", l.cpu, s.cpu)
	}
	if l.bytes > s.bytes+s.bytes/10 {
		t.Errorf("allocation of a read after another writer's commit grows with the chain: %d bytes at 100,000 events, %d at 10,000", l.bytes, s.bytes)
	}
}
