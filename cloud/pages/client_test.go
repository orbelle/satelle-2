package pages_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func idOf(n int) string { return fmt.Sprintf("act_%032x", n) }

func (w *world) told(id string) pages.ActAnswer {
	w.t.Helper()
	a, page := told[pages.ActAnswer](w)(w.answers().Act(w.t.Context(), "fac_1", id))
	if !strings.HasSuffix(page, "/f/fac_1/acts/"+id) {
		w.t.Errorf("AC5: the page of %s is %s", id, page)
	}
	return a
}

func (w *world) ask(a cloud.Act) pages.ActAnswer {
	w.t.Helper()
	got, _ := told[pages.ActAnswer](w)(w.answers().Ask(w.t.Context(), "fac_1", a))
	return got
}

func (w *world) settles(id string, do func(by engine.Actor) error) {
	w.t.Helper()
	i := slices.IndexFunc(w.source.acts, func(a cloud.Act) bool { return a.ID == id })
	by := engine.Client(w.source.acts[i].By, w.source.acts[i].Person)
	by.Place, by.Act = cloud.Web, id
	w.must(do(by))
	w.source.acts[i].Event = uint64(len(w.source.events["fac_1"]))
}

func TestAC3ThePageNamesTheClient(t *testing.T) {
	t.Parallel()
	w := filled(t)
	entered := func() uint64 {
		s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_3", 1, 1, 1))
		return s.Moves[0].For
	}()
	w.ask(cloud.Act{ID: idOf(1), What: cloud.ActMove, About: "sto_3", To: "inking", For: entered, Reason: "try again"})
	const story = "/f/fac_1/stories/sto_3"
	at := "/f/fac_1/acts/" + idOf(1)
	w.shows(at, "move to inking Claude for ann asked this at", "Reason: try again", "Take back")
	w.shows(story, "Claude for ann asked: move to inking waits , since")
	w.settles(idOf(1), func(by engine.Actor) error { return w.book.MoveSince("sto_3", entered, "inking", "", "try again", by) })
	w.shows(at, "It was carried out")
	w.shows(story, "Claude for ann asked: move to inking was carried out")
	if body := w.page(story); !strings.Contains(body, `<td data-label="By">Claude for ann</td>`) {
		t.Errorf("AC3: the ledger of the page does not name the client:\n%s", words(body))
	}
}

