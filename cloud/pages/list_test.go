package pages_test

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const listed = "/f/fac_1/stories"

func filter(show string) string { return listed + "?" + url.Values{"show": {show}}.Encode() }

func filtersOf(body string) []link { return linksOf(between(body, `<nav class="tabs"`, "</nav>")) }

func filterOf(body string) string {
	m := regexp.MustCompile(`(?s)<a href="[^"]*" aria-current="page">(.*?)</a>`).FindStringSubmatch(between(body, `<nav class="tabs"`, "</nav>"))
	if m == nil {
		return ""
	}
	return words(m[1])
}

func (w *world) rowOf(body, id string) string {
	w.t.Helper()
	_, row, ok := strings.Cut(body, `id="s-`+id+`">`)
	if !ok {
		w.t.Fatalf("there is no row of %s:\n%s", id, body)
	}
	row, _, _ = strings.Cut(row, "</tr>")
	return row
}

func (w *world) row(query, id string) string {
	w.t.Helper()
	return w.rowOf(w.page(listed+query), id)
}

var (
	rowID   = regexp.MustCompile(`<tr class="row" id="s-([^"]+)">`)
	chipped = regexp.MustCompile(`(?s)<(?:button|span|a) class="chip[^>]*>(.*?)</(?:button|span|a)>`)
)

