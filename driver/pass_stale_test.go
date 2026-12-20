package driver

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var _ StaleBacklogLedger = (*factory.Factory)(nil)

func staleBacklogFactory(t *testing.T, clock *time.Time, staleAfter, ownerMode string) (*factory.Factory, string) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return *clock }
	f.EventClock = f.Clock
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if staleAfter != "" {
		proc.Flow = &kernel.FlowSettings{StaleAfter: staleAfter}
	}
	proc.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"owner": {Mode: ownerMode, Role: factory.OwnerRole, Version: 1}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "waits"})
	if err != nil {
		t.Fatal(err)
	}
	return f, r.ID
}

func TestAC2OnlyTheDriverLeaseHolderSweepRaisesTheStaleRequestAndOnlyOnce(t *testing.T) {
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f, story := staleBacklogFactory(t, &clock, "7d", "decision")
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	if s := sweepTasksOnce(t, d, f, true); s.OpenStaleRequest() != "" {
		t.Fatal("AC2: a story younger than stale_after was raised")
	}
	clock = clock.AddDate(0, 0, 8)
	if s := sweepTasksOnce(t, d, f, false); s.OpenStaleRequest() != "" {
		t.Fatal("AC2: a serve without the driver lease raised the request")
	}
	s := sweepTasksOnce(t, d, f, true)
	req := s.OpenStaleRequest()
	if req == "" {
		t.Fatalf("AC2: the lease holder's sweep raised no request:\n%s", log.String())
	}
	if a := s.Items[req].Andon; a.Mode != "decision" || !strings.Contains(strings.Join(a.ActFor(factory.StaleArchive), " "), story) {
		t.Fatalf("AC2: request %+v", a)
	}
	if !strings.Contains(log.String(), "stale backlog: raised "+req+" to the owner") {
		t.Fatalf("AC2: the driver's log:\n%s", log.String())
	}
	from := s.Sequence
	if s = sweepTasksOnce(t, d, f, true); s.Sequence != from || s.OpenStaleRequest() != req {
		t.Fatalf("AC2: a second sweep raised again: sequence %d to %d, request %s", from, s.Sequence, s.OpenStaleRequest())
	}
}

func TestAC2ASweepWithoutAnOwnerDecisionPolicyRaisesNothingAndLogsTheRefusalOnce(t *testing.T) {
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f, _ := staleBacklogFactory(t, &clock, "7d", factory.FactoryStoppedPerson)
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	clock = clock.AddDate(0, 0, 8)
	for range 3 {
		if s := sweepTasksOnce(t, d, f, true); s.OpenStaleRequest() != "" {
			t.Fatal("AC2: a request was raised under a person-mode policy")
		}
	}
	if n := strings.Count(log.String(), "stale backlog: the request to the owner is not raised yet"); n != 1 {
		t.Fatalf("AC2: the refusal is logged %d times:\n%s", n, log.String())
	}
}

func TestAC3WithoutStaleAfterTheSweepRaisesNothing(t *testing.T) {
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f, _ := staleBacklogFactory(t, &clock, "", "decision")
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	clock = clock.AddDate(1, 0, 0)
	s := sweepTasksOnce(t, d, f, true)
	if s.OpenStaleRequest() != "" || log.Len() != 0 {
		t.Fatalf("AC3: request %q, log:\n%s", s.OpenStaleRequest(), log.String())
	}
}
