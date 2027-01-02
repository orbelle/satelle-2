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
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	needs   = home + "needs"
	waiting = `href="/f/fac_1/stories/sto_1?in=needs">Open the story that waits: Title of sto_1</a>`
)

var (
	errand = engine.Call{Kind: engine.CallDo, Title: "Fetch the paper", Reason: "The mill gives it only to a person. It is heavy.", Steps: []string{"Walk to the mill", "Carry it home"},
		Links: []string{"https://mill.example/paper?size=a4&n=2"}, Command: "\nfor s in a b; do\n  echo \"$s\" '<b>' && true\ndone"}
	choosing = engine.Call{Kind: engine.CallDecide, Title: "Which ink", Reason: "Both cost money.",
		Options: []engine.Option{{Title: "Black", Follows: "It is dear."}, {Title: "Blue", Follows: "It fades.", Recommended: true}, {Title: "Red", Follows: "It shouts."}}}
	permit = engine.Call{Kind: engine.CallAllow, Title: "Empty the attic", Reason: "It cannot be undone.", Act: "Burn every old draft", Target: "the drafts of the attic",
		Command: "\nburn --all \"$attic\" '<old>' &&\n  sweep", Refused: "The attic stays full."}
)

func valued(c engine.Call, value string) engine.Call {
	c.Value = value
	return c
}

func (w *world) asks(id string, c engine.Call) uint64 {
	w.t.Helper()
	w.create(id, engine.Created{Title: "Title of " + id})
	n, err := w.book.Ask(id, c, keeper)
	w.must(err)
	return n
}

func (w *world) endsWith(id string, c engine.Call) (action uint64) {
	w.t.Helper()
	w.create(id, engine.Created{Title: "Title of " + id})
	w.toInking(id)
	r := w.start(id).Answer("", "")
	r.Call = &c
	w.must(w.book.Finish(r, machine))
	w.book.View(func(_ engine.Applied, s engine.State) { action = s.Items[id].Call.ID })
	return action
}

func (w *world) detail(id string, person ...string) string {
	w.t.Helper()
	return w.viewAs(append(person, "ann")[0], needs, "s-"+id)
}

var (
	aReply  = regexp.MustCompile(`(?s)<form class="reply" method="post" action="([^"]*)">(.*?)</form>`)
	aHidden = regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`)
	aLabel  = regexp.MustCompile(`<label for="reason-[^<]*</label>`)
	aRadio  = regexp.MustCompile(`<input type="radio" name="option" value="([^"]*)"( checked)?>`)
	aButton = regexp.MustCompile(`<button type="submit"(?: name="([^"]*)" value="([^"]*)")?( formnovalidate)?>([^<]*)</button>`)
)

func (w *world) reply(id, button string) offered {
	w.t.Helper()
	return w.replyAt(needs, id, button)
}

func (w *world) replyAt(path, id, button string) offered {
	w.t.Helper()
	detail := ""
	if path == listed+"/"+id {
		detail = w.page(path)
	} else {
		detail = w.viewed(path, "s-"+id)
	}
	form := aReply.FindStringSubmatch(detail)
	if form == nil {
		w.t.Fatalf("%s has no form for its action", id)
	}
	o := offered{html.UnescapeString(form[1]), url.Values{}, ""}
	for _, f := range aHidden.FindAllStringSubmatch(form[2], -1) {
		o.fields.Set(f[1], html.UnescapeString(f[2]))
	}
	for _, r := range aRadio.FindAllStringSubmatch(form[2], -1) {
		if r[2] != "" {
			o.fields.Set("option", r[1])
		}
	}
	for _, b := range aButton.FindAllStringSubmatch(form[2], -1) {
		if b[4] == button {
			if o.text = b[4]; b[1] != "" {
				o.fields.Set(b[1], b[2])
			}
		}
	}
	if o.text == "" {
		w.t.Fatalf("%s has no button %q: %s", id, button, words(form[2]))
	}
	return o
}

func (w *world) refuses(a cloud.Act, do error) {
	w.t.Helper()
	if do == nil {
		w.t.Fatalf("%+v was not refused", a)
	}
	w.must(w.book.Note(cloud.OpRefused, a.About, map[string]string{"Reason": do.Error()}, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
}

var bo = engine.Actor{Name: "bo", Kind: ledger.KindPerson}

func TestAClosedActionSaysWhatIsAskedByWhomAndSinceWhen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.source.hosts = []cloud.Host{{ID: 7, Machine: "attic"}}
		w.create("sto_1", engine.Created{Title: "Ode"})
		w.toInking("sto_1")
		run := w.startsAt("sto_1", "host 7", "attic (host 7)", machine)
		time.Sleep(3 * time.Hour)
		r := run.Answer("", "")
		r.Call = &errand
		w.must(w.book.Finish(r, machine))
		first := len(w.source.events["fac_1"])
		w.create("sto_2", engine.Created{Title: "Sonnet"})
		time.Sleep(time.Hour)
		second, err := w.book.Ask("sto_2", choosing, keeper)
		w.must(err)
		time.Sleep(time.Hour)
		for _, path := range []string{home, needs} {
			for key, want := range map[string]string{
				"s-sto_1": fmt.Sprintf("%d Fetch the paper (Ode) do operator 2h 0m", first),
				"s-sto_2": fmt.Sprintf("%d Which ink (Sonnet) decide operator 1h 0m", second),
			} {
				if got := words(w.line(path, key)); got != want {
					t.Errorf("%s of %s is %q, and not %q", key, path, got, want)
				}
			}
		}
		w.has("who asked for the first", w.openedAt(needs, "s-sto_1"), fmt.Sprintf("Asked by scribe @ m7 , as action %d", first))
		w.has("who asked for the second", w.openedAt(needs, "s-sto_2"), fmt.Sprintf("Asked by ann , as action %d", second))
		w.source.beat(cloud.Host{ID: 9, Machine: "nut"})
		w.has("who asked for the first, once the machine has left the list", w.openedAt(needs, "s-sto_1"), fmt.Sprintf("Asked by scribe @ attic , as action %d", first))
		time.Sleep(time.Hour)
	})
}

