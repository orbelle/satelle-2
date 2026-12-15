package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// A template filled in as its comments say raises a story that passes its
// own shape; left unfilled it is refused for want of a title.
func TestStoryTemplateRoundTrips(t *testing.T) {
	shape := bddShape
	shape.Description = "One behaviour."
	shape.Sections[0].Template = "As a <role>, I want <x>, so that <y>."
	shape.Sections[1].Template = "1. Given <a>, when <b>, then <c>.\n2. Given <a>, when <b>, then <c>."
	out := string(StoryTemplate("story", &shape, strings.Repeat("ab", 20)))
	for _, want := range []string{"applied policy abababababab", "# One behaviour.", "satelle story new FILE",
		"#   Acceptance criteria: required; one numbered item per criterion, addressed AC1", "#   Out of scope: optional",
		"category = \"\"   # one of: feature, fix (required)", "tags = []        # any of: cli, ledger, priority:high", "## Description\nAs a <role>"} {
		if !strings.Contains(out, want) {
			t.Errorf("template lacks %q:\n%s", want, out)
		}
	}
	if _, err := ParseStory([]byte(out)); err == nil || !strings.Contains(err.Error(), "title is required") {
		t.Fatalf("an unfilled template was accepted: %v", err)
	}
	filled := strings.Replace(strings.Replace(out, "title = \"\"", "title = \"Hold names its move\"", 1), "category = \"\"", "category = \"fix\"", 1)
	st, err := ParseStory([]byte(filled))
	if err != nil {
		t.Fatal(err)
	}
	it := &Item{Fields: st.Fields(), Category: st.Category}
	it.Criteria = Criteria(shape, it.Fields)
	if len(it.Criteria) != 2 {
		t.Fatalf("criteria: %+v", it.Criteria)
	}
	if err := kernel.CheckFields(shape.Checks(it.FieldValues()), it.FieldValues()); err != nil {
		t.Fatalf("the filled template fails its own shape: %v", err)
	}
	minimal := string(StoryTemplate("story", nil, ""))
	// With no shape, nothing process-specific is generated: no section, no
	// scenario wording; only the generic front matter.
	if !strings.Contains(minimal, "No applied policy declares a shape") || strings.Contains(minimal, "\n## ") ||
		strings.Contains(strings.ToLower(minimal), "given") || strings.Contains(strings.ToLower(minimal), "intent") {
		t.Fatal(minimal)
	}
	if !strings.HasSuffix(minimal, "title = \"\"\nmember = \"self\"\n+++\n") {
		t.Fatalf("minimal front matter: %q", minimal)
	}
	if other := string(StoryTemplate("goal", &shape, "")); !strings.Contains(other, "raises stories only") {
		t.Fatal(other)
	}
}
