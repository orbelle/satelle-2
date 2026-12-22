package engine

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC7ThePageNamesEveryKeyOfAWorkflowFile(t *testing.T) {
	keys := testutil.Keys(file{})
	for _, known := range []string{"name", "steps.NAME.hold.rounds", "steps.NAME.gates", "route.when.repository", "gates.NAME.every", "workflows.rule.repository", "queues.NAME.at_once", "groups.over", "groups.at_once", "waiting.window"} {
		if !slices.Contains(keys, known) {
			t.Errorf("%s is not among the keys that were found: %v", known, keys)
		}
	}
	page := testutil.SubstratePage(t)
	if missing := testutil.Undocumented(page, keys); len(missing) != 0 {
		t.Errorf("the page does not name %v", missing)
	}
	if got := testutil.Undocumented(page, []string{"gates.NAME.colour"}); len(got) != 1 {
		t.Error("a key that the page does not name is not reported")
	}
}
