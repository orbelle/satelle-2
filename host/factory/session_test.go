package factory_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestEachProgramCanSayWhatItsMachineLacks(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, c := range []struct{ verdict, want string }{{"cannot", "a pen"}, {"passed", ""}} {
		t.Run(c.verdict, func(t *testing.T) {
			output := `{"verdict":"` + c.verdict + `","reason":"I looked","lacks":" a pen "}`
			quoted, err := json.Marshal(output)
			hosttest.Must(t, err)
			hosttest.StandIns(t, map[string]string{
				"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
				"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
				"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
			})
			for program := range factory.Adapters {
				for _, offered := range []bool{true, false} {
					s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: factory.Question, Lacks: offered}
					r := w.Runner(func(ctx context.Context, _ engine.Action) (engine.Report, error) {
						return w.AskAgent(ctx, factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil), nil
					}).Run(t.Context(), engine.Action{Kind: engine.KindCold, Item: "sto_1", Gate: "g", Revision: engine.Revision{ID: "a"}})
					if string(r.Verdict) != c.verdict || r.Lacks != c.want {
						t.Errorf("%s: %+v", program, r)
					}
					told := strings.Join(factory.Adapters[program].Args(s), " ")
					if program == "grok" {
						told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
					}
					if strings.Contains(told, `"lacks"`) != offered || strings.Contains(told, factory.LacksOf) != offered {
						t.Errorf("%s: offered %t, it is told %s", program, offered, told)
					}
				}
			}
		})
	}
	for _, s := range []factory.AgentSession{{Lacks: true}, {Lacks: true, Actions: true, Criteria: []string{"AC1"}}, {Lacks: true, Answers: []string{"keep"}}} {
		var schema struct {
			Properties map[string]any
			Required   []string
		}
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &schema))
		if schema.Properties["lacks"] == nil || slices.Contains(schema.Required, "lacks") {
			t.Errorf("%+v", schema)
		}
	}
}
