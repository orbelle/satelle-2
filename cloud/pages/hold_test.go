package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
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

func TestActionsHoldsWhatWaitsForAPersonOrTheOrchestratorAlsoOnHoldWithAnOpenAction(t *testing.T) {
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

	const heads = " ID Title Updated "
	w.shows(needs, "Actions 3"+heads+"sto_1 Ode: patron is asked to pass it inking operator ", "sto_2 Elegy: the ink ran dry ! limbo orchestrator ", "Queue queue monday holds 1 and waits to be started by orchestrator waits orchestrator")
	w.shows(hold, "On hold 1"+heads+"sto_3 Haiku idea on hold ")
	w.has("why it is on hold", w.openedAt(hold, "s-sto_3"), "Why it waits on hold until it is taken off: no paper")
	w.shows("/f/", "Actions 1")
	w.same("AC2: ann", w.offersOpened(needs, "ann"), "Reason Yes No", "Start monday")
	w.same("AC2: ann", w.offersOpened(filter("queues/monday"), "ann"), "Start monday")
	w.shows("/f/fac_1/stories/sto_3", "Now Why it waits on hold until it is taken off: no paper")
	w.shows("/f/fac_1/stories/sto_2", "step :! limbo", "Next waits for a move to inking", "Last move the ink ran dry")

	var entered uint64
	w.book.View(func(_ engine.Applied, state engine.State) { entered = state.Items["sto_2"].EnteredBy })
	w.ask(cloud.Act{ID: idOf(1), What: cloud.ActMove, About: "sto_2", To: "inking", For: entered, Reason: "there is ink"})
	w.shows(needs+"?open=sto_2", "Claude for ann asked: move to inking waits")

	w.create("sto_5", engine.Created{Title: "Sonnet"})
	w.toLimbo("sto_5")
	_, err := w.book.Ask("sto_5", choosing, keeper)
	w.must(err)
	w.source.person = "ann"
	w.shows("/f/", "Actions 2")
	places := []string{needs, home, listed + "/sto_5"}
	before := map[string]offered{}
	for _, path := range places {
		before[path] = w.replyAt(path, "sto_5", "Choose")
	}
	w.must(w.book.Pause("sto_5", "", time.Time{}, "no light", keeper))
	w.shows(hold, "On hold 1"+heads+"sto_3 Haiku")
	w.shows("/f/", "Actions 2")
	const until = "on hold until it is taken off: no light"
	for _, path := range []string{needs, home} {
		w.shows(path, "Actions 4")
		w.has("the row of a story on hold with an open action on "+path, words(w.line(path, "s-sto_5")), "Which ink (Sonnet)", until, "decide operator")
		w.has("the view of its action from "+path, w.openedAt(path, "s-sto_5"), "Which ink", "Both cost money.", "Why it waits "+until)
	}
	w.shows(listed+"/sto_5", "Which ink", "Now Why it waits "+until)
	for _, path := range places {
		if now := w.replyAt(path, "sto_5", "Choose"); !reflect.DeepEqual(now, before[path]) {
			t.Errorf("on hold %s offers %+v, and before the hold %+v", path, now, before[path])
		}
	}
}

func asksOnHold(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.beat(working(4, "nut"))
	w.asks("sto_1", choosing)
	w.asks("sto_2", errand)
	w.must(w.book.Pause("sto_1", "", time.Time{}, "no light", keeper))
	return w
}

func (w *world) isHeld(when string) {
	w.t.Helper()
	w.lists(when, "sto_1", false)
	w.counts(when, 1, 1)
	w.has(when+" the filter On hold", w.openedAt(home+"hold", "s-sto_1"), "on hold until it is taken off: no light")
	if whoIn(w.line(home+"hold", "s-sto_1")) != engine.StandsOnHold {
		w.t.Errorf("%s it stands as %q", when, words(w.line(home+"hold", "s-sto_1")))
	}
	o := w.overview()
	if len(o.Person.Items) != 1 || o.Person.Items[0].Story != "sto_2" || len(o.OnHold.Items) != 1 || o.OnHold.Items[0].Story != "sto_1" {
		w.t.Errorf("%s the overview says %+v needs a person and %+v is on hold", when, o.Person.Items, o.OnHold.Items)
	}
}

