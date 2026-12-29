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
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const atNow = home + "now"

var (
	aLine = regexp.MustCompile(`(?s)<div class="meta asked" id="act_[0-9a-f]+">.*?</div>`)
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

func (r *reader) Open(address string) *browsertest.Page {
	page := r.Browser.Open(address)
	for page.Status == http.StatusFound {
		page = r.Follow(page)
	}
	return page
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
	if len(got) != len(want) || !strings.Contains(page.Body, "<h1>Active</h1>") {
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

func TestAFormThatIsSentLeadsToActiveWhichSaysWhatWasSentAndForWhat(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.beat(working(4, "nut"))
	w.create("sto_7", engine.Created{Title: "Haiku"})
	w.toPatron("sto_7")
	asked := uint64(len(w.source.events["fac_1"]))
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "Claude for ann", Proposed: "Claude for ann", What: cloud.ActAnswer, About: "sto_7", Answer: cloud.No, For: asked, Made: time.Now()}}
	r := w.reader()
	cases := []struct {
		path, button string
		values       url.Values
		subject      string
		says         string
		line         bool
	}{
		{filter("queues/monday") + "&open=queue-monday", "Start monday", nil, "queue monday", "start monday", true},
		{home + "acts/" + idOf(1), "Confirm", url.Values{"answer": {"no"}}, "Haiku (sto_7)", "answer no", false},
	}
	var all []string
	for _, c := range cases {
		if c.line {
			all = append([]string{"Sent for " + c.subject + ": " + c.says + " waits for a machine to take it , since"}, all...)
		}
		now := r.Follow(r.sends(c.path, c.button, c.values))
		r.lines(c.button, now, all...)
		if line := aLine.FindString(now.Body); strings.Contains(strings.ToLower(line), "confirm") || strings.Contains(line, `name="answer"`) {
			t.Errorf("%s: the line asks for more: %s", c.button, line)
		}
		page := r.Open(r.base + home + "acts/" + w.last().ID)
		if c.line {
			page = r.Click(now, c.says)
		}
		if page.URL.Path != home+"acts/"+w.last().ID || !strings.Contains(page.Body, "Take back") || !strings.Contains(words(page.Body), c.says) {
			t.Errorf("%s: the line leads to %s:\n%s", c.button, page.URL, words(page.Body))
		}
	}
}

func offersMore(detail string) bool {
	return aReply.MatchString(detail) || len(forms(detail)) != 0
}

func TestAnAnsweredItemIsNotOfferedForAnAnswerOnActiveWhileTheActWaits(t *testing.T) {
	t.Parallel()
	w := filled(t)
	action := w.asks("sto_6", choosing)
	w.asks("sto_7", errand)
	allow := w.asks("sto_8", permit)
	r := w.reader()
	row := func(key string) (closed, detail string) {
		t.Helper()
		return words(w.line(home, key)), w.viewed(home, key)
	}
	offers := func(when, key string, want bool) (closed, detail string) {
		t.Helper()
		closed, detail = row(key)
		if got := offersMore(detail); got != want {
			t.Errorf("%s Active offers a form for %s: %t", when, key, got)
		}
		return closed, detail
	}
	keys := []string{"s-sto_1", "s-sto_6", "s-sto_8"}
	for _, key := range append(keys, "queue-monday", "s-sto_7") {
		offers("before an answer", key, true)
	}
	r.sends(needs+"?open=sto_1", "Yes No", url.Values{"answer": {"no"}})
	r.sends(filter("queues/monday")+"&open=queue-monday", "Start monday", nil)
	r.sends(needs+"?open=sto_6", "Choose", url.Values{"option": {"3"}})
	reply := w.last()
	r.sends(needs+"?open=sto_8", "Refuse", url.Values{"answer": {"no"}})
	if closed, detail := offers("while the act waits", "queue-monday", false); !strings.Contains(words(detail), "ann asked: start monday waits") {
		t.Errorf("the queue is %q, opened %q", closed, words(detail))
	}
	for i, says := range []string{"answer no", fmt.Sprintf("answer action %d, Which ink: 3: Red", action), fmt.Sprintf("answer action %d, Empty the attic: no: refused", allow)} {
		if closed, detail := offers("while the act waits", keys[i], false); !strings.Contains(closed, " answered ") || !strings.Contains(words(detail), "waits for a machine: "+says) {
			t.Errorf("the row of %s is %q, opened %q", keys[i], closed, words(detail))
		}
	}
	if _, detail := row("s-sto_6"); !strings.Contains(words(detail), "Black It is dear. Blue recommended It fades. Red It shouts.") {
		t.Errorf("the options are not shown while the answer waits: %s", words(detail))
	}
	if _, detail := row("s-sto_8"); !strings.Contains(words(detail), "What exactly will happen "+permit.Act+" To what "+permit.Target) {
		t.Errorf("what is asked to be allowed is not shown while the answer waits: %s", words(detail))
	}
	if closed, _ := offers("while others wait", "s-sto_7", true); strings.Contains(closed, "answered") {
		t.Errorf("the row that nobody answered is %q", closed)
	}
	others := w.viewAs("bo", atNow, "s-sto_6")
	if !strings.Contains(others, "ann asked") || offersMore(others) || !strings.Contains(words(others), "answered by ann, waits for a machine: answer action") {
		t.Errorf("another person sees the answered item as %s", words(others))
	}
	w.refuse(reply, "the shop is closed")
	if closed, _ := offers("after the refusal", "s-sto_6", true); !strings.Contains(closed, " refused Which ink (Title of sto_6)") {
		t.Errorf("after the refusal the row is %q", closed)
	}
}

func TestARefreshOfActiveSaysThatAnActWasRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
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
		d.is("once it was answered", fmt.Sprintf("!document.getElementById(%q)", a.ID))
		return a
	}
	refreshes := func(do func()) {
		t.Helper()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("Active asks for %q", got)
		}
		d.is("after the refresh", "window.stayed")
	}

	refused := sends(".reply button")
	refreshes(func() { w.refuse(refused, "the shop is closed") })
	line("after the refusal", refused, "was refused and does not count: the shop is closed")
}

