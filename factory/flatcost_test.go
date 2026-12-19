package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"runtime"
	"syscall"
	"testing"
	"time"
)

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

func measureSeal(t *testing.T, m Manifest, header []byte, n int) commandCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	alloc, cpu := ms.TotalAlloc, cpuTime()
	_, ids := sealSorted("sha256:head", header, m, nil)
	for range n {
		sealSorted("sha256:head", header, m, ids)
	}
	cost := commandCost{cpu: (cpuTime() - cpu) / time.Duration(n)}
	runtime.ReadMemStats(&ms)
	cost.bytes = (ms.TotalAlloc - alloc) / uint64(n)
	return cost
}

func syntheticManifest(items int) Manifest {
	m := make(Manifest, items)
	for i := range items {
		sum := sha256.Sum256([]byte(fmt.Sprint(i)))
		d := "sha256:" + hex.EncodeToString(sum[:])
		m[fmt.Sprintf("sto_%08x", i)] = ItemDigests{Item: d, Stub: d}
	}
	return m
}

func (c commandCost) less(seal commandCost) commandCost {
	return commandCost{cpu: max(c.cpu-seal.cpu, 0), bytes: c.bytes - min(seal.bytes, c.bytes)}
}

func TestCommandCostDoesNotGrowWithTheLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, smallIDs := flatLedger(t, 10_000)
	large, largeIDs := flatLedger(t, 100_000)
	smallSeal, smallHeader := sealInputs(t, small)
	largeSeal, largeHeader := sealInputs(t, large)
	const rounds, n, seals = 15, 200, 400
	best := func(a, b commandCost) commandCost {
		return commandCost{cpu: min(a.cpu, b.cpu), bytes: min(a.bytes, b.bytes)}
	}
	var s, l, ss, ls commandCost
	for r := range rounds {
		cs, cl := measureCommand(t, small, smallIDs, n), measureCommand(t, large, largeIDs, n)
		css, cls := measureSeal(t, smallSeal, smallHeader, seals), measureSeal(t, largeSeal, largeHeader, seals)
		if r == 0 {
			s, l, ss, ls = cs, cl, css, cls
			continue
		}
		s, l, ss, ls = best(s, cs), best(l, cl), best(ss, css), best(ls, cls)
	}
	t.Logf("one-event command at 10,000 events (%d items): %v CPU, %d bytes allocated; seal 2's manifest hash %v, %d bytes", len(smallSeal), s.cpu, s.bytes, ss.cpu, ss.bytes)
	t.Logf("one-event command at 100,000 events (%d items): %v CPU, %d bytes allocated; seal 2's manifest hash %v, %d bytes", len(largeSeal), l.cpu, l.bytes, ls.cpu, ls.bytes)
	s, l = s.less(ss), l.less(ls)
	t.Logf("without the manifest hash: %v and %d bytes at 10,000 events, %v and %d bytes at 100,000", s.cpu, s.bytes, l.cpu, l.bytes)
	if l.cpu >= 3*s.cpu {
		t.Errorf("CPU per command grows with the ledger: %v at 100,000 events, 3x or more the %v at 10,000, where growth with a ledger 10x larger would be near 10x", l.cpu, s.cpu)
	}
	if float64(l.bytes) > 1.1*float64(s.bytes) {
		t.Errorf("allocation per command grows with the ledger: %d bytes at 100,000 events, %d at 10,000", l.bytes, s.bytes)
	}
}

func sealInputs(t *testing.T, f *Factory) (Manifest, []byte) {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Manifest, headerJSON(s)
}

func sealHashedBytes(m Manifest, header []byte) int {
	n := len("seal 2\nsha256:head\n") + len(header) + 1
	for id, e := range m {
		n += len(id) + len(e.Item) + len(e.Stub) + 3
	}
	return n
}

func bestOf(rounds, n int, fn func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range rounds {
		cpu := cpuTime()
		for range n {
			fn()
		}
		best = min(best, (cpuTime()-cpu)/time.Duration(n))
	}
	return best
}

func sealHashCost(m Manifest, header []byte, n int) time.Duration {
	_, ids := sealSorted("sha256:head", header, m, nil)
	return bestOf(5, n, func() { sealSorted("sha256:head", header, m, ids) })
}

func TestSealManifestHashCostsAboutHashingItsBytesAndGrowsLinearly(t *testing.T) {
	f, _ := flatLedger(t, 1_000)
	_, header := sealInputs(t, f)
	small, large := syntheticManifest(1_000), syntheticManifest(10_000)
	buf := make([]byte, sealHashedBytes(large, header))
	bare := bestOf(5, 50, func() { sha256.Sum256(buf) })
	smallCost, largeCost := sealHashCost(small, header, 500), sealHashCost(large, header, 50)
	t.Logf("seal 2's manifest hash: %v at 1,000 items, %v at 10,000 items; sha256 over the same %d bytes %v", smallCost, largeCost, len(buf), bare)
	if largeCost > 3*bare {
		t.Errorf("seal 2's manifest hash takes %v at 10,000 items, more than 3x the %v sha256 takes over its %d bytes", largeCost, bare, len(buf))
	}
	smallBytes, largeBytes := sealHashedBytes(small, header), len(buf)
	smallPerByte, largePerByte := float64(smallCost)/float64(smallBytes), float64(largeCost)/float64(largeBytes)
	if largePerByte > 2*smallPerByte {
		t.Errorf("seal 2's manifest hash is not linear: %.3fns a byte over %d bytes at 10,000 items, more than 2x the %.3fns a byte over %d bytes at 1,000", largePerByte, largeBytes, smallPerByte, smallBytes)
	}
}
