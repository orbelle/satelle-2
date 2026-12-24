package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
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

func TestActionsHoldsWhatWaitsForAPersonOrTheOrchestratorAndNotWhatIsOnHold(t *testing.T) {
	t.Parallel()
	const needs, hold = home + "needs", home + "hold"
	w := threefold(t)
	w.shows(home, "Actions 0 Nothing waits for an answer.")
	w.equal("the parts of Active with nothing in them", headsOf(w.page(home)), "Actions 0", "Running 0", "Next 0")
	w.shows(home, "Nothing runs.", "Nothing comes next.")
	w.shows(hold, "On hold 0", "Nothing fits.")
	for id, title := range map[string]string{"sto_1": "Ode", "sto_2": "Elegy", "sto_3": "Haiku", "sto_4": "Ballad"} {
		w.create(id, engine.Created{Title: title})
	}
	w.shows(needs, "Nothing waits for an answer.")
	w.toLimbo("sto_2")
	w.must(w.book.Pause("sto_3", "", time.Time{}, "no paper", keeper))
	w.finish(w.toPatron("sto_4"), engine.Passed, "I like it", patron)
	w.must(w.book.Do(w.next("sto_4"), machine, ""))
	w.toPatron("sto_1")

	const heads = " ID Step Who Title Category Age "
	w.shows(needs, "Actions 3"+heads+"sto_1 inking operator gate patron asks patron Ode", "sto_2 limbo orchestrator set aside from inking: the ink ran dry Elegy", "Queue orchestrator queue monday holds 1 and waits to be started by orchestrator carries 1")
	w.shows(hold, "On hold 1"+heads+"sto_3 idea Haiku on hold until it is taken off: no paper")
	w.shows("/f/", "Actions 3")
	w.same("AC2: ann", w.offersOpened(needs, "ann"), "Reason Yes No", "Start monday")
	w.same("AC2: ann", w.offers(home+"queues/monday", "ann"), "Start monday")
	w.shows("/f/fac_1/stories/sto_3", "Now on hold until it is taken off: no paper, since")
	w.hides("/f/fac_1/stories/sto_3", "You may move it")
	w.shows("/f/fac_1/stories/sto_2", "Now set aside from inking: the ink ran dry, since")
	if page := w.page("/f/fac_1/stories"); strings.Count(page, `st-park`) != 1 {
		t.Errorf("AC2: the list does not mark what is on hold alone:\n%s", page)
	}

	w.post(w.form(listed+"/sto_2", "Move to inking"), "reason", "there is ink")
	w.shows(needs+"?open=sto_2", "ann asked: move to inking waits")
}

func TestAReviewedActionStandsUnderActionsWithWhomItWaitsFor(t *testing.T) {
	t.Parallel()
	const needs = home + "needs"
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
		w.shows(needs, "Nothing waits for an answer.")
		w.hides(needs, "Buy ink")
		w.shows("/f/", "Actions 0")
	}
	unseen()
	w.shows(home+"before/tray", fmt.Sprintf("waits until action %d is reviewed", ids["sto_2"]))
	var reviews []engine.Action
	for id := range ids {
		reviews = append(reviews, w.start(id))
		unseen()
		w.shows("/f/fac_1/stories/"+id, "reviewing the action")
	}
	for _, a := range reviews {
		w.finish(a, engine.Failed, "there is ink", machine)
	}
	w.shows(needs, "Actions 2", "orchestrator waits for the orchestrator, action", "Buy ink for sto_1 Ode", "Buy ink for sto_2 Elegy")
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Release(ids[id], "it is another ink", keeper))
	}
	w.shows(needs, "Actions 2", "do operator Buy ink for sto_1 Ode", "sto_2 tray orchestrator waits for room, action", "Buy ink for sto_2: "+engine.NoRoom+" Elegy")
	w.shows("/f/", "Actions 2")
	set.Actions.AtOnce = nil
	_, err := w.book.Apply(set, patron)
	w.must(err)
	w.shows(needs, "Actions 2", "do operator Buy ink for sto_1 Ode", "do operator Buy ink for sto_2 Elegy")
	w.shows("/f/", "Actions 2")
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
	o, _ := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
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
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, page, 1, 1, 1, 1))
		return o.Orchestrator, at
	})
	walk(w, "what is on hold", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, page, 1, 1, 1))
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
	w.create("sto_4", engine.Created{Title: "Ballad"})
	w.must(w.book.Pause("sto_4", "", time.Time{}, "no paper", keeper))
	for id, ends := range map[string]string{"sto_1": "sto_3 ends, which is at idea: the same ink", "sto_2": until.Format(time.RFC3339) + ": the shop is closed", "sto_4": "it is taken off: no paper"} {
		w.shows(home+"hold?open="+id, "Next is on hold until "+ends)
		w.shows(listed+"/"+id, "Now on hold until "+ends)
	}
	if page := w.page(home + "hold"); len(regexp.MustCompile(`<time (data-ago )?datetime="`+day).FindAllString(page, -1)) != 3 {
		t.Errorf("AC4: the view does not say since when all are on hold:\n%s", page)
	}
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	w.hides(home+"hold", "the same ink")
}