func TestTheLineOfAnActIsForItsSenderAndGoesOnceTheActWasTaken(t *testing.T) {
	t.Parallel()
	queued := func() *reader {
		t.Helper()
		w := newWorld(t)
		w.create("sto_1", engine.Created{Title: "Ode"})
		w.finish(w.toPatron("sto_1"), engine.Passed, "I like it", patron)
		w.start("sto_1")
		return w.reader()
	}
	starts := func(r *reader) *browsertest.Page {
		t.Helper()
		return r.sends(filter("queues/monday")+"&open=queue-monday", "Start monday", nil)
	}
	taken := func(r *reader) {
		t.Helper()
		r.w.must(r.w.book.Do(r.w.offer(), as(r.w.last()), ""))
	}
	r := queued()
	cookie := func() string {
		t.Helper()
		c := r.Cookie(r.base+home, "satelle-sent")
		if c == nil {
			t.Fatal("the browser does not remember what was sent")
		}
		return c.Name + "=" + c.Value
	}
	const waits = "start monday waits for a machine to take it"
	r.lines("once it was sent", r.Follow(starts(r)), waits)
	r.lines("loaded again", r.Open(r.base+atNow), waits)
	r.lines("opened from the menu", r.Open(r.base+home), waits)
	if got := linesOf(r.w.get(atNow, "Person", "bo", "Cookie", cookie()).Body.String()); len(got) != 0 {
		t.Errorf("another person at the same browser is shown %q", got)
	}
	taken(r)
	fresh := r.w.get(atNow, "Satelle-Refresh", "1", "Cookie", cookie())
	if got := linesOf(fresh.Body.String()); len(got) != 1 || !strings.Contains(got[0], "start monday was carried out") || fresh.Header().Get("Set-Cookie") != "" {
		t.Errorf("a refresh after it was taken shows %q, and sets %q", got, fresh.Header().Get("Set-Cookie"))
	}
	r.lines("opened after it was taken", r.Open(r.base+atNow))

	r = queued()
	sent := starts(r)
	taken(r)
	r.lines("taken before Active was shown", r.Follow(sent), "start monday was carried out")
	r.lines("loaded after that", r.Open(r.base+atNow))

	r = queued()
	sent = starts(r)
	refused := r.w.last()
	r.w.refuse(refused, "it holds nothing")
	const why = "start monday was refused : it holds nothing"
	r.lines("refused", r.Follow(sent), why)
	r.lines("refused, and loaded again", r.Open(r.base+atNow), why)
	r.Open(r.base + home + "acts/" + refused.ID)
	r.lines("after the refusal was read", r.Open(r.base+atNow))
}

