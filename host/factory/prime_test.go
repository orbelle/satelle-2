package factory_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAMachineSaysEveryFlagThatEarlierServersKnow(t *testing.T) {
	testutil.Beside(t)
	text, err := json.Marshal(factory.Says())
	hosttest.Must(t, err)
	var said map[string]any
	hosttest.Must(t, json.Unmarshal(text, &said))
	for _, flag := range []string{"acts", "clients", "members", "mail", "letters", "services", "readers", "duties", "slack", "github", "machines", "issues", "keys", "commands", "questions", "attachments", "answer_attachments"} {
		if said[flag] != true {
			t.Errorf("a server of the release before is told %s: %v", flag, said[flag])
		}
	}
	var kinds []string
	for _, kind := range said["kinds"].([]any) {
		kinds = append(kinds, kind.(string))
	}
	slices.Sort(kinds)
	if want := []string{"alert", "answer", "carried", "change", "contributor", "decline", "detach", "github", "hand-in", "heard", "hold", "issue", "key", "letter", "machine", "mail", "member", "message", "move", "new",
		"raise", "reply", "request", "schedule", "setting", "slack", "start", "take", "take-back", "talk", "tell", "unhold", "wording"}; !slices.Equal(kinds, want) {
		t.Errorf("a machine says that it knows %q, and not %q", kinds, want)
	}
}
