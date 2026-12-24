package pages_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAC3TheStoryPageShowsWhyAndWhatMadeItStale(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	essay := set.Workflows["essay"]
	essay.Look = &engine.Look{Gate: "still", After: 1, To: map[string]string{"keep": "idea", "faded": "binned"}}
	set.Workflows["essay"] = essay
	set.Gates["still"] = engine.Gate{Command: "weigh"}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.hides("/f/fac_1/stories/sto_1", "Last look")
	look := func(id string, v engine.Verdict, answer, reason string, because ...string) {
		t.Helper()
		r := w.start(id).Answer(v, reason)
		r.Answer, r.Because = answer, because
		w.must(w.book.Finish(r, machine))
	}
	look("sto_1", engine.Cannot, "", "the scale is broken")
	w.shows("/f/fac_1/stories/sto_1", "Last look When", "Answer it could not be judged Reason the scale is broken")
	look("sto_2", engine.Passed, "keep", "it is fresh")
	look("sto_1", engine.Passed, "faded", "the elegy says it", "sto_2")
	w.shows("/f/fac_1/stories/sto_1", "Answer faded Reason the elegy says it Because of Elegy sto_2")
	if body := w.page("/f/fac_1/stories/sto_1"); !strings.Contains(body, `<dt>Because of</dt><dd><a href="/f/fac_1/stories/sto_2">`) {
		t.Error("the story that made it stale is no link")
	}
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	w.shows("/f/fac_1/stories/sto_1", "step :binned", "Last move the elegy says it", "moved to binned the elegy says it")
}