func TestAnOpenedDoShowsAllThatIsNeededToDoIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	n := w.endsWith("sto_1", errand)
	detail := w.detail("sto_1")
	w.has("the opened action", words(detail), errand.Reason, "Walk to the mill Carry it home", "Links, as scribe wrote them "+errand.Links[0], "Command, as scribe wrote it")
	if links := linksOf(detail); !slices.Contains(links, link{errand.Links[0], errand.Links[0]}) || !strings.Contains(detail, waiting) {
		t.Errorf("the opened action leads to %q, or not to its story:\n%s", links, detail)
	}
	if want := fmt.Sprintf("<pre class=\"text\" id=\"command-%d\">\n%s</pre>", n, errand.Command); !strings.Contains(html.UnescapeString(detail), want) || !strings.Contains(detail, fmt.Sprintf(`data-copy="command-%d" hidden>Copy</button>`, n)) {
		t.Errorf("the command and its button are not shown:\n%s", detail)
	}
}

func TestAnOpenedDecisionShowsWhatFollowsFromEachOption(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	detail := w.detail("sto_1")
	w.has("the opened decision", words(detail), choosing.Reason, "Black It is dear. Blue recommended It fades. Red It shouts.")
	if got := fmt.Sprint(aRadio.FindAllStringSubmatch(detail, -1)); strings.Count(got, "checked") != 2 || w.reply("sto_1", "Choose").fields.Get("option") != "2" {
		t.Errorf("the options are %s", got)
	}
	if !strings.Contains(detail, waiting) {
		t.Errorf("the opened decision does not lead to its story:\n%s", detail)
	}
}

func TestAnOpenedRequestForPermissionShowsWhatWillBeDoneToWhatAndWhatARefusalMeans(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	n := w.endsWith("sto_1", permit)
	w.has("the row of the request", words(w.line(needs, "s-sto_1")), "Empty the attic (Title of sto_1) allow operator")
	detail := w.detail("sto_1")
	w.has("the opened request", words(detail), fmt.Sprintf("%s Asked by scribe @ desk , as action %d What exactly will happen %s To what %s Command, as scribe wrote it", permit.Reason, n, permit.Act, permit.Target), "Refuse "+permit.Refused)
	if want := fmt.Sprintf("<pre class=\"text\" id=\"command-%d\">\n%s</pre>", n, permit.Command); !strings.Contains(html.UnescapeString(detail), want) || !strings.Contains(detail, fmt.Sprintf(`data-copy="command-%d" hidden>Copy</button>`, n)) {
		t.Errorf("the command and its button are not shown:\n%s", detail)
	}
	bare := permit
	bare.Command = ""
	w.asks("sto_2", bare)
	detail = w.detail("sto_2")
	w.has("a request with no command", words(detail), "To what "+permit.Target+" Allow once ", "Refuse "+permit.Refused)
	if strings.Contains(detail, "Command, as") || strings.Contains(detail, "data-copy") {
		t.Errorf("a request with no command shows one:\n%s", detail)
	}
}

func TestAlwaysAllowSaysThatTheRuleComesIntoForceOnlyAfterAReview(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", permit)
	const says = "asks for a rule of the factory, which comes into force only once it is reviewed"
	if got := words(w.detail("sto_1")); !strings.Contains(got, says+". Refuse "+permit.Refused) || strings.Count(got, says) != 1 || strings.Index(got, says) > strings.Index(got, "Allow once Always allow Refuse Send back") {
		t.Errorf("what follows from Always allow is not said once, before the buttons: %s", got)
	}
}

func TestTheHistoryOfAnItemSaysWhichPermissionWasAskedForAndHowItWasAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i, c := range []struct{ answer, says string }{
		{engine.ReplyOnce, "once: allowed for this one run"},
		{engine.ReplyAlways, "always: allowed for this one run, and wanted as a rule"},
		{engine.ReplyNo, "no: refused"},
	} {
		id := fmt.Sprintf("sto_%d", i+1)
		n := w.endsWith(id, permit)
		w.must(w.book.Reply(n, c.answer, "I looked at it", bo))
		_, ledger, _ := strings.Cut(w.page(listed+"/"+id), `id="ledger"`)
		w.has("the history of "+id, words(ledger),
			fmt.Sprintf("asked for permission by scribe, action %d: Empty the attic It cannot be undone.; what exactly will happen: Burn every old draft; to what: the drafts of the attic", n),
			fmt.Sprintf("bo inking answered action %d, Empty the attic: %s I looked at it", n, c.says))
	}
}

func TestAnActionIsAnsweredFromItsRowWithoutScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	doing, deciding, allowing := w.asks("sto_1", errand), w.asks("sto_2", choosing), w.asks("sto_3", permit)
	for _, c := range []struct {
		id, button string
		action     uint64
		says       string
		want       []string
	}{
		{"sto_1", "Done", doing, "Fetch the paper: done", []string{"done"}},
		{"sto_1", "Cannot do it", doing, "Fetch the paper: cannot", []string{"cannot"}},
		{"sto_1", "Send back", doing, "Fetch the paper: back", []string{"back"}},
		{"sto_2", "Choose", deciding, "Which ink: 2: Blue", []string{"2"}},
		{"sto_2", "Choose", deciding, "Which ink: 3: Red", []string{"3", "option", "3"}},
		{"sto_2", "None of these", deciding, "Which ink: none", []string{"none"}},
		{"sto_2", "Send back", deciding, "Which ink: back", []string{"back"}},
		{"sto_3", "Allow once", allowing, "Empty the attic: once: allowed for this one run", []string{"once"}},
		{"sto_3", "Always allow", allowing, "Empty the attic: always: allowed for this one run, and wanted as a rule", []string{"always"}},
		{"sto_3", "Refuse", allowing, "Empty the attic: no: refused", []string{"no"}},
		{"sto_3", "Send back", allowing, "Empty the attic: back", []string{"back"}},
	} {
		w.source.acts = nil
		o := w.reply(c.id, c.button)
		sent := w.post(o, append([]string{"reason", " as I said "}, c.want[1:]...)...)
		if sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
			t.Fatalf("%s is answered with %d, and sent %+v", c.button, sent.Code, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != cloud.ActReply || a.About != c.id || a.For != c.action || a.Answer != c.want[0] || a.Reason != "as I said" {
			t.Errorf("%s sent %+v", c.button, a)
		}
		says := fmt.Sprintf("ann asked: answer action %d, %s waits", c.action, c.says)
		w.has("the row while its answer waits", words(w.detail(c.id)), says)
	}
	w.source.acts = nil
	for _, wrong := range [][2]string{{"for", ""}, {"for", "0"}, {"option", ""}, {"option", "\x00"}, {"about", ""}} {
		if got := w.post(w.reply("sto_2", "Choose"), wrong[0], wrong[1]); got.Code != http.StatusBadRequest || len(w.source.acts) != 0 {
			t.Errorf("with %s as %q it answers %d, and holds %+v", wrong[0], wrong[1], got.Code, w.source.acts)
		}
	}
}

