package factory

import (
	"encoding/json"
	"testing"
	"time"
)

func (x *leaseFixture) head() Head {
	x.t.Helper()
	h, err := x.f.Head()
	if err != nil {
		x.t.Fatal(err)
	}
	return h
}

func (x *leaseFixture) evidence(id, op string) []map[string]any {
	x.t.Helper()
	var out []map[string]any
	for _, e := range x.state().Events {
		if e.Subject != id || e.Operation != op {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			x.t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func TestAC1ARenewedLeaseOrDriverLeaseUpdatesItsExpiryInPlaceAndAppendsNoEvent(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	before := x.head()
	x.clock = x.clock.Add(100 * time.Second)
	r, err := x.f.Renew("claude", id, a.Lease.Epoch)
	want := x.clock.UnixMilli() + LeaseSeconds*1000
	if err != nil || r.Lease.Until != want {
		t.Fatalf("AC1: renew: %+v %v", r, err)
	}
	if after := x.head(); after != before {
		t.Fatalf("AC1: the renewal moved the head from %v to %v", before, after)
	}
	rows, err := x.f.Expiries()
	if err != nil || rows[id].Until != want || rows[id].Epoch != a.Lease.Epoch || rows[id].Renewed != x.clock.UnixMilli() {
		t.Fatalf("AC1: the expiry row is %+v (%v)", rows[id], err)
	}
	if got := x.state().Items[id].Lease.Until; got != want {
		t.Fatalf("AC1: the lease reads expiry %d, want %d", got, want)
	}

	f, now := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	head, _ := f.Head()
	*now = now.Add(100 * time.Second)
	l, err := f.RenewDriver("m1", DriverClaim{Host: "machine-a", Epoch: 1, Version: "2.1.0"})
	if err != nil || l.Until != now.UnixMilli()+LeaseSeconds*1000 {
		t.Fatalf("AC1: driver renew: %+v %v", l, err)
	}
	if after, _ := f.Head(); after != head {
		t.Fatalf("AC1: the driver renewal moved the head from %v to %v", head, after)
	}
	s, err := f.Snapshot()
	if err != nil || s.DriverLease.Until != l.Until || s.DriverLease.Version != "2.1.0" {
		t.Fatalf("AC1: the driver lease reads %+v (%v)", s.DriverLease, err)
	}
}

func TestAC2ALapseOrHandOverChainsExactlyOneEventWithTheLastRenewalTime(t *testing.T) {
	x := newLeaseFixture(t)
	dispatched, handed := x.ids[0], x.ids[1]
	a, err := x.f.Claim("claude", Claim{Item: dispatched, Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	b, err := x.f.Claim("claude", Claim{Item: handed})
	if err != nil {
		t.Fatal(err)
	}
	x.clock = x.clock.Add(100 * time.Second)
	renewed := x.clock.UnixMilli()
	for _, id := range []string{dispatched, handed} {
		if _, err := x.f.Renew("claude", id, 1); err != nil {
			t.Fatal(err)
		}
	}
	x.clock = x.clock.Add(LeaseSeconds*time.Second + time.Second)
	before := x.head().Seq
	if _, err := x.f.Lapse(dispatched, a.Lease.Epoch, LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	if after := x.head().Seq; after != before+1 {
		t.Fatalf("AC2: the lapse chained %d events", after-before)
	}
	lapses := x.evidence(dispatched, OpLapse)
	if len(lapses) != 1 || lapses[0]["renewed"] != float64(renewed) {
		t.Fatalf("AC2: the lapse events are %v, want one renewed at %d", lapses, renewed)
	}

	before = x.head().Seq
	c, err := x.f.Claim("claude", Claim{Item: handed})
	if err != nil || c.Lease.Epoch != b.Lease.Epoch+1 {
		t.Fatalf("AC2: the hand-over claim: %+v %v", c, err)
	}
	if after := x.head().Seq; after != before+1 {
		t.Fatalf("AC2: the hand-over chained %d events", after-before)
	}
	claims := x.evidence(handed, OpClaim)
	previous, _ := claims[len(claims)-1]["previous"].(map[string]any)
	if previous == nil || previous["epoch"] != float64(b.Lease.Epoch) || previous["renewed"] != float64(renewed) {
		t.Fatalf("AC2: the hand-over records %v, want epoch %d renewed at %d", claims[len(claims)-1], b.Lease.Epoch, renewed)
	}

	f, now := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(100 * time.Second)
	driverRenewed := now.UnixMilli()
	if _, err := f.RenewDriver("m1", DriverClaim{Host: "machine-a", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	head, _ := f.Head()
	if _, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"}); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.Head(); after.Seq != head.Seq+1 {
		t.Fatalf("AC2: the driver hand-over chained %d events", after.Seq-head.Seq)
	}
	driverClaims := driverEvents(t, f, OpDriverClaim)
	prev, _ := driverClaims[len(driverClaims)-1]["previous"].(map[string]any)
	if prev == nil || prev["epoch"] != float64(1) || prev["renewed"] != float64(driverRenewed) {
		t.Fatalf("AC2: the driver hand-over records %v, want epoch 1 renewed at %d", driverClaims[len(driverClaims)-1], driverRenewed)
	}
}

func TestAC4ASessionThatRenews1000TimesGrowsTheLedgerByNoEventAndItsExpiryIsCurrent(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	before := x.head()
	for range 1000 {
		x.clock = x.clock.Add(LeaseSeconds * time.Second / 3)
		if _, err := x.f.Renew("claude", id, a.Lease.Epoch); err != nil {
			t.Fatal(err)
		}
	}
	if after := x.head(); after != before {
		t.Fatalf("AC4: 1,000 renewals moved the head from %d to %d", before.Seq, after.Seq)
	}
	it := x.state().Items[id]
	if want := x.clock.UnixMilli() + LeaseSeconds*1000; it.Lease == nil || it.Lease.Until != want {
		t.Fatalf("AC4: the lease reads %+v, want expiry %d", it.Lease, want)
	}
	if _, err := x.f.CheckLease("claude", id, a.Lease.Epoch); err != nil {
		t.Fatalf("AC4: the renewed lease is not live: %v", err)
	}
}