func TestAC5AClientIsToldWhatBecameOfItsAct(t *testing.T) {
	t.Parallel()
	w := filled(t)
	is := func(what string, got pages.ActAnswer, state, note string) {
		t.Helper()
		if got.State != state || !strings.Contains(got.Note, note) || note == "" && got.Note != "" {
			t.Errorf("AC5: %s is told %+v, and not %q with %q", what, got, state, note)
		}
	}
	story := &cloud.Story{Title: "Elegy", Tags: []string{" long ", ""}}
	is("with no prime", w.ask(cloud.Act{ID: idOf(1), What: cloud.ActNew, Story: story}), "waits for a machine", "no machine leads now")
	if held := w.source.acts[0].Story; !slices.Equal(held.Tags, []string{"long"}) {
		t.Errorf("AC1: the story is not taken as from the page: %+v", held)
	}
	w.source.hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, Serves: true}}
	is("an act that was sent", w.told(idOf(1)), "waits for a machine", "It is sent. Read this act")
	w.source.acts[0].Made = time.Now().Add(-cloud.LeaseLife - time.Second)
	is("an act that the prime leaves", w.told(idOf(1)), "waits for a machine", "the lead has not taken it. The satelle that it runs may be too old for acts of AI clients")
	w.source.acts[0].Handed, w.source.acts[0].Back = true, true
	is("an act that a machine has", w.told(idOf(1)), "is being taken back", "It is sent")
	w.source.acts[0].Back = false
	w.source.settles = func() {
		w.settles(idOf(1), func(by engine.Actor) error { return w.book.Create("sto_8", engine.Created{Title: "Elegy"}, by) })
	}
	got := w.told(idOf(1))
	if is("an act that is carried out", got, "carried out", ""); got.Story != "sto_8" || got.By != "Claude for ann" || got.What != "new story Elegy" || !strings.HasSuffix(got.Page, "/f/fac_1/stories/sto_8") {
		t.Errorf("AC5: it is told %+v", got)
	}
	w.ask(cloud.Act{ID: idOf(2), What: cloud.ActNew, Story: &cloud.Story{Title: "Far", Repository: "moon"}})
	w.settles(idOf(2), func(by engine.Actor) error {
		return w.book.Note(cloud.OpRefused, "", map[string]string{"Reason": "there is no moon"}, by)
	})
	if got := w.told(idOf(2)); got.State != "refused" || got.Reason != "there is no moon" {
		t.Errorf("AC5: a refusal is told as %+v", got)
	}
	w.ask(cloud.Act{ID: idOf(3), What: cloud.ActNew, Story: story})
	back, _ := told[pages.ActAnswer](w)(w.answers().Retract(t.Context(), "fac_1", idOf(3)))
	is("an act that was taken back", back, "taken back", "")

	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1))
	if len(s.Asks) != 1 || s.Asks[0].Gate != "patron" || !s.Asks[0].Person || s.NoChange == "" || s.ChangeFor != 0 {
		t.Fatalf("AC1: what may be done with sto_1 is %+v", s)
	}
	yes := cloud.Act{ID: idOf(4), What: cloud.ActAnswer, About: "sto_1", For: s.Asks[0].For, Answer: cloud.Yes, Reason: "it rains"}
	is("an answer", w.ask(yes), "waits for the person", "Give them the address under page")
	w.shows("/f/fac_1/stories/sto_1", "Claude for ann proposes: answer yes waits for a person , since")
	w.shows("/f/fac_1/needs?open=sto_1", "Claude for ann proposes: answer yes waits for a person , since")
	if strings.Contains(w.page("/f/fac_1/acts/"+idOf(4)), "http-equiv") {
		t.Error("AC4: the page that a person fills in loads itself again")
	}
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	if got := w.told(idOf(4)); got.State != "refused" || !strings.Contains(got.Reason, "sto_1 is now at binned") {
		t.Errorf("AC5: a proposal for a step that was left is told as %+v", got)
	}
	w.hides("/f/fac_1/acts/"+idOf(4), "Confirm")
	for _, id := range []string{idOf(9), "act_1", "", "sto_1"} {
		if _, err := w.answers().Act(t.Context(), "fac_1", id); err == nil || !strings.Contains(err.Error(), "There is no such act") {
			t.Errorf("AC5: the act %q that nobody sent: %v", id, err)
		}
	}
}

func TestAClientIsToldThatAFactoryTakesNoRequests(t *testing.T) {
	t.Parallel()
	w := filled(t)
	_, err := w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(1), What: cloud.ActRequest, Story: &cloud.Story{Text: "An ode, please."}})
	if err == nil || !strings.Contains(err.Error(), "this factory names no workflow for requests") || len(w.source.acts) != 0 {
		t.Errorf("the client is told %v, and %d acts are sent", err, len(w.source.acts))
	}
	w.apply(func(set *engine.Set) { set.Requests = &engine.Requests{Workflow: "essay"} })
	_, err = w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(1), What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: "One gate less, please."}})
	if err == nil || !strings.Contains(err.Error(), "does not keep requests about the process apart") || len(w.source.acts) != 0 {
		t.Errorf("of a request about the process the client is told %v, and %d acts are sent", err, len(w.source.acts))
	}
}

