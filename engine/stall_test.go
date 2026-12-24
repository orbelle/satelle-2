package engine

import (
	"reflect"
	"testing"
	"time"
)

func (w *world) stalls(when string, want ...Stall) {
	w.t.Helper()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	if got := Stalls(applied, state, due); !reflect.DeepEqual(got, want) {
		w.t.Fatalf("%s:\n%+v\nwant\n%+v", when, got, want)
	}
}

func TestAQueueStandsStillFromTheLastThatWasTakenOrTheFirstThatCame(t *testing.T) {
	t.Parallel()
	w := gathers(t, "factory.toml", `wait = "15m"`, "wait = \"15m\"\nissue_after = \"2h\"")
	since := func(at time.Time, ids ...string) Stall {
		return Stall{Queue: "release", For: ForPerson, Waits: ids, Since: at, After: Duration(2 * time.Hour)}
	}
	w.stalls("with nobody there")
	came := w.now()
	w.inQueue("sto_1")
	w.pass(time.Hour)
	w.inQueue("sto_2", "sto_3")
	w.stalls("a newcomer", since(came, "sto_1", "sto_2", "sto_3"))

	w.pass(time.Hour)
	w.carriesOut(takes("sto_2"))
	w.stalls("once a task took the first", since(w.now(), "sto_2", "sto_3"))
	w.pass(time.Hour)
	w.settle()
	w.at("sto_2", "done")
	w.stalls("once the task took another along", since(w.now(), "sto_3"))

	w.carriesOut(Report{Verdict: Passed})
	w.settle()
	w.stalls("with the queue empty")
	w.pass(7 * 24 * time.Hour)
	came = w.now()
	w.inQueue("sto_4")
	w.stalls("after a week without any", since(came, "sto_4"))
	_, err := w.book.Apply(loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)), owner)
	w.must(err)
	w.stalls("without the key")
}

func TestAParkedStepStandsStillFromTheLastThatLeft(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(holding(t), "aaa", "plan"))
	stop := func(id string) { w.t.Helper(); w.must(w.book.Move(id, "blocked", "", "stop", owner)) }
	since := func(at time.Time, ids ...string) Stall {
		return Stall{Workflow: "delivery", Step: "blocked", For: ForOrchestrator, Waits: ids, Since: at, After: Duration(24 * time.Hour)}
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_held"} {
		w.create(id, Created{Repository: "child"})
	}
	came := w.now()
	stop("sto_1")
	stop("sto_held")
	w.pause("sto_held")
	w.stalls("without the key")

	_, err := w.book.Apply(allows(holding(t, "delivery.toml", "[steps.blocked]", "[steps.blocked]\nissue_after = \"1d\""), "aaa", "plan"), owner)
	w.must(err)
	w.stalls("a key that came later", since(came, "sto_1"))
	w.pass(time.Hour)
	stop("sto_2")
	stop("sto_3")
	w.try("sto_tried", allows(holding(t), "bbb", "plan"), Created{})
	stop("sto_tried")
	w.stalls("newcomers, one on hold and a trial", since(came, "sto_1", "sto_2", "sto_3"))

	w.pass(time.Hour)
	w.must(w.book.Move("sto_tried", Prior, "", "go on", owner))
	w.stalls("once the trial left", since(came, "sto_1", "sto_2", "sto_3"))
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	w.stalls("once the first left", since(w.now(), "sto_2", "sto_3"))
	w.pass(time.Hour)
	w.must(w.book.Reword("sto_2", Created{Title: "moved", Repository: "site"}, owner))
	w.stalls("once one was sent to another repository", since(w.now(), "sto_3"))

	applied, state := w.fold()
	state.Items["sto_3"].Run = &Run{}
	if got := Stalls(applied, state, nil); len(got) != 1 || got[0].For != ForOrchestrator {
		t.Errorf("where only a task of a schedule waits: %+v", got)
	}
	_, err = w.book.Apply(holding(t, "delivery.toml", "[steps.blocked]", "[steps.blocked]\nissue_after = \"1d\"", "delivery.toml", "to = \"@prior\"", "to = \"@prior\"\nby = [\"owner\"]"), owner)
	w.must(err)
	applied, state = w.fold()
	state.Items["sto_3"].Version = applied.Current
	if got := Stalls(applied, state, nil); len(got) != 1 || got[0].For != ForPerson {
		t.Errorf("where only the owner leads back: %+v", got)
	}
	_, err = w.book.Apply(holding(t), owner)
	w.must(err)
	w.stalls("once the key was taken out")
}
