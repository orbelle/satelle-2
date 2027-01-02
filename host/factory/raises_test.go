package factory_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestEachProgramCanGiveStoriesWhereTheStepAllowsIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	const sound = `"stories":[{"title":"one","text":"a text","category":"bug","tags":["small"],"repository":"child","source":"slack","source_name":"ann"},{"title":"two"}],"joins":["sto_9"]`
	may := &engine.Raises{Workflows: []string{"delivery"}, Most: 3}
	for _, program := range []string{"claude", "grok", "agy"} {
		for name, c := range map[string]struct {
			gives   string
			raises  *engine.Raises
			verdict engine.Verdict
			reason  string
			stories int
		}{
			"with both":           {sound, may, engine.Passed, "s is done", 2},
			"with none":           {`"stories":null,"joins":[]`, may, engine.Passed, "s is done", 0},
			"with an unknown key": {`"stories":[{"title":"one","colour":"red"}]`, may, engine.Failed, `stories of the answer cannot be read: json: unknown field "colour"`, 0},
			"with no list":        {`"joins":"sto_9"`, may, engine.Failed, "joins of the answer cannot be read", 0},
			"where it may not":    {sound, nil, engine.Passed, "s is done", 0},
		} {
			t.Run(program+" "+name, func(t *testing.T) {
				testutil.Beside(t)
				s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Actions: true, Raises: c.raises, Prompt: "gives-s " + c.gives + "\n- item: x\n- step: s\n"}
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) || (r.Stories != nil) != (c.stories != 0) {
					t.Fatalf("%+v", r)
				}
				if r.Stories != nil {
					one, two := r.Stories.New[0], r.Stories.New[1]
					if len(r.Stories.New) != c.stories || one.Title != "one" || one.Text != "a text" || one.Category != "bug" || !slices.Equal(one.Tags, []string{"small"}) || one.Repository != "child" ||
						one.Origin != (engine.Origin{Source: "slack", Name: "ann"}) || two.Title != "two" || one.ID == two.ID || !strings.HasPrefix(one.ID, "sto_") || !slices.Equal(r.Stories.Open, []string{"sto_9"}) {
						t.Errorf("%+v", r.Stories)
					}
				}
				told := strings.Join(factory.Adapters[program].Args(s), " ")
				if program == "grok" {
					told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
				}
				for _, schema := range []string{factory.StoriesSchema, factory.JoinsSchema} {
					if strings.Contains(told, schema) != (c.raises != nil) {
						t.Errorf("with %+v it is told %s", c.raises, told)
					}
				}
			})
		}
	}
}