func TestGoingBackOrReloadingActiveSendsNoActAgain(t *testing.T) {
	w := newWorld(t)
	for i := range 25 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Title: "Ode"})
		w.toPatron(fmt.Sprintf("sto_%02d", i))
	}
	var posts atomic.Int64
	served := w.handler
	w.handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		served.ServeHTTP(rw, r)
	})
	c, _ := w.chromium(w.itemOf(needs+"?page=1", "sto_24"))
	c.Look(400, 200, "light", "reduce")
	c.Wait("document.querySelector('.action textarea')")
	c.Run("document.querySelector('.action textarea').value = 'no ink'", nil)
	far := false
	c.Run("document.querySelector('.action form button').scrollIntoView({behavior: 'instant'}); scrollY > 100", &far)
	if !far {
		t.Fatal("the form is not far down the page")
	}
	const shown = "location.pathname === '" + atNow + "' && document.readyState === 'complete' && document.querySelector('h1')?.textContent === 'Active'"
	c.Click(".action form button")
	c.Wait(shown + " && scrollY === 0")
	c.Run("window.before = true; setTimeout(() => location.reload())", nil)
	c.Wait("!window.before && " + shown)
	c.Run("setTimeout(() => history.back())", nil)
	c.Wait("location.pathname.includes('/needs/sto_24') && document.readyState === 'complete'")
	c.Run("setTimeout(() => history.forward())", nil)
	c.Wait(shown)
	if n := posts.Load(); n != 1 || len(w.source.acts) != 1 || w.last().About != "sto_24" {
		t.Errorf("the form was sent %d times, and stored is %+v", n, w.source.acts)
	}
}

func (w *world) carries(a cloud.Act) {
	w.t.Helper()
	if a.What == cloud.ActTakeBack {
		_, err := w.book.TakeBack(w.answerOf(cloud.Act{ID: a.To}), "", as(a))
		w.must(err)
		return
	}
	w.must(w.book.Reply(a.For, a.Answer, a.Reason, as(a)))
}

func (w *world) answerOf(a cloud.Act) (sequence uint64) {
	for _, e := range w.source.events["fac_1"] {
		if e.Session == a.ID {
			sequence = e.Sequence
		}
	}
	return sequence
}

func (r *reader) answers(id, option string) cloud.Act {
	r.w.t.Helper()
	r.sends(needs+"?open="+id, "Choose", url.Values{"option": {option}})
	return r.w.last()
}

func offersBack(body string, a cloud.Act) bool {
	return strings.Contains(body, `action="`+home+"acts/"+a.ID+`/back"`)
}

func TestAnAnswerCanBeTakenBackWhereverItIsShownAsSent(t *testing.T) {
	t.Parallel()
	for name, prime := range map[string]bool{"with a prime": true, "with no prime": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			takenBackWhereverItIsShown(t, prime)
		})
	}
}

