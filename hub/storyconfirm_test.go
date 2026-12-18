package hub

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestStoryConfirmAC3ALeaseCredentialCannotConfirmAStory(t *testing.T) {
	scope := Scope{Item: "sto_00000001", Epoch: 1}
	for _, item := range []string{"sto_00000001", "sto_00000002"} {
		if err := scope.Permit(Command{Op: factory.OpStoryConfirm, Item: item, Epoch: 1}); !errors.Is(err, ErrScoped) {
			t.Errorf("AC3: a lease credential confirmed %s: %v", item, err)
		}
	}
	if !slices.Contains(Commands, factory.OpStoryConfirm) || slices.Contains(LeaseOps, factory.OpStoryConfirm) {
		t.Fatal("AC3: story.confirm must be a hub command and never a lease's")
	}
	if !slices.Contains(LocalOps, factory.OpStoryConfirm) || !placesStory(factory.OpStoryConfirm) {
		t.Fatal("AC5: story.confirm must be a command a page applies, and run the intake that follows placement")
	}
}
