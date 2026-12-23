package pages_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

func walled(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}}
	essay := set.Workflows["essay"]
	essay.Start, essay.Waits = "porch", "idea"
	essay.Steps["porch"] = engine.Step{Gates: [][]string{{"wall"}}, Pass: "idea"}
	set.Workflows["essay"] = essay
	set.Gates["wall"] = engine.Gate{Command: "wall", Room: engine.Duration(7 * 24 * 3600e9)}
	set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	return w
}

func (w *world) passes(id, answer, reason string) {
	w.t.Helper()
	r := w.start(id).Answer(engine.Passed, reason)
	r.Report.Answer = answer
	w.must(w.book.Finish(r, machine))
	w.must(w.book.Do(w.next(id), machine, ""))
}

func TestAC3TheOverviewShowsWhatToFinishNext(t *testing.T) {
	t.Parallel()
	w := walled(t)
	w.shows(home, "Finish next 0", "No story holds another one back.")
	w.hides(home, "ready to start", "Let in above the limit")
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_2", engine.Created{Title: "Elegy", Tags: []string{"after:sto_1"}})
	w.create("sto_3", engine.Created{Title: "Haiku", Tags: []string{"after:sto_2"}})
	w.create("sto_4", engine.Created{Title: "Ballad"})
	w.passes("sto_1", "", "")
	w.passes("sto_2", "room", "")
	w.passes("sto_3", "above", "it is short")
	w.finish(w.start("sto_4"), engine.Failed, "three are enough", machine)
	w.shows(home, "Finish next 2 idea is full, says gate wall: three are enough 1 waiting for room, the first in line first: sto_4",
		"ready to start: 1, waiting for another story: 2, let in above the limit: 1",
		"Story ID Step Holds back Since Ode sto_1 idea 2 ", "Elegy sto_2 idea 1 ", "Let in above the limit 1 Story ID Step Why Since Haiku sto_3 idea it is short")
	o, _ := told[pages.OverviewAnswer](w)(w.answers().Overview(t.Context(), "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	if o.Ready != 1 || o.Dependent != 2 || o.Full == nil || o.Full.Reason != "three are enough" || o.Full.Waits != 1 || o.Next.Total != 2 || o.Next.Items[0].Story != "sto_1" || o.Next.Items[0].Holds != 2 || o.Above.Items[0].Reason != "it is short" {
		t.Errorf("AC3: %+v", o)
	}
	w.has("AC3: an open row of what to finish next", w.opened("next-sto_1"), "Holds back 2", "Workflow essay", "Since 20")
	w.has("AC3: an open row of what was let in", w.opened("above-sto_3"), "Why it is short", "Workflow essay", "Since 20")
	w.must(w.book.Pause("sto_2", "", beaten.AddDate(50, 0, 0), "no paper", keeper))
	w.shows(home, "Since Elegy sto_2 idea 1 is stopped or needs a person")
}

func TestAC3AnAIClientReadsAllThatIsToBeFinishedNext(t *testing.T) {
	w := crowded(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}}
	step := nasty(9)
	essay := set.Workflows["essay"]
	essay.Start, essay.Waits = "porch", step
	essay.Steps["porch"] = engine.Step{Gates: [][]string{{nasty(10)}}, Pass: step}
	essay.Steps[step] = engine.Step{Gates: [][]string{{"worthy"}}, Pass: "inking", Fail: "inking"}
	delete(essay.Steps, "idea")
	set.Workflows["essay"] = essay
	set.Gates[nasty(10)] = engine.Gate{Command: "wall", Room: engine.Duration(7 * 24 * 3600e9)}
	set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	for i := range 32 {
		id := fmt.Sprintf("new_%d", i)
		w.create(id, engine.Created{Title: nasty(60), Tags: []string{fmt.Sprintf("after:new_%d", i+1)}})
		w.passes(id, "above", nasty(90))
	}
	w.create("out", engine.Created{Title: nasty(60)})
	w.finish(w.start("out"), engine.Failed, nasty(90), machine)
	p, ctx := w.answers(), t.Context()
	first, err := p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
	w.must(err)
	known := map[string]string{}
	w.rests(first, known)
	if !strings.Contains(known[" full"], nasty(90)) || known["new_0 above"] != nasty(90) {
		t.Errorf("AC4: the reasons are not told in whole: %d and %d bytes", len(known[" full"]), len(known["new_0 above"]))
	}
	walk(w, "what to finish next", func(n pages.NextAnswer) string { return n.Story }, func(n pages.NextAnswer) string { return `id="next-` + n.Story + `"` }, func(page int) (pages.List[pages.NextAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, page, 1))
		return o.Next, at
	})
	walk(w, "what was let in above the limit", func(a pages.AboveAnswer) string { return a.Story }, func(a pages.AboveAnswer) string { return `id="above-` + a.Story + `"` }, func(page int) (pages.List[pages.AboveAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, page))
		return o.Above, at
	})
}