func TestAnOpenStoryOffersHoldOrTakeOffHoldAndATaskOrEndedStoryNeither(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.create("sto_held", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_held", "", time.Time{}, "no paper", keeper))
	w.create("sto_gone", engine.Created{Title: "Elegy"})
	w.must(w.book.Move("sto_gone", "binned", "", "no", patron))
	w.must(w.book.Do(w.offer(), patron, ""))
	for id, last := range map[string]string{"sto_1": "Reason Hold", "sto_2": "Reason Hold", "sto_3": "Reason Hold", "sto_held": "Reason Take off hold", "sto_gone": "", "tsk_1": ""} {
		row := opens(listed+"?ended=1", id)
		if id == "tsk_1" {
			row = opens(listed+"?kind=task", id)
		}
		if !strings.Contains(w.page(row), `<tr class="detail">`) {
			t.Errorf("%s does not open %s", row, id)
		}
		for _, path := range []string{listed + "/" + id, row} {
			last := last
			if path == row && (id == "sto_1" || id == "sto_3") {
				last = ""
			}
			for _, person := range []string{"ann", "bo"} {
				got := slices.DeleteFunc(w.offers(path, person), func(text string) bool { return text == "Reason Yes No" })
				at := slices.IndexFunc(got, func(text string) bool { return strings.HasSuffix(strings.ToLower(text), "hold") })
				switch {
				case last == "" && at >= 0:
					t.Errorf("%s offers %s %q", path, person, got)
				case last != "" && (at != len(got)-1 || got[at] != last):
					t.Errorf("%s offers %s %q, and not %q as the last", path, person, got, last)
				case id == "sto_held" && len(got) != 1:
					t.Errorf("%s offers %s %q for a story on hold", path, person, got)
				}
			}
			w.same(path+" for eve, whom the factory does not name", w.offers(path, "eve"))
		}
	}
}

func TestAHoldIsSentOnlyWithAReasonAndTakingItOffNeedsNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	const story, row = listed + "/sto_1", listed + "?open=sto_1"
	field := regexp.MustCompile(`<input name="reason"[^>]* required>`)
	if !field.MatchString(w.page(story)) || !field.MatchString(w.page(row)) {
		t.Error("the page lets a hold be sent without a reason")
	}
	hold := w.form(story, "Hold")
	for _, reason := range []string{"", "  "} {
		if got := w.post(hold, "reason", reason); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "A hold needs a reason.") {
			t.Errorf("a hold with the reason %q answers %d: %s", reason, got.Code, got.Body)
		} else if got.Header().Get("Set-Cookie") != "" || got.Header().Get("Location") != "" {
			t.Errorf("a hold that was not sent is remembered, or leads away: %v", got.Header())
		}
	}
	if len(w.source.acts) != 0 {
		t.Fatalf("a hold without a reason is stored: %+v", w.source.acts)
	}
	for range 2 {
		if got := w.post(hold, "reason", "no paper"); got.Code != http.StatusSeeOther {
			t.Errorf("a hold with a reason answers %d: %s", got.Code, got.Body)
		}
	}
	if len(w.source.acts) != 1 || w.source.acts[0].What != cloud.ActHold || w.source.acts[0].About != "sto_1" || w.source.acts[0].Reason != "no paper" {
		t.Fatalf("one form that is sent twice is %+v", w.source.acts)
	}
	w.shows(story, "ann asked: hold waits")
	w.shows(home+"start/idea?open=sto_1", "ann asked: hold waits")

	w.must(w.book.Pause("sto_1", "", time.Time{}, "no paper", keeper))
	if page := w.page(story); field.MatchString(page) || !strings.Contains(page, `<input name="reason"`) {
		t.Error("the page does not leave the reason of taking off a hold to the person")
	}
	for _, reason := range []string{"", "there is paper"} {
		w.source.acts = nil
		if got := w.post(w.form(story, "Take off hold"), "reason", reason); got.Code != http.StatusSeeOther {
			t.Errorf("taking off a hold with the reason %q answers %d: %s", reason, got.Code, got.Body)
		}
		if len(w.source.acts) != 1 || w.source.acts[0].What != cloud.ActUnhold || w.source.acts[0].About != "sto_1" || w.source.acts[0].Reason != reason {
			t.Errorf("taking off a hold with the reason %q is %+v", reason, w.source.acts)
		}
	}
	w.shows(story, "ann asked: take off hold waits")
}

