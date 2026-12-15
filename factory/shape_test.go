package factory

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const bddStory = `+++
title = "Hold names its next move"
category = "feature"
tags = ["cli", "priority:high"]
+++
## Description
As an operator, I want a held story to show the command that resumes it,
so that I can act on the hold without reading the ledger.

## Acceptance criteria
1. Given a story held at plan, when I run satelle status,
   then the output names the resume command.
2. Given a story that is not held, when I run satelle status, then no resume command is shown.

## Out of scope
Holds of requests.

` + "```text\n## Not a section\n```\n"

var bddShape = kernel.Shape{
	Sections: []kernel.Section{
		{Heading: "Description", Required: true, Matches: `(?is)\bas an? .+\bI want\b.+\bso that\b`},
		{Heading: "Acceptance criteria", Required: true},
		{Heading: "Out of scope"},
	},
	Criteria:        "Acceptance criteria",
	Criterion:       `(?is)^given\b.+\bwhen\b.+\bthen\b`,
	Categories:      []string{"feature", "fix"},
	Tags:            []string{"cli", "ledger", "priority:high"},
	RequireCategory: true,
}

func TestBDDStoryParsesToFieldsTagsAndCriteria(t *testing.T) {
	st, err := ParseStory([]byte(bddStory))
	if err != nil {
		t.Fatal(err)
	}
	if st.Category != "feature" || !slices.Equal(st.Tags, []string{"cli", "priority:high"}) {
		t.Fatalf("labels: %+v", st)
	}
	if _, ok := st.Sections["not-a-section"]; ok || !strings.Contains(st.Sections["out-of-scope"], "## Not a section") {
		t.Fatalf("a heading in a fence became a section: %v", st.Sections)
	}
	fields := st.Fields()
	criteria := Criteria(bddShape, fields)
	if len(criteria) != 2 || criteria[0].ID != "AC1" || criteria[1].ID != "AC2" ||
		criteria[0].Text != "Given a story held at plan, when I run satelle status, then the output names the resume command." {
		t.Fatalf("criteria: %+v", criteria)
	}
	it := &Item{Fields: fields, Tags: st.Tags, Category: st.Category, Criteria: criteria}
	values := it.FieldValues()
	if values["tags"] != "cli\npriority:high" || values["category"] != "feature" || values["AC2"] == "" || !it.HasCriterion("AC2") || it.HasCriterion("AC3") {
		t.Fatalf("values: %v", values)
	}
	if err := kernel.CheckFields(bddShape.Checks(values), values); err != nil {
		t.Fatalf("a well-shaped story failed its shape: %v", err)
	}
	// The digest covers tags and category: relabelling is another story.
	other := st
	other.Tags = []string{"ledger"}
	if other.Digest() == st.Digest() {
		t.Fatal("tags are not part of the story's content")
	}
	if Criteria(kernel.Shape{}, fields) != nil {
		t.Fatal("a kind with no criteria section numbered criteria")
	}
}

func TestShapeFlagsEachFault(t *testing.T) {
	bad := `+++
title = "x"
category = "chore"
tags = ["cli", "surface:tui"]
+++
## Description
I want things.

## Acceptance criteria
1. Given a, when b, then c.
2. It works.
`
	st, err := ParseStory([]byte(bad))
	if err != nil {
		t.Fatal(err)
	}
	it := &Item{Fields: st.Fields(), Tags: st.Tags, Category: st.Category}
	it.Criteria = Criteria(bddShape, it.Fields)
	err = kernel.CheckFields(bddShape.Checks(it.FieldValues()), it.FieldValues())
	for _, want := range []string{`field "description" must match`, `field "category": "chore" is not one of feature, fix`,
		`field "tags": "surface:tui" is not one of`, `field "AC2" must match`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if err != nil && strings.Contains(err.Error(), `"AC1"`) {
		t.Errorf("AC1 is well shaped: %v", err)
	}
	// No criteria at all: AC1 is required.
	empty := &Item{Fields: map[string]string{"title": "x", "description": "As a, I want b, so that c", "acceptance-criteria": "Works."}, Category: "fix"}
	if err := kernel.CheckFields(bddShape.Checks(empty.FieldValues()), empty.FieldValues()); err == nil || !strings.Contains(err.Error(), `field "AC1" is required`) {
		t.Fatalf("a criteria section with no list passed: %v", err)
	}
}
