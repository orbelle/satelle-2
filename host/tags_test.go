package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEachProgramCanNameTagsWhereItsStepListsThem(t *testing.T) {
	virtually(t, func(t *testing.T) {
		const secret = "said-in-a-tag-4711"
		conceal(secret)
		w := newTrial(t)
		const reason, action = `"verdict":"failed","reason":"I looked"`, `"action":{"kind":"do","title":"t","reason":"I looked","steps":["a"]},"reason":"I looked"`
		const tags = `,"tags":[{"tag":"big","reason":"it grew by ` + secret + `"}]`
		given := []engine.Tagging{{Tag: "big", Reason: "it grew by " + hidden}}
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
			asPart(t, c.name, func(t *testing.T) {
				output := "{" + c.output + "}"
				quoted, err := json.Marshal(output)
				must(t, err)
				standIns(t, map[string]string{
					"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
					"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
					"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
				})
				for program := range adapters {
					for _, listed := range [][]string{{"big", "loud"}, nil} {
						s := session{id: newUUID(), dir: t.TempDir(), prompt: question, actions: true, tags: listed}
						r := w.answers(program, s)
						if !slices.Equal(r.Tags, c.want) || (r.Call != nil) != c.asks || !c.asks && r.Verdict != engine.Failed || !strings.HasPrefix(r.Reason, "I looked") {
							t.Errorf("%s: %+v", program, r)
						}
						if unread := strings.Contains(r.Reason, "the tags of the answer cannot be read"); unread != strings.Contains(c.name, "cannot be read") {
							t.Errorf("%s: the reason is %q", program, r.Reason)
						}
						told := strings.Join(adapters[program].args(s), " ")
						if program == "grok" {
							told = read(t, w.sessionDir(s.id), "prompt.md")
						}
						if strings.Contains(told, tagsOf) != (listed != nil) || strings.Contains(told, `"enum":["big","loud"]`) != (listed != nil) {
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
		all := session{tags: []string{"big"}, misses: true, lacks: true, actions: true, raises: &engine.Raises{}, criteria: []string{"AC1"}}
		must(t, json.Unmarshal([]byte(all.schema()), &schema))
		if schema.Properties["tags"] == nil || slices.Contains(schema.Required, "tags") {
			t.Errorf("%+v", schema)
		}
	})
}
