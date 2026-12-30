package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const inkQuestion = "Shall it dry? The ink is fresh."

func asking(set *engine.Set) {
	set.Workflows["essay"].Steps["limbo"] = engine.Step{Park: true, For: engine.ForPerson, Answers: []engine.StepAnswer{
		{Title: "Dry it", Follows: "The scribe goes on.", To: engine.Prior}, {Title: "Burn it", Follows: "Nothing is left of it.", To: "binned"}}}
}

func asksEverywhere(t *testing.T) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) {
		set.People["bo"] = nil
		asking(set)
		essay := set.Workflows["essay"]
		essay.Steps["cove"] = engine.Step{Park: true, Answers: []engine.StepAnswer{{Title: "Bring it home", Follows: "It is inked again.", To: "inking"}}}
		essay.Steps["porch"] = engine.Step{Gates: [][]string{{"wall"}}, Answers: []engine.StepAnswer{{Title: "Take it in", Follows: "It waits for its turn.", To: "idea"}}}
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"idea"}, To: "cove"}, engine.Route{From: []string{"idea"}, To: "limbo"}, engine.Route{From: []string{"cove"}, To: "inking", By: []string{"patron"}})
		set.Workflows["essay"] = essay
	})
	w.asks("sto_action", choosing)
	for _, id := range []string{"sto_gate", "sto_limbo", "sto_cove", "sto_queue"} {
		w.raise(id)
	}
	w.finish(w.toPatron("sto_queue"), engine.Passed, "I like it", patron)
	w.start("sto_queue")
	w.toPatron("sto_gate")
	w.must(w.book.Move("sto_limbo", "limbo", "", inkQuestion, patron))
	w.must(w.book.Move("sto_cove", "cove", "", "The cove is full.", patron))
	w.create("sto_porch", engine.Created{Title: "Title of sto_porch"})
	w.work("sto_porch")
	return w
}

func stays(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.staffed, w.source.person = true, "ann"
	w.apply(func(set *engine.Set) {
		ruled(set)
		set.Gates["wall"] = engine.Gate{Command: "wall"}
		set.Workflows["custom"].Steps["said"] = engine.Step{Gates: [][]string{{"wall"}}}
	})
	w.create("sto_stays", engine.Created{Title: "Fewer rules", Category: "custom", Repository: "desk"})
	w.finish(w.start("sto_stays"), engine.Failed, "it names no rule", machine)
	w.must(w.book.Do(w.next("sto_stays"), machine, ""))
	return w
}

func (w *world) entered(id string) (event uint64) {
	w.book.View(func(_ engine.Applied, s engine.State) { event = s.Items[id].EnteredBy })
	return event
}

func buttonsOf(detail string) (texts []string) {
	for _, form := range aReply.FindAllStringSubmatch(detail, -1) {
		for _, b := range aButton.FindAllStringSubmatch(form[2], -1) {
			texts = append(texts, b[4])
		}
	}
	return texts
}

func TestEveryItemForTheOperatorShowsWhatIsAskedAndItsAnswersWhenOpened(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	for key, c := range map[string]struct {
		asks    []string
		buttons []string
	}{
		"s-sto_action": {[]string{"Which ink", "Black It is dear."}, []string{"Choose", "None of these", "Send back"}},
		"s-sto_gate":   {[]string{"Does \"Title of sto_gate\" pass gate patron at step inking?"}, []string{"Yes", "No"}},
		"s-sto_limbo":  {[]string{"Shall it dry?", inkQuestion, "Dry it The scribe goes on.", "Burn it Nothing is left of it."}, []string{"Dry it", "Burn it"}},
		"s-sto_cove":   {[]string{"The cove is full.", "Bring it home It is inked again."}, []string{"Bring it home"}},
		"s-sto_porch":  {[]string{"waits for a move to idea by patron", "Take it in It waits for its turn."}, []string{"Take it in"}},
		"queue-monday": {[]string{"queue monday holds 1 and waits to be started by person", "Start monday"}, nil},
	} {
		w.has("the closed "+key, words(w.line(needs, key)), " operator ")
		detail := w.viewed(needs, key)
		w.has("the opened "+key, words(detail), c.asks...)
		w.equal("the buttons of "+key, buttonsOf(detail), c.buttons...)
		if key == "queue-monday" && len(forms(detail)) != 1 {
			t.Errorf("the queue cannot be started: %s", words(detail))
		}
	}
	w = stays(t)
	for _, text := range []string{w.openedAt(needs, "s-sto_stays"), words(w.page(listed + "/sto_stays"))} {
		w.has("a story that stays until it changes", text, "it names no rule", "This cannot be answered here.", "satelle story revise sto_stays FILE", "Or use Change it on the page of the story")
	}
}

