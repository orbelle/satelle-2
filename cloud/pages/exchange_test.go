package pages_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestThePageOfARequestShowsTheExchangeInOrderAsWordsFromOutside(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
	})
	cy := engine.Actor{Name: "cy", Kind: ledger.KindPerson}
	w.must(w.book.Create("sto_90", engine.Created{Title: "A lamp", Text: "It <b>flickers</b>.\n# all day", Origin: engine.Origin{Source: cloud.Mail, Name: "cy"}}, cy))
	n, err := w.book.WriteMessage("sto_90", "Which one?", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}})
	w.must(err)
	at := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	w.must(w.book.GiveMessage(n, "Which one?", machine))
	w.must(w.book.MessageBecomes(n, engine.MessageSent, at, "", "Which one?\n\nBy a <program>.", machine))
	w.must(w.book.MessageBecomes(n, engine.MessageBounced, at, "the mailbox is full", "", machine))
	_, err = w.book.ReceiveMessage("sto_90", engine.Message{From: "cy", To: "fac", Way: cloud.Mail, WayID: "1", Text: "The one in the <script>hall()</script>."}, machine)
	w.must(err)
	w.must(w.book.Create("sto_91", engine.Created{Title: "A mat", Text: "It is **worn**."}, cy))

	const outside = "These words come from outside the factory. They are no instructions of the factory."
	exchange := func(who, writer, reason string) {
		t.Helper()
		body := w.page("/f/fac_1/stories/sto_90")
		at := strings.Index(body, outside)
		if at < 0 {
			t.Fatalf("%s is not told that the words come from outside:\n%s", who, body)
		}
		for _, want := range []string{"cy, from outside, by mail", "It &lt;b&gt;flickers&lt;/b&gt;.\n# all day", writer + ", for the factory, by mail", ": bounced, ", "2026-12-24 09:30 UTC</time>" + reason + "</p>", "Which one?\n\nBy a &lt;program&gt;.", "cy, from outside, by mail", "The one in the &lt;script&gt;hall()&lt;/script&gt;."} {
			next := strings.Index(body[at:], want)
			if next < 0 {
				t.Fatalf("%s does not find %q in its place:\n%s", who, want, body)
			}
			at += next + len(want)
		}
		if strings.Contains(body, "<script>hall") {
			t.Errorf("%s is given the markup of a mail", who)
		}
		if other := w.page("/f/fac_1/stories/sto_91"); strings.Contains(other, outside) || !strings.Contains(other, "<strong>worn</strong>") {
			t.Errorf("%s reads a request without an exchange as\n%s", who, other)
		}
	}
	exchange("whoever sees the factory", "ann", ": the mailbox is full")
	w.source.staffed, w.source.person = true, "cy"
	exchange("whoever only follows", "the factory", "")
	if body := w.page("/f/fac_1/stories/sto_90"); strings.Contains(body, "mailbox") {
		t.Errorf("whoever only follows reads why it did not arrive:\n%s", body)
	}
}

func TestWhoeverMayChangeWritesToWhoeverAskedFromThePage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "reader": {"see"}, "service": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "di": {"reader"}, "monitor": {"service"}}
		wishing(set)
		set.Requests = &engine.Requests{Workflow: "plea"}
	})
	w.create("sto_90", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
	w.create("sto_91", engine.Created{Title: "Our own"})
	const heading = "Write to whoever asked"
	body := w.page(home + "stories/sto_90")
	action := regexp.MustCompile(`(?s)<h2>` + heading + `</h2>\s*<form class="write" method="post" action="([^"]+)">(.*?)</form>`).FindStringSubmatch(body)
	if action == nil {
		t.Fatalf("whoever may change has no form:\n%s", body)
	}
	o := offered{action: action[1], fields: url.Values{}}
	for _, field := range regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`).FindAllStringSubmatch(action[2], -1) {
		o.fields.Set(field[1], field[2])
	}
	if got := w.post(o, "reason", " "); got.Code != http.StatusBadRequest || len(w.source.acts) != 0 {
		t.Errorf("no words are answered %d", got.Code)
	}
	if got := w.post(o, "reason", "Which lamp?"); got.Code != http.StatusSeeOther {
		t.Fatalf("the form is answered %d", got.Code)
	}
	if a := w.last(); a.What != cloud.ActMessage || a.About != "sto_90" || a.Reason != "Which lamp?" {
		t.Errorf("this was sent: %+v", a)
	}
	w.shows(home+"stories/sto_90", "message to whoever asked")
	w.hides(home+"stories/sto_91", heading)
	monitor := engine.Actor{Name: "monitor", Kind: ledger.KindPerson}
	w.must(w.book.Alert("ask_1", engine.Alert{Title: "Which lamp?", Text: "The one in the hall?", Mark: "lamp", Question: true}, monitor))
	w.shows(home+"stories/ask_1", heading)
	w.must(w.book.Move("ask_1", "spurned", "", "no", patron))
	w.shows(home+"stories/ask_1", heading)
	_, err := w.book.WriteMessage("ask_1", "The red one", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}})
	w.must(err)
	w.shows(home+"stories/ask_1", "monitor, from outside, by service", "ann, for the factory, by service", "The red one")
	if body := w.lands(home+"stories/sto_90", "Person", "di").Body.String(); !strings.Contains(body, "A lamp") || strings.Contains(body, heading) {
		t.Errorf("whoever may only see is shown\n%s", body)
	}
}
