package integration

import (
	"fmt"
	"net/url"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAPersonAddsAContributorOnTheWebAndTheirMachineTakesAStep(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	owners := w.machine("owners", w.newer)
	owners.makeFactory("trial", map[string]string{"satelle.toml": strings.Replace(settings("trial", ""), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
		"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"contribute\"]\n", u.Username), 1)})
	owners.works()
	theirs := w.bosWorld().machine("theirs", w.newer)
	w.machines = append(w.machines, theirs)
	theirs.clones("trial")
	theirs.login("--device")
	theirs.ok("join", "--as", "own", "--no-service")
	theirs.serve()

	goOn := w.pauses("first")
	busy := owners.raise("The first of ann", "Do it\nmake one made | changed")
	w.await("the machine of the owner works", func() bool { return owners.worksOn(busy) == "host 1" })
	id := owners.raise("The second of ann", "Do it\nmake two made | changed")
	w.await("the second story waits for a machine that may do it", func() bool {
		return strings.Contains(owners.ok("status"), "it takes only steps of stories that bo contributes to")
	})
	if all := owners.begun(id); len(all) != 0 {
		t.Fatalf("the second story was started before bo contributes to it: %+v", all)
	}

	form := regexp.MustCompile(`<form class="filters" method="post" action="([^"]+)">(?:<input type="hidden"[^>]*>)*<label>Name <input name="at"[^>]*></label><button type="submit">Add</button>`)
	var page *browsertest.Page
	var action []string
	w.await("the page of the story offers to add a contributor", func() bool {
		page = w.item("/f/trial/stories/" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil
	})
	w.carriedOut(w.browser.Submit(page, action[1], url.Values{"at": {"bo"}}))
	w.await("the page of the story names bo", func() bool {
		return regexp.MustCompile(`Contributors (?:\S+ )*?bo `).MatchString(shown(w.open("/f/trial/stories/" + id)))
	})
	w.await("the machine of bo works on the second story", func() bool { return owners.worksOn(id) == "host 2" })
	goOn()
	w.await("both stories end", func() bool { return owners.ended(busy, id) })
	log := owners.log()
	w.endedOnce(log, busy, id)
	added := slices.IndexFunc(log, func(e entry) bool { return e.Item == id && e.Did == "story.contributor-added" })
	started := slices.IndexFunc(log, func(e entry) bool { return e.Did == "started" && e.Evidence.Worker == "host 2" })
	if added < 0 || started < added || log[started].Item != id || log[started].Step != "first" {
		t.Errorf("bo was added at entry %d, and the first start on the machine of bo is entry %d of\n%+v", added, started, log)
	}
}
