package gate

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// The fields builtin with shape = true checks the item kind's shape, and a
// finding about a criterion cites it.
func TestFieldsGateChecksTheKindShape(t *testing.T) {
	shape := kernel.Shape{
		Sections:  []kernel.Section{{Heading: "Description", Required: true}, {Heading: "Acceptance criteria", Required: true}},
		Criteria:  "Acceptance criteria",
		Criterion: `(?is)^given\b.+\bwhen\b.+\bthen\b`,
		Tags:      []string{"cli"},
	}
	it := &factory.Item{Fields: map[string]string{"description": "As a ...", "acceptance-criteria": "1. Given a when b then c\n2. It works"},
		Tags: []string{"cli"}}
	it.Criteria = factory.Criteria(shape, it.Fields)
	c := check{name: "story-shape", definition: kernel.Gate{Kind: "check", Builtin: "fields", Shape: true}, shape: &shape}
	r := factory.CheckResult{Gate: "story-shape", Result: "pass"}
	out := c.execute(t.Context(), "", it, &r)
	if r.Result != "reject" || len(r.Findings) != 1 || !slices.Equal(r.Findings[0].Criteria, []string{"AC2"}) || !strings.Contains(string(out), `field "AC2" must match`) {
		t.Fatalf("%+v %s", r, out)
	}
	it.Criteria[1].Text = "Given x when y then z"
	r = factory.CheckResult{Gate: "story-shape", Result: "pass"}
	if c.execute(t.Context(), "", it, &r); r.Result != "pass" {
		t.Fatalf("a well-shaped item: %+v", r)
	}
	// A blank criterion does not stop the checks: every address is checked.
	it.Fields["acceptance-criteria"] = "1. Given a when b then c\n2. \n3. broken"
	it.Criteria = factory.Criteria(shape, it.Fields)
	r = factory.CheckResult{Gate: "story-shape", Result: "pass"}
	out = c.execute(t.Context(), "", it, &r)
	if len(it.Criteria) != 3 || r.Result != "reject" || !slices.Equal(r.Findings[0].Criteria, []string{"AC2", "AC3"}) ||
		!strings.Contains(string(out), `field "AC2" is required`) || !strings.Contains(string(out), `field "AC3" must match`) {
		t.Fatalf("blank criterion: %+v %s", r, out)
	}
	// The gate digest binds the shape: a changed shape is a changed gate.
	before := c.digest()
	shape.Tags = append(shape.Tags, "ledger")
	if c.digest() == before {
		t.Fatal("shape change kept the gate digest")
	}
}

func TestCheckFindingsCiteCriteria(t *testing.T) {
	r := factory.CheckResult{Gate: "unit"}
	classifyExit(&r, 1, "SATELLE-FINDING TestHold AC2,AC3 resume command missing\nSATELLE-FINDING TestX ACME broke\nSATELLE-FINDING TestY AC1\n")
	if len(r.Findings) != 3 || !slices.Equal(r.Findings[0].Criteria, []string{"AC2", "AC3"}) || r.Findings[0].Text != "resume command missing" ||
		r.Findings[1].Criteria != nil || r.Findings[1].Text != "ACME broke" || r.Findings[2].Criteria != nil || r.Findings[2].Text != "AC1" {
		t.Fatalf("%+v", r.Findings)
	}
	// Only criteria the item has are kept.
	citedOnly(&r, &factory.Item{Criteria: []factory.Criterion{{ID: "AC1"}, {ID: "AC2"}}})
	if !slices.Equal(r.Findings[0].Criteria, []string{"AC2"}) {
		t.Fatalf("%+v", r.Findings)
	}
}
