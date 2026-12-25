package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	parks    = "[steps.blocked]\npark = true\n"
	theWords = "[[steps.blocked.answers]]\ntitle = \"Sail\"\nfollows = \"The ship leaves today.\"\nto = \"@prior\"\n" +
		"[[steps.blocked.answers]]\ntitle = \"Scuttle\"\nfollows = \"The ship is given up.\"\nto = \"cancelled\"\n"
	onlyAPerson = "from = [\"blocked\"]\nto = \"@prior\"\nby = [\"owner\"]"
	asksToSail  = "Shall the ship leave? The tide is at noon."
)

func harbour(t *testing.T, changes ...string) *world {
	t.Helper()
	return newWorld(t, manned(startingAt(t, "code", append([]string{"delivery.toml", parks, parks + "for = \"person\"\n" + theWords}, changes...)...)))
}

func (w *world) anchors(id string) uint64 {
	w.t.Helper()
	w.create(id, Created{})
	r, err := w.Revision(w.t.Context(), id)
	w.must(err)
	w.must(w.book.Revise(id, r, satelle))
	w.must(w.book.Move(id, "blocked", "", asksToSail, owner))
	return w.item(id).EnteredBy
}

func (w *world) asksAt(id string) *OpenCall {
	w.t.Helper()
	applied, state := w.fold()
	return Question(applied, state, id)
}

func TestAStepThatOnlyAPersonCanMoveOnAsksInTheWordsOfTheProcess(t *testing.T) {
	t.Parallel()
	const inbox = "[steps.tray]\n[[steps.tray.answers]]\ntitle = \"Take it in\"\nfollows = \"It waits for its turn.\"\nto = \"plan\"\n" +
		"[[route]]\nfrom = [\"tray\"]\nto = \"plan\"\nby = [\"owner\"]\n"
	asks := func(w *world, title, reason string, options ...string) {
		t.Helper()
		open := w.asksAt("sto_1")
		if open == nil {
			t.Fatalf("nothing is asked\n%s", w.history("sto_1"))
		}
		var titles []string
		for _, o := range open.Options {
			titles = append(titles, o.Title+": "+o.Follows)
		}
		if open.ID != w.item("sto_1").EnteredBy || open.For != ForPerson || open.Title != title || open.Reason != reason || !slices.Equal(titles, options) {
			t.Errorf("it asks %+v", open)
		}
	}
	both := []string{"Sail: The ship leaves today.", "Scuttle: The ship is given up."}
	w := harbour(t)
	w.anchors("sto_1")
	asks(w, "Shall the ship leave?", asksToSail, both...)
	unsaid := newWorld(t, manned(startingAt(t, "code", "delivery.toml", parks, parks+theWords, "delivery.toml", "from = [\"blocked\"]\nto = \"@prior\"", onlyAPerson)))
	unsaid.anchors("sto_1")
	asks(unsaid, "Shall the ship leave?", asksToSail, both...)
	open := newWorld(t, manned(startingAt(t, "code", "delivery.toml", parks, parks+theWords)))
	open.anchors("sto_1")
	if q := open.asksAt("sto_1"); q != nil {
		t.Errorf("what the orchestrator may move on asks a person: %+v", q)
	}
	tray := newWorld(t, manned(startingAt(t, "tray", "delivery.toml", "[steps.plan]", inbox+"[steps.plan]")))
	tray.create("sto_1", Created{})
	asks(tray, "waits for a move to plan by owner", "", "Take it in: It waits for its turn.")

	w.pause("sto_1")
	if q := w.asksAt("sto_1"); q != nil {
		t.Errorf("a story on hold asks: %+v", q)
	}
	w.unpause("sto_1")
	if _, err := w.book.Ask("sto_1", *toDo(), keeper); err != nil {
		t.Fatal(err)
	}
	if q := w.asksAt("sto_1"); q != nil {
		t.Errorf("a story with an open action asks a second time: %+v", q)
	}
	applied, state := w.fold()
	it := state.Items["sto_1"]
	it.Call = nil
	if Question(applied, state, "sto_1") == nil {
		t.Fatal("without the action nothing is asked")
	}
	it.Trial = &Trial{}
	if q := Question(applied, state, "sto_1"); q != nil {
		t.Errorf("a trial asks a person: %+v", q)
	}
}