func ids(body string) []string {
	var out []string
	for _, m := range rowID.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func texts(found [][]string) []string {
	var out []string
	for _, m := range found {
		out = append(out, strings.ReplaceAll(words(m[len(m)-1]), " :", ":"))
	}
	return out
}

func (w *world) remarks(detail string) string {
	w.t.Helper()
	fields := fieldsOf(detail)
	return strings.TrimSpace(words(fields["Runs now"]) + " " + words(fields["Why it waits"]))
}

func (w *world) unfolded(query, id string) string {
	w.t.Helper()
	return w.viewed(listed+query, "s-"+id)
}

func (w *world) checked(when, id, want string) {
	w.t.Helper()
	w.showsField(when, w.unfolded("?ended=1", id), "Checks", want)
}

func TestAStoryIsOneRowWithItsChipsAC1(t *testing.T) {
	now := time.Now().Add(-time.Hour)
	w := newWorldAt(t, func() time.Time { now = now.Add(time.Second); return now })
	w.create("sto_1", engine.Created{Title: "Ode to rain", Category: "verse", Repository: "attic", Tags: []string{"priority:high", "long"}})
	w.toInking("sto_1")
	if said := w.remarks(w.unfolded("", "sto_1")); said != "waits for a machine: step inking" {
		t.Errorf("AC1: with no machine the row says %q", said)
	}
	work := w.start("sto_1")
	body := w.page(listed)
	if got := ids(body); !slices.Equal(got, []string{"sto_1"}) {
		t.Fatalf("AC1: the rows are %v", got)
	}
	row := w.rowOf(body, "sto_1")
	if got := texts(chipped.FindAllStringSubmatch(row, -1)); !slices.Equal(got, []string{"priority:high", "tag:long"}) {
		t.Errorf("AC1: the closed row has the chips %q", got)
	}
	began := ""
	for _, e := range w.source.events["fac_1"] {
		if e.Operation == engine.OpStarted {
			began = e.At[:len("2026-12-22T01:02:03")]
		}
	}
	for _, want := range []string{">Ode to rain</a>", `<span data-id="sto_1">sto_1</span>`, `<time data-ago datetime="` + began + `Z" title="`} {
		if !strings.Contains(row, want) {
			t.Errorf("AC1: the row lacks %s:\n%s", want, row)
		}
	}
	if text := words(row); !strings.Contains(text, "scribe @ desk") || w.remarks(w.unfolded("", "sto_1")) != "step inking" {
		t.Errorf("AC1: the row does not name the agent, the machine and the step: %s", text)
	}
	if got, want := texts(chipped.FindAllStringSubmatch(w.unfolded("", "sto_1"), -1)), []string{"step:inking", "next:shelf", "category:verse", "repository:attic", "workflow:essay", "priority:high", "tag:long"}; !slices.Equal(got, want) {
		t.Errorf("AC1: the chips of the opened row are %q, and not %q", got, want)
	}
	w.source.hosts = []cloud.Host{{ID: 7, Machine: "attic"}}
	w.finish(work, engine.Passed, "", machine)
	critic := w.next("sto_1")
	w.must(w.book.Do(critic, machine, "host 7"))
	if row, view := words(w.row("", "sto_1")), words(w.unfolded("", "sto_1")); !strings.Contains(row, "Ode to rain inking ● grumbler @ m7 priority :high tag :long ") || !strings.Contains(view, "Machine attic, since") {
		t.Errorf("AC1: the name of the host is not in the row %s, or not in the view %s", row, view)
	}
	tag := w.get(listed).Header().Get("ETag")
	w.source.hosts = []cloud.Host{{ID: 7, Machine: "cellar"}}
	if again := w.get(listed, "If-None-Match", tag); again.Code != http.StatusOK || !strings.Contains(words(w.rowOf(again.Body.String(), "sto_1")), "grumbler @ m7") {
		t.Errorf("AC1: after the host has a new name the list answers %d", again.Code)
	}
	w.finish(critic, engine.Passed, "", machine)
	w.start("sto_1")
	if row := w.row("", "sto_1"); !strings.Contains(words(row), "Ode to rain: patron is asked to pass it inking operator priority :high tag :long ") {
		t.Errorf("AC1: with a person to answer the row says %s", words(row))
	}
}

func (w *world) apply(change func(*engine.Set)) {
	w.t.Helper()
	set, err := engine.Load("testdata/factory")
	w.must(err)
	change(set)
	_, err = w.book.Apply(set, patron)
	w.must(err)
}

func together(set *engine.Set) {
	set.Gates["metre"] = engine.Gate{Command: "count", When: engine.When{Tag: "strict"}}
	set.Gates["rhyme"] = engine.Gate{Command: "match"}
	inking := set.Workflows["essay"].Steps["inking"]
	inking.Gates = [][]string{{"critic", "metre", "rhyme"}, {"patron"}}
	set.Workflows["essay"].Steps["inking"] = inking
}

func (w *world) startAll(id string, n int) map[string]engine.Action {
	w.t.Helper()
	out := map[string]engine.Action{}
	for range n {
		a := w.start(id)
		out[a.Gate] = a
	}
	return out
}

func TestTheChecksSayHowManyPassedAndForWhomOneWaits(t *testing.T) {
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Gates["ruler"] = engine.Gate{Ask: "ask-the-ruler", Answer: "hear-the-ruler"}
		shelf := set.Workflows["essay"].Steps["shelf"]
		shelf.Gates = [][]string{{"ruler"}}
		set.Workflows["essay"].Steps["shelf"] = shelf
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.checked("with a command", "sto_1", "0 of 1 passed, worthy waits for the command weigh")
	worthy := w.start("sto_1")
	w.checked("with a command under way", "sto_1", "0 of 1 passed, worthy waits for the command weigh")
	w.finish(worthy, engine.Passed, "", machine)
	w.start("sto_1")
	work := w.start("sto_1")
	w.checked("while the work of the step runs", "sto_1", "0 of 2 passed")
	w.finish(work, engine.Passed, "", machine)
	w.checked("with an agent", "sto_1", "0 of 2 passed, critic waits for grumbler")
	critic := w.start("sto_1")
	w.checked("with an agent under way", "sto_1", "0 of 2 passed, critic waits for grumbler")
	w.finish(critic, engine.Passed, "", machine)
	w.checked("before a person is asked", "sto_1", "1 of 2 passed, patron waits for patron")
	asked := w.start("sto_1")
	w.finish(asked, engine.Passed, "", patron)
	w.start("sto_1")
	w.checked("with an answer from outside", "sto_1", "0 of 1 passed, ruler waits for an answer from outside")
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	w.checked("at its end", "sto_1", "")
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.toInking("sto_2")
	w.finish(w.start("sto_2"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_2")
	w.checked("at a step with no gates", "sto_2", "")
}

func TestAFailedGateShowsWhileAnotherRunsAC2(t *testing.T) {
	w := newWorld(t)
	w.apply(together)
	w.create("sto_1", engine.Created{Title: "Ode", Tags: []string{"strict"}})
	w.toInking("sto_1")
	w.work("sto_1")
	gates := w.startAll("sto_1", 3)
	w.finish(gates["critic"], engine.Passed, "", machine)
	w.finish(gates["metre"], engine.Failed, "a foot too many", machine)
	w.checked("before the move", "sto_1", "1 of 4 passed, metre failed, rhyme waits for the command match")
	w.finish(gates["rhyme"], engine.Passed, "", machine)
	w.start("sto_1")
	w.checked("after the move", "sto_1", "")
}

func TestAPassedGateLeavesTheProgressWhenItsResultDoesAC2(t *testing.T) {
	w := newWorld(t)
	w.apply(together)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toInking("sto_1")
	w.work("sto_1")
	pass := func(names ...string) {
		t.Helper()
		gates := w.startAll("sto_1", 3)
		for _, name := range names {
			w.finish(gates[name], engine.Passed, "", machine)
		}
	}
	pass("critic", "rhyme")
	w.checked("with two that passed and one that is skipped", "sto_1", "2 of 3 passed, patron waits for patron")
	w.must(w.book.Reword("sto_1", engine.Created{Title: "Ode to sun"}, patron))
	w.checked("once reworded", "sto_1", "0 of 3 passed, critic waits for grumbler, rhyme waits for the command match")
	pass("critic", "rhyme")
	w.checked("judged again", "sto_1", "2 of 3 passed, patron waits for patron")
	w.must(w.book.Describe("sto_1", "", []string{"strict"}, patron))
	w.finish(w.start("sto_1"), engine.Passed, "", machine)
	w.checked("with a third gate that is met", "sto_1", "3 of 4 passed, patron waits for patron")
	w.must(w.book.Describe("sto_1", "", nil, patron))
	w.checked("once described", "sto_1", "2 of 3 passed")
}

func TestARowSaysWhatRunsOrWhatItWaitsFor(t *testing.T) {
	w := filled(t)
	w.create("sto_6", engine.Created{Title: "Epilogue", Tags: []string{"after:sto_5"}})
	w.apply(func(set *engine.Set) { set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}} })
	w.create("sto_7", engine.Created{Title: "Coda", Tags: []string{"after:sto_5"}})
	w.must(w.book.Do(w.offer(), patron, ""))
	for id, want := range map[string]string{
		"sto_2": "step inking",
		"sto_4": "waits for tsk_1, which carries it",
		"sto_7": "waits for sto_5, which is at idea",
	} {
		if got := w.remarks(w.unfolded("", id)); got != want {
			t.Errorf("AC2: the row of %s says %q, and not %q", id, got, want)
		}
	}
	w = filled(t)
	if got := w.remarks(w.unfolded("", "sto_4")); got != "waits in queue monday" {
		t.Errorf("AC2: a story in a queue shows %s", got)
	}
}

func hrefOf(t *testing.T, body, text string) string {
	t.Helper()
	for _, m := range regexp.MustCompile(`(?s)<a class="chip[^"]*" href="([^"]*)">(.*?)</a>`).FindAllStringSubmatch(body, -1) {
		if strings.Contains(strings.ReplaceAll(words(m[2]), " :", ":"), text) {
			return html.UnescapeString(m[1])
		}
	}
	t.Fatalf("there is no box %q:\n%s", text, body)
	return ""
}

func TestFiltersCombineAndAreTakenAwayAC3(t *testing.T) {
	w := filled(t)
	const all = "?q=step%3Aink+rain&step=inking&category=verse&tag=long&tag=mood%3Awet"
	body := w.page(listed + all)
	if got := ids(body); !slices.Equal(got, []string{"sto_1"}) || !strings.Contains(words(body), "1 / 6") {
		t.Fatalf("AC3: together the filters find %v", got)
	}
	asked, err := url.ParseQuery(all[1:])
	w.must(err)
	for text, gone := range map[string][2]string{"words:": {"q", ""}, "step:inking": {"step", "inking"}, "category:verse": {"category", "verse"}, "tag:long": {"tag", "long"}, "mood:wet": {"tag", "mood:wet"}} {
		left, err := url.ParseQuery(hrefOf(t, body, text)[1:])
		w.must(err)
		want := url.Values{}
		for name, values := range asked {
			for _, v := range values {
				if name != gone[0] || gone[1] != "" && v != gone[1] {
					want.Add(name, v)
				}
			}
		}
		if left.Encode() != want.Encode() {
			t.Errorf("AC3: without %s the address is %s, and not %s", text, left.Encode(), want.Encode())
		}
	}
	if got := ids(w.page(listed + hrefOf(t, body, "clear all"))); !slices.Equal(got, []string{"sto_1", "sto_3", "sto_2", "sto_5", "sto_4"}) {
		t.Errorf("AC3: without filters the list holds %v", got)
	}
	if body := w.page(listed); strings.Contains(body, "clear all") || !strings.Contains(body, `class="chip standard"`) {
		t.Error("AC3: with nothing chosen the page does not show just the filter that is there by default")
	}
	if got := ids(w.page(listed + "?q=step:limbo")); !slices.Equal(got, []string{"sto_3"}) {
		t.Errorf("AC3: the words step:limbo find %v", got)
	}
}

func counted(body string) string {
	_, form, _ := strings.Cut(body, `id="finds"`)
	_, after, _ := strings.Cut(form, "</nav>")
	return between(after, `<span class="count">`, "</span>")
}

func TestTheCountIsShownOfAllAC1(t *testing.T) {
	w := filled(t)
	w.must(w.book.Do(w.offer(), patron, ""))
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	check := func(want map[string]string) {
		t.Helper()
		for query, count := range want {
			if got := counted(w.page(listed + query)); got != count {
				t.Errorf("AC1: %q shows the count %q, and not %q", query, got, count)
			}
		}
	}
	check(map[string]string{"": "5 / 6", "?kind=story": "4 / 6", "?ended=1": "6 / 6", "?q=rain": "1 / 6", "?q=nothing": "0 / 6", "?kind=task": "1 / 6"})
	w.work("tsk_1")
	w.start("tsk_1")
	check(map[string]string{"?kind=task": "0 / 6", "?kind=task&ended=1": "1 / 6"})
	w = newWorld(t)
	for i := range 101 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{})
	}
	check(map[string]string{"": "101 / 101", "?page=2": "101 / 101"})
}