func TestTheServerStoresNoHoldFromSomebodyWhomTheFactoryDoesNotName(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	for _, person := range []string{"eve", "bo"} {
		w.source.person = person
		for i, what := range []string{cloud.ActHold, cloud.ActUnhold} {
			w.source.acts = nil
			got := w.post(offered{action: home + "acts/" + idOf(i+1), fields: url.Values{"what": {what}, "about": {"sto_1"}, "reason": {"no paper"}}})
			if person == "bo" {
				if got.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
					t.Errorf("%s of bo answers %d, and stored is %+v", what, got.Code, w.source.acts)
				}
			} else if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "eve is not one of the people of this factory") || len(w.source.acts) != 0 {
				t.Errorf("%s of eve answers %d %s, and stored is %+v", what, got.Code, got.Body, w.source.acts)
			}
		}
	}
}

func TestTheQuestionOfAGateNamesTheOrchestratorUntilItIsPassedOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Actions = &engine.Actions{First: engine.ForOrchestrator}
		set.People = map[string][]string{"ann": {"patron"}}
		gate := set.Gates["patron"]
		gate.Question, gate.Yes, gate.No = "Does {title} please?", "It is printed.", "It is written again."
		set.Gates["patron"] = gate
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toPatron("sto_1")
	question := uint64(len(w.source.events["fac_1"]))
	const amber = `<dd class="tone-waiting">1</dd>`
	coloured := func(when string, want bool) {
		t.Helper()
		if tile := w.tiles()["Scriptorium"]; strings.Contains(tile, amber) != want {
			t.Errorf("%s Actions on the tile is in amber: %t\n%s", when, !want, tile)
		}
		if entry := between(w.page(home), `/needs"`, "</a>"); strings.Contains(entry, "tone-waiting") != want {
			t.Errorf("%s Actions in the menu is in amber: %t\n%s", when, !want, entry)
		}
	}
	w.has("before it is passed on", words(w.line(needs, "s-sto_1")), fmt.Sprintf("%d decide orchestrator Does Ode please? Ode", question))
	w.has("before it is passed on", w.openedAt(needs, "s-sto_1"), "who :orchestrator")
	coloured("before it is passed on", false)
	w.must(w.book.Release(question, "yes It scans well.", keeper))
	w.has("once it is passed on", words(w.line(needs, "s-sto_1")), fmt.Sprintf("%d decide operator Does Ode please? Ode", question))
	coloured("once it is passed on", true)
}
