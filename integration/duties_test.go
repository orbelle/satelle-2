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

func (m *machine) worksOn(id string) (worker string) {
	m.w.t.Helper()
	for _, r := range m.status().Runs {
		if r.Item == id {
			worker = r.Worker
		}
	}
	return worker
}

type begun struct {
	Did, Item, Step string
	Evidence        struct{ Gate, Worker string }
}

func (m *machine) begun(id string) (all []begun) {
	m.w.t.Helper()
	m.reads(&all, "log")
	return slices.DeleteFunc(all, func(b begun) bool { return b.Item != id || b.Did != "started" })
}

const members = "/f/trial/members"

func (w *world) bosWorld() *world {
	w.t.Helper()
	var link string
	w.await("the owner invites bo", func() bool {
		page := w.browser.Open(w.server + members)
		if !strings.Contains(page.Body, "Invite a person") {
			return false
		}
		made := w.browser.Submit(page, members, url.Values{"do": {"invite"}, "address": {"bo@example.com"}, "name": {"bo"}, "role": {"developer"}})
		link = regexp.MustCompile(`http://[^<\s]+/invitation/[^<\s]+`).FindString(made.Body)
		return link != ""
	})
	bos := *w
	bos.browser = browsertest.New(w.t, nil)
	invited := cloudtest.SignIn(bos.browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-bo", Email: "bo@example.com"}, strings.TrimPrefix(link, w.server))
	if page := bos.browser.Follow(bos.browser.Submit(invited, link, nil)); page.Status != http.StatusOK || page.URL.Path != "/f/trial/" {
		w.t.Fatalf("bo does not join: %d at %s\n%s", page.Status, page.URL, page.Body)
	}
	return &bos
}

func TestADeveloperWorksOnTheirOwnStoryAndAnotherMachineJudgesIt(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	owners := w.machine("owners", w.newer)
	owners.makeFactory("trial", map[string]string{"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
		"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"contribute\"]\nguest = [\"see\"]\n", u.Username), 1)})
	owners.works()

	bos := w.bosWorld()
	theirs := bos.machine("theirs", w.newer)
	w.machines = append(w.machines, theirs)
	theirs.clones("trial")
	theirs.login("--device")
	if out, err := theirs.satelle("join", "--as", "lead", "--no-service"); err == nil || !strings.Contains(out, "lead needs the right manage, which bo has not got in this factory. This machine may do own, watch") {
		t.Fatalf("bo joins as lead: %v\n%s", err, out)
	}
	if out := theirs.ok("join", "--as", "own", "--no-service"); !strings.Contains(out, "this machine does own: it takes only steps of stories that you contribute to") {
		t.Errorf("join says\n%s", out)
	}
	theirs.serve()
	w.await("the machines are listed with whose they are and what they do", func() bool {
		said, page := owners.ok("status"), shown(w.open("/f/trial/machines"))
		return strings.Contains(said, "of ann, does lead") && strings.Contains(said, "of bo, does own") && strings.Contains(page, "does :own") && strings.Contains(page, "orchestrator :active")
	})
	view := w.item("/f/trial/machines?open=" + theirs.shownAs())
	if said := shown(view.Body); !strings.Contains(said, "Signed in by bo (") || !strings.Contains(said, "Does own Orchestrator it cannot become the orchestrator") {
		t.Errorf("the opened machine of bo does not say who signed it in, what it does and that it cannot become the orchestrator:\n%s", said)
	}
	if said := w.opened("machines", owners.shownAs()); !strings.Contains(said, "Does lead Orchestrator it is the orchestrator now") {
		t.Errorf("the opened machine of the owner does not say what it does and that it is the orchestrator:\n%s", said)
	}

	goOn := w.pauses("first")
	client := bos.client()
	asks := func(key string) string {
		return client.raises(map[string]any{"key": key, "title": "Bo asks for " + key, "text": "Do it\nmake " + key + " made | changed", "repository": "trial"})
	}
	busy := owners.raise("The first of ann", "Do it\nmake one made | changed")
	w.await("the machine of the owner works", func() bool { return owners.worksOn(busy) == "host 1" })
	later := owners.raise("The second of ann", "Do it\nmake two made | changed")
	own := asks("three")
	w.await("the machine of bo works on the story of bo", func() bool { return owners.worksOn(own) == "host 2" })
	w.await("the other story of ann waits for a machine that may do it", func() bool {
		return strings.Contains(owners.ok("status"), "it takes only steps of stories that bo contributes to")
	})
	release := w.pauses(busy)
	goOn()
	w.await("the gate of the story of bo waits for another machine", func() bool {
		return strings.Contains(owners.ok("status"), "bo contributes to this story and may not judge it")
	})
	release()
	w.await("the three stories end", func() bool { return owners.ended(busy, later, own) })
	w.endedOnce(owners.log(), busy, later, own)
	for _, b := range append(owners.begun(busy), owners.begun(later)...) {
		if b.Evidence.Worker != "host 1" {
			t.Errorf("%s of a story of ann was given to %s", b.Step, b.Evidence.Worker)
		}
	}
	for i, b := range owners.begun(own) {
		if i == 0 && (b.Step != "first" || b.Evidence.Worker != "host 2") || b.Evidence.Gate != "" && b.Evidence.Worker != "host 1" {
			t.Errorf("start %d of the story of bo is %+v", i+1, b)
		}
	}

	goOn = w.pauses("first")
	busy = owners.raise("The third of ann", "Do it\nmake four made | changed")
	w.await("the machine of the owner works again", func() bool { return owners.worksOn(busy) == "host 1" })
	own = asks("five")
	w.await("the machine of bo works on the next story of bo", func() bool { return owners.worksOn(own) == "host 2" })
	given := w.browser.Submit(w.item(members+"?open=member-bo"), members, url.Values{"do": {"role"}, "name": {"bo"}, "role": {"guest"}})
	if given.Status != http.StatusSeeOther {
		t.Fatalf("the role of bo is not changed: %d\n%s", given.Status, given.Body)
	}
	w.await("the machine of bo has lost the step, and says what it does now", func() bool {
		return owners.worksOn(own) != "host 2" && strings.Contains(theirs.ok("status"), "does watch (own was chosen, and bo has no right contribute)")
	})
	goOn()
	w.await("the story goes on elsewhere to its end", func() bool { return owners.ended(busy, own) })
	log := owners.log()
	w.endedOnce(log, busy, own)
	if n := log.times(own, "started", "first"); n != 2 {
		t.Errorf("the step that the machine of bo lost was started %d times", n)
	}
	for i, b := range owners.begun(own) {
		if (i == 0) != (b.Evidence.Worker == "host 2") {
			t.Errorf("start %d after the role of bo was made smaller is %+v", i+1, b)
		}
	}
}
