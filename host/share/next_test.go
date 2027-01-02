package share_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAnUrgentStoryStartsWhileManyWaitButNotAboveTheHardLimit(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"small\"\ngates = [\"seen\"]", 1),
		"workflows/seen.toml": strings.Split(hosttest.Seen, "[[workflows.rule]]")[0], "workflows/rules.toml": hosttest.Rushed, "scripts/look": "#!/bin/sh\n"})
	w.Stories(3)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 3\nwaiting = 1\n")
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_new", "sto_hot", "sto_put"} {
		c := engine.Created{Title: id, Repository: "child"}
		if id == "sto_hot" {
			c.Tags = []string{"now"}
		}
		hosttest.Must(t, w.Book.Create(id, c, hosttest.Ann))
		hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
	}
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		for w.ItemStep(id) == "first" {
			r := w.Begin(id, factory.Worker).Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: "made"}
			if r.Gate != "" {
				r.After = nil
			}
			hosttest.Must(t, w.Book.Finish(r, factory.Satelle))
			w.MoveOn(id)
		}
		hosttest.Must(t, w.Book.Note(engine.OpLeft, id, engine.Action{Reason: "no place"}, factory.Satelle))
	}
	hosttest.Must(t, w.Book.Order([]string{"sto_put"}, hosttest.Writer))
	w.Begin("sto_1", factory.Worker)
	told := func(id string) string { return w.Paced(c, engine.Action{Item: id}) }
	if why := told("sto_new"); !strings.Contains(why, "starts a new one below") {
		t.Errorf("AC10: another new one is told %q", why)
	}
	if why := told("sto_hot"); why != "" {
		t.Errorf("AC10: the urgent one is told %q", why)
	}
	if why := told("sto_put"); why != "" {
		t.Errorf("a new one in the order is told %q", why)
	}
	w.Begin("sto_2", factory.Worker)
	w.Begin("sto_3", factory.Worker)
	if why := told("sto_hot"); why != "the factory works on 3 of 3 items" {
		t.Errorf("AC10: above the hard limit it is told %q", why)
	}
	if why := told("sto_put"); why != "the factory works on 3 of 3 items" {
		t.Errorf("above the hard limit the one in the order is told %q", why)
	}
}

func TestAnAnswerFromAnOutageCountsOnlyOnTheSameFacts(t *testing.T) {
	testutil.Beside(t)
	for name, differs := range map[string]bool{"the same": false, "others": true} {
		w := hosttest.NewSmall(t)
		hosttest.Write(t, w.Root+"/"+factory.Folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\nwaits = \"yard\"\n[steps.first]\ngates = [\"room\"]\npass = \"yard\"\n[steps.yard]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n")
		hosttest.Write(t, w.Root+"/"+factory.Folder+"/workflows/rules.toml", "[gates.room]\ncommand = \"small\"\nroom = \"7d\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
		hosttest.Git(t, w.Root, "add", "--all")
		hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Room")
		w.ApplyNow()
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
			hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "r1"}, factory.Satelle))
		}
		common, err := w.Store.Read(0)
		hosttest.Must(t, err)
		next := w.Clone()
		hosttest.Must(t, next.Store.Append(common))
		hosttest.Must(t, next.Book.Follow())
		w.Finish("sto_1", engine.KindCommand, "")
		hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "nut", File: "one", Events: 2, Results: w.LostAfter(len(common))}, factory.Satelle))
		due, err := next.Book.Due()
		hosttest.Must(t, err)
		if differs {
			hosttest.Must(t, next.Book.Note(engine.OpMoved, "sto_2", engine.Action{Step: "first", To: "yard", Onto: due[0].Version, Cause: engine.CausePass}, factory.Satelle))
		}
		due, err = next.Book.Due()
		hosttest.Must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" && a.Backlog != nil })
		if i < 0 {
			t.Fatalf("AC7: %s: the gate is not due: %+v", name, due)
		}
		if r, _, waits := next.Had(t.Context(), due[i]); waits || (r == nil) != differs {
			t.Errorf("AC7: on %s facts the answer is %+v", name, r)
		}
	}
}
