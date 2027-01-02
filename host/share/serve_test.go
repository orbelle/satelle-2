package share_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheMachineTakesNoMoreThanItsLimitsAllow(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("agents.toml", "at_once = 2", "at_once = 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.ApplyNow()
	room := func(id, agent, want string, wantFull bool) {
		t.Helper()
		if got, full := w.Room(t.Context(), engine.Action{Item: id, Agent: agent}); got != want || full != wantFull {
			t.Errorf("%s: %q, %t and not %q, %t", id, got, full, want, wantFull)
		}
	}
	room("sto_1", "", "", false)
	w.Count("sto_1", 1)
	w.Count("sto_2", 1)
	room("sto_3", "", "this machine works on 2 of 2 items", true)
	room("sto_1", "", "", false)
	w.Count("sto_2", -1)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child", Workflow: "article"}, hosttest.Ann))
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Do(due[0], factory.Satelle, factory.Worker))
	room("sto_1", "writer", "", false)
	w.Edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Set another limit")
	w.ApplyNow()
	room("sto_3", "writer", "agent writer has 1 of 1 sessions open", false)
	room("sto_3", "reviewer", "", false)
}

func TestWorkGoesOnWhenTheNumberFallsAndOneItemCanAlwaysRun(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.ApplyNow()
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	w.Begin("sto_1", factory.Worker)
	w.Begin("sto_2", factory.Worker)
	start := time.Now()
	for i := range 6 {
		hosttest.Stat(t, 100*i, 0)
		hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
	}
	room := func(id string) string {
		why, _ := w.Room(t.Context(), engine.Action{Item: id, Step: "first"})
		return why
	}
	if got := room("sto_3"); got != "this machine works on 2 of 1 items" {
		t.Errorf("a third item: %q", got)
	}
	if one, two := room("sto_1"), room("sto_2"); one != "" || two != "" {
		t.Errorf("work that runs is held up: %q, %q", one, two)
	}
	if held := w.Held()[factory.Worker]; len(held) != 2 {
		t.Errorf("work was stopped: %+v", held)
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Lapse(id, factory.Worker, "it is over", factory.Satelle))
	}
	if got := room("sto_3"); got != "" {
		t.Errorf("with nothing running and under full load: %q", got)
	}
}

func TestASecondItemWaitsForAFullGroup(t *testing.T) {
	w := hosttest.NewSmall(t)
	path := filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml")
	hosttest.Write(t, path, "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n[[workflows.rule]]\nworkflow = \"small\"\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Limit a group")
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
	a := w.Begin("sto_1", factory.Worker)
	const full = "group heavy has 1 of 1 items on this machine"
	room := func(id, step, want string) {
		t.Helper()
		if got, full := w.Room(t.Context(), engine.Action{Item: id, Step: step}); got != want || full {
			t.Errorf("%s at %s: %q, %t and not %q", id, step, got, full, want)
		}
	}
	room("sto_2", "first", full)
	room("sto_2", "last", "")
	room("sto_1", "first", "")
	w.Count("sto_2", 1)
	room("sto_2", "first", full)
	other := engine.Action{Item: "sto_2", Step: "first"}
	if got, _ := w.Crowded(t.Context(), other, w.Held()["host 2"], w.Held()["host 2"], "it", 2); got != "" {
		t.Errorf("another host is held to the count of this one: %q", got)
	}
	if got, _ := w.Crowded(t.Context(), other, map[string][]engine.Action{"sto_1": {a}}, map[string][]engine.Action{"sto_1": {a}}, "it", 2); got != "group heavy has 1 of 1 items on it" {
		t.Errorf("another host that is full: %q", got)
	}
}

func TestWorkWhoseCommitsAreOnAnotherHostWaitsUntilTheyAreFetched(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	c := w.Clone()
	p := w.Story("sto_1", "child")
	hosttest.Write(t, filepath.Join(p.Dir, "new"), "x\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "New")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	hosttest.Must(t, c.Store.Append(events))
	hosttest.Must(t, c.Book.Follow())
	_, err = c.Revision(t.Context(), "sto_1")
	hosttest.Holds(t, err, "which this machine does not hold")
	due, err := c.Book.Due()
	hosttest.Must(t, err)
	for _, others := range []int{0, 1} {
		c.Count("sto_2", others)
		c.Count("sto_3", others)
		if why, full := c.Room(t.Context(), due[0]); full || !strings.Contains(why, "fetch it from the machine") {
			t.Errorf("the work does not wait for its commits: %q, %t", why, full)
		}
		c.Count("sto_2", -others)
		c.Count("sto_3", -others)
	}
	hosttest.Git(t, c.Child, "fetch", "--quiet", w.Child, "satelle/sto_1")
	why, _ := c.Room(t.Context(), due[0])
	if r, err := c.Revision(t.Context(), "sto_1"); err != nil || r.ID != w.RevisionOf("sto_1").ID || why != "" {
		t.Errorf("the work does not go on from its commits: %+v %v %q", r, err, why)
	}
}