func TestAStoryIsReachedWithoutScriptAC4(t *testing.T) {
	b, page := filled(t).browse(listed)
	if !strings.Contains(page.Body, `<form class="list" id="finds" method="get" action="/f/fac_1/stories">`) {
		t.Fatalf("AC4: the list has no form that filters it:\n%s", page.Body)
	}
	opened := b.Click(page, "Ode to rain: patron is asked to pass it")
	if story := b.Click(opened, "Open the story that waits: Ode to rain"); story.URL.Path != "/f/fac_1/stories/sto_1" || !strings.Contains(story.Body, ">Ode to rain</h1>") {
		t.Errorf("AC4: the opened row leads to %s", story.URL)
	}
}

func TestTheLabelOfAStepIsTheSameWhateverItsPlaceAndVersion(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.must(w.book.Pause("sto_5", "", time.Time{}, "no paper", keeper))
	w.create("sto_early", engine.Created{Title: "Early"})
	w.start("sto_early")
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	w.apply(func(set *engine.Set) {
		essay := set.Workflows["essay"]
		essay.Start, essay.Waits = "porch", "idea"
		essay.Steps["porch"] = engine.Step{Pass: "idea"}
		set.Workflows["essay"] = essay
	})
	w.create("sto_late", engine.Created{Title: "Late"})
	w.must(w.book.Do(w.next("sto_late"), machine, ""))
	w.book.View(func(_ engine.Applied, state engine.State) {
		if early, late := state.Items["sto_early"], state.Items["sto_late"]; early.Step != late.Step || early.Version == late.Version {
			t.Fatalf("%s is at %s of %s, and %s at %s of %s", early.ID, early.Step, early.Version, late.ID, late.Step, late.Version)
		}
	})
	body := w.page(listed + "?ended=1")
	colours := map[string]string{}
	for id, step := range map[string]string{"sto_early": "idea", "sto_late": "idea", "sto_2": "inking", "sto_5": "idea", "sto_1": "binned"} {
		row := w.rowOf(body, id)
		word := regexp.MustCompile(`<button class="word at-step (step-\d+)" name="step" value="` + step + `" form="finds">` + step + `</button>`).FindStringSubmatch(row)
		if word == nil {
			t.Errorf("%s lacks the word %s: %s", id, step, row)
			continue
		}
		if was := colours[step]; was != "" && was != word[1] {
			t.Errorf("%s has %s for %s, and another item has %s", id, word[1], step, was)
		}
		colours[step] = word[1]
	}
}

