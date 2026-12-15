package delivery

import (
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestExampleDoesNotShareFactoryOverrides(t *testing.T) {
	a := Example()
	a.Stations[a.Start].Checks[0].Field = "custom"
	delete(a.Stations, "approve")
	b := Example()
	if err := kernel.Validate("workflow.json", b); err != nil {
		t.Fatal(err)
	}
	if err := kernel.CheckFields(b.Stations[b.Start].Checks, map[string]string{"intent": "deliver"}); err != nil {
		t.Fatal(err)
	}
}
