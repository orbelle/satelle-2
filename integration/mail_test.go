package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"os/user"
	"regexp"
	"strings"
	"testing"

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

	writes := func(letter posttest.Mail) {
		t.Helper()
		letter.From, letter.To, letter.DMARC = "Monitor <monitor@example.com>", []string{address}, "pass"
		if status := w.mail.Delivers(t, w.server, w.mail.Receives(letter)); status != http.StatusNoContent {
			t.Fatalf("the hook answers %d", status)
		}
	}
	writes(posttest.Mail{Subject: "A lamp for the hall", Text: "Dear all,\n  the lamp *flickers*."})
	id := ""
	w.await("the mail is a request", func() bool {
		if at := regexp.MustCompile(`href="/f/trial/stories/([^"]+)"`).FindStringSubmatch(w.open(mail)); at != nil {
			id = at[1]
		}
		return id != ""
	})
	w.await("the request is done", func() bool { return m.ended(id) })

	number := m.ok("message", "write", id, "Which hall is it?")
	m.ok("message", "take", "mail")
	m.ok("message", "sent", number, "--id", "<letter@mail.example.com>")
	page := ""
	w.await("the page shows the answer of the factory", func() bool {
		page = w.open("/f/trial/stories/" + id)
		return strings.Contains(page, "Which hall is it?") && strings.Contains(page, ": sent")
	})
	writes(posttest.Mail{Subject: "Re: A lamp for the hall", Text: "The one <b>below</b>.", Headers: map[string]string{"in-reply-to": "<letter@mail.example.com>"}})
	w.await("the page shows the answer of the sender", func() bool {
		page = w.open("/f/trial/stories/" + id)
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