func takenBackWhereverItIsShown(t *testing.T, prime bool) {
	w := newWorld(t)
	if prime {
		w.source.beat(working(4, "nut"))
	}
	action := w.asks("sto_1", choosing)
	r := w.reader()
	reply := r.answers("sto_1", "1")
	offered := func(when string) {
		t.Helper()
		row := opens(listed, "sto_1")
		for _, path := range []string{opens(needs, reply.ID), row, listed + "/sto_1", home + "acts/" + reply.ID} {
			body := r.Open(r.base + path).Body
			if !offersBack(body, reply) || !strings.Contains(words(body), "Take back") {
				t.Errorf("%s %s has no button:\n%s", when, path, words(body))
			}
			if body := w.lands(path, "Person", "eve").Body.String(); offersBack(body, reply) {
				t.Errorf("%s %s offers it to eve, whom the factory does not name", when, path)
			}
		}
		if path := opens(needs, "s-sto_1"); !prime && when == "before a machine took it," && !offersBack(r.Open(r.base+path).Body, reply) {
			t.Errorf("the opened row of the action has no button")
		}
	}
	offered("before a machine took it,")
	w.carries(reply)
	offered("after a machine took it,")
	w.must(w.book.Pause("sto_1", "", time.Time{}, "no ink", keeper))
	w.source.acts = append(w.source.acts, cloud.Act{ID: idOf(7), By: "ann", What: cloud.ActHold, About: "sto_1", Reason: "no ink", Made: time.Now(), Event: uint64(len(w.source.events["fac_1"]))})
	offered("on hold,")
	w.source.person = "eve"
	if got := w.post(backOf(reply)); got.Code != http.StatusForbidden || len(w.source.acts) != 2 {
		t.Errorf("eve takes back an answer to action %d: %d, and stored is %+v", action, got.Code, w.source.acts)
	}
}

func backOf(a cloud.Act) offered {
	return offered{home + "acts/" + a.ID + "/back", url.Values{}, ""}
}

func TestTheRowOfAnAnswerGoesWithTheNextRefreshOnceWorkHasBegun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	action := w.asks("sto_1", choosing)
	r := w.reader()
	reply := r.answers("sto_1", "1")
	d := w.desk(needs)
	d.Run("window.stayed = true", nil)
	row := fmt.Sprintf("window.stayed && document.getElementById(%q)", reply.ID)
	refreshes := func(do func()) {
		t.Helper()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("Actions asks for %q", got)
		}
	}
	d.is("before a machine took it", row)
	refreshes(func() { w.carries(reply) })
	d.is("after a machine took it", row)
	refreshes(func() { w.start("sto_1") })
	d.is("after work began", fmt.Sprintf("window.stayed && !document.getElementById(%q)", reply.ID))
	at := strings.Replace(w.source.events["fac_1"][len(w.source.events["fac_1"])-1].At[:16], "T", " ", 1) + " UTC"
	w.shows(listed+"/sto_1", fmt.Sprintf("answered action %d, Which ink: 1: Black", action))
	if body := r.Open(r.base + home + "acts/" + reply.ID).Body; offersBack(body, reply) || !strings.Contains(words(body), "work has begun: gate worthy began at "+at) {
		t.Errorf("the page of the act says %s", words(body))
	}
}

