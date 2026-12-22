package engine

import (
	"testing"
	"time"
)

func TestWhatAGateJudgedOnTheEarlierWordingIsJudgedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, noFail(t))
	w.exits("story-shape", 1, 1)
	w.create("sto_1", Created{Title: "one"})
	w.settle()
	w.pass(time.Hour)
	w.settle()
	if it := w.item("sto_1"); w.ran("story-shape") != 1 || it.Stay == "" {
		t.Fatalf("it does not wait until it changes: %s", w.history("sto_1"))
	}
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	if it := w.item("sto_1"); it.Title != "two" || it.Step != "backlog" || it.Stay != "" || len(it.Results) != 0 {
		t.Fatalf("after the correction it is %+v", it)
	}
	w.settle()
	if w.ran("story-shape") != 2 {
		t.Fatalf("the gate ran %d times", w.ran("story-shape"))
	}
	w.went("sto_1", "backlog hold blocked")
	w.must(w.book.Reword("sto_1", Created{Title: "three"}, owner))
	w.must(w.book.Move("sto_1", "backlog", "", "corrected", owner))
	w.until("sto_1", "done")
}

func TestAPassOnTheEarlierWordingDoesNotStand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)))
	w.create("sto_1", Created{})
	w.settle()
	units := w.ran("test")
	if w.item("sto_1").Step != "approved" {
		t.Fatal(w.history("sto_1"))
	}
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	if len(w.due(KindCommand, "sto_1")) != 1 || len(w.due(KindOffer, "")) != 0 {
		t.Fatal("the step does not judge what it needs again")
	}
	w.settle()
	if it := w.item("sto_1"); it.Step != "approved" || w.ran("test") != units+1 || len(w.due(KindOffer, "")) != 1 {
		t.Fatalf("at %s, and the gate ran %d times after %d", it.Step, w.ran("test"), units)
	}
}

func TestAStoryIsNotRewordedWhileItIsWorkedOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	refused := func(id, want string) {
		t.Helper()
		w.refused(w.book.Reword(id, Created{Title: "two"}, owner), id+" cannot be revised while "+want)
	}
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindCommand)
	w.must(w.book.Do(w.due(KindCommand, "sto_1")[0], satelle, "host-2"))
	refused("sto_1", "gate story-shape is under way")
	w.must(w.book.Lapse("sto_1", "host-2", "it was killed", satelle))
	w.settleTo("sto_1", KindAgent)
	w.must(w.book.Do(w.due(KindAgent, "sto_1")[0], satelle, "host-2"))
	refused("sto_1", "the work of step plan is under way")
	w.must(w.book.Lapse("sto_1", "host-2", "it was killed", satelle))
	w.must(w.book.Move("sto_1", "cancelled", "", "", owner))
	refused("sto_1", "its move to cancelled is being judged")

	w.exits("merge-candidate", 75)
	w.create("sto_2", Created{})
	w.until("tsk_00000001", "blocked")
	refused("sto_2", "tsk_00000001 carries it")
}

func TestARewordingIsHeldToTheWorkflowOnlyWhenItChangesTheChoice(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Workflow: "article"})
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	w.refused(w.book.Reword("sto_1", Created{Title: "three", Category: "substrate"}, owner), `on workflow "article" and cannot be moved to workflow "substrate"`)
}
