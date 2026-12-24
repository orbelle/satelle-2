package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const atNow = home + "now"

var (
	aLine = regexp.MustCompile(`(?s)<p class="meta" id="act_[0-9a-f]+">.*?</p>`)
	aPost = regexp.MustCompile(`(?s)<form [^>]*method="post" action="([^"]*)">(.*?)</form>`)
)

func linesOf(body string) (lines []string) {
	for _, line := range aLine.FindAllString(body, -1) {
		lines = append(lines, words(line))
	}
	return lines
}

type reader struct {
	*browsertest.Browser
	w    *world
	base string
}

func (w *world) reader() *reader {
	w.t.Helper()
	b, page := w.browse(home)
	return &reader{b, w, page.URL.Scheme + "://" + page.URL.Host}
}

func (r *reader) sends(path, button string, values url.Values) *browsertest.Page {
	r.w.t.Helper()
	page := r.Open(r.base + path)
	for _, form := range aPost.FindAllStringSubmatch(page.Body, -1) {
		if !strings.Contains(words(form[2]), button) {
			continue
		}
		sent := r.Submit(page, form[1], values)
		if sent.Status != http.StatusSeeOther || sent.Header.Get("Location") != atNow {
			r.w.t.Fatalf("%q on %s answers %d and leads to %q:\n%s", button, path, sent.Status, sent.Header.Get("Location"), sent.Body)
		}
		return sent
	}
	r.w.t.Fatalf("%s has no form with %q:\n%s", path, button, page.Body)
	return nil
}

func (r *reader) lines(when string, page *browsertest.Page, want ...string) {
	r.w.t.Helper()
	got := linesOf(page.Body)
	if len(got) != len(want) || !strings.Contains(page.Body, "<h1>Now</h1>") {
		r.w.t.Fatalf("%s: %s shows the lines %q, and not %q", when, page.URL, got, want)
	}
	for i, text := range want {
		if !strings.Contains(got[i], text) {
			r.w.t.Errorf("%s: the line is %q, and not %q", when, got[i], text)
		}
	}
}

func (w *world) last() cloud.Act { return w.source.acts[len(w.source.acts)-1] }

func as(a cloud.Act) engine.Actor {
	by := keeper
	by.Place, by.Act = cloud.Web, a.ID
	return by
}

func TestAFormThatIsSentLeadsToNowWhichSaysWhatWasSentAndForWhat(t *testing.T) {
	t.Parallel()
	w := filled(t)
	action := w.asks("sto_6", choosing)
	w.create("sto_7", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_7", "", time.Time{}, "no paper", keeper))
	allow := w.asks("sto_8", permit)
	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_2", 1, 1, 1))
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "Claude for ann", Proposed: "Claude for ann", What: cloud.ActMove, About: "sto_2", To: "binned", For: s.Moves[0].For, Made: time.Now()}}
	r := w.reader()
	cases := []struct {
		path, button string
		values       url.Values
		subject      string
		says         string
	}{
		{needs + "?open=sto_1", "Yes No", url.Values{"answer": {"yes"}}, "Ode to rain (sto_1)", "answer yes"},
		{needs + "?open=sto_6", "Choose", url.Values{"option": {"2"}}, "Title of sto_6 (sto_6)", fmt.Sprintf("answer action %d, Which ink: 2: Blue", action)},
		{needs + "?open=sto_8", "Allow once", url.Values{"answer": {"once"}}, "Title of sto_8 (sto_8)", fmt.Sprintf("answer action %d, Empty the attic: once: allowed for this one run", allow)},
		{listed + "/sto_3", "Move to inking", nil, "Lost limerick (sto_3)", "move to inking"},
		{filter("start/idea") + "&open=sto_5", "Hold", url.Values{"reason": {"no ink"}}, "Untouched haiku (sto_5)", "hold"},
		{filter("hold") + "&open=sto_7", "Take off hold", nil, "Haiku (sto_7)", "take off hold"},
		{filter("queues/monday") + "&open=queue-monday", "Start monday", nil, "queue monday", "start monday"},
		{home + "acts/" + idOf(1), "Confirm", nil, "Sonnet of dust (sto_2)", "move to binned"},
	}
	var all []string
	for _, c := range cases {
		all = append([]string{"Sent for " + c.subject + ": " + c.says + " waits for a machine to take it , since"}, all...)
		now := r.Follow(r.sends(c.path, c.button, c.values))
		r.lines(c.button, now, all...)
		page := r.Click(now, c.says)
		if page.URL.Path != home+"acts/"+w.last().ID || !strings.Contains(page.Body, "Take it back") {
			t.Errorf("%s: the line leads to %s:\n%s", c.button, page.URL, words(page.Body))
		}
	}
}

