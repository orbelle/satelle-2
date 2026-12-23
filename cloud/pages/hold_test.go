package pages_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var keeper = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron", engine.Orchestrator}}

func threefold(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	set.Workflows["essay"].Steps["limbo"] = engine.Step{Park: true, For: engine.ForOrchestrator}
	monday := set.Queues["monday"]
	monday.Start = "orchestrator"
	set.Queues["monday"] = monday
	_, err = w.book.Apply(set, patron)
	w.must(err)
	return w
}

func (w *world) toLimbo(id string) {
	w.t.Helper()
	w.toInking(id)
	w.finish(w.start(id), engine.Failed, "the ink ran dry", machine)
	w.must(w.book.Do(w.next(id), machine, ""))
}

func TestAC2ThreeViewsAreToldApartAndOnlyTheFirstIsCounted(t *testing.T) {
	t.Parallel()
	const needs, stopped, hold = home + "needs", home + "stopped", home + "hold"
	w := threefold(t)
	w.shows(home, "Actions 0 Nothing needs a person.", "Stopped 0 Nothing waits for the orchestrator.")
	w.shows(hold, "On hold 0 Nothing is here.")
	for id, title := range map[string]string{"sto_1": "Ode", "sto_2": "Elegy", "sto_3": "Haiku", "sto_4": "Ballad"} {
		w.create(id, engine.Created{Title: title})
	}
	w.toLimbo("sto_2")
	w.must(w.book.Pause("sto_3", "", time.Time{}, "no paper", keeper))
	w.finish(w.toPatron("sto_4"), engine.Passed, "I like it", patron)
	w.must(w.book.Do(w.next("sto_4"), machine, ""))
	w.shows(needs, "Nothing needs a person.")
	w.toPatron("sto_1")

	const heads = " ID Step Who Title Category Age "
	w.shows(needs, "Actions 1"+heads+"sto_1 inking Ode gate patron asks patron")
	w.shows(stopped, "Stopped 2"+heads+"sto_2 limbo Elegy set aside from inking: the ink ran dry", "Queue monday carries 1 queue monday holds 1 and waits to be started by orchestrator")
	w.shows(hold, "On hold 1"+heads+"sto_3 idea Haiku on hold until it is taken off: no paper")
	w.shows("/f/", "Scriptorium needs you: 1")
	w.same("AC2: ann", w.offersOpened(needs, "ann"), "Reason Yes No")
	w.same("AC2: ann", w.offersOpened(stopped, "ann"), "Reason Move to inking", "Reason Move to binned", "Start monday")
	w.same("AC2: ann", w.offers(home+"queues/monday", "ann"), "Start monday")
	w.shows("/f/fac_1/stories/sto_3", "Now on hold until it is taken off: no paper, since")
	w.hides("/f/fac_1/stories/sto_3", "You may move it")
	w.shows("/f/fac_1/stories/sto_2", "Now set aside from inking: the ink ran dry, since")
	if page := w.page("/f/fac_1/stories"); strings.Count(page, `st-park`) != 2 {
		t.Errorf("AC2: the list does not mark what is parked and what is on hold:\n%s", page)
	}

	w.post(w.form(stopped, "Move to inking"), "reason", "there is ink")
	w.shows(stopped+"?open=sto_2", "ann asked: move to inking waits")
}