func TestEveryListGivesAStepTheSameColour(t *testing.T) {
	t.Parallel()
	aStep := regexp.MustCompile(`(?s)<(?:span|a|button) class="(word|chip) at-step( step-\d+)?[^"]*"[^>]*>(.*?)</(?:span|a|button)>`)
	colours, first := map[string]string{}, map[string]string{}
	sees := func(what, look, body string, want ...string) {
		t.Helper()
		seen := map[string]bool{}
		for _, m := range aStep.FindAllStringSubmatch(body, -1) {
			name := words(m[3])
			name = strings.TrimPrefix(name[strings.LastIndex(name, ":")+1:], "! ")
			if seen[name] = true; first[name] == "" {
				colours[name], first[name] = m[2], what
			}
			if m[1] != look {
				t.Errorf("%s: the step %s is a %s, and not a %s", what, name, m[1], look)
			}
			if m[2] == "" || m[2] != colours[name] {
				t.Errorf("%s: the step %s has the colour %q, and in %s %q", what, name, m[2], first[name], colours[name])
			}
		}
		for _, name := range want {
			if !seen[name] {
				t.Errorf("%s shows no step %s with a colour: %s", what, name, words(body))
			}
		}
	}
	row := func(w *world, path, id string) string { return w.rowOf(w.page(path), id) }

	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		ruled(set)
		set.Epics = &engine.Epics{Tag: "epic"}
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
	})
	w.create("sto_new", engine.Created{Title: "New", Tags: []string{"epic:night"}})
	w.create("sto_ink", engine.Created{Title: "Ink", Tags: []string{"epic:night"}})
	w.toInking("sto_ink")
	w.start("sto_ink")
	w.create("sto_later", engine.Created{Title: "Later", Tags: []string{"after:sto_new", "after:sto_ink"}})
	w.wishes("sto_wish", "A softer pen", "", "cy")
	sees("the list of stories", "word", row(w, listed, "sto_new")+row(w, listed, "sto_ink")+row(w, listed, "sto_wish"), "idea", "inking", "heard")
	sees("Active", "word", row(w, home, "sto_ink"), "inking")
	sees("the view of an epic", "word", w.page(epics+"/epic-night"), "idea", "inking")
	sees("what an item waits for", "chip", fieldsOf(w.unfoldedAt(listed, "sto_later"))["Next"], "idea", "inking")
	sees("the requests about the process", "word", row(w, wanted, "sto_wish"), "heard")
	w.source.rights, w.source.person = []string{engine.RightFollow}, "cy"
	sees("Your requests", "word", row(w, home, "sto_wish"), "heard")
	sees("the view of one's own request", "word", between(w.page(listed+"/sto_wish"), `<p class="meta">sto_wish`, "</p>"), "heard")

	w = wished(t)
	w.toInking("sto_song")
	sees("the stories of a request of the inbox", "chip", fieldsOf(w.unfoldedAt(asked, "ask_1"))["Stories"], "idea", "inking")

	w = newWorld(t)
	for i := range 101 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat("\"long\" & ", 400), Category: strings.Repeat("<&>", 200)})
	}
	body := w.page(listed)
	w.has("a long list", body, "shown in short")
	sees("a list shown in short", "word", w.rowOf(body, "sto_050"), "idea")
}

func TestAnEpicShowsItsChildrenAC3(t *testing.T) {
	w := newWorld(t)
	for i, tags := range [][]string{{"epic:night"}, {"epic:day"}, {"epic:night"}, {"epic:night"}} {
		w.create(fmt.Sprintf("sto_%d", i), engine.Created{Tags: tags})
	}
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	if !strings.Contains(w.unfolded("", "sto_0"), `name="tag" value="epic:night"`) {
		t.Fatal("AC3: the epic of a story is not a chip that filters")
	}
	body := w.page(listed + "?tag=epic:night")
	if got := ids(body); !slices.Equal(got, []string{"sto_0", "sto_3"}) || !strings.Contains(words(body), "not ended (1 ended)") {
		t.Errorf("AC3: the epic shows %v: %s", got, words(body))
	}
}

func TestAnOpenedRowKeepsItsPageAC3(t *testing.T) {
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.Max, monday.AtOnce = 1, 0
		set.Queues["monday"] = monday
	})
	for i := range 102 {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{Title: "Verse " + id})
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
		a := w.offer()
		a.Item = fmt.Sprintf("tsk_%03d", i)
		w.must(w.book.Do(a, patron, ""))
	}
	const query = "?kind=task&step=rolling"
	if detail := w.openedAt(listed+query+"&page=2", "tsk_100"); !strings.Contains(detail, "Carries 1 Verse sto_100") {
		t.Errorf("AC3: the opened row shows %s", detail)
	}
	b, page := w.browse(listed + query + "&page=2")
	list := b.Click(b.Open(browsertest.Origin(page.URL)+w.itemOf(page.URL.RequestURI(), "tsk_100")), "←")
	if got := ids(list.Body); !slices.Equal(got, []string{"tsk_100", "tsk_101"}) {
		t.Fatalf("AC3: the page of the opened row holds %v", got)
	}
	for _, want := range []string{`type="hidden" name="kind" value="task"`, `type="hidden" name="step" value="rolling"`} {
		if !strings.Contains(list.Body, want) {
			t.Errorf("AC3: the opened row loses %s", want)
		}
	}
	if strings.Contains(list.Body, "at=tsk_100") {
		t.Error("AC3: a link of the page leads to the row again")
	}
}

