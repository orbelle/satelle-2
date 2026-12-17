package hub

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestRiskAC11NoHubCommandRecordsARiskAssessment(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"bob", "agent:claude"} {
		_, err := (Command{Op: factory.OpRiskAssessed, Item: "sto_00000000", Evidence: `{"moment":"raise","level":"normal"}`}).Apply(*f, actor)
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Fatalf("%s recorded a risk assessment through the hub: %v", actor, err)
		}
	}
	after, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Events) != len(before.Events) {
		t.Fatal("a refused command recorded an event")
	}
}