func TestAnActionThatIsNotWithTheOperatorIsNotCountedForAPerson(t *testing.T) {
	t.Parallel()
	const needs, stopped = home + "needs", home + "stopped"
	var set *engine.Set
	most := 1
	w := inboxed(t, func(s *engine.Set) {
		set = s
		set.Actions = &engine.Actions{AtOnce: &most, Do: &engine.ActionReview{Agent: "grumbler", Skill: "criticism", Refusals: 1}}
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.must(w.book.Move("sto_1", "idea", "", "agreed", patron))
	w.create("sto_2", engine.Created{Title: "Elegy"})
	ids := map[string]uint64{}
	for _, id := range []string{"sto_1", "sto_2"} {
		var err error
		ids[id], err = w.book.Ask(id, engine.Call{Kind: "do", Title: "Buy ink for " + id, Reason: "it costs money", Steps: []string{"Go to the shop"}}, keeper)
		w.must(err)
	}
	unseen := func() {
		t.Helper()
		w.shows(needs, "Nothing needs a person.")
		w.hides(needs, "Buy ink")
		w.hides("/f/", "needs you")
	}
	unseen()
	w.shows(home+"before/tray", fmt.Sprintf("waits until action %d is reviewed", ids["sto_2"]))
	for id := range ids {
		a := w.start(id)
		unseen()
		w.shows("/f/fac_1/stories/"+id, "reviewing the action")
		w.finish(a, engine.Failed, "there is ink", machine)
	}
	unseen()
	w.shows(stopped, "Stopped 2", "Buy ink for sto_1", "Buy ink for sto_2")
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Release(ids[id], "it is another ink", keeper))
	}
	w.shows(needs, "Actions 1", "Buy ink for sto_1")
	w.hides(needs, "Buy ink for sto_2")
	w.shows(stopped, "Stopped 1", "Buy ink for sto_2: "+engine.NoRoom)
	w.shows("/f/", "needs you: 1")
	set.Actions.AtOnce = nil
	_, err := w.book.Apply(set, patron)
	w.must(err)
	w.shows(needs, "Actions 2", "Buy ink for sto_1", "Buy ink for sto_2")
	w.shows("/f/", "needs you: 2")
}

func TestAC2AnAIClientReadsThreeLists(t *testing.T) {
	t.Parallel()
	w := threefold(t)
	for i := range 64 {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, engine.Created{Title: nasty(20)})
		if i%2 == 0 {
			w.toLimbo(id)
		} else {
			w.must(w.book.Pause(id, "", time.Time{}, nasty(30), keeper))
		}
	}
	p, ctx := w.answers(), t.Context()
	o, _ := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	if o.Person.Total != 0 || o.Orchestrator.Total != 32 || o.OnHold.Total != 32 || o.Waits.Total != 0 {
		t.Errorf("AC2: %+v", o)
	}
	if l := o.OnHold.Items[0]; l.Since.IsZero() || !strings.HasPrefix(l.What, "on hold until it is taken off: ") {
		t.Errorf("AC4: %+v", l)
	}
	w.rests(pages.Answer{Data: o}, map[string]string{})
	id := func(l pages.LineAnswer) string { return l.Story }
	link := func(l pages.LineAnswer) string { return "stories/" + l.Story + `"` }
	walk(w, "what is for the orchestrator", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, page, 1, 1, 1))
		return o.Orchestrator, at
	})
	walk(w, "what is on hold", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, page, 1, 1))
		return o.OnHold, at
	})
}

func TestAC4TheListSaysWhatEachWaitsForAndSinceWhen(t *testing.T) {
	t.Parallel()
	w := threefold(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.create("sto_3", engine.Created{Title: "Haiku"})
	until := time.Now().Add(48 * time.Hour).UTC()
	w.must(w.book.Pause("sto_1", "sto_3", time.Time{}, "the same ink", keeper))
	w.must(w.book.Pause("sto_2", "", until, "the shop is closed", keeper))
	day := time.Now().UTC().Format("2006-01-02")
	w.shows(home+"hold", "on hold until sto_3 ends, which is at idea: the same ink", "on hold until "+until.Format(time.RFC3339)+": the shop is closed")
	if page := w.page(home + "hold"); len(regexp.MustCompile(`<time (data-ago )?datetime="`+day).FindAllString(page, -1)) != 2 {
		t.Errorf("AC4: the view does not say since when both are on hold:\n%s", page)
	}
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	w.hides(home+"hold", "the same ink")
}
