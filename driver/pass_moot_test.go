package driver

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var _ MootLedger = (*factory.Factory)(nil)

func stoppedFactory(t *testing.T) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: factory.StoryKind, Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	proc.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"owner-action": {Mode: factory.FactoryStoppedPerson, Role: factory.OwnerRole, Version: 1}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAC3ThePrimaryClosesAFactoryStoppedRequestOnceHubCommandsSucceedAgain(t *testing.T) {
	f := stoppedFactory(t)
	since := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	id, _, err := f.RaiseFactoryStopped(factory.StoppedSpell{Since: rfc3339(since), Reason: "no hub command has succeeded"})
	if err != nil || id == "" {
		t.Fatalf("raise: %q %v", id, err)
	}
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}

	if s := sweepTasksOnce(t, d, f, false); s.Items[id].Done {
		t.Fatal("AC3: a serve without the driver lease closed the request")
	}
	d.alarm.spell = &spell{since: since, last: since}
	if s := sweepTasksOnce(t, d, f, true); s.Items[id].Done {
		t.Fatal("AC3: the primary closed the request of a stop still current")
	}
	d.alarm.spell = nil
	s := sweepTasksOnce(t, d, f, true)
	it := s.Items[id]
	if !it.Done || it.Andon.Status != factory.RequestClosed {
		t.Fatalf("AC3: the primary's sweep left the request open: %+v", it.Andon)
	}
	var closed factory.Event
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpRequestClosed {
			closed = e
		}
	}
	if closed.Actor != "satelle" || !strings.Contains(closed.Evidence, "the factory moves again") || !strings.Contains(log.String(), id) {
		t.Fatalf("AC3: the close names no why: %+v; log %s", closed, log.String())
	}
	before := s.Sequence
	if s = sweepTasksOnce(t, d, f, true); s.Sequence != before {
		t.Fatal("AC3: a sweep with nothing moot wrote to the ledger")
	}
}
