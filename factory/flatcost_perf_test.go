//go:build perf

package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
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
	large, largeIDs := flatLedger(t, 10_000)
	const rounds, n = 3, 100
	var l perf.Cost
	for r := range rounds {
		cl := measureCommand(t, large, largeIDs, n)
		if r == 0 {
			l = cl
			continue
		}
		l = perf.Best(l, cl)
	}
	perf.ReportDuration(t, "cpu-per-command-at-10000-events", l.CPU, 2.5, 100*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-command-at-10000-events", l.Bytes, 1.5, 16<<10)
}

func sealInputs(t *testing.T, f *Factory) (Manifest, []byte) {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Manifest, headerJSON(s)
}

func bestOf(rounds, n int, fn func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range rounds {
		best = min(best, perf.Measure(n, func(int) { fn() }).CPU)
	}
	return best
}

func sealHashCost(m Manifest, header []byte, n int) time.Duration {
	tree := newSealTree(m)
	id := slices.Sorted(maps.Keys(m))[len(m)/2]
	return bestOf(3, n, func() {
		tree.update(m, []string{id})
		tree.seal("sha256:head", header)
	})
}

func TestSealOfOneChangedItemCostsTheSameAt1000And10000Items(t *testing.T) {
	f, _ := flatLedger(t, 1_000)
	_, header := sealInputs(t, f)
	small, large := syntheticManifest(1_000), syntheticManifest(10_000)
	smallCost, largeCost := sealHashCost(small, header, 1000), sealHashCost(large, header, 1000)
	perf.ReportDuration(t, "seal-one-item-at-1000-items", smallCost, 2.5, 20*time.Microsecond)
	perf.ReportDuration(t, "seal-one-item-at-10000-items", largeCost, 2.5, 20*time.Microsecond)
}