func TestTheAnswerAtAParkedStepMovesTheItemAndGoesAlongWithItsQuestion(t *testing.T) {
	t.Parallel()
	w := harbour(t)
	for id, note := range map[string]string{"sto_1": "mind the reef", "sto_2": ""} {
		n := w.anchors(id)
		w.refused(w.book.Reply(n, "3", "", owner), `"3" does not answer action`)
		w.refused(w.book.Reply(n, ReplyBack, "why?", owner), "the answers are 1, 2")
		w.must(w.book.Reply(n, "1", note, owner))
		it := w.item(id)
		got := it.Replied
		if it.Step != "code" || got == nil || got.ID != n || got.Step != "code" || got.Says() != "1: Sail" || got.Note != note || got.By != owner.Name || got.At.IsZero() ||
			got.Call.Title != "Shall the ship leave?" || got.Call.Reason != asksToSail {
			t.Fatalf("%s is at %s with %+v", id, it.Step, got)
		}
		if want := strings.TrimSuffix(`answered "Shall the ship leave?" with Sail: `+note, ": "); it.Last.Reason != want || it.Last.By != owner.Name {
			t.Errorf("the move says %q by %s, and not %q", it.Last.Reason, it.Last.By, want)
		}
		w.refused(w.book.Reply(n, "2", "", owner), "there is no open action")
	}
}

func TestAnAnswerWhoseRouteHasGatesWaitsForThemAndAsksAgainWhenTheyFail(t *testing.T) {
	t.Parallel()
	w := harbour(t)
	n := w.anchors("sto_1")
	w.reports["cancel-review"] = []Report{{Verdict: Failed, Reason: "the cargo is aboard"}, {Verdict: Passed}}
	w.must(w.book.Reply(n, "2", "she leaks", owner))
	if it := w.item("sto_1"); it.Step != "blocked" || it.Request == nil || w.asksAt("sto_1") != nil {
		t.Fatalf("the answer does not wait for its gate: %+v", it)
	}
	w.refused(w.book.Reply(n, "1", "", owner), "there is no open action")
	w.settle()
	open := w.asksAt("sto_1")
	if it := w.item("sto_1"); open == nil || open.ID != n || it.Replied != nil || !strings.Contains(open.Reason, "the cargo is aboard") {
		t.Fatalf("after its gate failed it asks %+v and keeps %+v", open, it.Replied)
	}
	w.must(w.book.Reply(n, "2", "she sinks", owner))
	w.until("sto_1", "cancelled")
	if got := w.item("sto_1").Replied; got == nil || got.Note != "she sinks" || got.By != owner.Name {
		t.Errorf("the answer that passed its gate is %+v", got)
	}
}

func TestOnlyWhomTheRouteAndTheRightAnswerLetAnswersAParkedStep(t *testing.T) {
	t.Parallel()
	set := manned(startingAt(t, "code", "delivery.toml", parks, parks+"for = \"person\"\n"+theWords, "delivery.toml", "from = [\"blocked\"]\nto = \"@prior\"", onlyAPerson))
	set.People = map[string][]string{"ann": {"owner"}, "bo": {"mate"}, "cy": {"owner", "deaf"}}
	set.Roles = map[string][]string{"owner": {RightSee, RightChange, RightManage}, "mate": {RightSee, RightChange, RightAnswer}, "deaf": {RightSee}}
	set.People["ann"] = []string{"owner", "mate"}
	w := newWorld(t, set)
	n := w.anchors("sto_1")
	for _, by := range []Actor{Client(Orchestrator, ""), Client("Claude for ann", "ann"), {Name: "coder", Kind: ledger.KindAgent}, {Name: "bo", Kind: ledger.KindPerson, Roles: []string{"mate"}},
		{Name: "cy", Kind: ledger.KindPerson, Roles: []string{"owner", "deaf"}}, {Name: "dee", Kind: ledger.KindPerson, Roles: []string{"owner"}}} {
		if err := w.book.Reply(n, "1", "now", by); err == nil {
			t.Errorf("%s answers the step", by.Name)
		}
	}
	applied, state := w.fold()
	may := func(answer int) []string {
		return applied.Who(func(by Actor) bool { return MayAnswer(applied, state, "sto_1", answer, by) == nil })
	}
	if first, second := may(1), may(2); !slices.Equal(first, []string{"ann"}) || !slices.Equal(second, []string{"ann", "bo"}) {
		t.Errorf("the first answer is for %q and the second for %q", first, second)
	}
	w.pass(time.Minute)
	w.must(w.book.Reply(n, "1", "now", owner))
	if step := w.item("sto_1").Step; step != "code" {
		t.Errorf("after the answer it is at %s", step)
	}
}