func TestTheNoteIsAskedForOnlyWhereTheAnswerNeedsIt(t *testing.T) {
	w := newWorld(t)
	w.asks("sto_1", errand)
	w.asks("sto_2", valued(errand, "the number of the account"))
	w.asks("sto_3", choosing)
	w.asks("sto_4", permit)
	w.create("sto_5", engine.Created{Title: "Ode"})
	w.toPatron("sto_5")
	needed := map[string]string{"sto_1": "Cannot do it and Send back", "sto_2": "Cannot do it and Send back", "sto_3": "None of these and Send back", "sto_4": "Refuse and Send back", "sto_5": "No"}
	c, _ := w.chromium(needs)
	base := originOf(c)
	c.Scripts(false)
	c.Look(390, 900, "light", "reduce")
	button := func(text string) (selector string) {
		t.Helper()
		c.Run(fmt.Sprintf(`(() => { const all = [...document.querySelectorAll('.reply button')], i = all.findIndex(b => b.textContent === %q); return '.reply button:nth-of-type(' + (i + 1) + ')'; })()`, text), &selector)
		return selector
	}
	at := map[string]string{}
	for id := range needed {
		at[id] = w.itemOf(needs, id)
	}
	for _, s := range []struct {
		id, button, label string
		needs             bool
	}{
		{"sto_1", "Done", "Reason", false}, {"sto_1", "Cannot do it", "Reason", true}, {"sto_1", "Send back", "Reason", true},
		{"sto_2", "Done", "the number of the account", false}, {"sto_2", "Cannot do it", "the number of the account", true}, {"sto_2", "Send back", "the number of the account", true},
		{"sto_3", "Choose", "Reason", false}, {"sto_3", "None of these", "Reason", true}, {"sto_3", "Send back", "Reason", true},
		{"sto_4", "Allow once", "Reason", false}, {"sto_4", "Always allow", "Reason", false}, {"sto_4", "Refuse", "Reason", true}, {"sto_4", "Send back", "Reason", true},
		{"sto_5", "Yes", "Reason", false}, {"sto_5", "No", "Reason", true},
	} {
		w.source.acts = nil
		c.Open(base + at[s.id])
		c.Wait("document.querySelector('.reply') && document.URL.endsWith('" + at[s.id] + "')")
		var fits bool
		c.Run(fmt.Sprintf("document.documentElement.scrollWidth <= innerWidth && (e => e.labels[0].textContent === %q && document.getElementById(e.getAttribute('aria-describedby')).innerText === %q)(document.querySelector('.reply textarea'))", s.label, "Needed for "+needed[s.id]), &fits)
		if !fits {
			t.Errorf("%s: the page is wider than the screen, or its field is not %q, needed for %s", s.id, s.label, needed[s.id])
		}
		if s.id == "sto_3" {
			c.Click(".reply input[value='3']")
		}
		c.Click(".reply textarea")
		c.Press("Enter")
		c.Wait("document.querySelector('.reply textarea').value === '\\n'")
		var same bool
		c.Run("document.URL.endsWith('"+at[s.id]+"')", &same)
		if !same || len(w.source.acts) != 0 {
			t.Errorf("Enter in the note of %s leaves the page as it was %t, and sent %+v", s.id, same, w.source.acts)
		}
		c.Run("document.querySelector('.reply textarea').value = ''; document.activeElement.blur()", nil)
		c.Click(button(s.button))
		if !s.needs {
			c.Wait("location.pathname === '/f/fac_1/now'")
			if len(w.source.acts) != 1 {
				t.Errorf("%s of %s sent %+v", s.button, s.id, w.source.acts)
			}
			continue
		}
		c.Wait("document.activeElement === document.querySelector('.reply textarea')")
		var stays bool
		c.Run("document.URL.endsWith('"+at[s.id]+"') && (!document.querySelector('.reply input[type=radio]') || document.querySelector('.reply input[value=\"3\"]').checked)", &stays)
		if !stays || len(w.source.acts) != 0 {
			t.Errorf("%s of %s with no note leaves the page as it was %t, and sent %+v", s.button, s.id, stays, w.source.acts)
		}
	}
}

func TestTheCommandIsCopiedAsItWasWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	n := w.asks("sto_1", errand)
	d := w.desk(needs + "?open=sto_1")
	button := fmt.Sprintf("[data-copy=command-%d]", n)
	copies := func(when string) {
		t.Helper()
		d.is(when, fmt.Sprintf("document.querySelector('%s').getClientRects().length === 1", button))
		d.Run("window.copied = ''; navigator.clipboard.writeText = text => { window.copied = text; return Promise.resolve(); }", nil)
		d.Click(button)
		d.is(when, fmt.Sprintf("copied === %q", errand.Command))
		d.tick(2 * time.Second)
	}
	copies("at the start")
	d.Run("window.seen = document.querySelector('"+button+"')", nil)
	d.change(func() { w.asks("sto_2", choosing) })
	if got := d.tick(10 * time.Second); got != "changes page" {
		t.Fatalf("the page asks for %q", got)
	}
	d.is("after a refresh", "seen.isConnected && document.querySelector('.views a[href$=\"/needs\"] .count')?.textContent === '2'")
	copies("after a refresh")
	d.change(func() {
		w.must(w.book.Reply(n, engine.ReplyCannot, "", patron))
		n, _ = w.book.Ask("sto_1", errand, keeper)
	})
	d.open(listed + "/sto_1")
	button = fmt.Sprintf("[data-copy=command-%d]", n)
	copies("on the page of the story, of another action")
}

func TestAnAnsweredActionLeavesTheListOnARefresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := w.asks("sto_1", choosing), w.asks("sto_2", choosing)
	d := w.desk(needs)
	d.change(func() { w.must(w.book.Reply(first, "2", "", bo)) })
	d.tick(10 * time.Second)
	d.is("the answered one is gone", "!document.querySelector('#s-sto_1') && document.querySelector('#s-sto_2')")

	d.open(needs + "?open=sto_2")
	d.Click(".reply input[value='3']")
	d.Run("document.activeElement.blur()", nil)
	d.change(func() { w.asks("sto_3", errand) })
	d.tick(10 * time.Second)
	d.is("the choice stays", "document.querySelector('.views a[href$=\"/needs\"] .count')?.textContent === '2' && document.querySelector('.reply input[value=\"3\"]').checked")
	d.is("the form is that of the action", fmt.Sprintf("document.querySelector('.reply input[name=for]').value === '%d'", second))
}

func TestWhoeverIsSecondIsToldWhoAnsweredAndWhat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, gone := w.asks("sto_1", choosing), w.asks("sto_2", choosing)
	late := func(id string, action uint64, before func()) string {
		t.Helper()
		o := w.reply(id, "Choose")
		w.post(o)
		a := w.source.acts[len(w.source.acts)-1]
		before()
		w.refuses(a, w.book.Reply(action, a.Answer, "", patron))
		w.source.acts[len(w.source.acts)-1].Event = uint64(len(w.source.events["fac_1"]))
		return o.action
	}
	at := late("sto_1", first, func() { w.must(w.book.Reply(first, "3", "I like red", bo)) })
	const why = "bo answered it first: 3: Red, with the note: I like red"
	w.shows(at, fmt.Sprintf("answer action %d, Which ink: 2: Blue", first), "was refused : "+why)
	if said := w.told(w.source.acts[0].ID); said.State != "refused" || said.Reason != why {
		t.Errorf("an AI client is told %+v", said)
	}

	fourth := w.asks("sto_4", choosing)
	at = late("sto_4", fourth, func() {
		w.must(w.book.Reply(fourth, "1", "", patron))
		_, err := w.book.TakeBack(uint64(len(w.source.events["fac_1"])), "", patron)
		w.must(err)
		w.must(w.book.Reply(fourth, "3", "I like red", bo))
	})
	w.shows(at, fmt.Sprintf("answer action %d, Which ink: 2: Blue", fourth), "was refused : "+why)

	at = late("sto_2", gone, func() { w.must(w.book.Move("sto_2", "binned", "", "no", patron)) })
	w.shows(at, fmt.Sprintf("was refused : there is no open action %d", gone))
	w.hides(at, "answered it first")

	third := w.asks("sto_3", errand)
	w.post(w.reply("sto_3", "Send back"))
	a := w.source.acts[len(w.source.acts)-1]
	w.refuses(a, w.book.Reply(third, a.Answer, "", patron))
	w.must(w.book.Reply(third, engine.ReplyDone, "", bo))
	w.shows("/f/fac_1/acts/"+a.ID, "was refused : an action is sent back with a note")
}

func TestOnlyAPersonOfTheFactoryIsOfferedTheAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", errand)
	w.asks("sto_2", choosing)
	w.asks("sto_3", permit)
	for person, may := range map[string]bool{"ann": true, "bo": true, "eve": false} {
		do, decide, allow := w.detail("sto_1", person), w.detail("sto_2", person), w.detail("sto_3", person)
		w.has("the do for "+person, words(do), errand.Reason, errand.Steps[1], errand.Links[0], "Command, as ann wrote it")
		w.has("the decision for "+person, words(decide), choosing.Reason, "Blue recommended It fades.", "Red It shouts.")
		w.has("the request for permission for "+person, words(allow), permit.Reason, permit.Act, permit.Target, "Command, as ann wrote it", permit.Refused)
		for _, detail := range []string{do, decide, allow} {
			if strings.Contains(words(detail), "Who can answer: ann, bo") == may {
				t.Errorf("%s reads who can answer: %t: %s", person, may, words(detail))
			}
			for _, part := range []string{"<form", `type="submit"`, "<textarea"} {
				if strings.Contains(detail, part) != may {
					t.Errorf("%s is shown %s: %t", person, part, !may)
				}
			}
		}
		if got := len(aRadio.FindAllString(decide, -1)); got != map[bool]int{true: 3}[may] {
			t.Errorf("%s is shown %d options to choose", person, got)
		}
	}
}

