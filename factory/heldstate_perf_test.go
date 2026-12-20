//go:build perf

package factory

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestACommandMarshalsNoWholeStateToDecideOrToSeal(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 10_000)
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	whole, err := json.Marshal(Sealed(storedState(t, store)))
	if err != nil {
		t.Fatal(err)
	}
	c := f.Store.(*CachedLedger)
	command := func(i int) func(*State) error {
		if i < 0 {
			return func(*State) error { return nil }
		}
		return func(s *State) error {
			s.Items[ids[i%len(ids)]].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", ids[i%len(ids)], "", "{}")
			return nil
		}
	}
	var most uint64
	for i := -1; i < 20; i++ {
		chain, stored := cap(c.events), cap(store.events)
		cost := perf.Span(func() {
			if err := f.update(command(i)); err != nil {
				t.Fatal(err)
			}
		})
		if cap(c.events) == chain && cap(store.events) == stored {
			most = max(most, cost.Bytes)
		}
	}
	t.Logf("the whole state marshals to %d bytes", len(whole))
	perf.ReportBytes(t, "most-allocated-by-one-command-at-10000-events", most, 2, uint64(len(whole))/16)
}
