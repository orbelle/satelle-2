//go:build !race

package factory

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
)

func TestACommandMarshalsNoWholeStateToDecideOrToSeal(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 20_000)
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
	for i := -1; i < 20; i++ {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		before, chain, stored := ms.TotalAlloc, cap(c.events), cap(store.events)
		if err := f.update(command(i)); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&ms)
		if cap(c.events) != chain || cap(store.events) != stored {
			continue
		}
		if got := ms.TotalAlloc - before; got > uint64(len(whole))/8 {
			t.Fatalf("command %d allocated %d bytes against a whole state of %d bytes: it marshalled the state", i, got, len(whole))
		}
	}
}