func TestAnAnswerThatIsTakenBackLeadsToNowWhereTheActionIsOpenAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for id, taken := range map[string]bool{"sto_1": false, "sto_2": true} {
		action := w.asks(id, choosing)
		r := w.reader()
		open := func(when string, want bool) {
			t.Helper()
			detail := w.viewed(atNow, "s-"+id)
			if got := len(aRadio.FindAllString(detail, -1)) == 3 && aReply.MatchString(detail); got != want {
				t.Errorf("%s %s has its options and its form: %t\n%s", id, when, got, words(detail))
			}
		}
		says := fmt.Sprintf("answer action %d, Which ink: 1: Black", action)
		reply := r.answers(id, "1")
		open("while the answer waits", false)
		if taken {
			w.carries(reply)
		}
		now := r.Follow(r.sends(opens(needs, reply.ID), "Take back", nil))
		r.lines("once it was pressed", now)
		if taken {
			back := w.last()
			if back.What != cloud.ActTakeBack || back.To != reply.ID || offersBack(now.Body, reply) {
				t.Fatalf("stored is %+v, and Active says %s", back, words(now.Body))
			}
			w.carries(back)
		}
		open("after it was taken back", true)
		r.lines("loaded once more", r.Open(r.base+atNow))
		w.shows(home+"acts/"+reply.ID, says, "It was taken back")
		if again := r.answers(id, "2"); again.ID == reply.ID || again.What != cloud.ActReply || again.Answer != "2" {
			t.Errorf("the second answer is %+v", again)
		}
		w.carries(w.last())
	}
}

func TestWhoeverTakesAnAnswerBackTooLateIsToldWhatBeganAndWhen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	r := w.reader()
	reply := r.answers("sto_1", "1")
	w.carries(reply)
	page := r.Open(r.base + opens(needs, reply.ID))
	w.start("sto_1")
	r.lines("after work began", r.Open(r.base+atNow))
	at := strings.Replace(w.source.events["fac_1"][len(w.source.events["fac_1"])-1].At[:16], "T", " ", 1) + " UTC"
	why := "it is too late to take it back: gate worthy began at " + at
	now := r.Follow(r.Submit(page, home+"acts/"+reply.ID+"/back", nil))
	r.lines("pressed too late", now, "stands : "+why)
	back := w.last()
	_, err := w.book.TakeBack(w.answerOf(reply), "", as(back))
	w.refuses(back, err)
	r.lines("after the machine refused it", r.Open(r.base+atNow), "stands : "+why)
	if said := w.told(reply.ID); said.State != "carried out" || said.Reason != why {
		t.Errorf("an AI client is told %+v", said)
	}
	w.shows(home+"acts/"+reply.ID, "It stands : "+why)
	r.Open(r.base + home + "acts/" + reply.ID)
	r.lines("after its page was read", r.Open(r.base+atNow))
}

func TestWhoTakesBackTheAnswerOfAnotherIsToldWhatBecameOfIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	reply := w.reader().answers("sto_1", "1")
	w.carries(reply)
	w.source.person = "bo"
	sent := w.post(backOf(reply))
	cookie := sent.Result().Cookies()[0]
	shown := func() []string {
		return linesOf(w.get(atNow, "Person", "bo", "Cookie", cookie.Name+"="+cookie.Value).Body.String())
	}
	if got := shown(); len(got) != 0 {
		t.Errorf("while it is being taken back bo is shown %q", got)
	}
	back := w.last()
	w.start("sto_1")
	_, err := w.book.TakeBack(w.answerOf(reply), "", as(back))
	w.refuses(back, err)
	if got := shown(); len(got) != 1 || !strings.Contains(got[0], "stands : it is too late to take it back: gate worthy began at ") {
		t.Errorf("once it was refused bo is shown %q", got)
	}
}

