package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestSectionFieldAndCriteria(t *testing.T) {
	for heading, want := range map[string]string{"Intent": "intent", "Acceptance criteria": "acceptance-criteria", " Out of scope! ": "out-of-scope", "---": ""} {
		if got := SectionField(heading); got != want {
			t.Errorf("%q: %q, want %q", heading, got, want)
		}
	}
	got := ParseCriteria("Scenarios:\n1. Given a,\n   when b, then c.\n2) Given d when e then f\n- Given g when h then i\n\n* Given j when k then l")
	want := []string{"Given a, when b, then c.", "Given d when e then f", "Given g when h then i", "Given j when k then l"}
	if !slices.Equal(got, want) {
		t.Fatalf("criteria %q", got)
	}
	if got := ParseCriteria("1. Given a\n2.\n3. \n4. broken"); len(got) != 4 || got[1] != "" || got[2] != "" {
		t.Fatalf("blank items: %q", got)
	}
	if CriterionID(12) != "AC12" || !IsCriterionID("AC12") || IsCriterionID("AC0") || IsCriterionID("ac1") {
		t.Fatal("criterion IDs")
	}
}

func TestShapeChecksSkipAbsentOptionals(t *testing.T) {
	k := Shape{
		Sections:   []Section{{Heading: "Description", Required: true}, {Heading: "Out of scope", Matches: "^Not "}},
		Categories: []string{"feature"}, Tags: []string{"cli"},
	}
	fields := map[string]string{"description": "As a ..."}
	if err := CheckFields(k.Checks(fields), fields); err != nil {
		t.Fatalf("absent optional section, tags and category were checked: %v", err)
	}
	fields["out-of-scope"], fields["tags"], fields["category"] = "Everything", "cli\nother", "fix"
	err := CheckFields(k.Checks(fields), fields)
	for _, want := range []string{`"out-of-scope" must match`, `"tags": "other" is not one of cli`, `"category": "fix" is not one of feature`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %s in %v", want, err)
		}
	}
	if err != nil && strings.Contains(err.Error(), `"cli"`) {
		t.Errorf("an allowed tag was refused: %v", err)
	}
}

func TestDiagnoseShapes(t *testing.T) {
	p := Process{Shapes: map[string]Shape{
		"story": {
			Sections: []Section{{Heading: "Body"}, {Heading: "Why", Matches: "("}, {Heading: "why"}, {Heading: "AC1"}},
			Criteria: "Acceptance", Criterion: "(",
			Categories: []string{"a b"}, Tags: []string{"x", "x"},
		},
		"Bad_Kind": {},
	}}
	got := p.diagnoseShapes().Error()
	for _, want := range []string{
		`kind "Bad_Kind" is not a plain lowercase name`, `section "Body" would be field "body", which is reserved`,
		"sections[1].matches", `section "why" is declared twice`, `section "AC1" would be field "ac1"`,
		`criteria names section "Acceptance", which is not declared`, "criterion: invalid regular expression",
		`"a b" is not a plain name`, `"x" is listed twice`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	good := Process{Shapes: map[string]Shape{"story": {Sections: []Section{{Heading: "Acceptance criteria", Required: true}}, Criteria: "acceptance criteria", Criterion: "^Given"}}}
	if ds := good.diagnoseShapes(); len(ds) != 0 {
		t.Fatal(ds)
	}
}

func TestShapeGatesNeedAShapeAndInNeedsValues(t *testing.T) {
	p := Process{}
	p.Gates = map[string]Gate{
		"shape":   {Kind: "check", Builtin: "fields", Shape: true},
		"empty":   {Kind: "check", Builtin: "fields"},
		"misused": {Kind: "check", Command: "test", Shape: true},
		"in":      {Kind: "check", Builtin: "fields", Fields: []Check{{Field: "category", Op: "in", Value: " , "}}},
	}
	flow := Flow{Name: "delivery", Kind: "story", Stations: map[string]Station{"backlog": {Gates: []string{"shape"}}}}
	var all Diagnostics
	for _, name := range names(p.Gates) {
		all = append(all, p.diagnoseGate("gates."+name, p.Gates[name])...)
	}
	all = append(all, p.diagnoseShapeGates(".satelle/workflows/delivery.toml", flow)...)
	got := all.Error()
	for _, want := range []string{"gates.empty.fields: empty fields check", "gates.misused: check fields conflict", "in check lists no values",
		`gate "shape" checks the shape of kind "story", which no .satelle/kinds/story.toml declares`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "gates.shape") {
		t.Errorf("a shape gate was called empty: %s", got)
	}
	p.Shapes = map[string]Shape{"story": {}}
	if ds := p.diagnoseShapeGates("x", flow); len(ds) != 0 {
		t.Fatal(ds)
	}
}
