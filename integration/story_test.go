package integration

import (
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAPersonChangesAStoryFromItsPageAC6(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	at := filepath.Join(i.factory, ".satelle")
	for name, text := range map[string]string{
		"satelle.toml":         "name = \"trial\"\n[machine]\nitems = 1\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n[people]\nann = [\"reader\"]\n",
		"workflows/asked.toml": "name = \"asked\"\nstart = \"bag\"\n[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n[steps.sent]\nend = true\n[queues.post]\nworkflow = \"round\"\nstart = \"person\"\nmin = 1\n",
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
	writeFile(t, file, "title = \"A letter\"\ntext = \"Dear **reader**\"\ncategory = \"letter\"\nrepository = \"trial\"\ntags = [\"kind:short\"]\n")
	id := i.raise(file)
	address := server + "/f/trial/stories/" + id
	var story *browsertest.Page
	i.until("the page of the story has its form", func() bool {
		story = b.Open(address)
		_, ok := story.Form(story.URL.Path)
		return ok
	})
	for _, want := range []string{`<option value="trial"`, `<option value="letter"`} {
		if !strings.Contains(story.Body, want) {
			t.Errorf("AC6: the form does not offer %s:\n%s", want, story.Body)
		}
	}
	does := func(page *browsertest.Page, action string, typed url.Values) *browsertest.Page {
		t.Helper()
		preview := b.Submit(page, action, typed)
		if preview.Status != http.StatusOK || !strings.Contains(preview.Body, "<strong>reader</strong>") {
			t.Fatalf("AC6: the preview answers %d:\n%s", preview.Status, preview.Body)
		}
		typed.Set("do", "send")
		sent := b.Submit(preview, action, typed)
		if sent.Status != http.StatusSeeOther {
			t.Fatalf("AC6: %s answers %d:\n%s", action, sent.Status, sent.Body)
		}
		var last *browsertest.Page
		i.until("it is carried out", func() bool {
			last = b.Follow(sent)
			if strings.Contains(last.Body, "was refused") {
				t.Fatalf("AC6: %s:\n%s", action, last.Body)
			}
			return strings.Contains(last.Body, "was carried out")
		})
		return last
	}
	changed := does(story, story.URL.Path, url.Values{"title": {"A longer letter"}, "category": {"letter"}, "repository": {"trial"}, "tag": {"kind:long"}, "text": {"Dearest **reader**"}})
	story = b.Click(changed, "A longer letter")
	for _, want := range []string{"<h1>A longer letter</h1>", "Dearest <strong>reader</strong>", "kind:long"} {
		if !strings.Contains(story.Body, want) {
			t.Errorf("AC6: the story does not show %s:\n%s", want, story.Body)
		}
	}

	var did []string
	for _, e := range i.readBack(b, server) {
		if e.Session == "" {
			continue
		}
		did = append(did, e.Operation)
		if e.Subject != id || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web {
			t.Errorf("AC6: the ledger holds %+v", e)
		}
	}
	if !slices.Equal(did, []string{"engine.reworded"}) {
		t.Errorf("AC6: a person did %v", did)
	}
}
