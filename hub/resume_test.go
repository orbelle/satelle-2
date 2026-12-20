package hub

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func resumingHub(t *testing.T, grace string) *driverHub {
	t.Helper()
	x := newDriverHub(t)
	x.srv.Close()
	x.srv = httptest.NewServer(Server{Factory: x.f, Auth: x.auth, Wall: x.f.Clock})
	t.Cleanup(x.srv.Close)
	if grace != "" {
		proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
		proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
		proc.Driver.ReclaimGrace = grace
		if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
			return proc, strings.Repeat("c", 40), nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("machine A's driver claim: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpClaim, Item: x.id, For: "both", Selection: `{"agent":"both"}`}); code != 200 {
		t.Fatalf("the claim of %s: %d %v", x.id, code, err)
	}
	return x
}

func (x *driverHub) driverLease() factory.DriverLease {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return *s.DriverLease
}

func (x *driverHub) lapse(bearer string, epoch uint64) (int, error) {
	x.t.Helper()
	it := x.item()
	code, _, err := x.send(bearer, Command{Op: OpLapse, Item: it.ID, Epoch: it.Epoch, DriverEpoch: epoch,
		Act: &Act{Station: "code", Cause: factory.LapseExpired, Redispatch: 1}})
	return code, err
}

func TestAC3AHubThatServedNoRequestForAPeriodMovesEveryLeaseAndTheDriverLeaseByThatPeriodBeforeAnyLapse(t *testing.T) {
	x := resumingHub(t, "")
	item, driver := x.item().Lease.Until, x.driverLease().Until
	quiet := 20 * time.Minute
	x.now.Add(quiet.Milliseconds())

	code, err := x.lapse("d", 1)
	if code != 409 || !strings.Contains(err.Error(), "is live until") {
		t.Fatalf("AC3: the lapse at the first request after %s quiet: %d %v", quiet, code, err)
	}
	if l := x.item().Lease; l == nil || l.Epoch != 1 || l.Until != item+quiet.Milliseconds() {
		t.Fatalf("AC3: the item's lease after %s quiet: %+v, want epoch 1 until %d", quiet, l, item+quiet.Milliseconds())
	}
	if l := x.driverLease(); l.Epoch != 1 || l.Until != driver+quiet.Milliseconds() {
		t.Fatalf("AC3: the driver lease after %s quiet: %+v, want epoch 1 until %d", quiet, l, driver+quiet.Milliseconds())
	}
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 409 || !factory.DriverHeld(err) {
		t.Fatalf("AC3: another host's driver claim after the quiet: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpRenew, Item: x.id, Epoch: 1}); code != 200 {
		t.Fatalf("AC2: the holder's renewal after the quiet: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a", Epoch: 1}}); code != 200 {
		t.Fatalf("AC6: the driver lease holder's renewal after the quiet: %d %v", code, err)
	}
	if l := x.driverLease(); l.Epoch != 1 || l.Host != "machine-a" {
		t.Fatalf("AC6: the driver lease after the quiet: %+v", l)
	}
}

func TestAC3AQuietPeriodMovesNoLeaseThatHadExpiredBeforeIt(t *testing.T) {
	x := resumingHub(t, "")
	until := x.item().Lease.Until
	for range 7 {
		x.now.Add(time.Minute.Milliseconds())
		if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a", Epoch: 1}}); code != 200 {
			t.Fatalf("the driver lease renewal: %d %v", code, err)
		}
	}
	x.now.Add(time.Hour.Milliseconds())
	if code, err := x.lapse("d", 1); code != 200 {
		t.Fatalf("AC3: the lapse of a lease that expired at %d, before the quiet: %d %v", until, code, err)
	}
	if l := x.item().Lease; l != nil {
		t.Fatalf("AC3: a lease that expired before the quiet was moved: %+v", l)
	}
}

func TestAC4AHostSilentForTheReclaimGraceWhileTheHubServedOtherHostsLapsesAndAnotherHostClaimsTheNextEpoch(t *testing.T) {
	x := resumingHub(t, "10m")
	renewed := x.item().Lease.Until
	if grace := time.Duration(renewed-x.now.Load()) * time.Millisecond; grace != 10*time.Minute {
		t.Fatalf("AC4: the claim holds the lease for %s, want the policy's reclaim grace 10m", grace)
	}
	for minute := 1; minute <= 9; minute++ {
		x.now.Add(time.Minute.Milliseconds())
		if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a", Epoch: 1}}); code != 200 {
			t.Fatalf("the driver lease renewal at minute %d: %d %v", minute, code, err)
		}
		if minute == 6 {
			if code, err := x.lapse("d", 1); code != 409 {
				t.Fatalf("AC4: a lapse after 6m of silence, inside the 10m reclaim grace: %d %v", code, err)
			}
		}
	}
	x.now.Add(time.Minute.Milliseconds() + 1)
	if code, err := x.lapse("d", 1); code != 200 {
		t.Fatalf("AC4: the sweep's lapse after the host was silent for the reclaim grace: %d %v", code, err)
	}
	if l := x.item().Lease; l != nil {
		t.Fatalf("AC4: the lease did not lapse: %+v", l)
	}
	if code, _, err := x.send("d2", Command{Op: factory.OpClaim, Item: x.id, For: "both", Selection: `{"agent":"both"}`, Origin: factory.Origin{Host: "machine-b"}}); code != 200 {
		t.Fatalf("AC4: another host's claim after the lapse: %d %v", code, err)
	}
	if l := x.item().Lease; l == nil || l.Epoch != 2 {
		t.Fatalf("AC4: the next claim's lease: %+v, want epoch 2", l)
	}
}

func TestAC4AHubInstanceThatServedNoRequestWhileAnotherServedTheHostsMovesNoLease(t *testing.T) {
	x := resumingHub(t, "")
	other, err := factory.Open(x.f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	other.Clock = x.f.Clock
	a, b := x.srv, httptest.NewServer(Server{Factory: other, Auth: x.auth, Wall: other.Clock})
	t.Cleanup(b.Close)
	x.srv = b
	if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a", Epoch: 1}}); code != 200 {
		t.Fatalf("the driver lease renewal at instance B: %d %v", code, err)
	}
	x.srv = a
	for range 10 {
		x.now.Add(time.Minute.Milliseconds())
		if code, _, err := x.send("d", Command{Op: factory.OpDriverRenew, Epoch: 1, Driver: &factory.DriverClaim{Host: "machine-a", Epoch: 1}}); code != 200 {
			t.Fatalf("the driver lease renewal at instance A: %d %v", code, err)
		}
	}
	x.srv = b
	if code, err := x.lapse("d", 1); code != 200 {
		t.Fatalf("AC4: instance B's lapse of a lease silent for 10m while instance A served the hosts: %d %v", code, err)
	}
	if l := x.item().Lease; l != nil {
		t.Fatalf("AC4: instance B moved a silent host's lease: %+v", l)
	}
}