func TestAnAnswerHasNoLineOnActiveUnlessItDoesNotCount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		call   *engine.Call
		button string
		values url.Values
	}{
		"do":     {&errand, "Done", url.Values{"answer": {"done"}}},
		"decide": {&choosing, "Choose", url.Values{"option": {"2"}}},
		"allow":  {&permit, "Allow once", url.Values{"answer": {"once"}}},
		"a gate": {nil, "Yes No", url.Values{"answer": {"yes"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.source.beat(working(4, "nut"))
			questions := map[string]engine.Action{}
			for _, id := range []string{"sto_1", "sto_2"} {
				if c.call != nil {
					w.asks(id, *c.call)
					continue
				}
				w.create(id, engine.Created{Title: "Ode"})
				questions[id] = w.toPatron(id)
			}
			r := w.reader()
			r.lines("once it was sent", r.Follow(r.sends(needs+"?open=sto_1", c.button, c.values)))
			r.lines("loaded again", r.Open(r.base+atNow))
			if a := w.last(); c.call != nil {
				w.carries(a)
			} else {
				w.finish(questions["sto_1"], engine.Passed, "", as(a))
			}
			r.lines("once a machine took it", r.Open(r.base+atNow))

			sent := r.sends(needs+"?open=sto_2", c.button, c.values)
			r.lines("while the second waits", r.Follow(sent))
			refused := w.last()
			w.refuse(refused, "the shop is closed")
			const why = "was refused and does not count: the shop is closed"
			r.lines("once it was refused", r.Open(r.base+atNow), why)
			r.lines("refused, and loaded again", r.Open(r.base+atNow), why)
			r.Open(r.base + home + "acts/" + refused.ID)
			r.lines("after the refusal was read", r.Open(r.base+atNow))
		})
	}
}

func TestARowSaysUnderWhoThatItsAnswerWaitsOrWasRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(7, "attic"))
	w.asks("sto_1", choosing)
	w.asks("sto_2", errand)
	r := w.reader()
	under := func(when, cue string) {
		t.Helper()
		for _, person := range viewers {
			for _, path := range []string{atNow, needs, listed} {
				rows := rowsOf(w.as(person, path))
				if got := words(between(rows["s-sto_1"], `<small class="cue">`, "</small>")); got != cue || !strings.HasSuffix(whoIn(rows["s-sto_1"]), cue) {
					t.Errorf("%s the row on %s says %q to %s, and not %q", when, path, whoIn(rows["s-sto_1"]), person, cue)
				}
				if other := rows["s-sto_2"]; other == "" || strings.Contains(other, `class="cue"`) {
					t.Errorf("%s the row on %s that nobody answered says %q to %s", when, path, whoIn(other), person)
				}
			}
		}
	}
	under("before an answer", "")
	first := r.answers("sto_1", "2")
	under("while the answer waits", "answered")
	w.refuse(first, "the shop is closed. It opens at noon.")
	under("once it was refused", "refused")
	w.has("the opened row of a refused answer", w.openedAt(needs, "s-sto_1"), "Answer the answer of ann was refused: the shop is closed. It opens at noon.")
	second := r.answers("sto_1", "1")
	under("once it was answered again", "answered")
	w.carries(second)
	r.sends(opens(needs, second.ID), "Take back", nil)
	under("while it is taken back", "taking back")
	w.carries(w.last())
	under("once it was taken back", "")
}

func TestARowOnActiveSaysToTheSenderAloneThatTheirActWaits(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const asked, running = "s-sto_1", "s-sto_2"
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_1", To: "binned", Made: time.Now()},
		{ID: idOf(2), By: "ann", What: cloud.ActHold, About: "sto_2", Made: time.Now()}}
	says := func(when, person, named string, want map[string]string) {
		t.Helper()
		rows := rowsOf(w.get(home, "Person", person, "Cookie", "satelle-sent="+named).Body.String())
		for key, cue := range want {
			if got := words(between(rows[key], `<small class="cue">`, "</small>")); rows[key] == "" || got != cue {
				t.Errorf("%s the row %s says %q to %s, and not %q: %s", when, key, got, person, cue, rows[key])
			}
		}
	}
	says("in a browser that sent nothing", "ann", "", map[string]string{asked: "sent", running: ""})
	says("in the browser that sent it", "ann", idOf(2), map[string]string{asked: "sent", running: "sent"})
	says("in the browser of another", "bo", idOf(2), map[string]string{asked: "", running: ""})
	w.source.acts[1].Handed, w.source.acts[1].Back = true, true
	says("while it is taken back", "ann", idOf(2), map[string]string{asked: "sent", running: "taking back"})
}
