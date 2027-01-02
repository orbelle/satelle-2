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

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAnInvitedPersonRaisesARequestFollowsItAndIsTakenOut(t *testing.T) {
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
		"workflows/wish.toml":  "name = \"wish\"\nstart = \"heard\"\n[steps.heard]\ncommand = \"look\"\npass = \"granted\"\n[steps.granted]\nend = true\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"wish\"\n",
		"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\ncy = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n", u.Username), 1),
	})
	m.works()
	other := m.raise("Not for cy", "Do it\nmake one made | changed")

	shown := regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`)
	const members = "/f/trial/members"
	w.await("ann invites cy", func() bool {
		active := w.browser.Open(w.server + "/f/trial/")
		if !strings.Contains(active.Body, `href="`+members+`"`) {
			return false
		}
		page := w.browser.Click(active, "Members")
		if !strings.Contains(page.Body, "Invite a person") {
			return false
		}
		made := w.browser.Submit(page, members, url.Values{"do": {"invite"}, "address": {"cy@example.com"}, "name": {"cy"}, "role": {"user"}})
		if shown.FindString(made.Body) == "" {
			t.Fatalf("no link is shown: %d\n%s", made.Status, made.Body)
		}
		return true
	})
	w.await("the invitation is mailed", func() bool { return len(w.mail.Sent()) == 1 })
	sent := w.mail.Sent()[0]
	link := shown.FindString(sent.Text)
	if !slices.Equal(sent.To, []string{"cy@example.com"}) || link == "" {
		t.Fatalf("the invitation goes out as %+v", sent)
	}
	report := w.mail.Report("email.delivered", sent, time.Now(), nil)
	if status := w.mail.Posts(t, w.server, report, w.mail.Sign(report, time.Now())); status != http.StatusNoContent {
		t.Fatalf("the report of Resend is answered %d", status)
	}
	row := func(name string) string {
		t.Helper()
		found := regexp.MustCompile(`(?s)<tr class="row"[^>]*>(?:[^\n]*)>` + name + `</a>.*?</tr>`).FindString(w.open(members))
		if found == "" {
			t.Fatalf("Members has no row of %s", name)
		}
		return found
	}
	if invited := row("cy"); !strings.Contains(invited, "invited") || !strings.Contains(invited, "raise requests, follow their own requests") || !strings.Contains(invited, "delivered") {
		t.Errorf("the invitation of cy is shown as %s", invited)
	}
	cys := *w
	cys.browser = browsertest.New(t, nil)
	invited := cloudtest.SignIn(cys.browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-cy", Email: sent.To[0]}, strings.TrimPrefix(link, w.server))
	if page := cys.browser.Follow(cys.browser.Submit(invited, link, nil)); page.Status != http.StatusOK || page.URL.Path != "/f/trial/" {
		t.Fatalf("cy does not join: %d at %s\n%s", page.Status, page.URL, page.Body)
	}

	if joined := row("cy"); strings.Contains(joined, "invited") || !strings.Contains(joined, "cy@example.com") || !strings.Contains(joined, "<time data-ago") {
		t.Errorf("cy, who joined and opened the factory, is shown as %s", joined)
	}

	const words = "The bell is *silent*.\n\nCan somebody look at it?"
	client := cys.client()
	asked := client.sends("request", map[string]any{"key": "bell", "text": words})
	type raised struct{ Title, Text, Workflow string }
	var byClient, atTerminal raised
	m.reads(&byClient, "story", "show", asked)
	m.reads(&atTerminal, "story", "show", strings.Fields(m.ok("request", words))[0])
	if byClient != atTerminal || byClient != (raised{"The bell is *silent*.", words, "wish"}) {
		t.Errorf("the client raised %+v, and satelle request %+v", byClient, atTerminal)
	}
	if page := cys.open("/f/trial/"); !strings.Contains(page, `href="/f/trial/stories/`+asked+`"`) {
		t.Errorf("cy does not find their request:\n%s", page)
	}

	own := client.raises(map[string]any{"key": "one", "title": "A lamp for the hall", "text": "Do it\nmake two made | changed", "repository": "trial"})
	if text, fault := client.calls("find", map[string]any{"ended": true}); fault || !strings.Contains(text, own) || strings.Contains(text, other) || strings.Contains(text, "Not for cy") {
		t.Errorf("the client of cy lists %s", text)
	}
	if page := cys.open("/f/trial/"); !strings.Contains(page, "A lamp for the hall") || strings.Contains(page, "Not for cy") || strings.Contains(page, "laptop") {
		t.Errorf("cy is shown\n%s", page)
	}
	for _, path := range []string{"/f/trial/stories/" + other, "/f/trial/now", "/f/trial/machines", members} {
		if page := cys.browser.Open(w.server + path); page.Status != http.StatusNotFound {
			t.Errorf("cy opens %s: %d", path, page.Status)
		}
	}
	w.await("cy reads that it is done", func() bool { return client.does("story", map[string]any{"story": own}).Step == "last" })

	w.await("satelle check says that cy has less than the settings say", func() bool {
		return strings.Contains(m.ok("check"), "people.cy says admin, and cy is a member as user")
	})
	sure := w.browser.Submit(w.item(members+"?open=member-cy"), members, url.Values{"do": {"out"}, "name": {"cy"}})
	if !strings.Contains(sure.Body, "Take cy out of trial?") {
		t.Fatalf("nobody is asked once more: %d\n%s", sure.Status, sure.Body)
	}
	if done := w.browser.Submit(sure, members, url.Values{"do": {"out"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("cy is not taken out: %d\n%s", done.Status, done.Body)
	}
	if page := cys.browser.Open(w.server + "/f/trial/"); page.Status == http.StatusOK {
		t.Errorf("cy was taken out, and is shown\n%s", page.Body)
	}
	w.await("satelle log names each change", func() bool {
		log := m.ok("log")
		return !slices.ContainsFunc([]string{"member.invited cy as user", "member.joined cy as user", "member.left cy and no longer user"}, func(want string) bool { return !strings.Contains(log, want) })
	})
	if log := fmt.Sprint(m.log(), m.ok("log")); strings.Contains(log, "@example.com") || strings.Contains(log, "/invitation/") {
		t.Errorf("satelle log holds an address or a link:\n%s", log)
	}
}
