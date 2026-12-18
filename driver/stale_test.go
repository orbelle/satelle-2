package driver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AC2ASessionIsOrphanedOnceItsStoryFinishesOrItsLeaseLapses(t *testing.T) {
	const now = int64(1_000_000)
	run := func(state string) *factory.Run { return &factory.Run{Epoch: 2, Session: "sto_a-2", State: state} }
	lease := func(epoch uint64, until int64) *factory.Lease {
		return &factory.Lease{Owner: "agent:claude", Epoch: epoch, Until: until, Dispatched: true}
	}
	interactive := run(factory.RunLive)
	interactive.Interactive = true
	for name, c := range map[string]struct {
		it   factory.Item
		want bool
	}{
		"AC1 done":                  {factory.Item{Done: true, Run: run(factory.RunLive)}, true},
		"AC1 cancelled":             {factory.Item{Cancelled: true, Run: run(factory.RunUnknown)}, true},
		"AC1 done under a lease":    {factory.Item{Done: true, Lease: lease(2, now+1), Run: run(factory.RunLive)}, true},
		"AC2 lapsed":                {factory.Item{Run: run(factory.RunLive)}, true},
		"AC2 expired":               {factory.Item{Lease: lease(2, now), Run: run(factory.RunStarting)}, true},
		"AC2 another epoch's lease": {factory.Item{Lease: lease(3, now+1), Run: run(factory.RunStopping)}, true},
		"live lease":                {factory.Item{Lease: lease(2, now+1), Run: run(factory.RunLive)}, false},
		"recorded ended":            {factory.Item{Done: true, Run: run(factory.RunStopped)}, false},
		"no session":                {factory.Item{Done: true}, false},
		"interactive":               {factory.Item{Done: true, Run: interactive}, false},
	} {
		if got := orphaned(&c.it, now); got != c.want {
			t.Errorf("%s: orphaned %v, want %v", name, got, c.want)
		}
	}
}

func TestAC1AFinishedStorysLauncherSessionWhoseWorktreeIsGoneIsProbedFromTheControlRepository(t *testing.T) {
	control := t.TempDir()
	gone := filepath.Join(t.TempDir(), "removed-worktree")
	d := &Driver{Control: control, Host: "this-host"}
	alive := []string{"sh", "-c", "test -f session-alive"}
	run := func(state string) *factory.Run {
		return &factory.Run{Epoch: 2, Session: "sto_a-2", State: state, Driver: "this-host:1:gonegone", Alive: alive, Dir: gone}
	}
	if got := d.probeOrphan(t.Context(), &factory.Item{Done: true, Run: run(factory.RunLive)}); got != absent {
		t.Errorf("AC1 done, probe exits 1 in the control repository: %v, want absent", got)
	}
	if got := d.probeOrphan(t.Context(), &factory.Item{Cancelled: true, Run: run(factory.RunUnknown)}); got != absent {
		t.Errorf("AC1 cancelled, probe exits 1 in the control repository: %v, want absent", got)
	}
	if got := d.probeOrphan(t.Context(), &factory.Item{Run: run(factory.RunLive)}); got != unknown {
		t.Errorf("an unfinished story's session with its worktree gone: %v, want unknown", got)
	}
	if err := os.WriteFile(filepath.Join(control, "session-alive"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := d.probeOrphan(t.Context(), &factory.Item{Done: true, Run: run(factory.RunLive)}); got != live {
		t.Errorf("AC1 done, probe exits 0 in the control repository: %v, want live", got)
	}
	foreign := run(factory.RunLive)
	foreign.Driver = "another-host:1:gonegone"
	if got := d.probeOrphan(t.Context(), &factory.Item{Done: true, Run: foreign}); got != unknown {
		t.Errorf("another host's session: %v, want unknown", got)
	}
}
