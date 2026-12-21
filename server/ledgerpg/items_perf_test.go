//go:build perf

package ledgerpg

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/perf"
)

// manifestHash is the CPU of hashing a seal 2 manifest of n entries once,
// as every commit does (factory.sealOver): one line of an ID and two
// digests per item, looked up by sorted ID, after a header that changes
// with every head, so no part of it can be kept from one commit to the
// next.
func manifestHash(n int) time.Duration {
	m := make(factory.Manifest, n)
	ids := make([]string, n)
	for i := range n {
		ids[i] = fmt.Sprintf("sto_%08x", i)
		m[ids[i]] = factory.ItemDigests{Item: fmt.Sprintf("sha256:%064x", i), Stub: fmt.Sprintf("sha256:%064x", n+i)}
	}
	best := time.Duration(1 << 62)
	for range 5 {
		c := perf.Span(func() {
			h := sha256.New()
			var line []byte
			for _, id := range ids {
				e := m[id]
				line = append(append(append(append(append(append(line[:0], id...), ' '), e.Item...), ' '), e.Stub...), '\n')
				h.Write(line)
			}
			h.Sum(nil)
		})
		best = min(best, c.CPU)
	}
	return best
}

// The cost gate's scale invariance in CPU (story sto_01d454b7, AC3): the
// same 100 commands on a factory of 500 items and of 20,000 cost the same
// CPU per command within 1.5 times, apart from hashing the seal 2 manifest
// once per commit, the one per-item term left: the seal still covers the
// whole state, and seal 2 hashes the manifest after the header, which
// changes with every head; a flat CPU needs a seal that can be kept.
func TestTheSameCommandsCostTheSameCPUAt500And20000Items(t *testing.T) {
	span := func(fn func()) time.Duration { return perf.Span(fn).CPU }
	small := measureCommands(t, 500, span)
	large := measureCommands(t, 20000, span)
	seal := manifestHash(large.items) - manifestHash(small.items)
	t.Logf("CPU per command: %v at %d items, %v at %d (%.2f times); hashing the seal 2 manifest once costs %v more at %d items",
		small.cpu, small.items, large.cpu, large.items, float64(large.cpu)/float64(small.cpu), seal, large.items)
	if bound := time.Duration(1.5*float64(small.cpu)) + 2*seal; large.cpu > bound {
		t.Errorf("AC3: CPU per command is %v at %d items, over %v: 1.5 times the %v at %d items and twice the %v of hashing the larger manifest once more; something else re-encodes or scans every item", large.cpu, large.items, bound, small.cpu, small.items, seal)
	}
	perf.ReportDuration(t, "cpu-per-command-at-20000-items", large.cpu, 2, 500*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-command-at-500-items", small.cpu, 2, 250*time.Microsecond)
}