func TestAnAnsweredItemIsNotOfferedForAnAnswerOnNowWhileTheActWaits(t *testing.T) {
	t.Parallel()
	w := filled(t)
	action := w.asks("sto_6", choosing)
	w.asks("sto_7", errand)
	allow := w.asks("sto_8", permit)
	r := w.reader()
	row := func(key string) (closed, detail string) {
		t.Helper()
		body := r.Open(r.base + opens(atNow, key)).Body
		closed, detail, found := strings.Cut(rowsOf(body)[key], `<tr class="detail">`)
		if !found {
			t.Fatalf("Now does not open %s:\n%s", key, words(body))
		}
		return words(closed), detail
	}
	offers := func(when, key string, want bool) (closed, detail string) {
		t.Helper()
		closed, detail = row(key)
		if got := strings.Contains(detail, `method="post"`); got != want {
			t.Errorf("%s Now offers a form for %s: %t", when, key, got)
		}
		return closed, detail
	}
	keys := []string{"s-sto_1", "s-sto_6", "queue-monday", "s-sto_8"}
	for _, key := range append(keys, "s-sto_7") {
		offers("before an answer", key, true)
	}
	r.sends(needs+"?open=sto_1", "Yes No", url.Values{"answer": {"no"}})
	r.sends(filter("queues/monday")+"&open=queue-monday", "Start monday", nil)
	r.sends(needs+"?open=sto_6", "Choose", url.Values{"option": {"3"}})
	reply := w.last()
	r.sends(needs+"?open=sto_8", "Refuse", url.Values{"answer": {"no"}})
	for i, says := range []string{"answer no", fmt.Sprintf("answer action %d, Which ink: 3: Red", action), "start monday", fmt.Sprintf("answer action %d, Empty the attic: no: refused", allow)} {
		if closed, _ := offers("while the act waits", keys[i], false); !strings.Contains(closed, "waits for a machine: "+says) {
			t.Errorf("the row of %s is %q", keys[i], closed)
		}
	}
	if _, detail := row("s-sto_6"); !strings.Contains(words(detail), "Black It is dear. Blue recommended It fades. Red It shouts.") {
		t.Errorf("the options are not shown while the answer waits: %s", words(detail))
	}
	if _, detail := row("s-sto_8"); !strings.Contains(words(detail), "What exactly will happen "+permit.Act+" To what "+permit.Target) {
		t.Errorf("what is asked to be allowed is not shown while the answer waits: %s", words(detail))
	}
	if closed, _ := offers("while others wait", "s-sto_7", true); strings.Contains(closed, "waits for a machine") {
		t.Errorf("the row that nobody answered is %q", closed)
	}
	others := rowsOf(w.get(opens(atNow, "s-sto_6"), "Person", "bo").Body.String())["s-sto_6"]
	if !strings.Contains(others, "ann asked") || strings.Contains(others, `method="post"`) || strings.Contains(others, "waits for a machine") {
		t.Errorf("another person sees the answered item as %s", words(others))
	}
	w.refuse(reply, "the shop is closed")
	if closed, _ := offers("after the refusal", "s-sto_6", true); !strings.Contains(closed, "recommended: Blue") {
		t.Errorf("after the refusal the row is %q", closed)
	}
}

func TestARefreshOfNowSaysThatAnActWasRefusedOrNeedsAConfirmation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		essay := set.Workflows["essay"]
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"idea"}, To: "limbo", Gates: [][]string{{"patron"}}})
		set.Workflows["essay"] = essay
	})
	w.asks("sto_1", choosing)
	w.create("sto_2", engine.Created{Title: "Ode"})
	d := w.desk(needs + "?open=sto_1")
	line := func(when string, a cloud.Act, says string) {
		t.Helper()
		text := ""
		d.Run(fmt.Sprintf("document.getElementById(%q)?.textContent ?? ''", a.ID), &text)
		if !strings.Contains(text, says) {
			t.Errorf("%s the line is %q, and not %q", when, text, says)
		}
		d.is(when, fmt.Sprintf("document.getElementById(%q).querySelector('a').getAttribute('href') === '%sacts/%[1]s'", a.ID, home))
	}
	sends := func(button string) cloud.Act {
		t.Helper()
		d.Run("window.left = true", nil)
		d.Click(button)
		d.Wait("!window.left && window.tick && location.pathname === '" + atNow + "'")
		d.Run("window.stayed = true", nil)
		d.requests()
		a := w.last()
		line("once it was sent", a, "waits for a machine to take it")
		return a
	}
	refreshes := func(do func()) {
		t.Helper()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("Now asks for %q", got)
		}
		d.is("after the refresh", "window.stayed")
	}

	refused := sends(".reply button")
	refreshes(func() { w.refuse(refused, "the shop is closed") })
	line("after the refusal", refused, "was refused: the shop is closed")

	d.open(listed + "/sto_2")
	d.Run("[...document.querySelectorAll('form.filters')].find(f => f.elements.to?.value === 'limbo').id = 'moves'", nil)
	move := sends("#moves button")
	refreshes(func() {
		w.must(w.book.MoveSince("sto_2", move.For, move.To, move.At, "", as(move)))
		w.start("sto_2")
	})
	line("after the machine asked", move, "needs you to confirm it: gate patron asks patron")
	d.open(atNow + "?open=sto_2")
	line("on the opened entry", move, "needs you to confirm it")
	answer := sends(".opened form button[value=yes]")
	if answer.What != cloud.ActAnswer || answer.About != "sto_2" {
		t.Errorf("the entry sends %+v", answer)
	}
	d.is("once it was confirmed", fmt.Sprintf("!document.getElementById(%q)", move.ID))
}