func TestAnAnswerToAnActionOfAStoryOnHoldIsRecordedAndTheStoryStaysOnHold(t *testing.T) {
	t.Parallel()
	w := asksOnHold(t)
	w.lists("before the answer", "sto_1", true)
	w.counts("before the answer", 2, 2)
	reply := w.reader().answers("sto_1", "2")
	w.isHeld("once it is sent")
	w.has("the story once it is sent", w.openedAt(home+"hold", "s-sto_1"), "Answer answered by ann, waits for a machine: ")
	w.carries(reply)
	w.isHeld("once it is recorded")
	w.shows(listed+"/sto_1", "answered action "+fmt.Sprint(reply.For)+", Which ink: 2: Blue", "Next is on hold until it is taken off: no light")
}

func TestAnAnswerTakenBackPutsTheActionOfAStoryOnHoldUnderActionsAtOnce(t *testing.T) {
	t.Parallel()
	for when, taken := range map[string]bool{"before a machine had the answer": false, "after a machine took the answer": true} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			w := asksOnHold(t)
			r := w.reader()
			reply := r.answers("sto_1", "2")
			if taken {
				w.carries(reply)
			}
			w.isHeld("once it is answered")
			back := func(when string) {
				t.Helper()
				w.lists(when, "sto_1", true)
				w.counts(when, 2, 2)
				w.has(when+" the row", words(w.line(needs, "s-sto_1")), "Which ink", "on hold until it is taken off: no light", "operator")
				o := w.overview()
				if len(o.Person.Items) != 2 || !strings.Contains(o.Person.Items[0].What+o.Person.Items[1].What, "on hold until it is taken off: no light") || len(o.OnHold.Items) != 0 {
					t.Errorf("%s the overview says %+v needs a person and %+v is on hold", when, o.Person.Items, o.OnHold.Items)
				}
			}
			r.Follow(r.sends(opens(needs, reply.ID), "Take back", nil))
			if back("once it was pressed"); taken {
				w.carries(w.last())
				back("once a machine took it back")
			}
			w.reply("sto_1", "Choose")
		})
	}
}

