package integration

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAPersonSignsInJoinsRaisesAStoryAndSeesItReleasedOnTheWeb(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\n[steps.draft]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"neat\", \"liked\"]\npass = \"bag\"\n" +
			"[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n[steps.sent]\nend = true\n[queues.post]\nworkflow = \"round\"\nstart = \"person\"\nmin = 1\n",
		"workflows/round.toml": "name = \"round\"\nstart = \"walk\"\n[steps.walk]\ncommand = \"look\"\npass = \"home\"\n[steps.home]\nend = true\ncarried = \"pass\"\n",
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]", 1),
	})
	m.works()
	w.await("this machine is prime, although nobody asked for it", func() bool { return m.status().prime() })

	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder", `category = "letter"`)
	presses := func(view, button string, values url.Values) {
		t.Helper()
		form := regexp.MustCompile(`(?s)<form class="filters" method="post" action="([^"]+)">(?:[^<]|<[^/]|</[^f])*?>` + button + `</button>`)
		var page *browsertest.Page
		var action []string
		w.await("the page offers "+button, func() bool {
			page = w.browser.Open(w.server + "/f/trial/" + view)
			action = form.FindStringSubmatch(page.Body)
			return action != nil
		})
		w.carriedOut(w.browser.Submit(page, action[1], values))
	}
	presses("needs?open="+id, "Hold", url.Values{"reason": {"the stamps are gone"}})
	if page := w.open("/f/trial/stories/" + id); !strings.Contains(page, "on hold until it is taken off: the stamps are gone") {
		t.Errorf("the page does not say what ends the hold:\n%s", page)
	}
	presses("hold?open="+id, "Take off hold", nil)
	presses("needs?open="+id, "Yes", url.Values{"answer": {"yes"}, "reason": {"I like it"}})
	presses("queues/post", "Start post", nil)
	w.await("the page shows the letter as sent", func() bool { return w.pageShows(id, "sent") })

	w.await("satelle story ls shows the letter and its release as ended", func() bool { return m.ended(id) })
	all := m.stories()
	at := slices.IndexFunc(all, func(s story) bool { return s.Workflow == "round" })
	if at < 0 || !all[at].Ended {
		t.Fatalf("satelle story ls shows no release that ended: %+v", all)
	}
	if !w.pageShows(all[at].ID, "home") {
		t.Error("the page does not show the release as ended")
	}
	log := m.log()
	for did, reason := range map[string]string{"paused": "the stamps are gone", "unpaused": ""} {
		if !slices.ContainsFunc(log, func(e entry) bool {
			return e.Actor == "ann" && e.Item == id && e.Did == did && e.Evidence.Reason == reason
		}) {
			t.Errorf("satelle log does not say that ann %s the letter with the reason %q: %+v", did, reason, log)
		}
	}
	if !slices.ContainsFunc(log, func(e entry) bool {
		return e.Actor == "ann" && e.Item == id && e.Did == "finished" && e.Evidence.Gate == "liked"
	}) || !slices.ContainsFunc(log, func(e entry) bool { return e.Actor == "ann" && e.Item == all[at].ID && e.Did == "created" }) {
		t.Errorf("satelle log does not say what ann answered and started: %+v", log)
	}
}
