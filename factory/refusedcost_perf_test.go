//go:build perf

package factory

import (
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

// What a refused command costs now that every refusal digests the held
// items again (no refused command's change survives), beside a command
// that commits, at 800 items: the refusal costs one digest of every item.
func TestTheCostOfARefusedCommandAt800Items(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	f, store, ids := flatLedgerEvery(t, 8_000, 10)
	store.movingHead = true
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	if n := len(storedState(t, store).Items); n < 800 {
		t.Fatalf("the ledger holds %d items", n)
	}
	refused := errors.New("refused")
	const rounds, n = 3, 50
	var r, c perf.Cost
	for i := range rounds {
		cr := perf.Measure(n, func(int) {
			if err := f.update(func(*State) error { return refused }); !errors.Is(err, refused) {
				t.Fatal(err)
			}
		})
		cc := perf.Measure(n, func(k int) {
			if err := renewItem(f, ids[k%len(ids)], i*n+k+1); err != nil {
				t.Fatal(err)
			}
		})
		if i == 0 {
			r, c = cr, cc
			continue
		}
		r, c = perf.Best(r, cr), perf.Best(c, cc)
	}
	if f.Store.(*CachedLedger).held == nil {
		t.Fatal("a refusal that changed nothing dropped the held state")
	}
	perf.ReportDuration(t, "cpu-per-refused-command-at-800-items", r.CPU, 2.5, time.Millisecond)
	perf.ReportDuration(t, "cpu-per-committed-command-at-800-items", c.CPU, 2.5, time.Millisecond)
}
