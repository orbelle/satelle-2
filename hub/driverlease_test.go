package hub

import (
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC7DriverClaimWithoutRoleDriverIsRefusedWith403NamingTheRole(t *testing.T) {
	x := newDriverHub(t)
	from := head(t, x.f)
	code, _, err := x.send("a", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}})
	if code != 403 || !strings.Contains(err.Error(), `"agent" lacks role driver`) {
		t.Fatalf("AC7: driver.claim by a principal without role driver: %d %v", code, err)
	}
	if err := (Scope{Item: x.id, Epoch: 1}).Permit(Command{Op: factory.OpDriverClaim}); err == nil {
		t.Fatal("AC7: a lease credential may send driver.claim")
	}
	if head(t, x.f) != from {
		t.Fatal("AC7: a refused driver.claim recorded an event")
	}
}

func TestAC1AC3AC4TheHubHoldsOneDriverLeaseAndRefusesAStaleDriverEpochAsFenced(t *testing.T) {
	x := newDriverHub(t)
	code, rep, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a", Version: "2.0.1", Commit: "abc"}})
	if code != 200 || rep.Result.DriverLease == nil || rep.Result.DriverLease.Epoch != 1 || rep.Result.DriverLease.Version != "2.0.1" {
		t.Fatalf("AC1: the first claim: %d %+v %v", code, rep.Result, err)
	}
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 409 ||
		!strings.Contains(err.Error(), factory.ErrDriverHeld.Error()) {
		t.Fatalf("AC1: a second serve's claim while the lease is held: %d %v", code, err)
	}
	wait := Command{Op: OpDriverWait, Item: x.id, Act: &Act{Station: "code", Cause: "primary act"}, DriverEpoch: 1}
	if code, _, err := x.send("d", wait); code != 200 {
		t.Fatalf("AC1: the primary's act at its epoch: %d %v", code, err)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	code, rep, err = x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}})
	if code != 200 || rep.Result.DriverLease.Epoch != 2 {
		t.Fatalf("AC3: the standby's claim after 300s: %d %v", code, err)
	}
	from := head(t, x.f)
	wait.Act.Cause = "stale act"
	code, _, err = x.send("d", wait)
	if code != 409 || !factory.DriverFenced(err) || !strings.Contains(err.Error(), "machine-b") {
		t.Fatalf("AC4: an act at the old driver epoch: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC4: the old primary's renewal: %d %v", code, err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC4: a fenced act recorded an event")
	}
	wait.DriverEpoch = 2
	if code, _, err := x.send("d2", wait); code != 200 {
		t.Fatalf("AC4: the new primary's act: %d %v", code, err)
	}
}

func TestAC4AnOldPrimarysActAtAStaleItemEpochIsRefusedAsDriverFenced(t *testing.T) {
	x := newDriverHub(t)
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("the first claim: %d %v", code, err)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 200 {
		t.Fatalf("the standby's claim after 300s: %d %v", code, err)
	}
	from := head(t, x.f)
	stale := Command{Op: OpDriverWait, Item: x.id, Epoch: x.item().Epoch + 3, Act: &Act{Station: "code", Cause: "stale act"}, DriverEpoch: 1}
	code, _, err := x.send("d", stale)
	if code != 409 || !factory.DriverFenced(err) || !strings.Contains(err.Error(), "machine-b") {
		t.Fatalf("AC4: an act at the old driver epoch on an item that moved on: %d %v", code, err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC4: a fenced act recorded an event")
	}
}

func TestAC4AHostsDriverReportIsRecordedForStatusAndNeedsRoleDriver(t *testing.T) {
	x := newDriverHub(t)
	limit := func(n int) *int { return &n }
	report := Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-b", MaxParallel: limit(4), Ready: true}}
	if code, _, err := x.send("a", report); code != 403 || !strings.Contains(err.Error(), "lacks role driver") {
		t.Fatalf("AC4: driver.report by a principal without role driver: %d %v", code, err)
	}
	if err := (Scope{Item: x.id, Epoch: 1}).Permit(report); err == nil {
		t.Fatal("AC4: a lease credential may send driver.report")
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 409 ||
		!strings.Contains(err.Error(), "no max_parallel") {
		t.Fatalf("AC4: a report with no max_parallel: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-b", MaxParallel: limit(-1)}}); code != 409 ||
		!strings.Contains(err.Error(), "max_parallel -1") {
		t.Fatalf("AC4: a report with a negative max_parallel: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-b", MaxParallel: limit(0)}}); code != 200 {
		t.Fatalf("AC2: a host's report of max_parallel 0: %d %v", code, err)
	}
	if code, _, err := x.send("d", report); code != 200 {
		t.Fatalf("AC4: the driver's report: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 200 {
		t.Fatalf("AC4: the driver's claim: %d %v", code, err)
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now := x.now.Load()
	if hosts := s.Hosts(now); !reflect.DeepEqual(hosts, []factory.HostLoad{{Host: "machine-b", MaxParallel: 4, Primary: true, Ready: true}}) {
		t.Fatalf("AC4: the hub's hosts %+v", hosts)
	}
	if hosts := s.Hosts(now + factory.HostLive.Milliseconds()); len(hosts) != 0 {
		t.Fatalf("AC2: a host with no report within two minutes is live: %+v", hosts)
	}
}
