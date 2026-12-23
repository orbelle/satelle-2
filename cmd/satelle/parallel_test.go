package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAC5StatusSaysWhatRunsWhatIsParkedAndWhatDecides(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "items = 4", "",
		"satelle.toml", "[repositories.child]", "[parallel]\nlimit = 6\n\n[repositories.child]")
	says := func(want host.Parallel, line string) {
		t.Helper()
		if got := w.status().Parallel; got == nil || *got != want {
			t.Errorf("AC5: status holds %+v and not %+v", got, want)
		}
		if out := w.ok("status"); !strings.Contains(out, "\n"+line+"\n") || strings.Contains(out, "items at once") {
			t.Errorf("AC5: status does not say %q:\n%s", line, out)
		}
	}
	const free = "neither the load nor the history asks for fewer"
	says(host.Parallel{Number: 6, Limit: 6, By: engine.ByLimit, Reason: free}, "0 run and 0 are parked, at most 6 now of the hard limit 6, by the hard limit: "+free)

	one, two := w.story("One", "one"), w.story("Two", "two")
	f, err := host.Open(w.factory)
	w.must(err)
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	begin := func(id string) engine.Action {
		t.Helper()
		due, err := f.Book.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		w.must(f.Book.Do(due[i], satelle, "serve"))
		return due[i]
	}
	for _, id := range []string{one, two} {
		w.must(f.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	}
	w.must(f.Book.Finish(begin(one).Answer(engine.Passed, ""), satelle))
	begin(one)
	begin(two)
	for _, c := range []struct {
		pace engine.Pace
		line string
	}{
		{engine.Pace{Number: 2, Limit: 6, History: 6, By: engine.ByLoad, Reason: "it is hot"}, "at most 2 now of the hard limit 6, by load: it is hot"},
		{engine.Pace{Number: 4, Limit: 6, History: 4, By: engine.ByHistory, Reason: "5 finished no more"}, "at most 4 now of the hard limit 6, by history: 5 finished no more"},
	} {
		w.must(f.Book.Note(engine.OpParallel, "", c.pace, satelle))
		says(host.Parallel{Runs: 1, Parked: 1, Number: c.pace.Number, Limit: 6, By: c.pace.By, Reason: c.pace.Reason}, "1 run and 1 are parked, "+c.line)
	}
	w.must(f.Close())
	if log := w.ok("log"); !strings.Contains(log, "parallel.changed") || !strings.Contains(log, "it is hot") {
		t.Errorf("AC6: the log does not give the reason:\n%s", log)
	}
}