func TestWhatAnAgentWroteInAnActionStaysTextAndLeadsOnlyToHttps(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const markup = `<img src=x> [here](https://evil.example/) **now**`
	leads := []string{"https://a.example/x?y=1&z=2#w", "HTTPS://b.example"}
	stays := []string{"http://c.example/", "javascript:alert(1)", "data:text/html,x", "mailto:ann@example.com", "//d.example/x", "/f/fac_1/", "https:", "https:///x", "https:e.example", "https://%zz/", " https://f.example/", "[g](https://g.example/)"}
	w.asks("sto_1", engine.Call{Kind: engine.CallDo, Title: "T " + markup, Reason: "R " + markup, Steps: []string{"S " + markup}, Links: append(stays, leads...), Command: "C " + markup, Value: "V " + markup})
	w.asks("sto_2", engine.Call{Kind: engine.CallDecide, Title: "T", Reason: "R", Options: []engine.Option{{Title: "O " + markup, Follows: "F " + markup, Recommended: true}, {Title: "o", Follows: "f"}}})
	w.asks("sto_3", engine.Call{Kind: engine.CallAllow, Title: "T", Reason: "R", Act: "A " + markup, Target: "G " + markup, Refused: "N " + markup})
	detail := w.detail("sto_1")
	for _, l := range linksOf(strings.Replace(detail, between(detail, `<p class="tags">`, "</p>"), "", 1)) {
		if len(leads) == 0 || l.text != leads[0] || !strings.EqualFold(l.href, leads[0]) {
			t.Fatalf("it leads to %+v", l)
		}
		leads = leads[1:]
	}
	if len(leads) != 0 {
		t.Errorf("it does not lead to %q", leads)
	}
	for _, address := range stays {
		if !strings.Contains(html.UnescapeString(detail), "<li>"+address+"</li>") {
			t.Errorf("%q is not shown as text", address)
		}
	}
	row := w.line(needs, "s-sto_1") + detail + w.line(needs, "s-sto_2") + w.detail("sto_2") + w.detail("sto_3")
	if strings.Contains(row, "<img") || strings.Contains(row, "<strong") {
		t.Errorf("what an agent wrote is markup:\n%s", row)
	}
	for _, of := range []string{"T ", "R ", "S ", "C ", "V ", "O ", "F ", "A ", "G ", "N "} {
		if !strings.Contains(html.UnescapeString(row), of+markup) {
			t.Errorf("%s is not shown as it was written", of)
		}
	}
}

const itsKey = "the key of <b>the mill</b>, which only the miller hands out"

func (w *world) looksFirst() {
	w.t.Helper()
	w.apply(func(set *engine.Set) {
		set.Actions = &engine.Actions{First: engine.ForOrchestrator}
		set.People = map[string][]string{"ann": {"patron"}}
	})
}

func TestAnActionNamesTheOperatorOrTheOrchestratorRightAfterItsKind(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	marked, open, allow := w.asks("sto_1", errand), w.asks("sto_2", choosing), w.asks("sto_3", permit)
	w.must(w.book.Release(marked, itsKey, keeper))
	for id, want := range map[string]string{
		"sto_1": fmt.Sprintf("%d Fetch the paper (Title of sto_1) do operator", marked),
		"sto_2": fmt.Sprintf("%d Which ink (Title of sto_2) decide orchestrator", open),
		"sto_3": fmt.Sprintf("%d Empty the attic (Title of sto_3) allow operator", allow),
	} {
		story := listed + "/" + id
		for _, path := range []string{home, needs} {
			if got := words(w.line(path, "s-"+id)); !strings.HasPrefix(got, want+" ") {
				t.Errorf("%s of %s is %q, and does not begin with %q", id, path, got, want)
			}
		}
		if n := strings.Count(w.page(story), "<h2>Action</h2>"); n != 1 {
			t.Errorf("the page of %s has %d actions", id, n)
		}
		w.hides(story, "Needs a person", "only you")
	}
}

func TestAnOpenedActionSaysAfterItsReasonWhatOnlyTheOperatorHasForIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	marked, open := w.asks("sto_1", errand), w.asks("sto_2", choosing)
	w.must(w.book.Release(marked, itsKey, keeper))
	for _, s := range []struct {
		path, id, button, answer string
		action                   uint64
		says                     string
	}{
		{listed + "/sto_1", "sto_1", "Done", "done", marked, errand.Command[len(errand.Command)-4:] + " Only the operator has for it: " + itsKey + " Done "},
		{needs, "sto_1", "Done", "done", marked, errand.Command[len(errand.Command)-4:] + " Only the operator has for it: " + itsKey + " Done "},
		{listed + "/sto_2", "sto_2", "Choose", "2", open, fmt.Sprintf("Asked by ann , as action %d The orchestrator can deal with this too. The first answer counts. Black ", open)},
		{needs, "sto_2", "Choose", "2", open, fmt.Sprintf("Asked by ann , as action %d The orchestrator can deal with this too. The first answer counts. Black ", open)},
	} {
		w.source.acts = nil
		got := words(viewIn(w.page(listed + "/" + s.id)))
		if s.path == needs {
			got = w.openedAt(s.path, "s-"+s.id)
		}
		if !strings.Contains(got, s.says) || strings.Count(got, "Only the operator has") != strings.Count(s.says, "Only the operator has") {
			t.Errorf("%s opened at %s does not say %q: %s", s.id, s.path, s.says, got)
		}
		sent := w.post(w.replyAt(s.path, s.id, s.button))
		if sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
			t.Fatalf("%s at %s is answered with %d, and sent %+v", s.id, s.path, sent.Code, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != cloud.ActReply || a.About != s.id || a.For != s.action || a.Answer != s.answer {
			t.Errorf("%s at %s sent %+v", s.id, s.path, a)
		}
	}
}

