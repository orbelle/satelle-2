package hub

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3ABreakGlassIsRecordedOnTheHubOnlyForTheOwnerPerson(t *testing.T) {
	x := newDriverHub(t)
	args, err := json.Marshal(BreakGlassArgs{Why: "sev-1: the hub is down", For: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, err := x.send("a", Command{Op: factory.OpBreakGlassOpen, Args: args}); code == 200 {
		t.Fatalf("AC3: an agent opened a break-glass on the hub: %v", err)
	}
	code, rep, err := x.send("b", Command{Op: factory.OpBreakGlassOpen, Args: args})
	if code != 200 {
		t.Fatalf("AC3: the owner's break-glass: %d %v", code, err)
	}
	var b factory.BreakGlass
	if rep.Result == nil || json.Unmarshal(rep.Result.Data, &b) != nil || b.Person != "bob" || b.Why != "sev-1: the hub is down" {
		t.Fatalf("AC3: %+v %+v", b, rep)
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := s.BreakGlassAt(time.UnixMilli(x.now.Load())); got == nil || *got != b {
		t.Fatalf("AC3: the hub's ledger holds %+v, want %+v", got, b)
	}
	if code, _, err := x.send("b", Command{Op: factory.OpBreakGlassClose}); code != 200 {
		t.Fatalf("AC4: close: %d %v", code, err)
	}
	s, _ = x.f.Snapshot()
	if got := s.BreakGlassAt(time.UnixMilli(x.now.Load())); got != nil {
		t.Fatalf("AC4: the hub still holds %+v", got)
	}
}
