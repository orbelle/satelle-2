package engine

import (
	"slices"
	"testing"
)

func TestAStoryThatComesBackStandsInItsOldPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	ids := []string{"sto_1", "sto_2", "sto_3"}
	stand := func(when string, want ...string) {
		t.Helper()
		_, state := w.fold()
		var kept []string
		w.book.View(func(_ Applied, state State) { kept = slices.Clone(state.Live) })
		if !slices.Equal(state.Live, want) || !slices.Equal(kept, want) {
			t.Errorf("%s the line is %v after a restart and %v before it, and not %v", when, state.Live, kept, want)
		}
	}
	for _, id := range ids {
		w.create(id, Created{Category: "small", Tags: []string{"after:sto_none"}, Repository: "child"})
	}
	stand("before any has ended", ids...)
	w.must(w.book.Move("sto_2", "cancelled", "", "not now", owner))
	stand("after the second has ended", "sto_1", "sto_3")
	w.must(w.book.Move("sto_1", "cancelled", "", "not now", owner))
	w.create("sto_4", Created{Category: "small", Tags: []string{"after:sto_none"}, Repository: "child"})
	stand("after the first has ended", "sto_3", "sto_4")
	w.must(w.book.Move("sto_2", "backlog", "", "after all", owner))
	stand("after the second came back", "sto_2", "sto_3", "sto_4")
	w.must(w.book.Move("sto_2", "cancelled", "", "no more", owner))
	w.must(w.book.Move("sto_1", "backlog", "", "after all", owner))
	stand("after the first came back", "sto_1", "sto_3", "sto_4")

	_, state := w.fold()
	var ended []string
	for _, it := range state.back(func(End) bool { return true }, func(*Item) bool { return true }) {
		ended = append(ended, it.ID)
	}
	if !slices.Equal(ended, []string{"sto_2"}) {
		t.Errorf("the ended ones are %v: one that ended twice is one, and one that came back is none", ended)
	}
}

func TestAWordAndACommitOfARequestThatEndedStillWait(t *testing.T) {
	t.Parallel()
	leaves := []string{"request.toml", "[[route]]", "[[route]]\nfrom = [\"sort\"]\nto = \"dropped\"\n\n[[route]]"}
	waits := func(w *world, when string, want ...string) {
		t.Helper()
		if _, state := w.fold(); !slices.Equal(state.Unheard, want) {
			t.Errorf("%s these wait to be heard: %v, and not %v", when, state.Unheard, want)
		}
	}
	w := newWorld(t, takesCode(t, leaves...))
	w.handsIn("req_1", handedCode())
	waits(w, "after the commit is handed in", "req_1")
	w.must(w.book.Move("req_1", "dropped", "", "not now", owner))
	waits(w, "after the end of the request with a commit", "req_1")
	w.reads("req_1", Reading{Author: "Ann", Files: []string{"lamp.go"}})
	waits(w, "after its commit is read")

	set := requests(t, leaves...)
	set.Requests = &Requests{Workflow: "request", Talk: &Talk{Agent: "planner", Skill: "sort", Turns: 9, Talks: 9}}
	w = newWorld(t, set)
	w.write("req_1", "story.txt", "a wish")
	w.must(w.book.Create("req_1", Created{Title: "a wish", Category: "request"}, owner))
	waits(w, "before a word is said")
	w.must(w.book.Say("req_1", "I want a bell", owner))
	w.must(w.book.Move("req_1", "dropped", "", "not now", owner))
	waits(w, "after the end of the request with a word", "req_1")
	w.tells("req_1", "How loud?")
	waits(w, "after its word is answered")
}
