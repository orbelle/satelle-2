package pages_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
	"github.com/orbelle/satelle/v2/web/assets"
)

func peopled(set *engine.Set) {
	drafting(set)
	set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "user": {"ask", "follow"}, "member": {"ask", "see"}, "reader": {"see"}, "follower": {"follow"}}
	set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}, "di": {"member"}, "ed": {"reader"}, "flo": {"follower"}}
}

func requesting(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(peopled)
	w.source.staffed = true
	return w
}

func (w *world) brings(id, act string, from engine.Origin, files ...ledger.Attachment) (event uint64) {
	w.t.Helper()
	_, _, err := w.book.Request(id, engine.Created{Title: "A lamp", Text: "It flickers.", Origin: from, Revision: engine.Revision{ID: "rev-" + id}, Attachments: files},
		engine.Actor{Name: "cy", Kind: ledger.KindPerson, Place: cloud.Web, Act: act})
	w.must(err)
	return uint64(len(w.source.events["fac_1"]))
}

func TestARequestShowsWhatCameWithItBesideItsText(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.keeps()
	both := []ledger.Attachment{came("the door.png", "image/png", 3<<10), came("notes.txt", "text/plain", 7)}
	event := w.brings("ask_1", idOf(1), engine.Origin{}, both...)
	w.brings("ask_2", idOf(2), engine.Origin{Source: cloud.Mail, Name: "cy"}, both...)
	_, err := w.book.TellWith("ask_1", "And this.", []ledger.Attachment{came("later.txt", "text/plain", 7)}, engine.Actor{Name: "cy", Kind: ledger.KindPerson, Place: cloud.Web, Act: idOf(3)})
	w.must(err)

	beside := func(who, path, from, to, act string) {
		t.Helper()
		_, part, _ := strings.Cut(w.page(path), from)
		part, _, _ = strings.Cut(part, to)
		w.arrived(who, part, act)
		if at := strings.Index(part, "It flickers."); at < 0 || at > strings.Index(part, `alt="the door.png"`) || strings.Contains(part, "later.txt") {
			t.Errorf("%s does not find the files of the request alone after its words:\n%s", who, part)
		}
	}
	first, second := listed+"/ask_1", listed+"/ask_2"
	for person, may := range map[string]bool{"cy": true, "ann": true, "di": false, "ed": false} {
		for path, act := range map[string]string{first: idOf(1), second: idOf(2)} {
			if body := w.readBy(person, path); strings.Contains(body, `action="`+awayAt(act, 1)+`"`) != may {
				t.Errorf("%s is offered at %s to take a file of the request away: %t\n%s", person, path, !may, body)
			}
		}
	}
	w.source.person = ""
	beside("whoever sees the request", first, "<h2>Text</h2>", "</section>", idOf(1))
	beside("whoever opens it from the inbox", w.itemOf(asked, "ask_1"), "<h2>Text</h2>", "</section>", idOf(1))
	beside("whoever reads the exchange", second, "<h2>Exchange</h2>", "</article>", idOf(2))
	w.source.person = "cy"
	beside("whoever asked", first, "<h1>", "<footer", idOf(1))
	beside("whoever asked by mail", second, "<h2>Exchange</h2>", "</article>", idOf(2))

	w.must(w.book.Detach("ask_1", event, "the door.png", engine.Actor{Name: "cy", Kind: ledger.KindPerson}))
	for _, person := range []string{"cy", "ann"} {
		w.source.person = person
		body := w.page(first)
		if strings.Contains(body, idOf(1)+"/attachments/1") || !strings.Contains(body, idOf(1)+"/attachments/2") {
			t.Errorf("%s is led to what was taken away, or not to what is left:\n%s", person, body)
		}
		w.has(person, words(body), "the door.png 3 KiB, taken away by cy at ")
	}
}

func TestNoPageRaisesARequest(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.keeps()
	w.brings("ask_1", idOf(1), engine.Origin{})
	for person, page := range map[string]struct{ path, begins string }{
		"di": {asked, `<div class="list"><div class="picked">`},
		"cy": {home, `<div class="list"><div class="table-scroll"`},
	} {
		w.source.person = person
		body := w.page(page.path)
		_, after, _ := strings.Cut(body, "</h1>")
		if !strings.HasPrefix(strings.TrimSpace(after), page.begins) {
			t.Errorf("%s of %s does not begin with its list:\n%s", page.path, person, after)
		}
		if main := between(body, "<main", "</main>"); strings.Contains(main, `method="post"`) || strings.Contains(main, "<textarea") {
			t.Errorf("%s of %s has a form:\n%s", page.path, person, main)
		}
		for name, files := range map[string][]ledger.Attachment{"words": nil, "words and a picture": {came("the door.png", "image/png", 3)}} {
			w.source.files = files
			got := w.post(offered{home + "acts/" + idOf(2), url.Values{"form": {"token"}, "what": {cloud.ActRequest}, "seed": {"one"}, "text": {"A lamp"}}, ""})
			if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "No page raises a request.") || len(w.source.acts) != 0 {
				t.Errorf("%s of %s are answered %d, with %d acts stored:\n%s", name, person, got.Code, len(w.source.acts), got.Body)
			}
		}
	}
}

func TestWhoMayAskIsToldHowARequestIsRaised(t *testing.T) {
	t.Parallel()
	const line = "A request is raised in plain words with an AI client, in a chat channel, by mail or with satelle request : Ask for something in plain words ."
	const leads = `<a href="` + assets.Repository + `/blob/main/docs/RUN.md#ask-for-something-in-plain-words">`
	w := requesting(t)
	paths := map[string]string{"di": asked, "cy": home, "ed": asked, "flo": home}
	tells := func(when string, want ...string) {
		t.Helper()
		for person, path := range paths {
			w.source.person = person
			body, times := w.page(path), 0
			if slices.Contains(want, person) {
				times = 1
			}
			if strings.Count(words(body), line) != times || strings.Count(body, leads) != times {
				t.Errorf("%s %s says to %s %d times how a request is raised, and not %d:\n%s", when, path, person, strings.Count(body, leads), times, words(body))
			}
		}
	}
	tells("with no request", "di", "cy")
	w.source.person = "cy"
	w.shows(home, "You have raised no request here.")
	without := func(change func(set *engine.Set)) {
		w.apply(func(set *engine.Set) {
			peopled(set)
			change(set)
		})
	}
	without(func(set *engine.Set) { set.Inbox = nil })
	tells("with no inbox", "di", "cy")
	without(func(set *engine.Set) { set.Requests = nil })
	tells("in a factory that takes no requests")
	without(func(*engine.Set) {})
	w.brings("ask_1", idOf(1), engine.Origin{})
	tells("with a request", "cy")
}
