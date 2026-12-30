package pages_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func inboxed(t *testing.T, changes ...func(*engine.Set)) *world {
	t.Helper()
	return inboxedAt(t, time.Now, changes...)
}

func inboxedAt(t *testing.T, now func() time.Time, changes ...func(*engine.Set)) *world {
	t.Helper()
	w := newWorldAt(t, now)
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
	for _, change := range changes {
		change(set)
	}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	return w
}

func TestAC4TheViewsShowTheHeldStories(t *testing.T) {
	t.Parallel()
	const needs, tray = home + "needs", home + "before/tray"
	w := inboxed(t)
	w.shows(needs, "Nothing waits for an answer.")
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.shows(needs, "Nothing waits for an answer.")
	w.shows(tray, "tray 1", "sto_1 Ode tray backlog for ")
	w.shows(tray+"?open=sto_1", "Why it waits ", "Next waits for gate worthy, then for a move to idea by patron", "Raised by ann through the terminal,", "worthy has not judged it yet")
	w.finish(w.start("sto_1"), engine.Passed, "it is worth it", machine)
	w.must(w.book.Create("sto_2", engine.Created{Title: "Elegy", Revision: engine.Revision{ID: "rev-2"}}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web}))
	w.finish(w.start("sto_2"), engine.Failed, "it is no elegy", machine)
	w.must(w.book.Do(w.next("sto_2"), machine, ""))
	w.shows(needs, "Actions 2", "Elegy: waits ")
	w.shows(needs+"?open=sto_1", "worthy passed: it is worth it")
	w.shows(needs+"?open=sto_2", "Raised by ann through the page,", "worthy failed: it is no elegy")
	w.hides(needs, "Nothing waits for an answer.")
	w.hides(home, "tray 1", "tray 2")
	w.shows("/f/", "Actions 1")
	w.shows("/f/fac_1/stories/sto_1", "Needs a person waits for a move to idea by patron", "step :tray 1 of 5 next :idea")
	w.same("AC4: ann", w.offersOpened(needs, "ann"))
	w.same("AC4: bo", w.offersOpened(needs, "bo"))

	w.must(w.book.Move("sto_1", "idea", "", "agreed", patron))
	w.shows(needs, "Actions 1", "Elegy")
	w.hides(needs, "Ode")
	a := cloud.Act{ID: idOf(1), By: "Claude for ann", Person: "ann", What: cloud.ActMove, About: "sto_2", To: "idea", Reason: "this too", Made: time.Now()}
	w.book.View(func(_ engine.Applied, state engine.State) { a.For = state.Items["sto_2"].EnteredBy })
	w.source.acts = []cloud.Act{a}
	err := w.book.MoveSince("sto_2", a.For, a.To, "", a.Reason, patron)
	if err == nil || !strings.Contains(err.Error(), "no place at idea: waiting to start: 1, limit: 1") {
		t.Fatalf("AC4: %v", err)
	}
	w.must(w.book.Note(cloud.OpRefused, "sto_2", map[string]string{"Reason": err.Error()}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
	w.shows(needs+"?open=sto_2", "Claude for ann asked: move to idea was refused : no place at idea: waiting to start: 1, limit: 1", "Elegy")
}

func TestAC4AnAIClientReadsTheHeldStories(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	p, ctx := w.answers(), t.Context()
	for i := range 32 {
		w.create(fmt.Sprintf("sto_%d", i), engine.Created{Title: nasty(60)})
	}
	w.finish(w.start("sto_0"), engine.Failed, nasty(90), machine)
	w.must(w.book.Do(w.next("sto_0"), machine, ""))
	o, _ := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	h := o.Held.Items[0]
	if h.Story != "sto_0" || h.Step != "tray" || h.By != "ann" || h.Through != "the terminal" || h.At.IsZero() || h.Awaits != "waits for a change" || !strings.HasPrefix(h.Said, "worthy failed: ") {
		t.Errorf("AC4: %+v", h)
	}
	if o.Waits.Total != 31 || o.Person.Total != 0 {
		t.Errorf("AC4: a held story is told twice: %+v", o)
	}
	walk(w, "the held stories", func(h pages.HeldAnswer) string { return h.Story }, func(h pages.HeldAnswer) string { return "stories/" + h.Story + `"` }, func(page int) (pages.List[pages.HeldAnswer], string) {
		o, at := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, page, 1, 1, 1, 1, 1, 1, 1))
		return o.Held, at
	})
	known := map[string]string{}
	w.rests(pages.Answer{Data: o}, known)
	if !strings.Contains(known["sto_0 held"], "worthy failed: "+nasty(90)) {
		t.Errorf("AC4: the rest of the validation: %q", known["sto_0 held"])
	}
}

func TestAC5TheActSaysWhereTheNewStoryIs(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	id := "act_" + strings.Repeat("a", 32)
	w.source.acts = []cloud.Act{{ID: id, By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}, Made: time.Now()}}
	w.must(w.book.Create("sto_1", engine.Created{Title: "Ode"}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: id}))
	w.shows("/f/fac_1/acts/"+id, "It was carried out", "sto_1 is at tray and waits for gate worthy, then for a move to idea by patron")
}

func TestAReviewerThatIsAskedAgainTakesNothingFromTheVerdictThatStands(t *testing.T) {
	t.Parallel()
	clock := time.Now()
	w := inboxedAt(t, func() time.Time { return clock }, func(set *engine.Set) {
		set.Gates["worthy"] = engine.Gate{Review: "criticism", Agents: []string{"grumbler"}, AgentWait: engine.Duration(time.Minute)}
		essay := set.Workflows["essay"]
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"tray"}, To: "limbo", Gates: [][]string{{"worthy"}}})
		set.Workflows["essay"] = essay
	})
	const passed = "worthy grumbler (bards) passed"
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.work("sto_1")
	w.shows(listed+"/sto_1", passed)

	w.must(w.book.Move("sto_1", "limbo", "", "not now", patron))
	a := w.start("sto_1")
	r := a.Answer(engine.Cannot, "nothing was said")
	r.Session, r.Family, r.Unread = "ses-mute", "mutes", true
	w.must(w.book.Finish(r, machine))
	w.shows(listed+"/sto_1", passed)

	loop := engine.Loop{Book: w.book, By: machine, Worker: "desk", Every: time.Millisecond, Revisions: revisions{w.book},
		Author: func(engine.Action) (engine.Author, error) { return engine.Author{}, engine.Waits("grumbler is away") }}
	w.must(loop.Settle(t.Context()))
	clock = clock.Add(time.Minute)
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	w.must(w.book.Move("sto_1", "idea", "", "agreed", patron))
	f, _ := told[pages.FormAnswer](w)(w.answers().Form(t.Context(), "fac_1"))
	if f.Example == nil || f.Example.Story != "sto_1" {
		t.Errorf("the story that passed its first gate is no example: %+v", f)
	}
}
