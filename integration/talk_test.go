package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAMemberTalksARequestThroughAndTheOwnerRaisesTheStory(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\ncy = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n", u.Username), 1),
		"skills/advise.md":     "Help them to say what they want.\n",
		"workflows/wish.toml":  "name = \"wish\"\nstart = \"wait\"\n[steps.wait]\n[steps.over]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"over\"\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"wish\"\ntalk = { agent = \"coder\", skill = \"advise\", turns = 2, talks = 1 }\n",
	})
	m.works()

	const members = "/f/trial/members"
	var link string
	w.await("ann invites cy", func() bool {
		page := w.browser.Open(w.server + members)
		if !strings.Contains(page.Body, "Invite a person") {
			return false
		}
		made := w.browser.Submit(page, members, url.Values{"do": {"invite"}, "address": {"cy@example.com"}, "name": {"cy"}, "role": {"user"}})
		link = regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`).FindString(made.Body)
		return link != ""
	})
	cys := *w
	cys.browser = browsertest.New(t, nil)
	invited := cloudtest.SignIn(cys.browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-cy", Email: "cy@example.com"}, strings.TrimPrefix(link, w.server))
	cys.browser.Follow(cys.browser.Submit(invited, link, nil))
	request := cys.client().sends("request", map[string]any{"key": "one", "text": "I want a bell at the door"})

	at := "/f/trial/stories/" + request
	send := func(w *world, what string, values url.Values) {
		t.Helper()
		form := regexp.MustCompile(`method="post" action="([^"]+)"><input type="hidden" name="form" value="[^"]*"><input type="hidden" name="what" value="` + what + `">`)
		var page *browsertest.Page
		var action []string
		w.await("the page takes a "+what, func() bool {
			page = w.browser.Open(w.server + at)
			action = form.FindStringSubmatch(page.Body)
			return action != nil
		})
		if sent := w.browser.Submit(page, action[1], values); sent.Status != http.StatusSeeOther || !strings.HasSuffix(sent.Header.Get("Location"), at+"#talk") {
			t.Fatalf("a %s is answered with %d:\n%s", what, sent.Status, sent.Body)
		}
	}
	reads := func(w *world, text string) {
		t.Helper()
		w.await("the page shows "+text, func() bool { return strings.Contains(shown(w.open(at)), text) })
	}
	send(&cys, "talk", url.Values{"reason": {"What do you need to know?\nanswer How loud should it be?"}})
	reads(&cys, "How loud should it be?")
	send(&cys, "talk", url.Values{"reason": {"Loud.\nanswer Here is a draft.\n" + `gives-talk "stories":[{"title":"A bell","text":"Do it\nmake bell quiet | louder","repository":"trial"}]`}})
	reads(&cys, "Here is a draft.")
	reads(&cys, "this talk had its 2 words in 24 hours, and takes the next one at ")
	if page := cys.open(at); strings.Contains(page, "Raise it as a story") || strings.Contains(page, "laptop") {
		t.Errorf("cy is shown\n%s", page)
	}
	send(&cys, "wording", url.Values{"title": {"A loud bell"}, "text": {"Do it\nmake bell loud | louder"}})
	reads(w, "A loud bell")
	send(w, "raise", nil)
	reads(w, "raised as sto_")
	raised := regexp.MustCompile(`raised as <a href="/f/trial/stories/(sto_\w+)">`).FindStringSubmatch(w.open(at))
	if raised == nil {
		t.Fatalf("the draft does not lead to its story:\n%s", w.open(at))
	}
	w.await("the story is done", func() bool { return m.ended(raised[1]) })
	if said := shown(w.open("/f/trial/stories/" + raised[1])); !strings.Contains(said, "A loud bell") || !strings.Contains(said, "make bell loud | louder") {
		t.Errorf("the story is not what cy wrote into the draft:\n%s", said)
	}
	log := m.log()
	for did, by := range map[string]string{"talk.said": "cy", "talk.answered": "satelle", "talk.worded": "cy"} {
		if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == request && e.Did == did && e.Actor == by }) {
			t.Errorf("satelle log does not say %s by %s: %+v", did, by, log)
		}
	}
	if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == raised[1] && e.Did == "created" && e.Actor == "ann" }) {
		t.Errorf("satelle log does not say that ann raised the story: %+v", log)
	}
}