func TestTheHistoryOfAnItemSaysWhatWasAskedAnsweredAndTakenBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	action := w.asks("sto_1", choosing)
	by := func(a engine.Actor, i int) engine.Actor {
		a.Place, a.Act = cloud.Web, idOf(i)
		return a
	}
	early := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	w.must(w.book.Note(cloud.OpTakenBack, "sto_1", map[string]any{"What": cloud.ActReply, "For": action, "Answer": "3", "Asked": "it is loud", "Reason": "bo took it back",
		"Sent": early, "BackBy": "bo", "BackAt": early.Add(time.Minute)}, by(patron, 1)))
	w.must(w.book.Reply(action, "2", "it is cheap", by(patron, 2)))
	answer := uint64(len(w.source.events["fac_1"]))
	_, err := w.book.TakeBack(answer, "a wrong click", by(bo, 3))
	w.must(err)
	w.must(w.book.Reply(action, "1", "it lasts", by(bo, 4)))
	of := fmt.Sprintf("action %d, Which ink: ", action)
	want := []string{
		"bo idea answered " + of + "1: Black it lasts",
		fmt.Sprintf("bo idea took back answer %d to %s2: Blue a wrong click", answer, of),
		"ann idea answered " + of + "2: Blue it is cheap",
		"ann answered " + of + "3: Red, at 2026-12-24 09:00 UTC; bo took it back at 2026-12-24 09:01 UTC, before a machine had it it is loud",
		fmt.Sprintf("ann idea asked action %d: Which ink", action),
	}
	_, table, _ := strings.Cut(w.page(listed+"/sto_1"), `id="ledger"`)
	rows := regexp.MustCompile(`(?s)<tr id="e(\d+)">.*?</tr>`).FindAllStringSubmatch(table, -1)
	events := w.source.events["fac_1"]
	for i, says := range want {
		e := events[len(events)-1-i]
		line := fmt.Sprintf("%d %s UTC %s", e.Sequence, strings.Replace(e.At[:16], "T", " ", 1), says)
		if got := words(rows[i][0]); got != line {
			t.Errorf("the history says %q, and not %q", got, line)
		}
	}
}

func TestTheHistoryOfAStorySaysThatNoMachineLed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		idea := set.Workflows["essay"].Steps["idea"]
		idea.Limit = engine.Duration(time.Hour)
		set.Workflows["essay"].Steps["idea"] = idea
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.must(w.book.Away(time.Now().Add(-time.Minute), machine))
	_, ledger, _ := strings.Cut(w.page(listed+"/sto_1"), `id="ledger"`)
	if w.has("the history", words(ledger), "resumed no machine led, and that time counts against no limit"); strings.Contains(ledger, "prime") {
		t.Errorf("the history calls a machine prime:\n%s", words(ledger))
	}
}

var conductor = engine.Actor{Name: "satelle", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}

func questioned(set *engine.Set) {
	set.Actions = &engine.Actions{First: engine.ForOrchestrator}
	set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	gate := set.Gates["patron"]
	gate.Question, gate.Yes, gate.No = "Does {title} please?", "It is printed.", "It is written again."
	set.Gates["patron"] = gate
}

func (w *world) wonders(id string) (question uint64) {
	w.t.Helper()
	w.create(id, engine.Created{Title: "Title of " + id})
	w.toPatron(id)
	return uint64(len(w.source.events["fac_1"]))
}

func (w *world) inOrder(what, text string, parts ...string) {
	w.t.Helper()
	left := text
	for _, part := range parts {
		_, after, found := strings.Cut(left, part)
		if !found {
			w.t.Errorf("%s does not show %q in its place: %s", what, part, text)
			return
		}
		left = after
	}
}

func TestTheTitleOfAnActionSaysWhatIsAskedAndAboutWhichStory(t *testing.T) {
	t.Parallel()
	w := filled(t)
	doing := w.asks("sto_6", errand)
	w.apply(func(set *engine.Set) {
		questioned(set)
		set.Actions = nil
	})
	question := w.wonders("sto_7")
	w.apply(func(set *engine.Set) {
		gate := set.Gates["patron"]
		gate.Question, gate.Yes, gate.No = "Is it good?", "It is.", "It is not."
		set.Gates["patron"] = gate
	})
	plain := w.wonders("sto_8")
	for _, path := range []string{home, needs, filter(engine.InActions)} {
		for key, want := range map[string]string{
			"s-sto_6":      fmt.Sprintf("%d Fetch the paper (Title of sto_6) do operator", doing),
			"s-sto_7":      fmt.Sprintf("%d Does Title of sto_7 please? decide operator", question),
			"s-sto_8":      fmt.Sprintf("%d Is it good? (Title of sto_8) decide operator", plain),
			"s-sto_1":      "sto_1 Ode to rain: patron is asked to pass it inking operator mood :wet tag :long",
			"s-sto_3":      "sto_3 Lost limerick: the ink ran dry ! limbo orchestrator",
			"queue-monday": "Queue queue monday holds 1 and waits to be started by person waits operator",
		} {
			if got := w.ageless(path, w.line(path, key)); got != want {
				t.Errorf("%s of %s is %q, and not %q", key, path, got, want)
			}
		}
		w.hides(path, "only you")
	}
	w.shows(listed+"?q=action:decide", "Does Title of sto_7 please?")
}

func TestWhatIsForTheOperatorStandsBeforeWhatIsForTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.asks("sto_1", errand)
	w.create("sto_2", engine.Created{Title: "Ode"})
	w.toPatron("sto_2")
	w.create("sto_3", engine.Created{Title: "Ballad"})
	w.finish(w.toPatron("sto_3"), engine.Passed, "", patron)
	w.start("sto_3")
	for _, path := range []string{home, needs, filter(engine.InActions)} {
		want := []string{"sto_2", "queue-monday", "sto_1"}
		if path == home {
			want = append(want, "sto_3")
		}
		w.equal(path, entriesOf(w.page(path)), want...)
	}
}

func TestTheOperatorAnswersWhatIsForTheOrchestratorAndReadsThatTheFirstAnswerCounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(questioned)
	const counts = "The first answer counts."
	action, question := w.asks("sto_1", choosing), w.wonders("sto_2")
	for _, s := range []struct {
		id, button, what, answer string
		of                       uint64
	}{{"sto_1", "Choose", cloud.ActReply, "2", action}, {"sto_2", "Yes", cloud.ActAnswer, "yes", question}} {
		w.source.acts = nil
		w.has("what is for the orchestrator", w.openedAt(needs, "s-"+s.id), "who :orchestrator", counts)
		if sent := w.post(w.reply(s.id, s.button)); sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
			t.Fatalf("%s is answered with %d, and sent %+v", s.id, sent.Code, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != s.what || a.About != s.id || a.For != s.of || a.Answer != s.answer || a.Reason != "" {
			t.Errorf("%s of %s sent %+v", s.button, s.id, a)
		}
	}
	w.source.acts = nil
	w.must(w.book.Release(action, itsKey, conductor))
	w.must(w.book.Release(question, "yes It scans well.", conductor))
	for _, id := range []string{"sto_1", "sto_2"} {
		if got := w.openedAt(needs, "s-"+id); strings.Contains(got, counts) || !strings.Contains(got, "who :operator") {
			t.Errorf("%s, which was passed on, is still for the orchestrator: %s", id, got)
		}
	}
	w.must(w.book.Recall(action, "the price is known", conductor))
	w.has("what was taken back", w.openedAt(needs, "s-sto_1"), "who :orchestrator", counts)
}

