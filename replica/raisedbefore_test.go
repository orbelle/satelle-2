package replica

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestRaisingNeverQueuesAC6StoriesRaisedBeforeTheRuleKeepTheirConfirmedState(t *testing.T) {
	f := sizedHub(t)
	before, err := f.Snapshot()
	check(t, err)
	old := map[string]bool{}
	for id, it := range before.Items {
		if it.Kind != factory.StoryKind {
			continue
		}
		if it.Unconfirmed != nil || it.AwaitsConfirmation() || it.InboxState() == factory.InboxUnconfirmed {
			t.Fatalf("AC6: %s, raised by the owner before the rule, reads as unconfirmed: %+v", id, it)
		}
		old[id] = it.InInbox()
	}
	if len(old) < 100 {
		t.Fatalf("AC6: the pre-change ledger holds %d stories", len(old))
	}
	check(t, f.AddPrincipal("bob", "scout", kernel.Principal{Roles: []string{factory.IntakeRole}}))
	waiting, err := f.NewStory("scout", factory.StoryFile{Title: "waits for a go-ahead", Body: "## Intent\nraised after the rule"})
	check(t, err)
	owners, err := f.NewStory("bob", factory.StoryFile{Title: "raised by the owner after the rule", Body: "## Intent\nwaits too"})
	check(t, err)
	reopened := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(factory.NewFileStore(f.Dir))}
	after, err := reopened.Snapshot()
	check(t, err)
	for id, inbox := range old {
		it := after.Items[id]
		if it.Unconfirmed != nil || it.InInbox() != inbox {
			t.Fatalf("AC6: %s changed state when the new build wrote to the ledger: %+v", id, it)
		}
	}
	for _, id := range []string{waiting.ID, owners.ID} {
		if !after.Items[id].AwaitsConfirmation() {
			t.Fatalf("AC6: %s raised after the rule does not read back unconfirmed: %+v", id, after.Items[id])
		}
	}
	for _, e := range after.Events {
		if e.Operation == factory.OpStoryConfirm {
			t.Fatalf("AC6: reading the old ledger recorded %+v", e)
		}
	}
}
