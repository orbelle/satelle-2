package hub

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1ADispatchedLeaseRenewedInPlacePastItsChainedExpiryStillAdmitsTheDriversLaunch(t *testing.T) {
	x := newDriverHub(t)
	if code, _, err := x.send("d", Command{Op: "claim", Item: x.id, For: "both", Selection: `{"agent":"both"}`}); code != 200 {
		t.Fatalf("claim for both: %d %v", code, err)
	}
	chained := *x.item().Lease
	before := head(t, x.f)
	x.now.Add(chained.Until - x.now.Load() - 1000)
	renewed, err := x.f.Renew("both", x.id, chained.Epoch)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Lease.Until <= chained.Until || head(t, x.f) != before {
		t.Fatalf("AC1: the renewal moved the expiry from %d to %d and the head from %d to %d", chained.Until, renewed.Lease.Until, before, head(t, x.f))
	}
	x.now.Add(2000)
	run := factory.Run{Session: "s1", Launcher: "child"}
	evidence, _ := json.Marshal(map[string]any{"agent": "both"})
	launch := Command{Op: OpDispatchedLaunch, Dispatched: true, Item: x.id, Epoch: chained.Epoch, Act: &Act{Run: &run, Launch: evidence}}
	if code, _, err := x.send("d", launch); code != 200 {
		t.Fatalf("AC1: the driver's launch on a lease renewed in place to %d, at %d past its chained expiry %d: %d %v", renewed.Lease.Until, x.now.Load(), chained.Until, code, err)
	}
	if r := x.item().Run; r == nil || r.Session != run.Session {
		t.Fatalf("AC1: the launch was not recorded: %+v", r)
	}
}
