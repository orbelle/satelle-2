package factory_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestEachProgramIsToldThatTheNextStepGetsOnlyTheReason(t *testing.T) {
	says := []string{"all of the reply that the next step gets", "with the verdict failed it holds each finding in full",
		"with the file and the line where it has one", "does not point to text elsewhere in the reply"}
	for _, c := range []struct {
		name             string
		form             factory.AgentSession
		fields, required string
	}{
		{"a verdict", factory.AgentSession{}, "reason:string verdict:string", "reason verdict"},
		{"an action", factory.AgentSession{Actions: true}, "action:object reason:string verdict:string", "reason"},
		{"a proposal", factory.AgentSession{Actions: true, Proposes: true}, "action:object reason:string verdict:string", "reason"},
		{"answers", factory.AgentSession{Answers: []string{"new", "old"}}, "answer:string because:array reason:string verdict:string", "answer because reason verdict"},
		{"answers and an action", factory.AgentSession{Answers: []string{"nothing"}, Actions: true}, "action:object answer:string reason:string verdict:string", "reason"},
		{"a branch", factory.AgentSession{Branches: true}, "branch:string branch_reason:string reason:string verdict:string", "branch branch_reason reason verdict"},
		{"stories", factory.AgentSession{Raises: &engine.Raises{}}, "joins:array reason:string stories:array verdict:string", "reason verdict"},
		{"criteria", factory.AgentSession{Criteria: []string{"AC1"}}, "criteria:object reason:string verdict:string", "criteria reason verdict"},
		{"tags", factory.AgentSession{Tags: []string{"big"}}, "reason:string tags:array verdict:string", "reason verdict"},
		{"lacks", factory.AgentSession{Lacks: true}, "lacks:string reason:string verdict:string", "reason verdict"},
		{"missed", factory.AgentSession{Misses: true}, "missed:string reason:string verdict:string", "missed reason verdict"},
		{"all that fit together", factory.AgentSession{Actions: true, Proposes: true, Branches: true, Raises: &engine.Raises{}, Criteria: []string{"AC1"}, Tags: []string{"big"}, Lacks: true, Misses: true},
			"action:object branch:string branch_reason:string criteria:object joins:array lacks:string missed:string reason:string stories:array tags:array verdict:string",
			"branch branch_reason criteria missed reason"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for program, use := range factory.Adapters {
				told := c.form.InWords()
				if !use.InWords {
					args := use.Args(c.form)
					var schema struct {
						Properties map[string]struct{ Type, Description string }
						Required   []string
					}
					hosttest.Must(t, json.Unmarshal([]byte(args[slices.Index(args, "--json-schema")+1]), &schema))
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