func TestAC4WhatIsForAPersonAloneIsWhatTheWorkflowSays(t *testing.T) {
	t.Parallel()
	w := filled(t)
	moves := func(id string) (said []string, entered uint64) {
		t.Helper()
		s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", id, 1, 1, 1))
		for _, m := range s.Moves {
			said, entered = append(said, fmt.Sprint(m.To, " ", m.Person)), m.For
		}
		return said, entered
	}
	got, entered := moves("sto_3")
	if !slices.Equal(got, []string{"inking false", "binned true"}) {
		t.Errorf("AC4: the moves of sto_3 are %v", got)
	}
	for n, c := range []struct {
		act      cloud.Act
		proposed bool
	}{
		{cloud.Act{What: cloud.ActMove, About: "sto_3", To: "binned", For: entered}, true},
		{cloud.Act{What: cloud.ActMove, About: "sto_3", To: "inking", For: entered}, false},
		{cloud.Act{What: cloud.ActMove, About: "sto_3", To: "binned", For: entered - 1}, false},
		{cloud.Act{What: cloud.ActMove, About: "sto_3", To: "nowhere", For: entered}, false},
		{cloud.Act{What: cloud.ActStart, About: "monday"}, true},
		{cloud.Act{What: cloud.ActStart, About: "tuesday"}, false},
	} {
		c.act.ID = idOf(n)
		w.ask(c.act)
		if a := w.source.acts[len(w.source.acts)-1]; a.ID != c.act.ID || a.Waiting() != c.proposed {
			t.Errorf("AC4: %+v is kept as %+v", c.act, a)
		}
	}
	w.shows(home+"queues/monday", "Claude for ann proposes: start monday waits for a person")
	w.source.person = "bo"
	if got, _ := moves("sto_3"); !slices.Equal(got, []string{"inking false"}) {
		t.Errorf("AC4: a client of bo, who has no role, is offered %v", got)
	}
	w.source.person = "eve"
	if got, _ := moves("sto_3"); got != nil {
		t.Errorf("AC1: a client of somebody whom the factory does not name is offered %v", got)
	}
}

func TestAC7TheFormHoldsAnExampleThatPassed(t *testing.T) {
	t.Parallel()
	w := filled(t)
	form := func() pages.FormAnswer {
		t.Helper()
		f, _ := told[pages.FormAnswer](w)(w.answers().Form(t.Context(), "fac_1"))
		return f
	}
	example := func(what, want string) {
		t.Helper()
		got := ""
		f := form()
		if f.Example != nil {
			got = f.Example.Story
		}
		if got != want || (f.Note == "") != (want != "") {
			t.Errorf("AC7: %s the example is %q and not %q, with %q", what, got, want, f.Note)
		}
	}
	example("at first", "sto_4")
	f := form()
	if e := f.Example; e.Title != "Ballad" || e.Category != "verse" {
		t.Errorf("AC7: the example is %+v", e)
	}
	if len(f.First) != 1 || f.First[0].Workflow != "essay" || f.First[0].Step != "idea" || !slices.Equal(f.First[0].Gates, []string{"worthy"}) || !slices.Contains(f.Categories.Items, "prose") || !slices.Contains(f.Tags.Items, "mood:wet") {
		t.Errorf("AC7: the form is %+v", f)
	}
	w.must(w.book.Do(w.offer(), patron, ""))
	w.work("tsk_1")
	example("after a task", "sto_4")
	_, err := w.book.Tag([]string{"sto_4"}, []string{"epic:rain"}, nil, "", engine.Client("ann", "ann"))
	w.must(err)
	example("after the newest was tagged", "sto_4")
	w.must(w.book.Describe("sto_4", "verse", nil, patron))
	example("after the newest was reworded", "sto_3")

	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.Repositories = []string{"attic"}
	essay := set.Workflows["essay"]
	idea := essay.Steps["idea"]
	idea.When = engine.When{Category: "verse"}
	essay.Steps["idea"] = idea
	_, err = w.book.Apply(set, patron)
	w.must(err)
	example("with another first step", "")
	if got := form().Repositories.Items; !slices.Equal(got, []string{"attic"}) {
		t.Errorf("AC7: the repositories are %v", got)
	}
	w.create("sto_6", engine.Created{Title: "Passed", Category: "verse"})
	w.work("sto_6")
	w.start("sto_6")
	w.create("sto_7", engine.Created{Title: "Skipped", Category: "prose"})
	w.start("sto_7")
	example("after a story that skipped the step", "sto_6")
	set.Gates["worthy"] = engine.Gate{Command: "scale"}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	example("with another gate", "")
	if e := w.source.events["fac_1"]; e[len(e)-1].ActorKind != ledger.KindPerson {
		t.Errorf("the ledger ends with %+v", e[len(e)-1])
	}
}