func TestTheLineOfAnActIsForItsSenderAndGoesOnceTheActWasTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, engine.Created{Title: "Title of " + id})
	}
	r := w.reader()
	holds := func(id string) *browsertest.Page {
		t.Helper()
		return r.sends(listed+"/"+id, "Hold", url.Values{"reason": {"no ink"}})
	}
	taken := func(id string) {
		t.Helper()
		w.must(w.book.Pause(id, "", time.Time{}, "no ink", as(w.last())))
	}
	cookie := func() string {
		t.Helper()
		c := r.Cookie(r.base+home, "satelle-sent")
		if c == nil {
			t.Fatal("the browser does not remember what was sent")
		}
		return c.Name + "=" + c.Value
	}
	const waits = "hold waits for a machine to take it"
	r.lines("once it was sent", r.Follow(holds("sto_1")), waits)
	r.lines("loaded again", r.Open(r.base+atNow), waits)
	r.lines("opened from the menu", r.Open(r.base+home), waits)
	if got := linesOf(w.get(atNow, "Person", "bo", "Cookie", cookie()).Body.String()); len(got) != 0 {
		t.Errorf("another person at the same browser is shown %q", got)
	}
	taken("sto_1")
	fresh := w.get(atNow, "Satelle-Refresh", "1", "Cookie", cookie())
	if got := linesOf(fresh.Body.String()); len(got) != 1 || !strings.Contains(got[0], "hold was carried out") || fresh.Header().Get("Set-Cookie") != "" {
		t.Errorf("a refresh after it was taken shows %q, and sets %q", got, fresh.Header().Get("Set-Cookie"))
	}
	r.lines("opened after it was taken", r.Open(r.base+atNow))

	sent := holds("sto_2")
	taken("sto_2")
	r.lines("taken before Now was shown", r.Follow(sent), "hold was carried out")
	r.lines("loaded after that", r.Open(r.base+atNow))

	sent = holds("sto_3")
	refused := w.last()
	w.refuse(refused, "it has ended")
	const why = "hold was refused : it has ended"
	r.lines("refused", r.Follow(sent), why)
	r.lines("refused, and loaded again", r.Open(r.base+atNow), why)
	r.Open(r.base + home + "acts/" + refused.ID)
	r.lines("after the refusal was read", r.Open(r.base+atNow))
}

func TestGoingBackOrReloadingNowSendsNoActAgain(t *testing.T) {
	w := newWorld(t)
	for i := range 25 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Title: "Ode"})
	}
	var posts atomic.Int64
	served := w.handler
	w.handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		served.ServeHTTP(rw, r)
	})
	c, _ := w.chromium(filter("start/idea") + "&open=sto_24")
	c.Look(1200, 400, "light", "reduce")
	c.Wait("document.querySelector('.opened input[name=reason]')")
	c.Run("document.querySelector('.opened input[name=reason]').value = 'no ink'", nil)
	far := false
	c.Run("document.querySelector('.opened form button').scrollIntoView({behavior: 'instant'}); scrollY > 400", &far)
	if !far {
		t.Fatal("the form is not far down the page")
	}
	const shown = "location.pathname === '" + atNow + "' && document.querySelector('[id^=act_]')"
	c.Click(".opened form button")
	c.Wait(shown + " && scrollY === 0")
	c.Run("window.before = true; setTimeout(() => location.reload())", nil)
	c.Wait("!window.before && " + shown)
	c.Run("setTimeout(() => history.back())", nil)
	c.Wait("location.pathname === '" + listed + "' && new URLSearchParams(location.search).get('show') === 'start/idea'")
	c.Run("setTimeout(() => history.forward())", nil)
	c.Wait(shown)
	if n := posts.Load(); n != 1 || len(w.source.acts) != 1 || w.last().About != "sto_24" {
		t.Errorf("the form was sent %d times, and stored is %+v", n, w.source.acts)
	}
}
