package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func TestAC3StatusAgainstAHubURLShowsTheDriverLeaseExpiryTheHubKeepsNotTheLastChainedOne(t *testing.T) {
	f, err := factory.InitOwned(filepath.Join(t.TempDir(), "runtime"), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	var now atomic.Int64
	now.Store(time.Now().UnixMilli())
	f.Clock = func() time.Time { return time.UnixMilli(now.Load()) }
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "nuc"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now.Add(int64(100 * time.Second / time.Millisecond))
	renewed, err := f.RenewDriver("satelle", factory.DriverClaim{Host: "nuc", Epoch: claimed.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Until <= claimed.Until {
		t.Fatalf("AC3: the renewal answered expiry %d, not past %d", renewed.Until, claimed.Until)
	}
	d, _, err := directHub(t.Context(), srv.URL, tokenPath, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Sequence != before.Sequence {
		t.Fatalf("AC3: the hub's snapshot is at event %d after the renewal, not %d", s.Sequence, before.Sequence)
	}
	if s.DriverLease == nil || s.DriverLease.Until != renewed.Until {
		t.Fatalf("AC3: status --hub shows driver lease %+v, the hub keeps expiry %d", s.DriverLease, renewed.Until)
	}
}