func TestAParkedStepIsAnsweredWithOnePressInTheWordsOfItsProcess(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	n := w.entered("sto_limbo")
	for _, path := range []string{needs, home, filter(engine.InActions)} {
		o := w.replyAt(path, "sto_limbo", "Burn it")
		w.source.acts = nil
		if sent := w.post(o); sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
			t.Fatalf("one press is answered with %d, and sent %+v", sent.Code, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != cloud.ActReply || a.About != "sto_limbo" || a.For != n || a.Answer != "2" || a.Reason != "" {
			t.Errorf("it sent %+v", a)
		}
		detail := w.viewed(needs, "s-sto_limbo")
		w.has("the row while its answer waits", words(detail), fmt.Sprintf("ann asked: answer action %d, Shall it dry?: 2: Burn it waits", n))
		if got := buttonsOf(detail); len(got) != 0 {
			t.Errorf("it can be answered a second time with %q", got)
		}
		w.source.acts = nil
	}
	w.has("the page of the story", words(w.page(listed+"/sto_limbo")), "Needs a person Shall it dry?", "It may be left empty Dry it Burn it")
	w.has("the page of a story before the backlog", words(w.page(listed+"/sto_porch")), "Needs a person waits for a move to idea by patron", "It may be left empty Take it in")
	w.must(w.book.Reply(n, "2", "it is dull", patron))
	w.has("the history", words(w.page(listed+"/sto_limbo")), fmt.Sprintf("answered action %d, Shall it dry?: 2: Burn it, which moved it to binned it is dull", n))
}

func TestWhoMayNotAnswerReadsTheQuestionAndWhoCan(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	for key, c := range map[string]struct{ asks, who string }{
		"s-sto_action": {"Which ink", "ann, bo"},
		"s-sto_gate":   {"Does \"Title of sto_gate\" pass gate patron at step inking?", "ann"},
		"s-sto_limbo":  {"Shall it dry?", "ann, bo"},
		"s-sto_cove":   {"Bring it home It is inked again.", "ann"},
		"s-sto_porch":  {"Take it in It waits for its turn.", "ann"},
		"queue-monday": {"queue monday holds 1", "ann, bo"},
	} {
		detail := w.viewAs("eve", needs, key)
		w.has(key+" for eve", words(detail), c.asks, "Who can answer: "+c.who)
		if strings.Contains(detail, "<form") {
			t.Errorf("eve is offered a form for %s: %s", key, words(detail))
		}
	}
	bo := w.viewAs("bo", needs, "s-sto_limbo")
	w.equal("bo, whom the route to the bin leaves out", buttonsOf(bo), "Dry it")
	w.has("what bo reads", words(bo), "Burn it Nothing is left of it.")

	roles := func(set *engine.Set) {
		asking(set)
		set.Roles = map[string][]string{"patron": {engine.RightSee, engine.RightChange, engine.RightAnswer, engine.RightManage}, "clerk": {engine.RightSee, engine.RightChange}}
		set.People = map[string][]string{"ann": {"patron"}, "bo": {"clerk"}}
	}
	w = newWorld(t)
	w.apply(roles)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toLimbo("sto_1")
	w.source.staffed, w.source.person = true, "bo"
	w.has("the question for a clerk", words(w.viewed(needs, "s-sto_1")), "the ink ran dry")
	sent := w.post(offered{home + "acts/" + idOf(1), url.Values{"what": {cloud.ActReply}, "about": {"sto_1"}, "for": {fmt.Sprint(w.entered("sto_1"))}, "answer": {"1"}}, ""})
	if sent.Code != http.StatusForbidden || len(w.source.acts) != 0 {
		t.Errorf("the answer of a clerk is answered with %d, and sent %+v", sent.Code, w.source.acts)
	}
}

func TestAParkedStepWithoutAnswersNamesTheCommandThatDecides(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		asking(set)
		limbo := set.Workflows["essay"].Steps["limbo"]
		limbo.Answers = nil
		set.Workflows["essay"].Steps["limbo"] = limbo
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toLimbo("sto_1")
	const cannot = "This cannot be answered here. A command at a terminal decides it: satelle move sto_1 inking satelle move sto_1 binned"
	for _, text := range []string{w.openedAt(needs, "s-sto_1"), words(w.page(listed + "/sto_1"))} {
		w.has("a step without answers", text, "the ink ran dry", cannot)
	}
	w.has("what eve reads", words(w.as("eve", opens(needs, "s-sto_1"))), "Who can answer: ann, bo", cannot)
}

func TestAStepThatAsksStillSaysThatAFaultStoppedTheWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		asking(set)
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toLimbo("sto_1")
	for _, path := range []string{home, needs, listed} {
		w.has("the closed row on "+path, words(w.line(path, "s-sto_1")), "sto_1 the ink ran dry (Ode) ! limbo operator ")
	}
	w.equal("the buttons of a story that a fault stopped", buttonsOf(w.viewed(needs, "s-sto_1")), "Dry it", "Burn it")
}

