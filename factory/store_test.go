package factory

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func testLedger(t *testing.T) *Factory {
	t.Helper()
	f, err := Create(testutil.TempDir(t), DefaultConfig("test", testutil.TempDir(t)), DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTransactionalRefusal(t *testing.T) {
	f := testLedger(t)
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(f.Dir, before.Config, before.Authority); err == nil {
		t.Fatal("recreated existing factory")
	}
	if err := f.update(func(s *State) error {
		s.Config.Name = "partial"
		return errors.New("failure")
	}); err == nil {
		t.Fatal("lost refusal")
	}
	if err := f.update(func(s *State) error {
		s.record("worker", "hold", "a", "intake", "missing field")
		return blocked(errors.New("stopped"))
	}); err == nil {
		t.Fatal("lost stop")
	}
	after, err := f.Snapshot()
	if err != nil || after.Config.Name != before.Config.Name || after.Sequence != before.Sequence+1 {
		t.Fatalf("state after rejection: %+v; %v", after, err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, "state.json"), []byte(`{"Schema":2,"unknown":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(f.Dir); err == nil {
		t.Fatal("accepted unknown or corrupt state")
	}
}

func TestConcurrentPublication(t *testing.T) {
	path := filepath.Join(testutil.TempDir(t), "out", "one")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := publishOnce(path, []byte("expected")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := publishOnce(path, []byte("unexpected")); err == nil {
		t.Fatal("replaced published bytes")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "expected" {
		t.Fatalf("published %q: %v", got, err)
	}
}

func TestLeaseFencingUsesAuthorityClock(t *testing.T) {
	f := testLedger(t)
	if _, err := f.Do("worker", Command{Op: "submit", ID: "item", Fields: map[string]string{"intent": "add"}}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	a, err := lease(s, "worker", Command{Op: "claim"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	first := *a.Item.Lease
	if err := fence(a.Item, first.Owner, first.Epoch, first.Until); err == nil {
		t.Fatal("accepted expired lease")
	}
	if _, err := lease(s, "worker2", Command{Op: "claim"}, first.Until-1); !errors.Is(err, ErrIdle) {
		t.Fatalf("double assignment: %v", err)
	}
	b, err := lease(s, "worker", Command{Op: "claim"}, first.Until)
	if err != nil || b.Item.Lease.Epoch == first.Epoch {
		t.Fatalf("not reclaimed: %+v %v", b, err)
	}
	if err := fence(b.Item, first.Owner, first.Epoch, first.Until); err == nil {
		t.Fatal("accepted previous worker generation")
	}
}