func TestTheHistoryOfAnItemSaysWhatWasTakenBackFromTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(questioned)
	passed := w.asks("sto_1", choosing)
	w.must(w.book.Release(passed, itsKey, conductor))
	w.must(w.book.Recall(passed, "the price is known", conductor))
	w.create("sto_2", engine.Created{Title: "Ode"})
	own, err := w.book.Ask("sto_2", errand, conductor)
	w.must(err)
	w.must(w.book.Recall(own, "I can do it", conductor))
	for id, says := range map[string]string{
		"sto_1": fmt.Sprintf("took back action %d, %s, from the operator the price is known", passed, choosing.Title),
		"sto_2": fmt.Sprintf("took back action %d, %s, which ended it I can do it", own, errand.Title),
	} {
		_, table, _ := strings.Cut(w.page(listed+"/"+id), `id="ledger"`)
		w.has("the history of "+id, words(table), conductor.Name+" idea "+says)
	}
}

func TestAnOpenedActionLeadsFromTheQuestionToTheButtonsInOneOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		questioned(set)
		set.Gates["muse"] = engine.Gate{Person: "patron", Question: "Does it sing?", Yes: "It is sung.", No: "It is hummed."}
		inking := set.Workflows["essay"].Steps["inking"]
		inking.Gates = [][]string{{"critic"}, {"patron", "muse"}}
		set.Workflows["essay"].Steps["inking"] = inking
	})
	w.must(w.book.Release(w.asks("sto_1", errand), itsKey, conductor))
	w.must(w.book.Release(w.asks("sto_2", choosing), itsKey, conductor))
	w.asks("sto_3", permit)
	w.create("sto_4", engine.Created{Title: "Ode"})
	first := w.toPatron("sto_4").Gate
	question := uint64(len(w.source.events["fac_1"]))
	w.start("sto_4")
	w.must(w.book.Release(question, "yes It scans well.", conductor))
	const only = "Only the operator has for it: " + itsKey
	ask := map[string][]string{
		"patron": {"Does Ode please?", "who :operator", "gate patron judges revision", "The orchestrator recommends yes: It scans well.", "Yes It is printed.", "No It is written again.", "Reason Needed for No", "Yes No"},
		"muse":   {"Does it sing?", "who :orchestrator", "gate muse judges revision", "Yes It is sung.", "No It is hummed.", "Reason Needed for No", "Yes No"},
	}
	if first == "muse" {
		ask["patron"], ask["muse"] = slices.Delete(ask["patron"], 3, 4), slices.Insert(ask["muse"], 3, "The orchestrator recommends yes: It scans well.")
		ask["patron"][1], ask["muse"][1] = ask["muse"][1], ask["patron"][1]
	}
	second := map[string]string{"patron": "muse", "muse": "patron"}[first]
	for id, parts := range map[string][]string{
		"sto_1": {errand.Title, "who :operator", errand.Reason, errand.Steps[1], errand.Links[0], only, "Done The step", "Cannot do it The step", "Send back The step", "Reason Needed for Cannot do it and Send back", "Done Cannot do it Send back"},
		"sto_2": {choosing.Title, "who :operator", choosing.Reason, only, "Black It is dear.", "Blue recommended It fades.", "None of these The step", "Reason Needed for None of these and Send back", "Choose None of these Send back"},
		"sto_3": {permit.Title, "who :operator", permit.Reason, permit.Act, permit.Target, "Allow once The step", "Refuse " + permit.Refused, "Reason Needed for Refuse and Send back", "Allow once Always allow Refuse Send back"},
		"sto_4": append(ask[first], ask[second]...),
	} {
		w.inOrder(id, w.openedAt(needs, "s-"+id), append(parts, "Open the story that waits")...)
	}
}

func TestTheTagsOfAnOpenedActionSayHowLongItWaitsSinceItWasAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.apply(questioned)
		action, question := w.asks("sto_1", errand), w.wonders("sto_2")
		time.Sleep(3 * time.Hour)
		w.must(w.book.Release(action, itsKey, conductor))
		w.must(w.book.Release(question, "yes It scans well.", conductor))
		time.Sleep(time.Hour)
		w.has("the tags of the do", w.openedAt(needs, "s-sto_1"), "who :operator kind :do story : sto_1 waiting : 4h 0m reviewed :orchestrator")
		w.has("the tags of the question", w.openedAt(needs, "s-sto_2"), "who :operator kind :decide story : sto_2 waiting : 4h 0m reviewed :orchestrator")
		time.Sleep(time.Hour)
	})
}

func TestOnlyWhatTheOrchestratorPassedOnIsTaggedAsReviewed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.create("sto_4", engine.Created{Title: "Ode"})
	w.toPatron("sto_4")
	w.apply(questioned)
	w.must(w.book.Release(w.asks("sto_1", errand), itsKey, conductor))
	w.must(w.book.Release(w.asks("sto_2", errand), itsKey, keeper))
	back := w.asks("sto_8", choosing)
	w.must(w.book.Release(back, itsKey, conductor))
	w.must(w.book.Recall(back, "it is known", conductor))
	w.asks("sto_3", permit)
	w.asks("sto_5", choosing)
	w.must(w.book.Release(w.wonders("sto_6"), "no It limps.", conductor))
	w.must(w.book.Release(w.wonders("sto_7"), "no It limps.", keeper))
	for id, want := range map[string]bool{"sto_1": true, "sto_2": false, "sto_3": false, "sto_4": false, "sto_5": false, "sto_6": true, "sto_7": false, "sto_8": false} {
		if got := w.openedAt(needs, "s-"+id); strings.Contains(got, "reviewed :orchestrator") != want {
			t.Errorf("%s is tagged as reviewed: %t: %s", id, !want, got)
		}
	}
	w.has("what the orchestrator recommends", w.openedAt(needs, "s-sto_6"), "The orchestrator recommends no: It limps.")
	w.has("what a person recommends", w.openedAt(needs, "s-sto_7"), "ann recommends no: It limps.")
}