func TestOpenStoriesComeFirstAC4(t *testing.T) {
	w := newWorld(t)
	for i := range 4 {
		w.create(fmt.Sprintf("sto_%d", i), engine.Created{})
	}
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	body := w.page(listed)
	if got := ids(body); !slices.Equal(got, []string{"sto_0", "sto_2"}) {
		t.Errorf("AC4: at first the list holds %v", got)
	}
	body = w.page(listed + hrefOf(t, body, "not ended (2 ended)"))
	if got := ids(body); !slices.Equal(got, []string{"sto_0", "sto_2", "sto_3", "sto_1"}) {
		t.Errorf("AC4: with those that ended the list holds %v", got)
	}
	if got := ids(w.page(listed + hrefOf(t, body, "with those that ended"))); len(got) != 2 {
		t.Errorf("AC4: a second click leaves %v", got)
	}
}

func grouped(body string) []string {
	_, groups, _ := strings.Cut(body, `<section class="group"><h2>`)
	return entriesOf(groups)
}

func (w *world) showing(filter string) string {
	w.t.Helper()
	return w.page(listed + strings.TrimPrefix(filter, listed))
}

func TestTheFiltersAreAllAndTheViewsInWhichSomethingStands(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.equal("the filters", textsOf(filtersOf(w.page(listed))), "All 9", "Actions 3", "Running 1", "porch 1", "On hold 1", "idea 1", "monday 1", "Waiting 1")
	w.equal("the filters of an empty factory", textsOf(filtersOf(newWorld(t).page(listed))), "All 0")
}

func TestAFilterShowsItsViewAloneTogetherWithWhatElseIsChosen(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.create("sto_over", engine.Created{Title: "Title of sto_over", Category: "verse", Tags: []string{"long"}})
	w.must(w.book.Move("sto_over", "binned", "", "no", patron))
	for id, tags := range map[string][]string{"sto_start": {"long"}, "sto_hold": nil} {
		w.must(w.book.Describe(id, "verse", tags, patron))
	}
	w.must(w.book.Describe("sto_runs", "prose", []string{"long"}, patron))
	views := []struct {
		name string
		id   []string
	}{{"Actions", []string{"sto_asks", "queue-monday", "sto_stopped"}}, {"Running", []string{"sto_runs"}}, {"porch", []string{"sto_before"}}, {"On hold", []string{"sto_hold"}},
		{"idea", []string{"sto_start"}}, {"monday", []string{"sto_queue"}}, {"Waiting", []string{"sto_waits"}}}
	titled := []string{"sto_asks", "sto_runs", "sto_stopped", "sto_hold", "sto_start", "sto_queue", "sto_waits"}
	for query, fits := range map[string][]string{
		"":                       append(slices.Clone(titled), "sto_before", "queue-monday"),
		"ended=1":                append(slices.Clone(titled), "sto_before", "queue-monday", "sto_over"),
		"category=verse":         {"sto_hold", "sto_start"},
		"category=verse&ended=1": {"sto_hold", "sto_start", "sto_over"},
		"tag=long":               {"sto_runs", "sto_start"},
		"q=title":                titled,
		"category=verse&ended=1&q=title&tag=long": {"sto_start", "sto_over"},
	} {
		body := w.page(listed + "?" + query)
		all := grouped(body)
		w.equal(query+" shows under All each item once", slices.Sorted(slices.Values(all)), slices.Sorted(slices.Values(fits))...)
		filters := filtersOf(body)
		want := []string{fmt.Sprintf("All %d", len(fits))}
		for i, view := range views {
			held := slices.DeleteFunc(slices.Clone(view.id), func(id string) bool { return !slices.Contains(fits, id) })
			want = append(want, fmt.Sprintf("%s %d", view.name, len(held)))
			if i+1 >= len(filters) {
				continue
			}
			chosen, err := url.Parse(filters[i+1].href)
			w.must(err)
			page := w.showing(filters[i+1].href)
			w.equal(query+" with "+view.name, grouped(page), held...)
			w.equal(query+" with "+view.name+" has the numbers", textsOf(filtersOf(page)), textsOf(filters)...)
			if got := filterOf(page); got != want[i+1] {
				t.Errorf("%q marks %q, and not %q", filters[i+1].href, got, want[i+1])
			}
			if asked := chosen.Query(); asked.Get("show") == "" {
				t.Errorf("the filter %s is not in its address", view.name)
			} else if asked.Del("show"); asked.Encode() != query {
				t.Errorf("with %s the address holds %q, and not %q", view.name, asked.Encode(), query)
			}
		}
		w.equal(query+" has the filters", textsOf(filters), want...)
	}

	w = filled(t)
	w.must(w.book.Do(w.offer(), patron, ""))
	w.equal("the stories", ids(w.page(listed+"?kind=story")), "sto_1", "sto_3", "sto_2", "sto_5", "sto_4")
	body := w.page(listed + "?kind=task")
	w.equal("the tasks", ids(body), "tsk_1")
	if left := hrefOf(t, body, "kind:task"); left != "?" {
		t.Errorf("without the kind the address is %s", left)
	}
}

func TestAQueueAndAFailedRunStandUnderTheFilterOfTheirView(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.apply(func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.Start = "orchestrator"
		set.Queues["monday"] = monday
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"}}
	})
	run := w.starts("dust", "host 7", "host 4", "host 7")[0]
	w.ends(run, engine.Failed, "", "the broom broke")
	actions := w.page(filter("needs"))
	w.equal("Actions holds", grouped(actions), "sto_1", "sto_3", run, "queue-monday")
	if got := filterOf(actions); got != "Actions 4" {
		t.Errorf("the filter says %q", got)
	}
	for _, query := range []string{"", "?ended=1"} {
		body := w.page(listed + query)
		all := grouped(body)
		for _, key := range []string{run, "queue-monday"} {
			if n := strings.Count(" "+strings.Join(all, "  ")+" ", " "+key+" "); n != 1 {
				t.Errorf("%q shows %s %d times: %q", query, key, n, all)
			}
		}
		if heads := headsOf(body); !slices.Contains(heads, "Actions 4") || !strings.HasPrefix(filterOf(body), fmt.Sprintf("All %d", len(all))) {
			t.Errorf("%q has the groups %q under %q", query, heads, filterOf(body))
		}
	}
	w.equal("the words of the queue find", grouped(w.page(filter("needs")+"&q=monday+orchestrator")), "queue-monday")
	w.equal("a category leaves", grouped(w.page(filter("needs")+"&category=verse")), "sto_1", "sto_3")
	w.equal("the tasks that ended hold", grouped(w.page(listed+"?kind=task&ended=1")), run)
}

