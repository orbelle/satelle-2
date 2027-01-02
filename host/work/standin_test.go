package work_test

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAFallbackHasItsOwnLevel(t *testing.T) {
	for more, want := range map[string]string{`effort = "low"`: "low", "": "medium"} {
		w := hosttest.NewTrial(t)
		w.Hires(hosttest.AgentText("coder", "claude", "m", "effort = \"max\"\nfallback = \"writer\""), hosttest.AgentText("writer", "agy", "other", more))
		w.ApplyNow()
		w.Story("sto_1", "child")
		a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder"}
		who, err := w.Author(t.Context(), a)
		if err != nil || who.Agent != "coder" || who.Effort != "max" {
			t.Errorf("%+v %v", who, err)
		}
		w.Book.View(func(_ engine.Applied, state engine.State) {
			account := engine.Account{Agent: "coder", Program: "claude", Model: "m"}
			state.Limits[account] = engine.Limit{Account: account, Until: time.Now().Add(time.Hour)}
		})
		who, err = w.Author(t.Context(), a)
		if err != nil || who.Agent != "writer" || who.Model != "other" || who.Effort != want {
			t.Errorf("%q: %+v %v", more, who, err)
		}
	}
}
