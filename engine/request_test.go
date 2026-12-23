package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEveryScriptOfARoutesGateIsToldOfTheMoveAndNoneOfAStepsGate(t *testing.T) {
	t.Setenv("SATELLE_MOVE_BY", "somebody")
	t.Setenv("SATELLE_MOVE_TO", "somewhere")
	t.Setenv("SATELLE_MOVE_REASON", "something")
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", `to = "@prior"`, "to = \"@prior\"\ngates = [\"legal\", \"story-shape\"]")))
	scripts := t.TempDir()
	for _, name := range []string{"story-shape", "legal-ask", "legal-answer"} {
		text := "#!/bin/sh\necho \"${SATELLE_MOVE_BY-unset} ${SATELLE_MOVE_TO-unset} ${SATELLE_MOVE_REASON-unset}\" > \"$WORLD/state/$SATELLE_STEP-" + name + "\"\n"
		w.must(os.WriteFile(filepath.Join(scripts, name), []byte(text), 0o755))
	}
	commands := w.loop.Runners[KindCommand].(Commands)
	commands.Scripts = func(string) string { return scripts }
	for _, kind := range []Kind{KindCommand, KindAsk, KindCheck} {
		w.loop.Runners[kind] = commands
	}
	w.reports["plan"] = []Report{{Verdict: Cannot, Reason: "no plan"}}
	w.create("sto_1", Created{})
	w.until("sto_1", "blocked")
	if got := w.state("backlog-story-shape"); got != "unset unset unset\n" {
		t.Errorf("the gate of a step was told %q", got)
	}
	w.must(w.book.Move("sto_1", Prior, "", "it can go on", owner))
	w.settle()
	for _, name := range []string{"story-shape", "legal-ask", "legal-answer"} {
		if got := w.state("blocked-" + name); got != "ann plan it can go on\n" {
			t.Errorf("%s was told %q", name, got)
		}
	}
}

func TestTheCheckOfAGateThatAStepAskedIsNotToldOfALaterMove(t *testing.T) {
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", `gates = ["story-shape"]`, `gates = ["legal"]`,
		"delivery.toml", `gates = ["cancel-review"]`, `gates = ["legal"]`)))
	w.create("sto_1", Created{})
	w.settle()
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	if due := w.due(KindCheck, "sto_1"); len(due) != 1 || due[0].Request != nil {
		t.Fatalf("%+v", due)
	}
	w.answer("sto_1", "yes")
	w.until("sto_1", "cancelled")
}

func TestTheStartOfAReviewRecordsTheListOfItsGate(t *testing.T) {
	for _, c := range []struct {
		key, recorded string
		list          []string
		reasons       bool
	}{
		{"evidence = [\"steps.plan\"]\n", `["steps.plan"]`, []string{"steps.plan"}, false},
		{"evidence = []\n", "[]", []string{}, false},
		{"", "", nil, true},
	} {
		w := newWorld(t, loaded(t, edited(t, "factory.toml", "[gates.plan-review]\n", "[gates.plan-review]\n"+c.key)))
		w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: "too thin"}}
		w.create("sto_1", Created{})
		w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Gate != "plan-review" || len(w.moves("sto_1")) < 2, false })
		w.settle()
		due := w.due(KindCold, "sto_1")
		if len(due) != 1 || due[0].Gate != "plan-review" {
			t.Fatalf("%q: %+v\n%s", c.key, due, w.history("sto_1"))
		}
		w.must(w.book.Do(due[0], satelle, "host-1"))
		events, _ := w.store.Read(0)
		started := events[len(events)-1]
		var said map[string]json.RawMessage
		w.must(json.Unmarshal([]byte(started.Evidence), &said))
		if _, reasons := said["Evidence"]; started.Operation != OpStarted || string(said["Sees"]) != c.recorded || reasons != c.reasons {
			t.Errorf("%q: %s %s", c.key, started.Operation, started.Evidence)
		}
		w.open("host-1")
		begun := w.book.Begun(func(a Action) bool { return a.Gate == "plan-review" })
		if len(begun) != 1 || !reflect.DeepEqual(begun[0].Sees, c.list) {
			t.Errorf("%q: after a restart %+v is under way", c.key, begun)
		}
	}
}