func TestAFullPageStaysUnderItsLimitAC6(t *testing.T) {
	w := newWorld(t)
	var tags []string
	for i := range 30 {
		tags = append(tags, fmt.Sprintf("tag-%d:%s", i, strings.Repeat("<&>", 60)))
	}
	for i := range 101 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat("\"long\" & ", 400), Category: strings.Repeat("<&>", 200), Tags: tags, Text: strings.Repeat("<b>", 5000)})
	}
	query := "?q=" + strings.Repeat("long+", 2000) + "&ended=1"
	for _, tag := range tags {
		query += "&tag=" + url.QueryEscape(tag)
	}
	for _, query := range []string{"", query} {
		body := w.page(listed + query)
		if n := strings.Count(body, "<time data-ago"); n != 100 || len(linked(body)) != 100 {
			t.Errorf("AC6: the page shows %d stories and links %d", n, len(linked(body)))
		}
		if len(body) > 300<<10 {
			t.Errorf("AC6: the page holds %d bytes", len(body))
		}
		if !strings.Contains(body, "shown in short") {
			t.Error("AC6: the page does not say that it is shown in short")
		}
		for key, row := range rowsOf(body) {
			if under := strings.Split(inPlaces(row), " | ")[2]; !strings.HasPrefix(under, "idea backlog tag-0:<") || !strings.HasSuffix(under, "…") {
				t.Errorf("under the title %s says %q", key, under)
			}
		}
	}
}

func TestWhatWasShownIsAnsweredAnewWhenItChangesAC6(t *testing.T) {
	w := filled(t)
	first := w.get(listed + "?category=verse")
	tag := first.Header().Get("ETag")
	if again := w.get(listed+"?category=verse", "If-None-Match", tag); again.Code != http.StatusNotModified || again.Header().Get("ETag") != tag {
		t.Errorf("AC6: an unchanged list answers %d", again.Code)
	}
	if other := w.get(listed+"?category=prose", "If-None-Match", tag); other.Code != http.StatusOK {
		t.Errorf("AC6: another list answers %d", other.Code)
	}
	w.must(w.book.Describe("sto_1", "prose", nil, patron))
	if changed := w.get(listed+"?category=verse", "If-None-Match", tag); changed.Code != http.StatusOK || slices.Contains(ids(changed.Body.String()), "sto_1") {
		t.Errorf("AC6: a changed list answers %d", changed.Code)
	}
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	pages := []string{listed + "?ended=1&tag=epic%3Arain", listed + "?ended=1&q=epic:rain", listed + "/sto_5"}
	tags := map[string]string{}
	for _, page := range pages {
		tags[page] = w.get(page).Header().Get("ETag")
		w.hides(page, "Untouched haiku epic", "workflow :essay epic :rain")
	}
	_, err := w.book.Tag([]string{"sto_5"}, []string{"epic:rain"}, nil, "", engine.Client("ann", "ann"))
	w.must(err)
	for _, page := range pages {
		rec := w.get(page, "If-None-Match", tags[page])
		if body := rec.Body.String(); rec.Code != http.StatusOK || page != listed+"/sto_5" && !slices.Equal(ids(body), []string{"sto_5"}) || page == listed+"/sto_5" && !strings.Contains(words(body), "Tags workflow :essay epic :rain") {
			t.Errorf("after a tag was set on an ended story %s answers %d:\n%s", page, rec.Code, words(body))
		}
	}
}

func TestTheSearchFindsALabelAsItIsWritten(t *testing.T) {
	t.Parallel()
	w := wished(t)
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.Inbox.Status[0].Name = "Not yet heard"
	})
	w.create("sto_ode", engine.Created{Title: "Ode", Category: "verse", Repository: "abbey", Tags: []string{"mood:wet", "long"}})
	w.toInking("sto_ode")
	w.asks("sto_asks", choosing)
	finds := func(label string) []string {
		t.Helper()
		return entriesOf(w.page(listed + "?" + url.Values{"q": {label}}.Encode()))
	}
	found := func(id string, labels ...string) {
		t.Helper()
		if len(labels) == 0 {
			t.Errorf("%s has no label", id)
		}
		for _, label := range labels {
			if got := finds(label); !slices.Contains(got, id) {
				t.Errorf("the search for %q finds %q, and not %s", label, got, id)
			}
		}
	}
	shown := texts(chipped.FindAllStringSubmatch(w.unfolded("", "sto_ode"), -1))
	w.equal("the labels of the opened row", shown, "step:inking", "next:shelf", "category:verse", "repository:abbey", "workflow:essay", "mood:wet", "tag:long")
	found("sto_ode", shown...)
	found("sto_ode", "kind:story", "ODE next:shelf  mood:wet", "next:shelf next:shelf")
	found("ask_4", "status:Not yet heard", "status:not yet heard psalm", "step:heard")
	found("sto_asks", "action:decide")
	for _, l := range linksOf(labelsOf(w.page(home), "Tags")) {
		at := strings.LastIndex(l.text, " ")
		if got := finds(l.text[:at]); fmt.Sprint(len(got)) != l.text[at+1:] {
			t.Errorf("the search for %q of the menu finds %q, and its label says %s", l.text[:at], got, l.text[at+1:])
		}
	}
	for _, other := range []string{"shelf", "next:shel", "next:printed", "kind:task", "action:do", "status:growing"} {
		if got := finds(other); slices.Contains(got, "sto_ode") || slices.Contains(got, "sto_asks") {
			t.Errorf("the search for %q finds %q", other, got)
		}
	}
}

