package pages_test

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func inboxed(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	essay := set.Workflows["essay"]
	essay.Start, essay.Waits = "tray", "idea"
	essay.Steps["tray"] = engine.Step{Gates: [][]string{{"worthy"}}}
	essay.Routes = append(essay.Routes, engine.Route{From: []string{"tray"}, To: "idea", By: []string{"patron"}})
	set.Workflows["essay"] = essay
	day := engine.Duration(24 * time.Hour)
	set.Waiting = &engine.Waiting{Min: 1, Max: 1, Last: day, Window: day}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	return w
}

func TestAC4NeedsYouListsTheHeldStoriesWithTheirMoves(t *testing.T) {
	t.Parallel()
	const needs = "/f/fac_1/needs"
	w := inboxed(t)
	w.shows(needs, "Needs You: none", "Nothing needs a person.")
	w.hides(needs, "Held")
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.shows(needs, "Needs You: none", "Held 1", "Ode", "tray raised by ann through the terminal,", "waits for gate worthy, then for a move to idea by patron", "worthy has not judged it yet")
	w.finish(w.start("sto_1"), engine.Passed, "it is worth it", machine)
	w.must(w.book.Create("sto_2", engine.Created{Title: "Elegy", Revision: engine.Revision{ID: "rev-2"}}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web}))
	w.finish(w.start("sto_2"), engine.Failed, "it is no elegy", machine)
	w.must(w.book.Do(w.next("sto_2"), machine, ""))
	w.shows(needs, "Needs You: 2", "Held 2", "worthy passed: it is worth it", "raised by ann through the page,", "worthy failed: it is no elegy", "waits for a change")
	w.hides(needs, "Nothing needs a person.")
	w.shows("/f/fac_1/", "What needs a person: 2", "Nothing waits.")
	w.shows("/f/", "needs you: 2")
	w.shows("/f/fac_1/stories/sto_1", "Now waits for a move to idea by patron", "tray idea inking shelf printed")
	w.same("AC4: ann", w.offers(needs, "ann"), "Reason Move to binned", "Reason Move to idea", "Reason Move to binned", "Reason Move to idea")
	w.same("AC4: bo", w.offers(needs, "bo"))

	w.must(w.book.Move("sto_1", "idea", "", "agreed", patron))
	w.shows(needs, "Needs You: 1", "Held 1", "Elegy")
	w.hides(needs, "Ode")
	f := w.form(needs, "Move to idea")
	w.post(f, "reason", "this too")
	a := w.source.acts[0]
	err := w.book.MoveSince("sto_2", a.For, a.To, "", a.Reason, patron)
	if err == nil || !strings.Contains(err.Error(), "no place at idea: waiting to start: 1, limit: 1") {
		t.Fatalf("AC4: %v", err)
	}
	w.must(w.book.Note(cloud.OpRefused, "sto_2", map[string]string{"Reason": err.Error()}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
	w.shows(needs, "ann asked: move to idea was refused : no place at idea: waiting to start: 1, limit: 1", "Elegy")
}

func TestAC5TheActSaysWhereTheNewStoryIs(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	id := "act_" + strings.Repeat("a", 32)
	w.source.acts = []cloud.Act{{ID: id, By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}, Made: time.Now()}}
	w.must(w.book.Create("sto_1", engine.Created{Title: "Ode"}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: id}))
	w.shows("/f/fac_1/acts/"+id, "It was carried out", "sto_1 is at tray and waits for gate worthy, then for a move to idea by patron")
}
