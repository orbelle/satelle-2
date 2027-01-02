package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/githubtest"
)

func TestAnOwnerConnectsAFactoryToGitHubAndTheLedgerSaysWhatIsConnected(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.github = githubtest.New(t)
	w.github.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/trial"}, githubtest.Repository{ID: 72, Name: "acme/barn"})
	w.github.SignsIn("ann-at-github")
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"workflows/wish.toml":  "name = \"wish\"\nstart = \"wait\"\n[steps.wait]\n[steps.over]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"over\"\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"wish\"\n"})
	m.works()

	const page = "/f/trial/github"
	opened := w.browser.Click(w.browser.Open(w.server+"/f/trial/members"), "GitHub")
	offered := w.browser.Follow(w.browser.Click(opened, "Choose an installation at GitHub"))
	connected := w.browser.Follow(w.browser.Submit(offered, page, url.Values{"do": {"connect"}}))
	if connected.Status != http.StatusOK || !strings.Contains(connected.Body, `value="71" checked`) || strings.Contains(connected.Body, `value="72" checked`) {
		t.Fatalf("the page does not mark the repository of the factory: %d at %s\n%s", connected.Status, connected.URL, connected.Body)
	}
	saved := w.browser.Follow(w.browser.Submit(connected, page, url.Values{"do": {"save"}, "repository": {"71", "72"}}))
	if saved.Status != http.StatusOK || !strings.Contains(saved.Body, `value="72" checked`) {
		t.Fatalf("the repositories are not confirmed: %d\n%s", saved.Status, saved.Body)
	}
	recorded := func(words ...string) {
		t.Helper()
		w.await("satelle log says "+strings.Join(words, " "), func() bool {
			for _, line := range strings.Split(m.ok("log"), "\n") {
				says := strings.Contains(line, "web.github") && strings.Contains(line, "ann")
				for _, word := range words {
					says = says && strings.Contains(line, word)
				}
				if says {
					return true
				}
			}
			return false
		})
	}
	recorded("connected", "acme")
	recorded("added", "acme/barn, acme/trial")

	w.stop(m.serving)
	w.github.Permits("acme/barn", "ann-at-github", "admin")
	bell := githubtest.Issue{Installation: 7, Repository: githubtest.Repository{ID: 72, Name: "acme/barn"}, Number: 5, Title: "A bell for the barn", Text: "It rings when somebody comes.", Writer: "octo-visitor", Sender: "ann-at-github"}
	delivers := func() {
		t.Helper()
		if status := w.github.Delivers(w.server, bell); status != http.StatusNoContent {
			t.Fatalf("the labelled issue is answered %d", status)
		}
	}
	delivers()
	m.serve()
	w.await("the issue is a request", func() bool { return len(m.stories()) == 1 })
	id := m.stories()[0].ID
	shown := m.ok("story", "show", id)
	for _, want := range []string{bell.Title, bell.Text, bell.Address(), bell.Writer, "github"} {
		if !strings.Contains(shown, want) {
			t.Errorf("satelle story show does not say %s:\n%s", want, shown)
		}
	}
	bell.Again = 1
	delivers()
	w.await("the ledger says that the issue came again", func() bool { return m.log().times(id, "host.asked-again", "") == 1 })
	if all := m.stories(); len(all) != 1 {
		t.Errorf("one issue is the requests %+v", all)
	}
	if done := w.browser.Follow(w.browser.Submit(saved, page, url.Values{"do": {"disconnect"}})); !strings.Contains(done.Body, "Choose an installation at GitHub") {
		t.Fatalf("the factory is not disconnected: %d\n%s", done.Status, done.Body)
	}
	recorded("disconnected", "acme/barn, acme/trial")
	said := m.ok("log", "--json")
	for _, s := range w.services {
		said += s.program.Said()
	}
	for _, secret := range w.github.Secrets() {
		if strings.Contains(said, secret) {
			t.Error("a secret of the App is in the ledger or in what a service says")
		}
	}
}

func TestAnAgentConnectsASecondFactoryWithCommandsAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.github = githubtest.New(t)
	w.github.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/trial"}, githubtest.Repository{ID: 72, Name: "acme/barn"}, githubtest.Repository{ID: 73, Name: "acme/press"})
	w.github.SignsIn("ann-at-github")
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.login()
	m.ok("join", "--as", "lead", "--no-service")
	const page = "/f/trial/github"
	offered := w.browser.Follow(w.browser.Click(w.browser.Open(w.server+page), "Choose an installation at GitHub"))
	if connected := w.browser.Follow(w.browser.Submit(offered, page, url.Values{"do": {"connect"}})); connected.Status != http.StatusOK {
		t.Fatalf("the first factory is not connected: %d\n%s", connected.Status, connected.Body)
	}

	more := ""
	for _, name := range []string{"acme/barn", "strangers/vault"} {
		_, short, _ := strings.Cut(name, "/")
		more += fmt.Sprintf("[repositories.%s]\npath = \"../%s\"\nurl = \"https://github.com/%s.git\"\nbranch = \"main\"\n", short, short, name)
	}
	m.makeFactory("press", map[string]string{"satelle.toml": settings("press", "") + more})
	m.ok("join", "--as", "lead", "--no-service")
	git(t, m.factory, "remote", "set-url", "origin", "https://github.com/acme/press.git")
	type stands struct {
		Connected    bool
		Repositories []struct{ Name, Is, Why, Run, Open string }
	}
	is := func(connected bool, want ...string) (now stands) {
		t.Helper()
		m.reads(&now, "github")
		var got []string
		for _, r := range now.Repositories {
			got = append(got, r.Name+" "+r.Is)
		}
		if now.Connected != connected || !slices.Equal(got, want) {
			t.Fatalf("connected is %t, and the repositories are %q, not %q", now.Connected, got, want)
		}
		return now
	}
	is(false, "acme/press missing", "acme/barn missing", "strangers/vault missing")
	said := m.ok("github", "connect")
	vault := is(true, "acme/press connected", "acme/barn connected", "strangers/vault missing").Repositories[2]
	if !strings.Contains(vault.Why, "acme") || vault.Open != "https://github.com/strangers/vault/settings" || !strings.Contains(said, vault.Why) {
		t.Errorf("of the repository of another organisation it says %+v, and connect\n%s", vault, said)
	}
	if again := m.ok("github", "connect"); again != said || m.ok("github") != said {
		t.Errorf("connect said\n%s\nand again\n%s", said, again)
	}
	m.ok("github", "remove", "acme/barn")
	if barn := is(true, "acme/press connected", "acme/barn missing", "strangers/vault missing").Repositories[1]; barn.Run != "satelle github connect" {
		t.Errorf("for the repository that was taken out the next command is %q", barn.Run)
	}
	m.ok("github", "disconnect")
	is(false, "acme/press missing", "acme/barn missing", "strangers/vault missing")
}
