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
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	awaitsAnswer = "waits for the orchestrator"
	inLine       = "a message waits for the orchestrator"
)

var (
	aTell    = regexp.MustCompile(`(?s)<form class="reply message" method="post"[^>]* action="([^"]*)">(.*?)</form>`)
	aMessage = regexp.MustCompile(`(?s)<article class="message">(.*?)</article>`)
)

func (w *world) fields(path string, person ...string) (found []offered) {
	w.t.Helper()
	for _, m := range aTell.FindAllStringSubmatch(w.lands(path, "Person", append(person, "ann")[0]).Body.String(), -1) {
		o := offered{html.UnescapeString(m[1]), url.Values{}, words(m[2])}
		for _, f := range aHidden.FindAllStringSubmatch(m[2], -1) {
			o.fields.Set(f[1], html.UnescapeString(f[2]))
		}
		found = append(found, o)
	}
	return found
}

func (w *world) field(path string, person ...string) offered {
	w.t.Helper()
	all := w.fields(path, person...)
	if len(all) != 1 {
		w.t.Fatalf("%s has %d fields for a message to the orchestrator", path, len(all))
	}
	return all[0]
}

func messagesOf(body string) (all []string) {
	for _, m := range aMessage.FindAllStringSubmatch(body, -1) {
		all = append(all, words(m[1]))
	}
	return all
}

func TestAStoryOffersOneFieldForTheOrchestratorAndNoButtonThatMovesOrHoldsIt(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		asking(set)
	})
	w.create("sto_asks", engine.Created{Title: "Rondel"})
	w.toLimbo("sto_asks")
	w.create("sto_held", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_held", "", time.Time{}, "no paper", keeper))
	w.create("sto_gone", engine.Created{Title: "Elegy"})
	w.must(w.book.Move("sto_gone", "binned", "", "no", patron))
	for id, rows := range map[string][]string{
		"sto_1":    nil,
		"sto_2":    {home, home + "running", listed + "?q=dust"},
		"sto_3":    nil,
		"sto_asks": nil,
		"sto_held": {filter("hold"), listed + "?q=haiku"},
		"sto_gone": {listed + "?ended=1"},
	} {
		paths := []string{listed + "/" + id}
		for _, row := range rows {
			paths = append(paths, opens(row, id))
		}
		for _, path := range paths {
			f := w.field(path)
			if f.text != "Message the orchestrator about this story Send A message decides nothing." || f.fields.Get("what") != cloud.ActTell || f.fields.Get("about") != id {
				t.Errorf("%s offers %+v", path, f)
			}
			body := w.lands(path).Body.String()
			for _, o := range forms(body) {
				if what := o.fields.Get("what"); what != cloud.ActAnswer && what != cloud.ActContributor {
					t.Errorf("%s offers %q, which is %s", path, o.text, what)
				}
			}
			for _, button := range aButton.FindAllStringSubmatch(body, -1) {
				if text := strings.ToLower(button[4]); strings.Contains(text, "hold") || strings.Contains(text, "move") || strings.Contains(text, "cancel") {
					t.Errorf("%s has the button %q", path, button[4])
				}
			}
		}
	}
}

