package ledgerpg

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
	"github.com/orbelle/satelle/v2/kernel"
)

// Fable M1 (sto_c1a132a7): a renewal through one machine is seen by a
// command on another at once, though that machine cached the expiry rows
// within expiryCacheAge: a command reads them under the writer lock, so a
// live driver lease is never folded as lapsed and claimed.
func TestACommandOnAnotherMachineSeesARenewalItsCacheMissed(t *testing.T) {
	db, _ := newDB(t)
	store, m1 := initFactory(t, db)
	now := time.Now()
	clock := func() time.Time { return now }
	m1.Clock = clock
	driver := kernel.Principal{Roles: []string{factory.DriverRole}}
	for _, p := range []string{"home", "nuc"} {
		if err := m1.AddPrincipal("bob", p, driver); err != nil {
			t.Fatal(err)
		}
	}
	other := db.Store(store.ID())
	m2 := &factory.Factory{Store: factory.NewCachedLedger(other), Dir: m1.Dir, Clock: clock}
	if _, err := m1.ClaimDriver("home", factory.DriverClaim{Host: "home"}); err != nil {
		t.Fatal(err)
	}
	// m2 caches the rows as they are before the renewal.
	if _, err := other.LoadExpiries(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Duration(factory.LeaseSeconds-5) * time.Second)
	if _, err := m1.RenewDriver("home", factory.DriverClaim{Host: "home", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	// Past the lease as first claimed, within its renewal, and within m2's
	// cache age.
	now = now.Add(10 * time.Second)
	if cached, err := other.LoadExpiries(); err != nil {
		t.Fatal(err)
	} else if x, ok := cached[factory.DriverLeaseSubject]; ok && x.Until > now.UnixMilli() {
		t.Fatal("the test needs m2's cache to predate the renewal")
	}
	_, err := m2.ClaimDriver("nuc", factory.DriverClaim{Host: "nuc"})
	if !errors.Is(err, factory.ErrDriverHeld) {
		t.Fatalf("a claim on m2 within its cache age of a renewal on m1: %v, want the lease held", err)
	}
}

// Two machines initialising an empty database at once create one ledger;
// the other's init is refused naming it (sto_c1a132a7).
func TestConcurrentInitsOnTwoMachinesCreateOneLedger(t *testing.T) {
	db, _ := newDB(t)
	stores := []*Store{db.Store(""), db.Store("")}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, s := range stores {
		s.OnlyFactory()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = factory.InitOwnedIn(s, "app", storetest.Owner)
		}()
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrFactoryExists):
			t.Fatalf("an init refused for another reason: %v", err)
		}
	}
	factories, err := db.Factories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ok != 1 || len(factories) != 1 {
		t.Fatalf("%d inits succeeded, %d factories in the database, want 1 and 1: %v", ok, len(factories), errs)
	}
}

// The writer lock's transaction outlives the idle limit while its machine
// runs a command, however long (sto_c1a132a7).
func TestALongCommandKeepsTheWriterLock(t *testing.T) {
	db, _ := newDB(t)
	store, _ := initFactory(t, db)
	saved := lockIdle
	lockIdle = 600 * time.Millisecond
	t.Cleanup(func() { lockIdle = saved })
	held := func() int {
		var n int
		if err := db.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND classid = $1 AND granted`, uint32(lockTransaction)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	err := store.Serialize(func() error {
		time.Sleep(3 * lockIdle)
		if n := held(); n != 1 {
			t.Errorf("after three idle limits in a command, %d writer locks are held, want 1", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := held(); n != 0 {
		t.Errorf("%d writer locks held after the command", n)
	}
}
