package hub

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func driverProbe(it *factory.Item, op string, epoch uint64) Command {
	if DriverLeaseOp(op) {
		return Command{Op: op, Epoch: epoch, Driver: &factory.DriverClaim{Host: "machine-b"}}
	}
	return Command{Op: op, Item: it.ID, Epoch: it.Epoch, DriverEpoch: epoch, Act: &Act{Station: "code", Cause: "probe " + op}}
}

func TestAC1HubInfoListsEveryDriverCommandItAccepts(t *testing.T) {
	x := newDriverHub(t)
	anonymous, err := AnonymousClient(x.srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	signedIn, err := NewClient(x.srv.URL, "d")
	if err != nil {
		t.Fatal(err)
	}
	for name, cl := range map[string]*Client{"anonymous": anonymous, "driver": signedIn} {
		rep, err := cl.Info(t.Context())
		if err != nil || rep.Info == nil {
			t.Fatalf("AC1: GET %s as %s: %v", InfoPath, name, err)
		}
		for _, op := range DriverCommands {
			if !slices.Contains(rep.Info.Commands, op) {
				t.Errorf("AC1: GET %s as %s does not list %s: %v", InfoPath, name, op, rep.Info.Commands)
			}
		}
		for _, op := range Commands {
			if !slices.Contains(rep.Info.Commands, op) {
				t.Errorf("AC1: GET %s as %s no longer lists %s", InfoPath, name, op)
			}
		}
		for i, op := range rep.Info.Commands {
			if slices.Contains(rep.Info.Commands[:i], op) {
				t.Errorf("AC1: GET %s lists %s twice", InfoPath, op)
			}
		}
	}
	for _, op := range DriverCommands {
		if !DriverLeaseOp(op) && !(Command{Op: op}).DriverCommand() {
			t.Errorf("AC1: %s is listed as a driver command the hub does not apply as one", op)
		}
	}
	for _, op := range DriverOps {
		if !slices.Contains(DriverCommands, op) {
			t.Errorf("AC1: the hub applies driver command %s but DriverCommands omits it", op)
		}
	}
}

func TestAC2DriverCommandsAreRecordedForTheDriverAtTheCurrentDriverEpochAndRefusedOtherwise(t *testing.T) {
	x := newDriverHub(t)
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("the first driver claim: %d %v", code, err)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	code, rep, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}})
	if code != 200 || rep.Result.DriverLease == nil || rep.Result.DriverLease.Epoch != 2 {
		t.Fatalf("the second driver claim: %d %v", code, err)
	}
	current, stale := rep.Result.DriverLease.Epoch, rep.Result.DriverLease.Epoch-1
	if code, _, err := x.send("d2", Command{Op: factory.OpClaim, Item: x.id, For: "both", Selection: `{"agent":"both"}`}); code != 200 {
		t.Fatalf("a dispatched claim for both: %d %v", code, err)
	}
	it := x.item()
	x.auth.scopes["lease"] = Scope{Item: it.ID, Epoch: it.Epoch}

	for _, op := range DriverOps {
		from := head(t, x.f)
		if code, _, err := x.send("a", driverProbe(it, op, current)); code != 403 || !strings.Contains(err.Error(), "driver") {
			t.Errorf("AC2: %s by a principal without role driver: %d %v", op, code, err)
		}
		if code, _, err := x.send("d2", driverProbe(it, op, stale)); code != 409 || !factory.DriverFenced(err) {
			t.Errorf("AC2: %s at a stale driver epoch: %d %v", op, code, err)
		}
		if code, _, err := x.send("lease", driverProbe(it, op, current)); code != 403 || !strings.Contains(err.Error(), ErrScoped.Error()) {
			t.Errorf("AC2: %s with a lease credential: %d %v", op, code, err)
		}
		if head(t, x.f) != from {
			t.Errorf("AC2: a refused %s recorded an event", op)
		}
	}

	if code, _, err := x.send("d2", driverProbe(it, OpDriverWait, current)); code != 200 {
		t.Fatalf("AC2: driver.wait by the driver at the current driver epoch: %d %v", code, err)
	}
	if w := x.item().CheckWait; w == nil || w.Cause != "probe "+OpDriverWait {
		t.Errorf("AC2: driver.wait by the driver at the current driver epoch was not recorded: %+v", w)
	}
	from := head(t, x.f)
	lapse := driverProbe(it, OpLapse, current)
	lapse.Act.Cause, lapse.Act.Redispatch = factory.LapseEnded, 1
	if code, _, err := x.send("d2", lapse); code != 200 {
		t.Fatalf("AC2: lease.lapse by the driver at the current driver epoch: %d %v", code, err)
	}
	if l := x.item().Lease; l != nil || head(t, x.f) == from {
		t.Errorf("AC2: lease.lapse by the driver at the current driver epoch was not recorded: %+v", l)
	}
	it = x.item()
	if code, _, err := x.send("d2", driverProbe(it, OpDriverHold, current)); code != 200 {
		t.Fatalf("AC2: driver.hold by the driver at the current driver epoch: %d %v", code, err)
	}
	if h := x.item().Hold; h == nil || !strings.Contains(h.Evidence, "probe "+OpDriverHold) {
		t.Errorf("AC2: driver.hold by the driver at the current driver epoch was not recorded: %+v", h)
	}
	for _, op := range DriverOps {
		code, _, err := x.send("d2", driverProbe(it, op, current))
		if err != nil && (code == 403 || strings.Contains(err.Error(), "not allowed at the hub") || factory.DriverFenced(err)) {
			t.Errorf("AC2: %s by the driver at the current driver epoch was refused: %d %v", op, code, err)
		}
	}
	for _, op := range []string{factory.OpDriverRenew, factory.OpDriverRelease} {
		if code, _, err := x.send("d2", driverProbe(it, op, current)); code != 200 {
			t.Errorf("AC2: %s by the holder at the current driver epoch: %d %v", op, code, err)
		}
	}
}