func TestTheFormSaysThatStoriesAreStillBeingReadWhenItFindsNoExampleYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.create("sto_old", engine.Created{Title: "Ballad"})
		w.work("sto_old")
		w.start("sto_old")
		w.must(w.book.Move("sto_old", "binned", "", "no", patron))
		for i := range 30 {
			w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Title: "Draft"})
		}
		for i := range 30 {
			w.must(w.book.Move(fmt.Sprintf("sto_%02d", i), "binned", "", "no", patron))
		}
		sent := w.watched()
		w.lacks()
		subjects(sent)
		form := func() pages.FormAnswer {
			t.Helper()
			a, err := w.handler.(*pages.Pages).Form(t.Context(), "fac_1")
			w.must(err)
			return a.Data.(pages.FormAnswer)
		}
		if f := form(); f.Example != nil || f.Note != "Stories are still being read, so there is no example yet." {
			t.Errorf("before the filling the example is %+v, with %q", f.Example, f.Note)
		}
		if stories, atOnce := storiesIn(subjects(sent)); stories != 20 || atOnce > 5 {
			t.Errorf("the form reads the events of %d stories, and of %d at once", stories, atOnce)
		}
		w.must(w.source.settled(t.Context()))
		if f := form(); f.Example == nil || f.Example.Story != "sto_old" || f.Note != "" {
			t.Errorf("after the filling the example is %+v, with %q", f.Example, f.Note)
		}
	})
}

func TestAC7TheExampleOfAFactoryWithAnInboxPassedTheGatesThere(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	example := func(what, want string) {
		t.Helper()
		f, _ := told[pages.FormAnswer](w)(w.answers().Form(t.Context(), "fac_1"))
		got := ""
		if f.Example != nil {
			got = f.Example.Story
		}
		if got != want || !slices.Equal(f.First[0].Gates, []string{"worthy"}) {
			t.Errorf("AC7: %s the example is %q and not %q: %+v", what, got, want, f)
		}
	}
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.work("sto_1")
	example("while it is held", "")
	w.must(w.book.Move("sto_1", "idea", "", "agreed", patron))
	example("after it was let in", "sto_1")
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.work("sto_2")
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	example("after the next was binned", "sto_1")
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	w.create("sto_3", engine.Created{Title: "Epic"})
	w.finish(w.start("sto_3"), engine.Failed, "too long", machine)
	w.must(w.book.Move("sto_3", "idea", "", "all the same", patron))
	example("after one that failed was let in", "sto_1")
}

func TestAC3AC4AHeldStoryNamesItsClientAndWaitsForThePerson(t *testing.T) {
	t.Parallel()
	const needs = "/f/fac_1/needs"
	w := inboxed(t)
	w.ask(cloud.Act{ID: idOf(1), What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}})
	w.settles(idOf(1), func(by engine.Actor) error {
		return w.book.Create("sto_1", engine.Created{Title: "Ode", Revision: engine.Revision{ID: "rev-1"}}, by)
	})
	w.shows(home+"before/tray?open=sto_1", "Raised by Claude for ann through an AI client,")
	w.work("sto_1")
	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1))
	i := slices.IndexFunc(s.Moves, func(m pages.MoveAnswer) bool { return m.To == "idea" })
	if i < 0 || !s.Moves[i].Person {
		t.Fatalf("AC4: the moves are %+v", s.Moves)
	}
	if got := w.ask(cloud.Act{ID: idOf(2), What: cloud.ActMove, About: "sto_1", To: "idea", For: s.Moves[i].For}); got.State != "waits for the person" || !strings.Contains(got.Note, "they run satelle move at a terminal") {
		t.Errorf("AC4: %+v", got)
	}
	w.shows(needs+"?open=sto_1", "Claude for ann proposes: move to idea waits for a person")
}

func TestAC1AClientIsOfferedTheRouteOutOfAnEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	essay := set.Workflows["essay"]
	essay.Routes = append(essay.Routes, engine.Route{From: []string{"binned"}, To: "idea"})
	set.Workflows["essay"] = essay
	_, err = w.book.Apply(set, patron)
	w.must(err)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1))
	if len(s.Moves) != 1 || s.Moves[0].To != "idea" || s.Moves[0].For == 0 || s.Moves[0].Person || len(s.Asks) != 0 || s.ChangeFor != 0 {
		t.Errorf("AC1: what may be done with a story that has ended is %+v", s)
	}
}