func TestARepositoryOpensItsOwnStoriesAlone(t *testing.T) {
	t.Parallel()
	w := housed(t)
	want := map[string][]string{
		"loft":        {"sto_held", "sto_loft", "sto_ode", "tsk_1"},
		"abbey":       {"sto_abbey", "sto_psalm"},
		"quiet":       nil,
		"Scriptorium": {"sto_named", "sto_plain"},
	}
	entries := repositoriesOf(w.page(home))
	if len(entries) != len(want) {
		t.Fatalf("the menu has the repositories %q", textsOf(entries))
	}
	for _, l := range entries {
		name, number, _ := strings.Cut(l.text, " ")
		body := w.page(l.href)
		w.equal("the rows of "+name, slices.Sorted(slices.Values(entriesOf(body))), want[name]...)
		w.equal("the heading and the mark of "+name, append(markedOf(body), words(between(body, "<h1>", "</h1>"))), l.href, "Stories of "+name)
		w.equal("the stories of "+name, textsOf(filtersOf(w.page(l.href + "&kind=story")))[:1], "All "+number)
	}
	w.work("tsk_1")
	w.start("tsk_1")
	for _, l := range entries {
		name, _, _ := strings.Cut(l.text, " ")
		if listed := slices.Contains(entriesOf(w.page(l.href+"&ended=1")), "tsk_1"); listed != slices.Contains(want[name], "tsk_1") {
			t.Errorf("the run that ended is listed with %s: %t", name, listed)
		}
	}
}

func TestStoriesOfTheFactorysOwnRepositoryAreFoundByEitherOfItsNames(t *testing.T) {
	t.Parallel()
	w := housed(t)
	w.work("tsk_1")
	w.start("tsk_1")
	run := w.offer()
	run.Item = "tsk_2"
	w.must(w.book.Do(run, patron, ""))
	w.apply(func(set *engine.Set) {
		set.Repositories, set.Own = []string{"abbey", "loft", "quiet"}, []string{"abbey"}
	})
	entry := repositoriesOf(w.page(home))[2]
	for _, path := range []string{entry.href, listed + "?repository=Scriptorium", listed + "?repository=abbey", listed + "?repository=abbey&repository=Scriptorium"} {
		body := w.page(path)
		w.equal("the rows of "+path, slices.Sorted(slices.Values(entriesOf(body))), "sto_abbey", "sto_named", "sto_plain", "sto_psalm", "tsk_2")
		w.equal("the heading and the mark of "+path, append(markedOf(body), words(between(body, "<h1>", "</h1>"))), entry.href, "Stories of Scriptorium")
		if without := hrefOf(t, body, "repository:Scriptorium"); strings.Contains(without, "repository=") {
			t.Errorf("%s keeps a repository when its label is taken away: %s", path, without)
		}
	}
	for _, typed := range []string{"repository:abbey", "repository:Scriptorium"} {
		if found := ids(w.page(listed + "?q=" + url.QueryEscape(typed))); !slices.Contains(found, "sto_psalm") || slices.Contains(found, "sto_ode") {
			t.Errorf("%s finds %q", typed, found)
		}
	}
}

func TestTheFiltersAndTheirNumbersStayWithinARepository(t *testing.T) {
	t.Parallel()
	w := housed(t)
	const loft = listed + "?repository=loft"
	body := w.page(loft)
	filters, labels := filtersOf(body), linksOf(labelsOf(body, "Tags"))
	w.equal("the filters", slices.DeleteFunc(textsOf(filters), func(text string) bool { return strings.HasSuffix(text, " 0") }), "All 4", "Actions 1", "On hold 1", "rolling 1", "monday 1")
	w.equal("the labels", textsOf(labels), "category:verse 2", "tag:long 2", "category:prose 1", "mood:wet 1")
	for _, l := range append(filters, labels...) {
		page := w.page(reach(l))
		if found := len(grouped(page)); !strings.HasSuffix(l.text, fmt.Sprintf(" %d", found)) {
			t.Errorf("%s opens %d rows", l.text, found)
		}
		w.equal("what is marked and named after "+l.text, append(markedOf(page), words(between(page, "<h1>", "</h1>"))), loft, "Stories of loft")
	}
	for query, count := range map[string]string{"": "4 / 5", "&q=title": "3 / 5", "&q=psalm": "0 / 5", "&ended=1": "5 / 5"} {
		if got := counted(w.page(loft + query)); got != count {
			t.Errorf("%q shows the count %q, and not %q", query, got, count)
		}
	}
	all := w.page(viewsOf(body)[3].href)
	w.equal("Stories leads back to all", append(textsOf(filtersOf(all))[:1], words(between(all, "<h1>", "</h1>"))), "All 8", "Stories")
	verse := w.page(loft + "&category=verse")
	w.equal("without the repository the category stays", ids(w.page(listed+hrefOf(t, verse, "repository:loft"))), ids(w.page(listed+"?category=verse"))...)
}

