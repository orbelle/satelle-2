package ledgerpg

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AHubReadsTheExpiryRowsOnceAndThenFromMemory(t *testing.T) {
	db, u := newDB(t)
	store, _ := initFactory(t, db)
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutExpiries(head, []factory.Expiry{{Subject: "sto_1", Epoch: 1, Until: 1000, Renewed: 700}}); err != nil {
		t.Fatal(err)
	}
	first, err := store.LoadExpiries()
	if err != nil || first["sto_1"].Until != 1000 {
		t.Fatalf("first read: %+v %v", first, err)
	}
	if err := exec(t, u, `UPDATE hub_lease_expiries SET expiry = convert_to('{"subject":"sto_1","epoch":1,"until":5,"renewed":1}', 'UTF8') WHERE subject = 'sto_1'`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		rows, err := store.LoadExpiries()
		if err != nil {
			t.Fatal(err)
		}
		if rows["sto_1"].Until != 1000 {
			t.Fatalf("read %d queried the table: %+v", i, rows["sto_1"])
		}
	}
}

func TestAC2ARenewalThroughTheHubIsReadWithoutTheDatabase(t *testing.T) {
	db, u := newDB(t)
	store, _ := initFactory(t, db)
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadExpiries(); err != nil {
		t.Fatal(err)
	}
	if err := store.PutExpiries(head, []factory.Expiry{{Subject: "sto_1", Epoch: 1, Until: 2000, Renewed: 1700}}); err != nil {
		t.Fatal(err)
	}
	if err := exec(t, u, `DELETE FROM hub_lease_expiries`); err != nil {
		t.Fatal(err)
	}
	rows, err := store.LoadExpiries()
	if err != nil || rows["sto_1"].Until != 2000 {
		t.Fatalf("the renewal was not read from memory: %+v %v", rows, err)
	}
}

func TestAC2AnotherInstancesRenewalIsReadWithinTheCacheAge(t *testing.T) {
	db, _ := newDB(t)
	store, _ := initFactory(t, db)
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	other := db.Store(store.ID())
	if _, err := store.LoadExpiries(); err != nil {
		t.Fatal(err)
	}
	if err := other.PutExpiries(head, []factory.Expiry{{Subject: "sto_1", Epoch: 1, Until: 3000, Renewed: 2700}}); err != nil {
		t.Fatal(err)
	}
	was := expiryCacheAge
	expiryCacheAge = 50 * time.Millisecond
	t.Cleanup(func() { expiryCacheAge = was })
	time.Sleep(2 * expiryCacheAge)
	rows, err := store.LoadExpiries()
	if err != nil || rows["sto_1"].Until != 3000 {
		t.Fatalf("another instance's renewal was not read after the cache age: %+v %v", rows, err)
	}
}
