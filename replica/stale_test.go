package replica

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func staleDrivenLedger(t *testing.T) (*drivenLedger, string) {
	t.Helper()
	x := newDrivenLedger(t)
	x.f.EventClock = x.f.Clock
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Flow = &kernel.FlowSettings{StaleAfter: "7d"}
	proc.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"owner-decision": {Mode: "decision", Role: factory.OwnerRole, Version: 1}}
	_, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("e", 40), nil
	})
	check(t, err)
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: "waits unconfirmed"})
	check(t, err)
	x.now.Add(8 * 24 * 3600 * 1000)
	return x, r.ID
}

func TestAC2AJoinedDriverLeaseHolderRaisesTheStaleRequestAtTheHubOnce(t *testing.T) {
	x, story := staleDrivenLedger(t)
	url := x.serve(t)
	primary, standby := join(t, x.f, url, "driver"), join(t, x.f, url, "driver2")
	check(t, primary.Sync(t.Context(), false))
	lease, err := primary.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	from := head(t, x.f)
	if _, _, err := standby.RaiseStaleBacklog("satelle"); status(err) != 409 || !factory.DriverFenced(err) {
		t.Fatalf("AC2: a standby driver's raise without a driver epoch: %d %v", status(err), err)
	}
	if head(t, x.f) != from {
		t.Fatal("AC2: a refused raise recorded an event")
	}
	id, wrote, err := primary.AtDriverEpoch(lease.Epoch).RaiseStaleBacklog("satelle")
	if err != nil || !wrote || id == "" {
		t.Fatalf("AC2: the joined lease holder's raise: %q %v %v", id, wrote, err)
	}
	again, wrote, err := primary.AtDriverEpoch(lease.Epoch).RaiseStaleBacklog("satelle")
	if err != nil || wrote || again != id {
		t.Fatalf("AC2: a second raise: %q %v %v", again, wrote, err)
	}
	s, err := x.f.Snapshot()
	check(t, err)
	if req := s.Items[id]; req == nil || s.OpenStaleRequest() != id || !strings.Contains(strings.Join(req.Andon.ActFor(factory.StaleArchive), " "), story) {
		t.Fatalf("AC2: request at the hub %+v", req)
	}
}
