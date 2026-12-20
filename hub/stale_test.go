package hub

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func staleHub(t *testing.T) (*driverHub, string) {
	t.Helper()
	x := newDriverHub(t)
	x.f.EventClock = x.f.Clock
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Flow = &kernel.FlowSettings{StaleAfter: "7d"}
	proc.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"owner-decision": {Mode: "decision", Role: factory.OwnerRole, Version: 1}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("e", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: "waits unconfirmed"})
	if err != nil {
		t.Fatal(err)
	}
	x.now.Add(8 * 24 * 3600 * 1000)
	return x, r.ID
}

func TestAC2TheHubRaisesTheStaleRequestOnlyForTheDriverLeaseHolderAtItsEpoch(t *testing.T) {
	x, story := staleHub(t)
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("machine A's claim: %d %v", code, err)
	}
	from := head(t, x.f)
	if code, _, err := x.send("d2", Command{Op: factory.OpStaleBacklog}); code != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC2: a standby driver's raise naming no driver epoch: %d %v", code, err)
	}
	if code, _, err := x.send("a", Command{Op: factory.OpStaleBacklog, DriverEpoch: 1}); code < 400 {
		t.Fatalf("AC2: an agent's raise: %d %v", code, err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC2: a refused raise recorded an event")
	}
	code, rep, err := x.send("d", Command{Op: factory.OpStaleBacklog, DriverEpoch: 1})
	if code != 200 || rep.Result == nil || rep.Result.ID == "" || !rep.Result.Wrote {
		t.Fatalf("AC2: the lease holder's raise: %d %+v %v", code, rep, err)
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	req := s.Items[rep.Result.ID]
	if req == nil || s.OpenStaleRequest() != req.ID || !strings.Contains(strings.Join(req.Andon.ActFor(factory.StaleKeep), " "), story) {
		t.Fatalf("AC2: request %+v", req)
	}
	if code, again, err := x.send("d", Command{Op: factory.OpStaleBacklog, DriverEpoch: 1}); code != 200 || again.Result == nil || again.Result.Wrote || again.Result.ID != req.ID {
		t.Fatalf("AC2: a second raise: %d %+v %v", code, again, err)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 200 {
		t.Fatalf("machine B's claim: %d %v", code, err)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpStaleBacklog, DriverEpoch: 1}); code != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC2: the old primary's raise at epoch 1: %d %v", code, err)
	}
}
