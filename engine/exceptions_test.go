package engine

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const longest = 4 * time.Hour

func takingRequests(t *testing.T, more ...string) *Set {
	t.Helper()
	return requests(t, append([]string{"factory.toml", "[depends]", "[requests]\nworkflow = \"chore\"\n\n[depends]"}, more...)...)
}

func (w *world) opening(id string, lasts time.Duration) NewException {
	return NewException{ID: "exc_" + id, Request: "sto_" + id, Repository: "child", Reason: "the press is down", At: w.now(), Until: w.now().Add(lasts), Machine: "nut"}
}

func (w *world) excepted(id string) {
	w.t.Helper()
	w.must(w.book.BeginException(w.opening(id, time.Hour), longest, keeper))
}

func (w *world) exception(id string) Exception {
	w.t.Helper()
	_, state := w.fold()
	x := ExceptionIn(state.Exceptions, id)
	if x == nil {
		w.t.Fatalf("there is no exception %s", id)
	}
	return *x
}

func TestOnlyAPersonWithTheRightOpensAnException(t *testing.T) {
	t.Parallel()
	w, free := rostered(t, true), rostered(t, false)
	for _, w := range []*world{w, free} {
		for name, by := range map[string]Actor{
			"a session":        orchestrator,
			"an agent":         {Name: "coder", Kind: ledger.KindAgent},
			"an AI client":     Client("ann", "ann"),
			"a script":         satelle,
			"a person for one": {Name: "ann", Kind: ledger.KindPerson, For: "ann"},
		} {
			before := len(w.store.events)
			if err := w.book.BeginException(w.opening("x", time.Hour), longest, by); err == nil || !strings.Contains(err.Error(), "only by a person with the right answer") || len(w.store.events) != before {
				t.Errorf("%s opens an exception: %v", name, err)
			}
		}
	}
	w.refused(w.book.BeginException(w.opening("x", time.Hour), longest, w.person("but-answer")), "this needs the right answer")
	w.must(w.book.BeginException(w.opening("x", time.Hour), longest, w.person("only-answer")))
	if x := w.exception("exc_x"); x.By != "only-answer" || x.Repository != "child" || x.Reason != "the press is down" || x.Machine != "nut" || x.Until.Sub(x.At) != time.Hour {
		t.Errorf("the ledger holds %+v", x)
	}
	free.excepted("x")
}

func TestNoExceptionIsOpenedWithoutItsRequest(t *testing.T) {
	t.Parallel()
	stays := func(w *world, want string) {
		t.Helper()
		before := len(w.store.events)
		w.refused(w.book.BeginException(w.opening("2", time.Hour), longest, keeper), want)
		if _, state := w.fold(); len(w.store.events) != before || state.Items["sto_2"] != nil {
			t.Errorf("%s: the ledger went from %d to %d events", want, before, len(w.store.events))
		}
	}
	stays(newWorld(t, requests(t)), "names no workflow for requests")

	full := newWorld(t, loaded(t, edited(t, "factory.toml", "[depends]", "[requests]\nworkflow = \"delivery\"\n\n"+tight)))
	full.create("sto_1", Created{})
	before := len(full.store.events)
	err := full.book.BeginException(full.opening("2", time.Hour), longest, keeper)
	if !errors.As(err, new(Crowded)) || len(full.store.events) != before {
		t.Errorf("without room it ends with %v", err)
	}

	w := newWorld(t, takingRequests(t))
	w.excepted("1")
	stays(w, "exception exc_1 for repository child is open until")
	w.pass(time.Hour)
	stays(w, "nobody has said what was changed: satelle exception end WHAT comes first")
}

func TestTheRequestWaitsForTheEndAndThenNamesTheCommandsAndTheChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, takingRequests(t))
	w.excepted("1")
	at := w.exception("exc_1").Until.UTC().Format(time.RFC3339)
	waiting := "on hold until " + at + ": exception exc_1 has not ended"
	w.waits("sto_1", waiting)
	it := w.item("sto_1")
	for _, want := range []string{"exc_1", "repository child", "the press is down"} {
		if !strings.Contains(it.Text, want) {
			t.Errorf("the request does not name %q: %s", want, it.Text)
		}
	}
	const waits = "sto_1 waits for the end of exception exc_1"
	w.refused(w.book.Unpause("sto_1", "now", keeper), waits)
	w.refused(w.book.Reword("sto_1", Created{Title: "other words"}, keeper), waits)
	w.refused(w.book.Move("sto_1", "cancelled", "", "not needed", keeper), waits)

	ran := []OwnedRun{{Mark: "a", Command: "press print", At: w.now(), Machine: "nut"}, {Mark: "b", Command: "press print", At: w.now(), Machine: "nut"}}
	for range 2 {
		w.must(w.book.RanUnderException("exc_1", ran, satelle))
	}
	w.must(w.book.RanUnderException("exc_1", []OwnedRun{{Mark: "c", Command: "plates.sh go", At: w.now()}}, satelle))
	if x := w.exception("exc_1"); len(x.Ran) != 3 {
		t.Errorf("the ledger holds the runs %+v", x.Ran)
	}
	w.waits("sto_1", waiting)
	_, err := w.book.EndException(ExceptionEnded{What: "the plate was turned"}, keeper)
	w.must(err)
	it = w.item("sto_1")
	if it.Paused != nil || slices.ContainsFunc(w.due(KindWait, "sto_1"), func(a Action) bool { return a.Reason == waiting }) {
		t.Errorf("after the end the request is still on hold: %+v", it.Paused)
	}
	if strings.Count(it.Text, "press print") != 1 || !strings.Contains(it.Text, "plates.sh go") || !strings.Contains(it.Text, "the plate was turned") {
		t.Errorf("the request says\n%s", it.Text)
	}
	events, _ := w.store.Read(0)
	rows, err := livesFrom(events, 2, 1)
	w.must(err)
	row := rows.items["sto_1"]
	var said struct{ Text string }
	w.must(json.Unmarshal([]byte(events[row.Text-1].Evidence), &said))
	if said.Text != it.Text || !strings.Contains(*row.Words, "the plate was turned") {
		t.Errorf("its row has the text of event %d: %s\nand is found by %s", row.Text, said.Text, *row.Words)
	}
	w.must(w.book.Reword("sto_1", Created{Title: "other words"}, keeper))
}