func TestTheRowsOfTheListsOfferNoAnswerUntilTheyAreOpened(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	for _, path := range []string{home, needs, listed} {
		rows := rowsOf(w.page(path))
		for _, key := range []string{"s-sto_action", "s-sto_gate", "s-sto_limbo", "s-sto_cove", "s-sto_porch", "queue-monday"} {
			row, there := rows[key]
			if !there || strings.Contains(row, "<form") || strings.Contains(row, `type="submit"`) || strings.Contains(row, "Dry it") {
				t.Errorf("%s of %s is there %t, and offers an answer: %s", key, path, there, row)
			}
		}
	}
}

func TestAnAnswerAtAParkedStepIsTakenBackUntilAMachineHasIt(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	w.source.beat(working(4, "nut"))
	n := w.entered("sto_limbo")
	if sent := w.post(w.reply("sto_limbo", "Dry it"), "reason", "gently"); sent.Code != http.StatusSeeOther {
		t.Fatalf("the answer is answered with %d", sent.Code)
	}
	a := w.source.acts[0]
	if _, listed := rowsOf(w.page(needs))["s-sto_limbo"]; listed {
		t.Error("the answered question is still under Actions")
	}
	back := home + "acts/" + a.ID + "/back"
	if body := w.page(opens(needs, a.ID)); !strings.Contains(body, back) || !strings.Contains(words(body), "Shall it dry?: 1: Dry it") {
		t.Fatalf("the answer cannot be taken back: %s", words(body))
	}
	if got := w.post(offered{back, url.Values{}, ""}); got.Code != http.StatusSeeOther {
		t.Fatalf("taking it back is answered with %d: %s", got.Code, got.Body)
	}
	w.equal("the buttons after it was taken back", buttonsOf(w.viewed(needs, "s-sto_limbo")), "Dry it", "Burn it")

	w.source.acts = nil
	w.post(w.reply("sto_limbo", "Dry it"))
	a = w.source.acts[0]
	w.must(w.book.Reply(n, a.Answer, a.Reason, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron"}, Place: cloud.Web, Act: a.ID}))
	w.source.acts[0].Event, w.source.acts[0].Handed = uint64(len(w.source.events["fac_1"])), true
	if body := w.page(home + "acts/" + a.ID); strings.Contains(body, back) || !strings.Contains(words(body), "was carried out") {
		t.Errorf("an answer that moved the story can be taken back: %s", words(body))
	}
}

func wordless(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		essay := set.Workflows["essay"]
		essay.Steps["idea"] = engine.Step{Person: "patron", Pass: "inking", Fail: "limbo"}
		essay.Steps["inking"] = engine.Step{Gates: [][]string{{"patron"}, {"critic"}}, Queue: "monday", Pass: "printed", Fail: "limbo"}
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	return w
}

func (w *world) asksNow(id string, a engine.Action) (number uint64) {
	w.t.Helper()
	w.book.View(func(_ engine.Applied, s engine.State) {
		for _, open := range s.Items[id].Open {
			if open.Gate == a.Gate {
				number = open.Event()
			}
		}
	})
	return number
}

func TestAQuestionWithoutWordsNamesItsStoryItsStepAndWhereEachAnswerLeads(t *testing.T) {
	t.Parallel()
	w := wordless(t)
	for _, c := range []struct{ title, yes, no string }{
		{`Does "Ode" pass step idea?`, "Yes The story goes to step inking.", "No The story goes to step limbo."},
		{`Does "Ode" pass gate patron at step inking?`, "Yes The story goes to step printed once these pass: gate critic, queue monday.", "No The story goes to step limbo."},
	} {
		a := w.start("sto_1")
		at := fmt.Sprintf("%s/sto_1/%d", needs, w.asksNow("sto_1", a))
		reads := func(when string, want ...string) {
			t.Helper()
			text := words(w.page(at))
			w.has(c.title+" "+when, text, append(want, c.title)...)
			if strings.Contains(text, "the step names it") {
				t.Errorf("%s says %s: %s", c.title, when, text)
			}
		}
		reads("while it is open", c.yes, c.no)
		w.finish(a, engine.Passed, "it sings", patron)
		reads("once it is closed", "ann answered it at ", "Yes, with the reason: it sings")
		w.must(w.book.Do(w.next("sto_1"), machine, "desk"))
	}
}