func TestAMessageStandsWithItsTimeAndWaitsForTheOrchestratorUntilTheAnswerIsBelowIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	const story = listed + "/sto_1"
	row := opens(listed, "sto_1")
	stands := func(when string, want ...string) {
		t.Helper()
		for _, path := range []string{story, row} {
			got := messagesOf(w.lands(path).Body.String())
			if len(got) != len(want) {
				t.Fatalf("%s %s shows the messages %q, and not %q", when, path, got, want)
			}
			for i, text := range want {
				if !regexp.MustCompile("^" + text + "$").MatchString(got[i]) {
					t.Errorf("%s %s shows %q, and not %q", when, path, got[i], text)
				}
			}
		}
	}
	const at = ` \d{4}-\d\d-\d\d \d\d:\d\d UTC `
	sends := func(path, text string) cloud.Act {
		t.Helper()
		if got := w.post(w.field(path), "reason", text); got.Code != http.StatusSeeOther || got.Header().Get("Location") != story+"#messages" {
			t.Fatalf("a message from %s answers %d and leads to %q", path, got.Code, got.Header().Get("Location"))
		}
		return w.last()
	}
	recorded := func(a cloud.Act) uint64 {
		t.Helper()
		by := as(a)
		by.Roles = nil
		n, err := w.book.Tell("sto_1", a.Reason, by)
		w.must(err)
		w.source.acts[len(w.source.acts)-1].Event = n
		return n
	}

	old := w.get(story).Header().Get("ETag")
	first := sends(row, "Hold it until\nthe paper is here")
	stands("with no prime", "ann,"+at+"Hold it until the paper is here "+awaitsAnswer+`\. No machine of the factory answers now`)
	if got := w.get(story, "If-None-Match", old); got.Code != http.StatusOK || len(messagesOf(got.Body.String())) != 1 {
		t.Errorf("the page that is loaded again answers %d with %q", got.Code, messagesOf(got.Body.String()))
	}
	if section := between(w.page(story), `<section class="panel" id="messages">`, "</section>"); len(messagesOf(section)) != 1 {
		t.Errorf("the message does not stand where the person is led to: %s", words(section))
	}
	w.source.beat(working(4, "nut"))
	stands("before the prime has it", "ann,"+at+"Hold it until the paper is here "+awaitsAnswer)
	n := recorded(first)
	stands("once it is recorded", "ann,"+at+"Hold it until the paper is here "+awaitsAnswer)
	w.must(w.book.AnswerWish(n, "It is on hold", keeper))
	const answered = "ann," + at + "Hold it until the paper is here ann answered," + at + "It is on hold"
	stands("after the answer", answered)

	second := recorded(sends(story, "Bin it"))
	stands("with a second one", answered, "ann,"+at+"Bin it "+awaitsAnswer)
	w.must(w.book.DeclineWish(second, "sto_2 waits for it", "It is needed", keeper))
	const declined = "ann," + at + "Bin it ann declined it," + at + "It is needed What else would be affected: sto_2 waits for it"
	if got := messagesOf(w.page(story)); len(got) != 2 || !regexp.MustCompile(declined).MatchString(got[1]) {
		t.Errorf("after the orchestrator declined it the page of the story shows %q", got)
	}

	w.refuse(sends(row, "Print it"), "the ledger is full")
	for path, count := range map[string]int{story: 3, row: 3} {
		if got := messagesOf(w.lands(path).Body.String()); len(got) != count || !strings.Contains(got[count-1], "Print it was refused : the ledger is full") || strings.Contains(got[count-1], awaitsAnswer) {
			t.Errorf("after the prime refused it %s shows %q", path, got)
		}
	}
}

func TestAMessageShowsWhatCameWithItWhileItWaitsAndAfterItsAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.keeps()
	const story = listed + "/sto_1"
	both := []ledger.Attachment{came("the door.png", "image/png", 3<<10), came("notes.txt", "text/plain", 7)}
	shows := func(when string, i int, a cloud.Act, below string) string {
		t.Helper()
		all := aMessage.FindAllStringSubmatch(w.page(story), -1)
		if len(all) != len(w.source.acts) {
			t.Fatalf("%s the story has %d messages, and not %d", when, len(all), len(w.source.acts))
		}
		body := all[i][1]
		text, files, under := strings.Index(body, a.Reason), strings.Index(body, `<ul class="came">`), strings.Index(body, below)
		if text < 0 || files < text || under < files || strings.Count(body, `<ul class="came">`) != 1 {
			t.Errorf("%s what came does not stand between the words %q and %q:\n%s", when, a.Reason, below, body)
		}
		return body
	}
	sends := func(id int, text string) cloud.Act {
		w.source.acts = append(w.source.acts, cloud.Act{ID: idOf(id), By: "ann", What: cloud.ActTell, About: "sto_1", Reason: text, Made: time.Now(), Attachments: both})
		return w.last()
	}
	recorded := func(a cloud.Act) uint64 {
		t.Helper()
		n, err := w.book.TellWith("sto_1", a.Reason, both, as(a))
		w.must(err)
		w.source.acts[len(w.source.acts)-1].Event = n
		return n
	}

	first := sends(1, "See the picture")
	w.arrived("before a machine took it,", shows("before a machine took it", 0, first, awaitsAnswer), first.ID)
	n := recorded(first)
	w.arrived("once it is recorded,", shows("once it is recorded", 0, first, awaitsAnswer), first.ID)
	w.must(w.book.AnswerWish(n, "It is on hold", keeper))
	w.arrived("after the answer,", shows("after the answer", 0, first, "It is on hold"), first.ID)

	second := sends(2, "Bin it")
	declined := recorded(second)
	w.must(w.book.DeclineWish(declined, "sto_2 waits for it", "It is needed", keeper))
	w.arrived("after it was declined,", shows("after it was declined", 1, second, "It is needed"), second.ID)
	w.arrived("beside a second message,", shows("beside a second message", 0, first, "It is on hold"), first.ID)

	third := sends(3, "Print it")
	w.refuse(third, "the ledger is full")
	w.arrived("after the prime refused it,", shows("after the prime refused it", 2, third, "the ledger is full"), third.ID)

	w.must(w.book.Detach("sto_1", n, "the door.png", keeper))
	body := shows("after one was taken away", 0, first, "It is on hold")
	if strings.Contains(body, "attachments/1") || !strings.Contains(body, "attachments/2") {
		t.Errorf("the message leads to what was taken away, or not to what is left:\n%s", body)
	}
	w.has("the message", words(body), "the door.png 3 KiB, taken away by ann at ")
}

