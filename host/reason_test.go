package host

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEachProgramIsToldThatTheNextStepGetsOnlyTheReason(t *testing.T) {
	says := []string{"all of the reply that the next step gets", "with the verdict failed it holds each finding in full",
		"with the file and the line where it has one", "does not point to text elsewhere in the reply"}
	for _, c := range []struct {
		name             string
		form             session
		fields, required string
	}{
		{"a verdict", session{}, "reason:string verdict:string", "reason verdict"},
		{"an action", session{actions: true}, "action:object reason:string verdict:string", "reason"},
		{"a proposal", session{actions: true, proposes: true}, "action:object reason:string verdict:string", "reason"},
		{"answers", session{answers: []string{"new", "old"}}, "answer:string because:array reason:string verdict:string", "answer because reason verdict"},
		{"answers and an action", session{answers: []string{"nothing"}, actions: true}, "action:object answer:string reason:string verdict:string", "reason"},
		{"a branch", session{branches: true}, "branch:string branch_reason:string reason:string verdict:string", "branch branch_reason reason verdict"},
		{"stories", session{raises: &engine.Raises{}}, "joins:array reason:string stories:array verdict:string", "reason verdict"},
		{"criteria", session{criteria: []string{"AC1"}}, "criteria:object reason:string verdict:string", "criteria reason verdict"},
		{"tags", session{tags: []string{"big"}}, "reason:string tags:array verdict:string", "reason verdict"},
		{"lacks", session{lacks: true}, "lacks:string reason:string verdict:string", "reason verdict"},
		{"missed", session{misses: true}, "missed:string reason:string verdict:string", "missed reason verdict"},
		{"all that fit together", session{actions: true, proposes: true, branches: true, raises: &engine.Raises{}, criteria: []string{"AC1"}, tags: []string{"big"}, lacks: true, misses: true},
			"action:object branch:string branch_reason:string criteria:object joins:array lacks:string missed:string reason:string stories:array tags:array verdict:string",
			"branch branch_reason criteria missed reason"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for program, use := range adapters {
				told := c.form.inWords()
				if !use.inWords {
					args := use.args(c.form)
					var schema struct {
						Properties map[string]struct{ Type, Description string }
						Required   []string
					}
					must(t, json.Unmarshal([]byte(args[slices.Index(args, "--json-schema")+1]), &schema))
					told = schema.Properties["reason"].Description
					var fields []string
					for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
						fields = append(fields, name+":"+schema.Properties[name].Type)
					}
					slices.Sort(schema.Required)
					if got := strings.Join(fields, " "); got != c.fields {
						t.Errorf("%s is asked for the fields %s and not %s", program, got, c.fields)
					}
					if got := strings.Join(schema.Required, " "); got != c.required {
						t.Errorf("%s has to give %s and not %s", program, got, c.required)
					}
				}
				for _, phrase := range says {
					if strings.Count(told, phrase) != 1 {
						t.Errorf("%s is not told once %q:\n%s", program, phrase, told)
					}
				}
			}
		})
	}
}
