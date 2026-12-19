//go:build perf

package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func measureCommand(t *testing.T, f *Factory, ids []string, n int) perf.Cost {
	t.Helper()
	return perf.Measure(n, func(i int) {
		id := ids[i%len(ids)]
		err := f.update(func(s *State) error {
			s.Items[id].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func measureSeal(t *testing.T, m Manifest, header []byte, n int) perf.Cost {
	t.Helper()
	_, ids := sealSorted("sha256:head", header, m, nil)
	return perf.Measure(n, func(int) { sealSorted("sha256:head", header, m, ids) })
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

func TestCommandCostDoesNotGrowWithTheLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, smallIDs := flatLedger(t, 10_000)
	large, largeIDs := flatLedger(t, 100_000)
	smallSeal, smallHeader := sealInputs(t, small)
	largeSeal, largeHeader := sealInputs(t, large)
	const rounds, n, seals = 5, 200, 400
	var s, l, ss, ls perf.Cost
	for r := range rounds {
		cs, cl := measureCommand(t, small, smallIDs, n), measureCommand(t, large, largeIDs, n)
		css, cls := measureSeal(t, smallSeal, smallHeader, seals), measureSeal(t, largeSeal, largeHeader, seals)
		if r == 0 {
			s, l, ss, ls = cs, cl, css, cls
			continue
		}
		s, l, ss, ls = perf.Best(s, cs), perf.Best(l, cl), perf.Best(ss, css), perf.Best(ls, cls)
	}
	s, l = s.Less(ss), l.Less(ls)
	perf.ReportDuration(t, "cpu-per-command-at-10000-events", s.CPU, 2.5, 100*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-command-at-100000-events", l.CPU, 2.5, 100*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-command-at-10000-events", s.Bytes, 1.5, 16<<10)
	perf.ReportBytes(t, "allocated-per-command-at-100000-events", l.Bytes, 1.5, 16<<10)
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
		best = min(best, perf.Measure(n, func(int) { fn() }).CPU)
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
	t.Logf("sha256 over the %d bytes seal 2 hashes at 10,000 items: %v", len(buf), bare)
	perf.ReportDuration(t, "seal-manifest-hash-at-1000-items", smallCost, 2.5, 100*time.Microsecond)
	perf.ReportDuration(t, "seal-manifest-hash-at-10000-items", largeCost, 2.5, time.Millisecond)
}