func TestTheBacklogListsWhatWaitsToStartAndIsNeitherNextNorARequest(t *testing.T) {
	t.Parallel()
	lists := func(what string, w *world, want ...string) {
		t.Helper()
		body, whole := w.page(filter("start")), w.page(listed)
		got := ids(body)
		slices.Sort(got)
		w.equal(what, got, want...)
		size := fmt.Sprintf("Backlog %d", len(want))
		w.equal(what+": the filter", []string{filterOf(body)}, size)
		w.equal(what+": All keeps its number", textsOf(filtersOf(body)[:1]), textsOf(filtersOf(whole)[:1])...)
		if len(want) != 0 {
			w.equal(what+": the heading", headsOf(body), size)
		}
		next := groupOf(w.page(home), "Next")
		for _, id := range ids(next) {
			if slices.Contains(got, id) {
				t.Errorf("%s: %s is in Next too", what, id)
			}
		}
		for _, l := range filtersOf(body) {
			if to, err := url.Parse(l.href); err != nil || strings.HasPrefix(to.Query().Get("show"), "start/") {
				t.Errorf("%s: the filter %q stands beside the whole backlog", what, l.text)
			}
		}
	}
	lists("a factory with an inbox", wished(t), "sto_map", "sto_open", "sto_song")
	two := newWorld(t)
	two.apply(func(set *engine.Set) {
		set.Rules.Rule = []engine.Rule{{Category: "ditty", Workflow: "ditty"}}
		set.Workflows["ditty"] = engine.Workflow{Name: "ditty", Start: "aside", Steps: map[string]engine.Step{"aside": {Command: "hum", Pass: "kept"}, "kept": {End: true}}}
	})
	two.create("sto_1", engine.Created{Category: "ditty"})
	two.create("sto_2", engine.Created{})
	lists("two steps at which stories start", two, "sto_1", "sto_2")
	task := filled(t)
	task.must(task.book.Do(task.offer(), patron, ""))
	if next := groupOf(task.page(home), "Next"); !slices.Contains(ids(next), "tsk_1") {
		t.Fatal("the task at its first step is not in Next")
	}
	lists("a task at its first step", task, "sto_5")
}

func TestTheSearchFindsARowByWhatItsOpenedPartSaysAndNamesThePart(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	for _, id := range []string{"sto_hold", "sto_runs", "sto_gate", "sto_told", "sto_asks", "sto_plain"} {
		w.raise(id)
	}
	w.must(w.book.Pause("sto_hold", "", time.Time{}, "the paper is wet. The mill is flooded", keeper))
	w.start("sto_runs")
	w.toPatron("sto_gate")
	_, err := w.book.Ask("sto_told", errand, keeper)
	w.must(err)
	_, err = w.book.Tell("sto_told", "Hold it", keeper)
	w.must(err)
	_, err = w.book.Ask("sto_asks", choosing, keeper)
	w.must(err)
	w.source.beat(working(7, "attic"))
	w.reader().answers("sto_asks", "3")
	check := func(asked, id, part string) {
		t.Helper()
		at := listed + "?" + url.Values{"q": {asked}}.Encode()
		body := w.page(at)
		if got := entriesOf(body); !slices.Equal(got, []string{id}) {
			t.Fatalf("the search for %q finds %q, and not %s", asked, got, id)
		}
		row := rowsOf(body)["s-"+id]
		if found := words(between(row, `<span class="found">`, "</span>")); found != strings.TrimSuffix("found in: "+part, "found in: ") {
			t.Errorf("the search for %q says %q, and not that it is in %q", asked, found, part)
		}
		if part == "" {
			return
		}
		detail := w.viewed(at, id)
		holds := fieldsOf(detail)[part]
		if part == "The question" {
			holds = "<h1" + between(detail, "<h1", "</h1>")
		}
		if !strings.Contains(strings.ToLower(words(holds)), strings.ToLower(asked)) {
			t.Errorf("the opened part %q does not hold %q: %s", part, asked, words(detail))
		}
	}
	check("FLOODED", "sto_hold", "Why it waits")
	check("weigh", "sto_runs", "Runs now")
	check("gate patron at step", "sto_gate", "The question")
	check("a message waits", "sto_told", "Message")
	check("answered by ann", "sto_asks", "Answer")
	check("title of sto_plain", "sto_plain", "")
	w.equal("a word that is nowhere finds", entriesOf(w.page(listed+"?q=zeppelin")))

	for i := range 100 {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{Title: strings.Repeat("語", 1200)})
		w.must(w.book.Pause(id, "", time.Time{}, "the mill has burnt down", keeper))
	}
	body := w.page(listed + "?q=burnt")
	if n := strings.Count(body, ">found in: Why it waits</span>"); !strings.Contains(body, "it is shown in short") || n != 100 {
		t.Errorf("in a list that is shown in short %d of 100 rows name the part: %d bytes", n, len(body))
	}
}

func TestTheWholeIDFindsAnItemThatEnded(t *testing.T) {
	t.Parallel()
	w := wished(t)
	w.create("sto_gone", engine.Created{Title: "A dropped couplet"})
	w.create("sto_after", engine.Created{Title: "What came after sto_gone"})
	for _, id := range []string{"sto_gone", "sto_after"} {
		w.must(w.book.Move(id, "binned", "", "no", patron))
	}
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true}}
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "abbey"}}
	})
	idle := w.starts("dust", "host 4", "host 4")[0]
	w.ends(idle, engine.Passed, engine.FoundNothing, "no dust")
	finds := func(asked string) string { return w.page(listed + "?" + url.Values{"q": {asked}}.Encode()) }
	for asked, id := range map[string]string{"sto_gone": "sto_gone", " STO_Gone ": "sto_gone", "ask_2": "ask_2", idle: idle} {
		body := finds(asked)
		w.equal("the search for "+asked, entriesOf(body), id)
		w.equal("the groups after the search for "+asked, grouped(body), id)
		if got := strings.Fields(counted(body))[0]; got != "1" {
			t.Errorf("the search for %q counts %s", asked, got)
		}
	}
	w.has("what the search for an ID leaves out", words(finds("sto_gone")), "Ended 1", "not ended (1 ended)")
	for _, part := range []string{"sto_gon", "couplet", idle[:len(idle)-1]} {
		w.equal("the search for "+part, entriesOf(finds(part)))
	}
}
