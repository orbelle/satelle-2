package share_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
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
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/plain.toml": strings.Replace(hosttest.OneStep, "\"small\"", "\"plain\"", 1), factory.MachinesFile: leavingFor("1h", "nut", "barn")})
	for id, workflow := range map[string]string{"sto_1": "small", "sto_plain": "plain"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, hosttest.Ann))
	}
	all := func(when, id, workflow, want, because string) {
		t.Helper()
		for what, a := range hosttest.WorkOf(id, workflow) {
			w.GoesAs(when+": "+what+" of "+workflow, a, want, because)
		}
	}
	full := map[string]factory.Offer{"attic": {Items: 9, Full: "the machine has no place"}}
	begins := func(when, want, because string) {
		t.Helper()
		work := hosttest.WorkOf("sto_1", "small")
		for _, what := range []string{"a step", "a gate"} {
			w.GoesAs(when+": "+what, work[what], want, because)
		}
	}

	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 1}, "barn": {Items: 90}})
	all("beside a machine that does not leave it", "sto_1", "small", "host 2", "")
	w.JoinedBy(nil)
	all("alone", "sto_1", "small", "", leavesSmall)
	all("alone", "sto_plain", "plain", "host 1", "")
	w.JoinedBy(map[string]factory.Offer{"barn": {Items: 90}})
	all("beside a machine that leaves it too", "sto_1", "small", "", "m2: "+leavesSmall+" until ")
	w.JoinedBy(full)
	begins("beside a full machine", "", "m1: "+leavesSmall+" until ")

	w.Put(map[string]string{factory.MachinesFile: leavingFor("1ms", "nut")})
	begins("beside a full machine after the time", "host 1", "")
	w.JoinedBy(nil)
	all("alone after the time", "sto_1", "small", "host 1", "")

	hosttest.Must(t, w.Book.Create("sto_listed", engine.Created{Title: "listed", Repository: "child", Workflow: "small"}, hosttest.Ann))
	w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.OneStep, "pass", "gates = [\"seen\", \"asked\"]\npass", 1),
		"workflows/rules.toml": "[can_run.roles]\nworker = [\"small\", \"plain\"]\ntester = [{ gate = \"seen\" }, { gate = \"asked\" }]\n" + gatesOfSmall})
	listed := func(long, want, because string) {
		t.Helper()
		w.Put(map[string]string{factory.MachinesFile: strings.ReplaceAll(leavingFor(long, "nut", "barn"), "leaves =", "can_run = [\"tester\"]\nleaves =")})
		work := hosttest.WorkOf("sto_listed", "small")
		for _, what := range []string{"a gate", "a look for an answer"} {
			w.GoesAs("listed in a role, and left for "+long+": "+what, work[what], want, because)
		}
	}
	w.JoinedBy(map[string]factory.Offer{"barn": {Items: 90}})
	listed("1h", "", "m2: "+leavesSmall)
	w.JoinedBy(nil)
	listed("1ms", "host 1", "")
}

func TestAnItemThatWasTakenAfterTheTimeDoesNotWaitForItAgain(t *testing.T) {
	testutil.Beside(t)
	t.Run("a step", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		fl := s.Fleet(1, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
		a := fl.Hosts[0]
		a.Put(map[string]string{factory.MachinesFile: leavingFor("1ms", a.FullName())})
		a.RaiseAt("sto_1")
		a.Until("the machine takes the story after the time", a.Started("sto_1"))
		a.Put(map[string]string{factory.MachinesFile: leavingFor("1h", a.FullName())})
		a.RaiseAt("sto_2")
		a.Waits("sto_2", leavesSmall+" until ")
		hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
		a.Until("the story ends without another wait", func() bool { return a.Ended("sto_1") })
		if began := a.Did("sto_2", engine.OpStarted); len(began) != 0 {
			t.Errorf("the other story did not wait: %+v", began)
		}
	})
	t.Run("a look for an answer", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.Put(map[string]string{factory.MachinesFile: leavingFor("1h", "nut"), "workflows/small.toml": strings.Replace(hosttest.OneStep, "command = \"small\"", "gates = [\"asked\"]", 1),
			"workflows/rules.toml": "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + hosttest.OnlyRule})
		w.Story("sto_1", "child")
		w.Recorded("sto_1")
		w.JoinedBy(nil)
		ask := w.Begin("sto_1", w.Me())
		hosttest.Must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), factory.Satelle))
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		if len(due) != 1 || due[0].Kind != engine.KindCheck {
			t.Fatalf("this is due: %+v", due)
		}
		looks := 0
		look := func() {
			share.Spread{F: w.Factory.Factory.Factory, Local: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
				looks++
				return engine.Report{Verdict: engine.Cannot}, nil
			})}.Run(t.Context(), due[0])
		}
		look()
		if looks != 0 {
			t.Error("the machine looks before the time has passed")
		}
		w.Put(map[string]string{factory.MachinesFile: leavingFor("1ms", "nut")})
		look()
		if looks != 1 {
			t.Fatalf("after the time the machine looked %d times", looks)
		}
		w.Put(map[string]string{factory.MachinesFile: leavingFor("1h", "nut")})
		w.GoesAs("the next gate", hosttest.WorkOf("sto_1", "small")["a gate"], w.Me(), "")
	})
}
