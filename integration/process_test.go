package integration

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func (a *assistant) sends(tool string, args map[string]any) (sent told) {
	a.w.t.Helper()
	var got struct{ Data told }
	a.w.await("the server takes what the client sends", func() bool {
		said, fault := a.calls(tool, args)
		if page := changePage.FindString(said); fault && page != "" {
			a.allowed(page)
		}
		return !fault && json.Unmarshal([]byte(said), &got) == nil
	})
	return got.Data
}

func TestADeveloperAsksForAChangeOfTheProcessAndTheOwnerDecides(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	config := strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"owner\"]\n%q = [\"owner\"]\n"+
		"[roles]\nreader = []\nowner = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"ask\", \"follow\", \"see\", \"change\"]\n", u.Username), 1)
	before := strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"rules\"\nworkflow = \"custom\"\n[[workflows.rule]]", 1) + "[requests]\nworkflow = \"wish\"\n"
	m.makeFactory("trial", map[string]string{
		"satelle.toml":          config,
		"workflows/rules.toml":  before,
		"workflows/custom.toml": "name = \"custom\"\nstart = \"written\"\n[steps.written]\ncommand = \"write\"\npass = \"landed\"\n[steps.landed]\ncommand = \"land\"\npass = \"ruled\"\n[steps.ruled]\ncommand = \"rule\"\npass = \"kept\"\n[steps.kept]\nend = true\n",
		"workflows/wish.toml":   "name = \"wish\"\nstart = \"heard\"\n[steps.heard]\nagent = \"coder\"\nskill = \"do\"\npass = \"granted\"\n[steps.granted]\nend = true\n[steps.denied]\nend = true\n",
		"scripts/write":         "#!/bin/sh\nset -eu\necho \"Shorter.\" >> .satelle/skills/do.md\ngit add .satelle\ngit commit -q -m shorter\n",
		"scripts/land":          "#!/bin/sh\nset -eu\ngit push --quiet origin \"$SATELLE_REVISION:refs/heads/$SATELLE_BASE\"\n",
		"scripts/rule":          "#!/bin/sh\nexec \"$SATELLE\" apply\n",
	})
	writeFile(t, filepath.Join(m.factory, ".satelle", "satelle.toml"), config+"[apply]\nworkflow = \"custom\"\nby = [\"owner\"]\nmanage = true\n")
	writeFile(t, filepath.Join(m.factory, ".satelle", "workflows", "rules.toml"), before+"taken = \"granted\"\ndeclined = \"denied\"\n")
	git(t, m.factory, "commit", "-q", "-am", "Who starts a change")
	git(t, m.factory, "push", "-q", "origin", "main")
	m.ok("apply")
	m.works()

	var link string
	const members = "/f/trial/members"
	w.await("ann invites bo", func() bool {
		page := w.browser.Open(w.server + members)
		if !strings.Contains(page.Body, "Invite a person") {
			return false
		}
		made := w.browser.Submit(page, members, url.Values{"do": {"invite"}, "address": {"bo@example.com"}, "name": {"bo"}, "role": {"developer"}})
		link = regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`).FindString(made.Body)
		return link != ""
	})
	bos := *w
	bos.browser = browsertest.New(t, nil)
	invited := cloudtest.SignIn(bos.browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-bo", Email: "bo@example.com"}, strings.TrimPrefix(link, w.server))
	bos.browser.Follow(bos.browser.Submit(invited, link, nil))

	client := bos.client()
	sent := client.sends("raise", map[string]any{"key": "rule", "title": "A shorter skill", "text": "Shorten it.", "category": "rules", "repository": "trial"})
	var refused told
	w.await("the story of bo is refused", func() bool {
		refused = client.does("act", map[string]any{"act": sent.Act})
		return refused.State != "waits for a machine"
	})
	if refused.State != "refused" || !strings.Contains(refused.Reason, "for those with the right manage") || !strings.Contains(refused.Reason, "the tool request and process = true") {
		t.Fatalf("bo is told %+v", refused)
	}
	wish := func(key, text string) string {
		return client.carriedOut(client.sends("request", map[string]any{"key": key, "text": text, "process": true}).Act).Story
	}
	one, two := wish("one", "Shorten the skill, please."), wish("two", "And make it plain.")

	list := w.browser.Open(w.server + "/f/trial/process")
	form := regexp.MustCompile(`id="take" method="post" action="([^"]+)"`).FindStringSubmatch(list.Body)
	if form == nil || !strings.Contains(list.Body, "Shorten the skill, please.") || !strings.Contains(list.Body, "And make it plain.") {
		t.Fatalf("ann is shown no list to take from:\n%s", list.Body)
	}
	done := w.carriedOut(w.browser.Submit(list, form[1], url.Values{"item": {one, two}, "title": {"A shorter skill"}, "reason": {"both are right"}}))
	taken := regexp.MustCompile(`<a href="/f/trial/stories/(sto_[^"]+)">A shorter skill</a>`).FindStringSubmatch(done.Body)
	if taken == nil {
		t.Fatalf("the act names no story:\n%s", done.Body)
	}
	if page := w.open("/f/trial/stories/" + taken[1]); !strings.Contains(page, one+", asked by bo") || !strings.Contains(page, two+", asked by bo") {
		t.Errorf("the story does not say who asked:\n%s", page)
	}
	for _, id := range []string{one, two} {
		w.await("bo reads what became of "+id, func() bool {
			said, _ := client.calls("story", map[string]any{"story": id})
			return strings.Contains(said, taken[1]+" takes it up: both are right; "+taken[1]+" ended at kept")
		})
		if page := bos.open("/f/trial/stories/" + id); !strings.Contains(page, taken[1]+" takes it up: both are right") {
			t.Errorf("the page of %s does not say what became of it:\n%s", id, page)
		}
		if n := m.log().times(id, "started", "heard"); n != 0 {
			t.Errorf("%s started work %d times", id, n)
		}
	}
	if log := m.ok("log"); !strings.Contains(log, "brought by "+taken[1]) {
		t.Errorf("the change was not applied:\n%s", log)
	}
}
