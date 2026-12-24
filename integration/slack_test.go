package integration

import (
	"fmt"
	"net/url"
	"os/user"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAMemberAsksAFactoryInSlackAndReadsItsAnswersThere(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.slack = slacktest.New(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n", u.Username), 1),
		"skills/advise.md":     "Help them to say what they want.\n",
		"workflows/wish.toml":  "name = \"wish\"\nstart = \"wait\"\n[steps.wait]\n[steps.over]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"over\"\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"wish\"\ntalk = { agent = \"coder\", skill = \"advise\", turns = 2, talks = 1 }\n",
	})
	m.works()

	const members, page, channel = "/f/trial/members", "/f/trial/slack", "CWISHES"
	var link string
	w.await("ann invites cy", func() bool {
		shown := w.browser.Open(w.server + members)
		if !strings.Contains(shown.Body, "Invite a person") {
			return false
		}
		made := w.browser.Submit(shown, members, url.Values{"do": {"invite"}, "address": {"cy@example.com"}, "name": {"cy"}, "role": {"user"}})
		link = regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`).FindString(made.Body)
		return link != ""
	})
	cy := browsertest.New(t, nil)
	invited := cloudtest.SignIn(cy, w.issuer, w.server, cloudtest.Person{Subject: "sub-cy", Email: "cy@example.com"}, strings.TrimPrefix(link, w.server))
	cy.Follow(cy.Submit(invited, link, nil))
	w.slack.Joins("UCY", slacktest.Person{Email: "cy@example.com"})
	w.slack.Channel(channel, true)

	connected := w.browser.Follow(w.browser.Click(w.browser.Click(w.browser.Open(w.server+members), "Requests from Slack"), "Connect a Slack workspace"))
	if !strings.Contains(connected.Body, "The workspace "+slacktest.Workspace) {
		t.Fatalf("the workspace is not connected: %d at %s\n%s", connected.Status, connected.URL, connected.Body)
	}
	if done := w.browser.Follow(w.browser.Submit(connected, page, url.Values{"channel": {channel}, "do": {"listen"}})); !strings.Contains(done.Body, "#cwishes") {
		t.Fatalf("the factory does not listen in the channel: %d\n%s", done.Status, done.Body)
	}

	thread := w.slack.Says(w.server, channel, "UCY", "", "<@"+slacktest.Bot+"> I want a bell at the door")
	finds := func(text string) (post string) {
		t.Helper()
		w.await("the thread says "+text, func() bool {
			for _, post = range w.slack.Posts(channel, thread) {
				if strings.Contains(post, text) {
					return true
				}
			}
			return false
		})
		return post
	}
	request := regexp.MustCompile(`This is the request (sto_\w+)\.`).FindStringSubmatch(finds("This is the request "))[1]
	m.ok("message", "write", request, "Which door is it?")
	finds("Which door is it?")
	w.await("satelle story show says that the answer is sent", func() bool { return strings.Contains(m.ok("story", "show", request), "sent") })
	w.slack.Says(w.server, channel, "UCY", thread, "The one in the hall")
	w.await("satelle story show lists what cy wrote", func() bool { return strings.Contains(m.ok("story", "show", request), "The one in the hall") })
	w.slack.Says(w.server, channel, "UCY", thread, "<@"+slacktest.Bot+"> What do you need to know?\nanswer How loud should it be?")
	if post := finds("How loud should it be?"); slacktest.LinkIn(post) != w.server+"/f/trial/stories/"+request {
		t.Errorf("the agent's answer leads to %q", post)
	}
	shown := m.ok("story", "show", request)
	for _, want := range []string{"slack", "cy", slacktest.Permalink(channel, thread)} {
		if !strings.Contains(shown, want) {
			t.Errorf("satelle story show does not say %s:\n%s", want, shown)
		}
	}
	said := shown + m.ok("log", "--json")
	for _, s := range w.services {
		said += s.program.Said()
	}
	for _, key := range w.slack.Keys() {
		if strings.Contains(said, key) {
			t.Error("a key of Slack is in the ledger or in what a service says")
		}
	}
}