func TestAPersonOrTheOrchestratorEndsAnExceptionWithWords(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	ends := func(what string, by Actor) error {
		_, err := w.book.EndException(ExceptionEnded{What: what}, by)
		return err
	}
	w.refused(ends("nothing", w.person("ann")), "no exception is open")
	for i, by := range []Actor{w.person("only-answer"), orchestrator} {
		id := string(rune('a' + i))
		w.must(w.book.BeginException(w.opening(id, time.Hour), longest, w.person("ann")))
		w.refused(ends(" ", by), "words that say what was changed")
		w.refused(ends("all", Client("ann", "ann")), "by a person with the right answer or by the orchestrator")
		w.refused(ends("all", satelle), "by a person with the right answer or by the orchestrator")
		w.refused(ends("all", w.person("but-answer")), "this needs the right answer")
		w.must(ends("all of it", by))
		if x := w.exception("exc_" + id); x.Ended == nil || x.Ended.By != by.Name || x.Ended.What != "all of it" || !x.Ended.At.Equal(w.now()) {
			t.Errorf("ended by %s it is %+v", by.Name, x.Ended)
		}
	}
}

func TestAnExceptionEndsAtItsTimeAndTheOrchestratorIsAskedWhatWasChanged(t *testing.T) {
	t.Parallel()
	w := newSteered(t)
	set := w.book.f.applied.set(w.book.f.applied.Current)
	again := *set
	again.Requests, again.Source = &Requests{Workflow: "delivery"}, "again"
	_, err := w.book.Apply(&again, owner)
	w.must(err)
	w.excepted("1")
	matters := func() (found []Offered) {
		t.Helper()
		all, err := w.book.Offers(orchestrator, Presence{There: true})
		w.must(err)
		return slices.DeleteFunc(all, func(o Offered) bool { return o.What != "exc_1" })
	}
	if len(matters()) != 0 {
		t.Error("it is asked for words while the exception is open")
	}
	w.pass(time.Hour)
	if x := w.exception("exc_1"); x.Open(w.now()) || !x.LacksWords(w.now()) {
		t.Errorf("after its time it is %+v", x)
	}
	if on := w.due(KindGoOn, "sto_1"); len(on) != 1 {
		t.Fatalf("after its time the request does not go on: %v", w.kinds("sto_1"))
	} else {
		w.must(w.book.Do(on[0], satelle, ""))
	}
	found := matters()
	if len(found) != 1 || found[0].Item != "sto_1" || !strings.Contains(found[0].Title, "nobody has said what was changed") || !found[0].Since.Equal(w.now()) {
		t.Fatalf("the orchestrator is shown %+v", found)
	}
	w.must(w.book.BeginOn("exc_1", orchestrator))
	w.pause("sto_1")
	if found = matters(); len(found) != 1 || found[0].Begun == nil {
		t.Errorf("once begun on it is %+v", found)
	}
	_, err = w.book.EndException(ExceptionEnded{What: "the plate was turned"}, orchestrator)
	w.must(err)
	if it := w.item("sto_1"); it.Paused == nil || !strings.Contains(it.Text, "the plate was turned") {
		t.Errorf("late words took off another hold, or are not in the text: %+v\n%s", it.Paused, it.Text)
	}
	if len(matters()) != 0 {
		t.Error("it is asked for words that were given")
	}
}

func TestARequestWhoseExceptionRanOutIsEndedFromALaterHold(t *testing.T) {
	t.Parallel()
	w := newWorld(t, takingRequests(t, "chore.toml", "from = [\"todo\"]\nto = \"cancelled\"", "from = [\"*\"]\nto = \"cancelled\""))
	w.excepted("1")
	offered := func() bool {
		applied, state := w.fold()
		return slices.ContainsFunc(Routes(applied, state, "sto_1", keeper), func(way Way) bool { return way.To == "cancelled" })
	}
	if offered() {
		t.Error("an end is offered while the exception is open")
	}
	w.pass(time.Hour)
	w.does(KindGoOn, "sto_1")
	w.pause("sto_1")
	if !offered() {
		t.Error("no end is offered once the exception ran out")
	}
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", keeper))
	w.at("sto_1", "cancelled")
}
