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
	"time"

	"github.com/orbelle/satelle/v2/cloud/posttest"
)

func TestAPersonWritesToAFactoryByMailAndItsPageShowsTheExchange(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.mail = posttest.New(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nservice = [\"ask\", \"follow\"]\n", u.Username), 1),
		"workflows/letters.toml": "name = \"letters\"\nstart = \"read\"\n[steps.read]\ncommand = \"look\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml":   rules + "[requests]\nworkflow = \"letters\"\n"})
	m.works()

	const members, mail = "/f/trial/members", "/f/trial/mail"
	sends := func(to string, form url.Values) {
		t.Helper()
		if done := w.browser.Submit(w.browser.Open(w.server+to), to, form); done.Status != http.StatusSeeOther {
			t.Fatalf("%v is answered %d:\n%s", form, done.Status, done.Body)
		}
	}
	w.await("the server knows the roles", func() bool { return strings.Contains(w.open(members), "Register a service") })
	sends(members, url.Values{"do": {"register"}, "address": {"monitor@example.com"}, "name": {"monitor"}, "role": {"service"}})
	sends(mail, url.Values{"do": {"on"}})
	address := regexp.MustCompile(`trial@[a-z.]+`).FindString(w.open(mail))

	writes := func(letter posttest.Mail) posttest.Mail {
		t.Helper()
		letter.From, letter.To, letter.DMARC = "Monitor <monitor@example.com>", []string{address}, "pass"
		letter = w.mail.Receives(letter)
		if status := w.mail.Delivers(t, w.server, letter); status != http.StatusNoContent {
			t.Fatalf("the hook answers %d", status)
		}
		return letter
	}
	first := writes(posttest.Mail{Subject: "A lamp for the hall", Text: "Dear all,\n  the lamp *flickers*."})
	id := ""
	w.await("the mail is a request", func() bool {
		if at := regexp.MustCompile(`href="/f/trial/stories/([^"]+)"`).FindStringSubmatch(w.open(mail)); at != nil {
			id = at[1]
		}
		return id != ""
	})
	w.await("the request is done", func() bool { return m.ended(id) })

	story := "/f/trial/stories/" + id
	action := regexp.MustCompile(`(?s)<h2>Write to whoever asked</h2>\s*<form class="write" method="post" action="([^"]+)"`).FindStringSubmatch(w.open(story))
	if action == nil {
		t.Fatalf("the page has no form to write:\n%s", w.open(story))
	}
	w.carriedOut(w.browser.Submit(w.browser.Open(w.server+story), action[1], url.Values{"what": {"message"}, "about": {id}, "reason": {"Which hall is it?"}}))
	w.await("the answer of the factory goes out", func() bool { return len(w.mail.Sent()) == 1 })
	sent := w.mail.Sent()[0]
	if !slices.Equal(sent.To, []string{"monitor@example.com"}) || !strings.HasSuffix(sent.From, "<"+address+">") || sent.Subject != "Re: A lamp for the hall" ||
		sent.Headers["In-Reply-To"] != first.MessageID || !strings.HasPrefix(sent.Text, "Which hall is it?\n") || !strings.Contains(sent.Text, id) {
		t.Errorf("the answer of the factory is %+v", sent)
	}
	report := w.mail.Report("email.delivered", sent, time.Now(), nil)
	if status := w.mail.Posts(t, w.server, report, w.mail.Sign(report, time.Now())); status != http.StatusNoContent {
		t.Fatalf("the report of Resend is answered %d", status)
	}
	page := ""
	w.await("the page shows that the answer of the factory arrived", func() bool {
		page = w.open(story)
		return strings.Contains(page, "Which hall is it?") && strings.Contains(page, ": delivered")
	})
	writes(posttest.Mail{Subject: "Re: A lamp for the hall", Text: "The one <b>below</b>.", Headers: map[string]string{"in-reply-to": sent.MessageID}})
	w.await("the page shows the answer of the sender", func() bool {
		page = w.open(story)
		return strings.Contains(page, "The one &lt;b&gt;below&lt;/b&gt;.")
	})
	at := 0
	for _, want := range []string{"These words come from outside the factory", "monitor, from outside", "Dear all,\n  the lamp *flickers*.", "for the factory", "Which hall is it?", "monitor, from outside", "The one &lt;b&gt;below&lt;/b&gt;."} {
		next := strings.Index(page[at:], want)
		if next < 0 {
			t.Fatalf("the page does not show %q in its place:\n%s", want, page)
		}
		at += next + len(want)
	}
	if all := m.stories(); len(all) != 1 {
		t.Errorf("a mail and its answer are %+v", all)
	}
	if log := fmt.Sprint(m.log(), m.ok("log")); strings.Contains(log, "@example.com") {
		t.Errorf("satelle log holds an address:\n%s", log)
	}
}
