package host

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const leavesSmall = "it leaves workflow small to other machines"

func leavingFor(long string, machines ...string) string {
	text := "max_stories = 9\n"
	for _, name := range machines {
		text += fmt.Sprintf("[machines.%q]\nleaves = { small = %q }\n", name, long)
	}
	return text
}

func TestAMachineLeavesAWorkflowToOthersUntilItsTimeHasPassed(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/plain.toml": strings.Replace(oneStep, "\"small\"", "\"plain\"", 1), machinesFile: leavingFor("1h", "nut", "barn")})
	for id, workflow := range map[string]string{"sto_1": "small", "sto_plain": "plain"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
	}
	all := func(when, id, workflow, want, because string) {
		t.Helper()
		for what, a := range workOf(id, workflow) {
			w.goes(when+": "+what+" of "+workflow, a, want, because)
		}
	}
	full := map[string]offer{"attic": {Items: 9, Full: "the machine has no place"}}
	begins := func(when, want, because string) {
		t.Helper()
		work := workOf("sto_1", "small")
		for _, what := range []string{"a step", "a gate"} {
			w.goes(when+": "+what, work[what], want, because)
		}
	}

	w.joinedBy(map[string]offer{"attic": {Items: 1}, "barn": {Items: 90}})
	all("beside a machine that does not leave it", "sto_1", "small", "host 2", "")
	w.joinedBy(nil)
	all("alone", "sto_1", "small", "", leavesSmall)
	all("alone", "sto_plain", "plain", "host 1", "")
	w.joinedBy(map[string]offer{"barn": {Items: 90}})
	all("beside a machine that leaves it too", "sto_1", "small", "", "m2: "+leavesSmall+" until ")
	w.joinedBy(full)
	begins("beside a full machine", "", "m1: "+leavesSmall+" until ")

	w.put(map[string]string{machinesFile: leavingFor("1ms", "nut")})
	begins("beside a full machine after the time", "host 1", "")
	w.joinedBy(nil)
	all("alone after the time", "sto_1", "small", "host 1", "")

	must(t, w.Book.Create("sto_listed", engine.Created{Title: "listed", Repository: "child", Workflow: "small"}, ann))
	w.put(map[string]string{"workflows/small.toml": strings.Replace(oneStep, "pass", "gates = [\"seen\", \"asked\"]\npass", 1),
		"workflows/rules.toml": "[can_run.roles]\nworker = [\"small\", \"plain\"]\ntester = [{ gate = \"seen\" }, { gate = \"asked\" }]\n" + gatesOfSmall})
	listed := func(long, want, because string) {
		t.Helper()
		w.put(map[string]string{machinesFile: strings.ReplaceAll(leavingFor(long, "nut", "barn"), "leaves =", "can_run = [\"tester\"]\nleaves =")})
		work := workOf("sto_listed", "small")
		for _, what := range []string{"a gate", "a look for an answer"} {
			w.goes("listed in a role, and left for "+long+": "+what, work[what], want, because)
		}
	}
	w.joinedBy(map[string]offer{"barn": {Items: 90}})
	listed("1h", "", "m2: "+leavesSmall)
	w.joinedBy(nil)
	listed("1ms", "host 1", "")
}

func TestAnItemThatWasTakenAfterTheTimeDoesNotWaitForItAgain(t *testing.T) {
	t.Parallel()
	t.Run("a step", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			fl := s.fleet(1, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
			a := fl.hosts[0]
			a.put(map[string]string{machinesFile: leavingFor("1ms", a.fullName())})
			a.raise("sto_1")
			a.until("the machine takes the story after the time", a.started("sto_1"))
			a.put(map[string]string{machinesFile: leavingFor("1h", a.fullName())})
			a.raise("sto_2")
			a.waits("sto_2", leavesSmall+" until ")
			write(t, filepath.Join(fl.stage, "open-sto_1"), "")
			a.until("the story ends without another wait", func() bool { return a.ended("sto_1") })
			if began := a.did("sto_2", engine.OpStarted); len(began) != 0 {
				t.Errorf("the other story did not wait: %+v", began)
			}
		})
	})
	t.Run("a look for an answer", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			w := newSmall(t)
			w.put(map[string]string{machinesFile: leavingFor("1h", "nut"), "workflows/small.toml": strings.Replace(oneStep, "command = \"small\"", "gates = [\"asked\"]", 1),
				"workflows/rules.toml": "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule})
			w.story("sto_1", "child")
			w.recorded("sto_1")
			w.joinedBy(nil)
			ask := w.begin("sto_1", w.me())
			must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
			due, err := w.Book.Due()
			must(t, err)
			if len(due) != 1 || due[0].Kind != engine.KindCheck {
				t.Fatalf("this is due: %+v", due)
			}
			looks := 0
			look := func() {
				spread{w.Factory, w.runner(func(context.Context, engine.Action) (engine.Report, error) {
					looks++
					return engine.Report{Verdict: engine.Cannot}, nil
				})}.Run(t.Context(), due[0])
			}
			look()
			if looks != 0 {
				t.Error("the machine looks before the time has passed")
			}
			w.put(map[string]string{machinesFile: leavingFor("1ms", "nut")})
			time.Sleep(time.Millisecond)
			look()
			if looks != 1 {
				t.Fatalf("after the time the machine looked %d times", looks)
			}
			w.put(map[string]string{machinesFile: leavingFor("1h", "nut")})
			w.goes("the next gate", workOf("sto_1", "small")["a gate"], w.me(), "")
		})
	})
}
