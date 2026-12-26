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

func TestAnInvitedPersonRaisesARequestFollowsItAndIsTakenOut(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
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

	var link string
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
		link = regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`).FindString(made.Body)
		if link == "" {
			t.Fatalf("no link is shown: %d\n%s", made.Status, made.Body)
		}
		return true
	})
	row := func(name string) string {
		t.Helper()
		found := regexp.MustCompile(`(?s)<tr class="row"[^>]*>(?:[^\n]*)>` + name + `</a>.*?</tr>`).FindString(w.open(members))
		if found == "" {
			t.Fatalf("Members has no row of %s", name)
		}
		return found
	}
	if invited := row("cy"); !strings.Contains(invited, "invited") || !strings.Contains(invited, "raise requests, follow their own requests") {
		t.Errorf("the invitation of cy is shown as %s", invited)
	}
	cys := *w
	cys.browser = browsertest.New(t, nil)
	invited := cloudtest.SignIn(cys.browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-cy", Email: "cy@example.com"}, strings.TrimPrefix(link, w.server))
	if page := cys.browser.Follow(cys.browser.Submit(invited, link, nil)); page.Status != http.StatusOK || page.URL.Path != "/f/trial/" {
		t.Fatalf("cy does not join: %d at %s\n%s", page.Status, page.URL, page.Body)
	}

	if joined := row("cy"); strings.Contains(joined, "invited") || !strings.Contains(joined, "cy@example.com") || !strings.Contains(joined, "<time data-ago") {
		t.Errorf("cy, who joined and opened the factory, is shown as %s", joined)
	}

	const words = "The bell is *silent*.\n\nCan somebody look at it?"
	yours := cys.browser.Open(w.server + "/f/trial/")
	form := regexp.MustCompile(`(?s)<h2>Raise a request</h2>\s*<form class="write" method="post" action="([^"]+)"`).FindStringSubmatch(yours.Body)
	if form == nil {
		t.Fatalf("cy has no form for a request:\n%s", yours.Body)
	}
	done := cys.carriedOut(cys.browser.Submit(yours, form[1], url.Values{"text": {strings.ReplaceAll(words, "\n", "\r\n")}}))
	asked := regexp.MustCompile(`<a href="/f/trial/stories/([^"]+)">The bell is \*silent\*\.</a>`).FindStringSubmatch(done.Body)
	if asked == nil {
		t.Fatalf("the act of cy names no request:\n%s", done.Body)
	}
	type raised struct{ Title, Text, Workflow string }
	var onPage, atTerminal raised
	m.reads(&onPage, "story", "show", asked[1])
	m.reads(&atTerminal, "story", "show", strings.Fields(m.ok("request", words))[0])
	if onPage != atTerminal || onPage != (raised{"The bell is *silent*.", words, "wish"}) {
		t.Errorf("the page raised %+v, and satelle request %+v", onPage, atTerminal)
	}
	if page := cys.open("/f/trial/"); !strings.Contains(page, `href="/f/trial/stories/`+asked[1]+`"`) {
		t.Errorf("cy does not find their request:\n%s", page)
	}

	client := cys.client()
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
	if log := fmt.Sprint(m.log(), m.ok("log")); strings.Contains(log, "@example.com") {
		t.Errorf("satelle log holds an address:\n%s", log)
	}
}