func TestAStoryWithAnUnansweredMessageIsUnderActionsWithTheOrchestratorUntilItIsAnswered(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.create("sto_held", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_held", "", time.Time{}, "no paper", keeper))
	w.create("sto_gone", engine.Created{Title: "Elegy"})
	w.must(w.book.Move("sto_gone", "binned", "", "no", patron))
	w.asks("sto_asks", errand)
	where := func() map[string][]string {
		t.Helper()
		in := map[string][]string{}
		for _, tab := range filtersOf(w.page(listed)) {
			if name := strings.TrimRight(tab.text, " 0123456789"); name != "All" {
				for _, key := range entriesOf(w.page(reach(tab))) {
					in[key] = append(in[key], name)
				}
			}
		}
		return in
	}
	before := where()
	told := map[string]string{"sto_2": "orchestrator , ● scribe @ desk", "sto_1": "orchestrator , operator", "sto_4": "orchestrator", "sto_5": "orchestrator", "sto_held": "orchestrator", "sto_gone": "orchestrator", "sto_asks": "orchestrator , operator"}
	messages := map[string]uint64{}
	for id := range told {
		n, err := w.book.Tell(id, "Look at "+id, keeper)
		w.must(err)
		messages[id] = n
	}
	during := where()
	for id, who := range told {
		if got := during[id]; !slices.Equal(got, []string{"Actions"}) {
			t.Errorf("with an open message %s is in %q", id, got)
		}
		line := w.line(home+"needs", "s-"+id)
		if got := whoIn(line); strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(who, " ", "") {
			t.Errorf("WHO of %s is %q, and not %q", id, got, who)
		}
		w.showsField("the opened "+id, w.viewed(home+"needs", id), "Message", inLine)
	}
	w.shows(home, "Actions 9")
	w.shows("/f/", "Actions 3", "Running 0")
	for _, n := range messages {
		w.must(w.book.AnswerWish(n, "It is seen", keeper))
	}
	for id := range told {
		_, err := w.book.Tell(id, "Mind the margin of "+id, conductor)
		w.must(err)
	}
	w.hides(listed+"?ended=1", inLine)
	if after := where(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("after the answers and with notes of the orchestrator the stories are in %v, and before the messages they were in %v", after, before)
	}
}

func TestOnlyAMessageThatWaitsDoesNotColourTheNumberOfActions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	_, err := w.book.Tell("sto_1", "Hold it", keeper)
	w.must(err)
	if tile := w.tiles()["Scriptorium"]; strings.Contains(tile, "tone-waiting") || !strings.Contains(words(tile), "Actions 0") {
		t.Errorf("a message alone is counted or coloured on the tile as if a person were asked:\n%s", tile)
	}
	if menu := between(w.page(home), `<nav class="views"`, "</nav>"); strings.Contains(menu, "tone-waiting") || !strings.Contains(words(menu), "Actions 0") {
		t.Errorf("a message alone is counted or coloured in the menu as if a person were asked:\n%s", menu)
	}
}

func TestAListInShortStillSaysThatAMessageWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 100 {
		tags := []string{strings.Repeat("t", 900), strings.Repeat("u", 900)}
		if i > 50 {
			tags = tenTags
		}
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat("語", 1200), Tags: tags})
	}
	_, err := w.book.Tell("sto_050", "Hold it", keeper)
	w.must(err)
	body := w.page(listed)
	if !strings.Contains(body, "it is shown in short") {
		t.Fatalf("the list of %d bytes is not shown in short", len(body))
	}
	if line := words(rowsOf(body)["s-sto_050"]); !strings.Contains(line, inLine) || !strings.Contains(line, "orchestrator") {
		t.Errorf("the line of the message is %q", line)
	}
	if row := between(body, `<td class="id"><span data-id="sto_051">`, "</tr>"); whoIn(row) != "backlog" || strings.Contains(row, `class="dot`) {
		t.Errorf("a line in short names %q: %s", whoIn(row), row)
	}
	for id, want := range map[string]string{
		"sto_049": "idea backlog for AGE " + strings.Repeat("t", 900) + " …",
		"sto_051": "idea backlog for AGE " + strings.Join(tenTags, ", "),
	} {
		row := rowsOf(body)["s-"+id]
		if got := strings.Split(inPlaces(row), " | ")[2]; got != want {
			t.Errorf("under the title %s says in short %q, and not %q", id, got, want)
		}
		if strings.Contains(row, "<button") || strings.Count(row, "<a ") != 1 {
			t.Errorf("a row in short holds more than the link of its title: %s", row)
		}
	}
}

