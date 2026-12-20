package judge

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC2ARecordsReworkRoundShowsTheEarlierFindings(t *testing.T) {
	x := suite{p: &policy.Policy{}, state: &factory.State{}, f: &factory.Factory{Dir: t.TempDir()},
		item: &factory.Item{ID: "story", Member: "self", Station: "plan-review", Fields: map[string]string{"title": "t"}}, reset: map[string]time.Time{},
		records: []factory.RecordBody{{Record: factory.Record{Name: "plan"}, Body: []byte("the reworked plan")}}}
	r := review{def: kernel.Gate{Kind: "judge"}, result: factory.CheckResult{Gate: "review", Kind: "judge", Round: 2, Base: "b1"}}
	previous := factory.CheckResult{Gate: "review", Round: 1, Base: "b1",
		Findings: []factory.Finding{{ID: "plan-gap", Location: "plan:1", Text: "EARLIER-PLAN-FINDING"}}}
	input, err := x.inputs(t.Context(), t.TempDir(), &r, previous, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(input, "Earlier findings: ") || !strings.Contains(input, "EARLIER-PLAN-FINDING") || !strings.Contains(input, "the reworked plan") {
		t.Fatalf("AC2: a records rework round hides the earlier findings:\n%s", input)
	}
	input, err = x.inputs(t.Context(), t.TempDir(), &r, factory.CheckResult{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(input, "Earlier findings: ") || !strings.Contains(input, "No earlier review of round 1 is on record") {
		t.Fatalf("AC2: a records rework round with no earlier review on record:\n%s", input)
	}
}
