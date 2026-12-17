package hub

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AC5PriorityIsAHubAndPageCommandAndNeverALeases(t *testing.T) {
	scope := Scope{Item: "sto_00000001", Epoch: 1}
	for _, c := range []Command{
		{Op: factory.OpPrioritySet, Tag: "sprint:1", Level: "urgent", Epoch: 1},
		{Op: factory.OpPriorityClear, Tag: "sprint:1", Epoch: 1},
		{Op: factory.OpPrioritySet, Item: "sto_00000001", Tag: "sprint:1", Level: "urgent", Epoch: 1},
	} {
		if err := scope.Permit(c); !errors.Is(err, ErrScoped) {
			t.Errorf("AC1: a lease credential ran %s: %v", c.Op, err)
		}
	}
	for _, op := range []string{factory.OpPrioritySet, factory.OpPriorityClear} {
		if !slices.Contains(Commands, op) || slices.Contains(LeaseOps, op) || slices.Contains(DriverCommands, op) {
			t.Errorf("AC1: %s must be a hub command and never a lease's or a driver's", op)
		}
	}
	for _, op := range []string{factory.OpPrioritySet, factory.OpPriorityClear, factory.OpStoryTag} {
		if !slices.Contains(LocalOps, op) {
			t.Errorf("AC5: %s is not a command the hub's MCP entry applies", op)
		}
	}
}