func TestWhoMayNotAskReadsTheMessagesAndHasNoField(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		person string
		roles  bool
	}{"whoever may only see": {"di", true}, "whoever the factory does not name": {"eve", false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			if c.roles {
				w.source.staffed = true
				w.apply(func(set *engine.Set) {
					set.Roles = map[string][]string{"patron": {}, "reader": {"see"}, "admin": staff.Rights()}
					set.People = map[string][]string{"ann": {"patron", "admin"}, "di": {"reader"}}
				})
			}
			w.create("sto_1", engine.Created{Title: "Ode"})
			n, err := w.book.Tell("sto_1", "Hold it", keeper)
			w.must(err)
			w.must(w.book.AnswerWish(n, "It is on hold", keeper))
			paths := []string{listed + "/sto_1", opens(listed, "sto_1")}
			form := w.field(paths[0], "ann")
			w.source.person = c.person
			for _, path := range paths {
				if got := messagesOf(w.lands(path, "Person", c.person).Body.String()); len(got) != 1 || !strings.Contains(got[0], "Hold it") || !strings.Contains(got[0], "It is on hold") {
					t.Errorf("%s shows %s the messages %q", path, c.person, got)
				}
				if got := w.fields(path, c.person); len(got) != 0 {
					t.Errorf("%s offers %s %+v", path, c.person, got)
				}
			}
			if got := w.post(form, "reason", "Bin it"); got.Code != http.StatusForbidden || len(w.source.acts) != 0 {
				t.Errorf("a message of %s answers %d, and stored is %+v", c.person, got.Code, w.source.acts)
			}
		})
	}
}

func TestAMessageIsWrittenOnANarrowScreenWithTheKeyboardAndWithoutScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	n, err := w.book.Tell("sto_1", strings.Repeat("unbroken", 30), keeper)
	w.must(err)
	w.must(w.book.AnswerWish(n, "It is on hold", keeper))
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	const text = "Go on with it"
	for path, scheme := range map[string]string{w.itemOf(listed, "sto_1"): "light", listed + "/sto_1": "dark"} {
		w.source.acts = nil
		c.Look(360, 800, scheme, "reduce")
		fits := func(when string) {
			t.Helper()
			ok := false
			if c.Run("document.documentElement.scrollWidth <= innerWidth", &ok); !ok {
				t.Errorf("%s in %s %s is wider than the screen", when, scheme, path)
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s in %s these are below 4.5:1 on %s: %s", when, scheme, path, strings.Join(bad, ", "))
			}
		}
		reaches := func(what string) {
			t.Helper()
			reached, seen := false, false
			for i := 0; i < 80 && !reached; i++ {
				c.Press("Tab")
				c.Run("document.activeElement === document.querySelector('"+what+"')", &reached)
			}
			if c.Run("getComputedStyle(document.activeElement).outlineStyle === 'solid'", &seen); !reached || !seen {
				t.Fatalf("on %s Tab reaches %s: %t, and its outline is seen: %t", path, what, reached, seen)
			}
		}
		c.Open(base + path)
		c.Wait(fmt.Sprintf("location.pathname + location.search === %q && document.querySelector('.message textarea')", path))
		fits("before it is sent,")
		reaches(".message textarea")
		c.Type(text)
		reaches(".message button")
		c.Press("Enter")
		c.Wait("location.pathname + location.hash === '" + listed + "/sto_1#messages' && [...document.querySelectorAll('article.message')].some(e => e.textContent.includes('" + text + "') && e.textContent.includes('" + awaitsAnswer + "'))")
		fits("once it is sent,")
		if len(w.source.acts) != 1 || w.last().What != cloud.ActTell || w.last().Reason != text {
			t.Errorf("%s sent %+v", path, w.source.acts)
		}
	}
}

func TestANoteOfTheOrchestratorStandsWithItsWriterAndTimeAndDoesNotWait(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	n, err := w.book.Tell("sto_1", "Mind the margin", conductor)
	w.must(err)
	const story = listed + "/sto_1"
	want := regexp.MustCompile(`^satelle, \d{4}-\d\d-\d\d \d\d:\d\d UTC Mind the margin a note for the agent that works on this$`)
	for _, path := range []string{story, opens(listed, "sto_1")} {
		if got := messagesOf(w.lands(path).Body.String()); len(got) != 1 || !want.MatchString(got[0]) {
			t.Errorf("%s shows the messages %q", path, got)
		}
	}
	w.shows(story, fmt.Sprintf("note %d for the agent", n))
}