func TestAnAIClientReadsAStoryOnHoldWithAnOpenActionUnderWhatNeedsAPerson(t *testing.T) {
	t.Parallel()
	w := asksOnHold(t)
	w.create("sto_3", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_3", "", time.Time{}, "no paper", keeper))
	o := w.overview()
	i := slices.IndexFunc(o.Person.Items, func(l pages.LineAnswer) bool { return l.Story == "sto_1" })
	if o.Person.Total != 2 || i < 0 || o.OnHold.Total != 1 || o.OnHold.Items[0].Story != "sto_3" {
		t.Fatalf("%+v needs a person and %+v is on hold", o.Person, o.OnHold)
	}
	w.has("what the action waits for", o.Person.Items[i].What, "on hold until it is taken off: no light", "Which ink")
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
	w.shows(home+"before/tray", "sto_2")
	w.has("why it waits", w.openedAt(home+"before/tray", "s-sto_2"), fmt.Sprintf("waits until action %d is reviewed", ids["sto_2"]))
	var reviews []engine.Action
	for id := range ids {
		reviews = append(reviews, w.start(id))
		unseen()
		w.shows("/f/fac_1/stories/"+id, "reviewing the action")
	}
	for _, a := range reviews {
		w.finish(a, engine.Failed, "there is ink", machine)
	}
	w.shows(needs, "Actions 2", "Ode: waits for the orchestrator, action", "Buy ink for sto_1", "Elegy: waits for the orchestrator, action", "Buy ink for sto_2", "tray orchestrator ")
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Release(ids[id], "it is another ink", keeper))
	}
	w.shows(needs, "Actions 2", "Buy ink for sto_1 (Ode) do operator", "sto_2 Elegy: waits for room, action", "Buy ink for sto_2: "+engine.NoRoom)
	w.shows("/f/", "Actions 1")
	w.must(w.book.Pause("sto_2", "", time.Time{}, "no light", keeper))
	waits := fmt.Sprintf("on hold until it is taken off: no light; waits for room, action %d: Buy ink for sto_2: %s", ids["sto_2"], engine.NoRoom)
	w.has("the story on hold whose answer waits for room", w.openedAt(home+"hold", "s-sto_2"), waits)
	if o := w.overview(); len(o.OnHold.Items) != 1 || o.OnHold.Items[0].What != waits {
		t.Errorf("an AI client reads on hold %+v", o.OnHold.Items)
	}
	w.must(w.book.Unpause("sto_2", "there is light", keeper))
	set.Actions.AtOnce = nil
	_, err := w.book.Apply(set, patron)
	w.must(err)
	w.shows(needs, "Actions 2", "Buy ink for sto_1 (Ode) do operator", "Buy ink for sto_2 (Elegy) do operator")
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
	w.create("sto_4", engine.Created{Title: "Ballad"})
	w.must(w.book.Pause("sto_4", "", time.Time{}, "no paper", keeper))
	for id, ends := range map[string]string{"sto_1": "sto_3 ends, which is at idea: the same ink", "sto_2": until.Format(time.RFC3339) + ": the shop is closed", "sto_4": "it is taken off: no paper"} {
		w.shows(home+"hold?open="+id, "Why it waits on hold until "+ends, "Next is on hold until "+ends)
		w.shows(listed+"/"+id, "Now Why it waits on hold until "+ends)
	}
	if page := w.page(home + "hold"); len(regexp.MustCompile(`<time (data-ago )?datetime="`+day).FindAllString(page, -1)) != 3 {
		t.Errorf("AC4: the view does not say since when all are on hold:\n%s", page)
	}
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	if got := w.openedAt(listed, "sto_1"); !strings.Contains(got, "Why it waits gate worthy") || strings.Contains(between(got, "Now", "Messages"), "the same ink") {
		t.Errorf("what is off hold still says why it was: %s", got)
	}
}

func TestTheServerStoresNoMessageFromSomebodyWhomTheFactoryDoesNotName(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	for person, stored := range map[string]int{"eve": 0, "bo": 1} {
		w.source.person, w.source.acts = person, nil
		got := w.post(offered{action: home + "acts/" + idOf(1), fields: url.Values{"what": {cloud.ActTell}, "about": {"sto_1"}, "reason": {"no paper"}}})
		if len(w.source.acts) != stored {
			t.Errorf("a message of %s is stored as %+v", person, w.source.acts)
		}
		if named := got.Code == http.StatusSeeOther; named != (stored == 1) || !named && !strings.Contains(got.Body.String(), "eve is not one of the people of this factory") {
			t.Errorf("a message of %s answers %d: %s", person, got.Code, got.Body)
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
	w.equal("before it is passed on", []string{w.ageless("before it is passed on", w.line(needs, "s-sto_1"))}, fmt.Sprintf("%d Does Ode please? decide orchestrator", question))
	w.has("before it is passed on", w.openedAt(needs, "s-sto_1"), "who :orchestrator")
	coloured("before it is passed on", false)
	w.must(w.book.Release(question, "yes It scans well.", keeper))
	w.equal("once it is passed on", []string{w.ageless("once it is passed on", w.line(needs, "s-sto_1"))}, fmt.Sprintf("%d Does Ode please? decide operator", question))
	coloured("once it is passed on", true)
}
