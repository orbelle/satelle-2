package integration

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAnOperatorAllowsAnActOnceOnTheWebAndTheStoryGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"scripts/add": "#!/bin/sh\nset -eu\nif [ -z \"${SATELLE_PERMISSION:-}\" ]; then\n\tcat \"$SATELLE_FACTORY/.satelle/scripts/wipe.toml\" > \"$SATELLE_ACTION\"\n\texit 0\nfi\n" +
			"echo \"$SATELLE_PERMISSION\" > added\ngit add added\ngit commit -q -F added\n",
		"scripts/wipe.toml": "kind = \"allow\"\ntitle = \"Wipe the store\"\nreason = \"Nobody can bring it back\"\nact = \"Delete every picture\"\ntarget = \"the store of pictures\"\ncommand = \"wipe --all\"\nrefused = \"The store stays full\"\n",
	})
	m.works()
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")
	form := regexp.MustCompile(`(?s)<form class="reply" method="post"[^>]* action="([^"]+)">.*?value="once"[^>]*>Allow once</button>`)
	var page *browsertest.Page
	var action []string
	w.await("the page asks for the permission", func() bool {
		page = w.item("/f/trial/needs?open=" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil
	})
	if said := shown(page.Body); !regexp.MustCompile(`Wipe the store .*What exactly will happen Delete every picture To what the store of pictures .*wipe --all`).MatchString(said) {
		t.Errorf("the page shows the request as:\n%s", said)
	}
	w.carriedOut(w.browser.Submit(page, action[1], url.Values{"answer": {"once"}}))
	w.await("the page shows the story at its end", func() bool { return w.pageShows(id, "last") })
	if said := git(t, m.factory, "log", "--all", "--format=%B"); !regexp.MustCompile(`allowed: Delete every picture\nto what: the store of pictures\ncommand: wipe --all\nallowed by: ann, .*\nit covers this act on ` + id + ` for this one run of step second`).MatchString(said) {
		t.Errorf("the step was not given the permission:\n%s", said)
	}
	if said := m.ok("log", id); !regexp.MustCompile(`ann .*replied \d+ once: allowed for this one run`).MatchString(said) {
		t.Errorf("satelle log does not say who allowed it:\n%s", said)
	}
	if n := m.log().times(id, "started", "second"); n != 2 {
		t.Errorf("the step that asked was started %d times", n)
	}
	if strings.Contains(w.open("/f/trial/needs"), "Wipe the store") {
		t.Error("the page Actions still lists the request")
	}
}
