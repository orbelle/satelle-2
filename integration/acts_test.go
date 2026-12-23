package integration

import (
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAPersonRunsAStoryAndAReleaseFromThePagesAC8(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	at := filepath.Join(i.factory, ".satelle")
	for name, text := range map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n[people]\nann = [\"reader\"]\n",
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\n[steps.draft]\ncommand = \"work\"\ngates = [\"neat\", \"liked\"]\npass = \"bag\"\n[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n" +
			"[steps.sent]\nend = true\n[steps.aside]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"aside\"\n[[route]]\nfrom = [\"aside\"]\nto = \"@prior\"\n" +
			"[queues.post]\nworkflow = \"round\"\nstart = \"person\"\nmin = 1\n",
		"workflows/round.toml": "name = \"round\"\nstart = \"walk\"\n[steps.walk]\ncommand = \"work\"\npass = \"home\"\n[steps.home]\nend = true\ncarried = \"pass\"\n",
	} {
		writeFile(t, filepath.Join(at, name), text)
	}
	git(t, i.factory, "add", "--all")
	git(t, i.factory, "commit", "-q", "-m", "Ask")
	i.ok("apply")
	i.login(server, b)
	i.ok("join")
	i.serve()
	file := filepath.Join(i.home, "letter.toml")
	writeFile(t, file, "title = \"A letter\"\ntext = \"Dear reader\"\ncategory = \"letter\"\n")
	id := i.raise(file)

	needs, story := server+"/f/trial/needs", server+"/f/trial/stories/"+id
	does := func(address, button string, values url.Values) {
		t.Helper()
		form := regexp.MustCompile(`(?s)<form class="filters" method="post" action="([^"]+)">(?:[^<]|<[^/]|</[^f])*?>` + regexp.QuoteMeta(button) + `</button>`)
		var page *browsertest.Page
		var action string
		i.until(address+" offers "+button, func() bool {
			page = b.Open(address)
			m := form.FindStringSubmatch(page.Body)
			if m != nil {
				action = m[1]
			}
			return m != nil
		})
		sent := b.Submit(page, action, values)
		if sent.Status != http.StatusSeeOther {
			t.Fatalf("AC8: %s answers %d:\n%s", button, sent.Status, sent.Body)
		}
		var last *browsertest.Page
		i.until(button+" is carried out", func() bool {
			last = b.Follow(sent)
			if strings.Contains(last.Body, "was refused") {
				t.Fatalf("AC8: %s:\n%s", button, last.Body)
			}
			return strings.Contains(last.Body, "was carried out")
		})
	}
	i.until("the letter asks a person", func() bool { return strings.Contains(b.Open(needs).Body, "gate liked asks reader") })
	does(story, "Move to aside", url.Values{"reason": {"not today"}})
	does(story, "Move to draft", url.Values{"reason": {"today"}})
	does(needs, "Yes", url.Values{"answer": {"yes"}, "reason": {"I like it"}})
	does(server+"/f/trial/queues/post", "Start post", nil)
	i.until("the letter is sent", func() bool {
		return strings.Contains(b.Open(story).Body, `<li aria-current="step">sent</li>`)
	})

	var did []string
	for _, e := range i.readBack(b, server) {
		if e.Session == "" {
			continue
		}
		did = append(did, e.Operation)
		if e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web {
			t.Errorf("AC8: the ledger holds %+v", e)
		}
	}
	if !slices.Equal(did, []string{"engine.moved", "engine.moved", "engine.finished", "engine.created"}) {
		t.Errorf("AC8: a person did %v", did)
	}
}
