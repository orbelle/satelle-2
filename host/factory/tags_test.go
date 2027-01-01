package factory_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestEachProgramCanNameTagsWhereItsStepListsThem(t *testing.T) {
	const secret = "said-in-a-tag-4711"
	factory.Conceal(secret)
	w := hosttest.NewTrial(t)
	const reason, action = `"verdict":"failed","reason":"I looked"`, `"action":{"kind":"do","title":"t","reason":"I looked","steps":["a"]},"reason":"I looked"`
	const tags = `,"tags":[{"tag":"big","reason":"it grew by ` + secret + `"}]`
	given := []engine.Tagging{{Tag: "big", Reason: "it grew by " + factory.Hidden}}
	for _, c := range []struct {
		name, output string
		want         []engine.Tagging
		asks         bool
	}{
		{"beside a verdict", reason + tags, given, false},
		{"beside an action", action + tags, given, true},
		{"a list that cannot be read", reason + `,"tags":"big"`, nil, false},
		{"none", reason, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			output := "{" + c.output + "}"
			quoted, err := json.Marshal(output)
			hosttest.Must(t, err)
			hosttest.StandIns(t, map[string]string{
				"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
				"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
				"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
			})
			for program := range factory.Adapters {
				for _, listed := range [][]string{{"big", "loud"}, nil} {
					s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: factory.Question, Actions: true, Tags: listed}
					r := w.Answers(program, s)
					if !slices.Equal(r.Tags, c.want) || (r.Call != nil) != c.asks || !c.asks && r.Verdict != engine.Failed || !strings.HasPrefix(r.Reason, "I looked") {
						t.Errorf("%s: %+v", program, r)
					}
					if unread := strings.Contains(r.Reason, "the tags of the answer cannot be read"); unread != strings.Contains(c.name, "cannot be read") {
						t.Errorf("%s: the reason is %q", program, r.Reason)
					}
					told := strings.Join(factory.Adapters[program].Args(s), " ")
					if program == "grok" {
						told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
					}
					if strings.Contains(told, factory.TagsOf) != (listed != nil) || strings.Contains(told, `"enum":["big","loud"]`) != (listed != nil) {
						t.Errorf("%s: with the list %v it is told %s", program, listed, told)
					}
				}
			}
		})
	}
	var schema struct {
		Properties map[string]any
		Required   []string
	}
	all := factory.AgentSession{Tags: []string{"big"}, Misses: true, Lacks: true, Actions: true, Raises: &engine.Raises{}, Criteria: []string{"AC1"}}
	hosttest.Must(t, json.Unmarshal([]byte(all.Schema()), &schema))
	if schema.Properties["tags"] == nil || slices.Contains(schema.Required, "tags") {
		t.Errorf("%+v", schema)
	}
}
