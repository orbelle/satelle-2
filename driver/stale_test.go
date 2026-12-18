package driver

import (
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
