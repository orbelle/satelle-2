package main

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestStoryShowListsEachCriterionWithItsNewestVerdict(t *testing.T) {
	t.Parallel()
	const plan = "agent = \"planner\"\nskill = \"plan\""
	w := newWorld(t, "workflows/factory.toml", "[depends]", "[criteria]\nmatch = '(?m)^- (AC\\d+):'\n\n[depends]",
		"workflows/factory.toml", `review = "code-review"`, "review = \"code-review\"\ncriteria = true",
		"workflows/factory.toml", `start = "auto"`, `start = "person"`,
		"workflows/delivery.toml", plan, plan+"\ncriteria = true")
	const text = `
- AC1: There is a part.
- AC2: It is tested.
gives-plan "criteria":{"AC1":{"verdict":"met","shown_by":"the plan of it"},"AC2":{"verdict":"met","shown_by":"the plan of its test"}}
gives-approvalreview "criteria":{"AC1":{"verdict":"met","shown_by":"parts/one"},"AC2":{"verdict":"met","shown_by":"tests/one.sh"}}`
	id := w.story("Part one", part("one", "1", "2")+text)
	without := w.story("Part two", part("two", "1", "2"))
	criteria := func(id string) string {
		t.Helper()
		_, after, _ := strings.Cut(w.ok("story", "show", id), "\ncriteria\n")
		list, _, _ := strings.Cut(after, "\ngates")
		return strings.Join(strings.Fields(list), " ")
	}
	if got := criteria(id); got != "AC1 not judged AC2 not judged" {
		t.Errorf("before any verdict it lists %q", got)
	}
	w.serve()
	w.at("approved", id, without)
	w.stop()
	for _, want := range []string{"AC1 met parts/one review 20", "AC2 met tests/one.sh review 20"} {
		if got := criteria(id); !strings.Contains(got, want) {
			t.Errorf("%q does not hold %q", got, want)
		}
	}
	if out := w.ok("story", "show", without); strings.Contains(out, "\ncriteria\n") {
		t.Errorf("a story without criteria lists some: %s", out)
	}
	w.ok("story", "revise", id, w.correction("title = \"Part one\"\nrepository = \"child\"\ntext = '''\n"+part("one", "1", "2")+text+"\n- AC3: It is small.\n'''\n"))
	for _, want := range []string{"AC1 met, for an earlier text parts/one review 20", "AC2 met, for an earlier text tests/one.sh", "AC3 not judged"} {
		if got := criteria(id); !strings.Contains(got, want) {
			t.Errorf("%q does not hold %q", got, want)
		}
	}
	var s shown
	w.json(&s, "story", "show", id)
	if len(s.Criteria) != 3 {
		t.Fatalf("--json lists %+v", s.Criteria)
	}
	if one := s.Criteria[0]; one.Name != "AC1" || one.Verdict != engine.Met || one.Shown != "parts/one" || one.Gate != "review" || one.Step != "approval" || one.At.IsZero() || one.Worded == 0 || !one.Earlier {
		t.Errorf("--json says %+v", one)
	}
	if three := s.Criteria[2]; three.Name != "AC3" || three.Verdict != "" || three.Earlier {
		t.Errorf("--json says %+v", three)
	}
}
