package hub

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC6ALeaseCredentialCannotTagAStory(t *testing.T) {
	scope := Scope{Item: "sto_00000001", Epoch: 1}
	for _, item := range []string{"sto_00000001", "sto_00000002"} {
		err := scope.Permit(Command{Op: factory.OpStoryTag, Item: item, Epoch: 1, Add: []string{factory.PriorityUrgent}})
		if !errors.Is(err, ErrScoped) {
			t.Errorf("AC6: a lease credential tagged %s: %v", item, err)
		}
	}
	if !slices.Contains(Commands, factory.OpStoryTag) || slices.Contains(LeaseOps, factory.OpStoryTag) {
		t.Fatal("AC6: story.tag must be a hub command and never a lease's")
	}
}
