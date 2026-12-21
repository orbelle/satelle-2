package server_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func returnedOverMCP(t *testing.T, e *env, data, title string) string {
	t.Helper()
	id := e.confirmed(e.writeToken(bob.Subject), createArgs(title, "satelle-2", goodSections()))["id"].(string)
	forge(t, data, id, factory.OpCannot, "code", func(s *factory.State) {
		s.Items[id].Cannot = []factory.Cannot{
			{Station: "code", Host: "nuc", Reason: "no Fly token", Epoch: 1, By: "claude"},
			{Station: "code", Host: "laptop", Reason: "no Fly token", Epoch: 2, By: "claude"},
		}
	})
	return id
}

func TestMCPRetryStoryActsAsSatelleRetryForTheOrchestratorAndAnOperatorAC3(t *testing.T) {
	e, data := cleanupEnv(t)
	byOrc, byOperator := returnedOverMCP(t, e, data, "Retried by the orchestrator"), returnedOverMCP(t, e, data, "Retried by an operator")
	never := e.confirmed(e.writeToken(bob.Subject), createArgs("Never returned", "satelle-2", goodSections()))["id"].(string)
	orc, operator, carolToken := e.writeToken(orca.Subject), e.writeToken(olive.Subject), e.writeToken(carol.Subject)

	before := snapshot(t, data).Sequence
	if v, isError := e.tool(carolToken, "retry_story", scheduleArgs(byOrc, "the token is set")); !isError || !strings.Contains(v["error"].(string), "lacks role orchestrator or operator") {
		t.Errorf("AC3: carol's retry_story was not refused by role: %v", v)
	}
	if v, isError := e.tool(orc, "retry_story", map[string]any{"factory": readFactory, "id": byOrc}); !isError {
		t.Errorf("AC3: a retry_story without why: %v", v)
	}
	v, isError := e.tool(orc, "retry_story", scheduleArgs(never, "the token is set"))
	if msg, _ := v["error"].(string); !isError || !strings.Contains(msg, "no host returned "+never+" with satelle done --cannot at code") {
		t.Errorf("AC2 AC3: retry_story of a story no host returned: %v", v)
	}
	if snapshot(t, data).Sequence != before {
		t.Fatal("AC3: a refused retry_story wrote to the ledger")
	}

	for id, by := range map[string]string{byOrc: "orc", byOperator: "olive"} {
		token := map[string]string{"orc": orc, "olive": operator}[by]
		out := e.ok(token, "retry_story", scheduleArgs(id, "sto_4353e5a5 put the Fly token in the environment"))
		if out["station"] != "code" {
			t.Errorf("AC3 %s: retry_story answers %v", by, out)
		}
		it, ev := snapshot(t, data).Items[id], lastOpOf(t, data, id, factory.OpRetry)
		if len(it.Cannot) != 0 || it.Hold != nil || it.Station != "code" || ev.Actor != by || ev.Station != "code" ||
			!strings.Contains(ev.Evidence, `"why":"sto_4353e5a5 put the Fly token in the environment"`) || !strings.Contains(ev.Evidence, `"host":"laptop"`) {
			t.Errorf("AC1 AC3 %s's retry_story: %+v %+v", by, it, ev)
		}
	}
}
