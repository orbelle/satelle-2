package storetest

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// AC4: the file store passes the store contract (and AC3, the retry).
func TestFileStoreContract(t *testing.T) { Contract(t, File) }

// The reference store passes it too, so that the contract is not shaped by
// one file.
func TestMemStoreContract(t *testing.T) { Contract(t, Mem) }

// AC5: one command sequence against the file store and the reference
// store, its cache dropped before every command, commits byte-identical
// sealed states.
func TestParityFileAndMem(t *testing.T) { Parity(t, File, Mem) }

// counting counts the events a store hands out after a sequence.
type counting struct {
	factory.LedgerStore
	full, after atomic.Int64
}

func (c *counting) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	if after == 0 {
		c.full.Add(1)
	} else {
		c.after.Add(1)
	}
	return c.LedgerStore.ReadEvents(after, limit)
}

// AC2: a cached store catches up before each transaction with only the
// events after its cached head, verified onto its chain, so the transaction
// runs on the whole chain; a chain that does not continue is refused.
func TestCachedLedgerCatchesUp(t *testing.T) {
	mem := NewMemStore()
	if _, err := factory.InitOwnedIn(mem, "app", Owner); err != nil {
		t.Fatal(err)
	}
	reads := &counting{LedgerStore: mem}
	cached := factory.NewCachedLedger(reads)
	a := &factory.Factory{Store: cached, Dir: t.TempDir()}
	other := &factory.Factory{Store: mem, Dir: t.TempDir()}
	if err := grant("ada")(a); err != nil {
		t.Fatal(err)
	}
	if reads.full.Load() != 1 {
		t.Fatalf("first load read the chain %d times", reads.full.Load())
	}
	if err := grant("cy")(other); err != nil { // another machine moves the head
		t.Fatal(err)
	}
	base := hub.At(load(t, mem))
	// The transaction checks a base at the other writer's head: it needs the
	// events the cache caught up with.
	a.Guard = func(s *factory.State) error {
		if uint64(len(s.Events)) != s.Sequence {
			return errors.New("a transaction ran without the whole chain")
		}
		return base.Check(s)
	}
	if err := grant("dee")(a); err != nil {
		t.Fatal(err)
	}
	if reads.full.Load() != 1 || reads.after.Load() != 1 {
		t.Fatalf("catch-up read the whole chain %d times, after the head %d times", reads.full.Load(), reads.after.Load())
	}
	s := load(t, mem)
	for _, name := range []string{"ada", "cy", "dee"} {
		if _, ok := s.Authority[name]; !ok {
			t.Fatalf("%s missing", name)
		}
	}
	a.Guard = nil
	// An event after the cached head that does not continue its chain.
	if err := grant("eve")(other); err != nil {
		t.Fatal(err)
	}
	mem.TamperEvent(s.Sequence + 1)
	if err := grant("fay")(a); err == nil || !strings.Contains(err.Error(), "does not continue") {
		t.Fatalf("caught up onto a broken chain: %v", err)
	}
}

// AC2: Position.Check refuses, never panics on, a base beyond the events
// of the state it is given (a sealed state without its chain).
func TestPositionCheckBounds(t *testing.T) {
	mem := NewMemStore()
	if _, err := factory.InitOwnedIn(mem, "app", Owner); err != nil {
		t.Fatal(err)
	}
	full := load(t, mem)
	base := hub.At(full)
	if err := base.Check(full); err != nil {
		t.Fatal(err)
	}
	_, sealed, err := mem.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if err := base.Check(sealed); !errors.Is(err, hub.ErrDiverged) {
		t.Fatalf("a base beyond the events held: %v", err)
	}
}