func TestAnOpenedActionOffersNoMoveAndNoHoldAndLeadsToItsStory(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.asks("sto_6", errand)
	w.apply(questioned)
	w.wonders("sto_7")
	for _, id := range []string{"sto_1", "sto_3", "sto_6", "sto_7"} {
		for _, path := range []string{home, needs, filter(engine.InActions)} {
			detail := w.viewed(path, id)
			if strings.Contains(detail, `value="hold"`) || strings.Contains(detail, `value="move"`) {
				t.Errorf("%s opened at %s offers a hold or a move: %s", id, path, words(detail))
			}
			if !strings.Contains(detail, `<a class="open-story" href="`+listed+"/"+id+`?in=`) {
				t.Errorf("%s opened at %s does not lead to its story: %s", id, path, words(detail))
			}
		}
	}
}

func TestTheStoryPageNamesTheAnswerThatStandsAndAGateWithoutWordsSaysWhatDiffers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Gates["patron"] = engine.Gate{Person: "patron", CarryPaths: true, When: engine.When{Paths: []string{"nave/**"}}}
		essay := set.Workflows["essay"]
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"inking"}, To: "idea", Gates: [][]string{{"patron"}}})
		set.Workflows["essay"] = essay
	})
	revises := func(id string, files ...string) {
		t.Helper()
		r := engine.Revision{ID: id}
		for _, file := range files {
			path, patch, _ := strings.Cut(file, " ")
			r.Paths, r.Files = append(r.Paths, path), append(r.Files, engine.FileChange{Patch: patch})
		}
		w.must(w.book.Revise("sto_1", r, patron))
	}
	w.create("sto_1", engine.Created{Title: "Ode"})
	revises("rev-1", "nave/arch higher")
	w.finish(w.toPatron("sto_1"), engine.Passed, "it is sound", patron)
	revises("rev-2", "nave/arch higher", "notes new")
	w.finish(w.start("sto_1"), engine.Passed, "it scans", machine)
	if a := w.start("sto_1"); a.Kind != engine.KindStand {
		t.Fatalf("the yes does not stand: %+v", a)
	}
	const at = "/f/fac_1/stories/sto_1"
	w.shows(at, "patron ann passed it is sound; stands from answer ", " of ann, revision rev-1, ", "stood patron", "the yes of ann stands: answer ")
	revises("rev-3", "nave/arch lower", "nave/door new")
	w.finish(w.start("sto_1"), engine.Passed, "it scans", machine)
	w.start("sto_1")
	w.has("the opened question", words(w.detail("sto_1")), "ann last said yes to revision rev-1 at ", "since then: changed otherwise: nave/arch; changed now and not then: nave/door")
	w.must(w.book.Move("sto_1", "idea", "", "the arch is too low", bo))
	w.has("the opened question of a move", words(w.detail("sto_1")), "bo asks for the move to idea: the arch is too low", "since then: changed otherwise: nave/arch")
}

func TestTheQuestionOfAStepIsReadAndAnsweredOnItsPage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		essay := set.Workflows["essay"]
		essay.Steps["idea"] = engine.Step{Person: "patron", Question: "Is {title} worth the ink?", Yes: "It is shelved.", No: "It is inked again.", Pass: "shelf", Fail: "inking"}
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"idea"}, To: "inking"})
		set.Workflows["essay"] = essay
	})
	asks := func(id string) uint64 {
		t.Helper()
		w.create(id, engine.Created{Title: "Title of " + id})
		w.start(id)
		return uint64(len(w.source.events["fac_1"]))
	}
	one, two, three := asks("sto_1"), asks("sto_2"), asks("sto_3")
	if got, want := w.ageless(needs, w.line(needs, "s-sto_1")), fmt.Sprintf("%d Is Title of sto_1 worth the ink? decide operator", one); got != want {
		t.Errorf("the row is %q, and not %q", got, want)
	}
	w.inOrder("the opened question", w.openedAt(needs, "s-sto_1"), "Is Title of sto_1 worth the ink?", "step idea asks about revision rev-sto_1", "Yes It is shelved.", "No It is inked again.", "Yes No", "Open the story that waits")
	if sent := w.post(w.reply("sto_1", "Yes")); sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
		t.Fatalf("it is answered with %d, and sent %+v", sent.Code, w.source.acts)
	}
	if a := w.source.acts[0]; a.What != cloud.ActAnswer || a.About != "sto_1" || a.For != one || a.Answer != cloud.Yes {
		t.Errorf("it sent %+v", a)
	}

	w.must(w.book.Reply(two, "no", "it limps", patron))
	w.must(w.book.Do(w.next("sto_2"), machine, ""))
	w.must(w.book.Move("sto_3", "inking", "", "no time to ask", patron))
	for _, id := range []string{"sto_2", "sto_3"} {
		w.finish(w.start(id), engine.Passed, "it is inked", machine)
	}
	at := func(id string, question uint64) string { return fmt.Sprintf("%sneeds/%s/%d", home, id, question) }
	w.shows(at("sto_2", two), "Is Title of sto_2 worth the ink?", "ann answered it at ", ": No, with the reason: it limps")
	w.shows(at("sto_3", three), "Is Title of sto_3 worth the ink?", "It is not asked any more.")
	w.hides(at("sto_3", three), "answered it at")
}
