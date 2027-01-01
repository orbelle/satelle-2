package integration

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAServerGetsAnotherAddressAndItsMachinesAndLinksGoOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	pages := w.services[0]
	to, err := url.Parse(pages.URL)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(to))
	t.Cleanup(front.Close)
	w.trusts = filepath.Join(w.stage, "front.pem")
	writeFile(t, w.trusts, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw})))
	startsWith := func(settings ...string) {
		t.Helper()
		pages.kill()
		pages.env = append(pages.env, settings...)
		pages.start()
	}
	startsWith("SATELLE_SERVER_BASE_URL=" + front.URL)
	w.server, w.browser = front.URL, browsertest.New(t, front.Client().Transport)
	cloudtest.SignIn(w.browser, w.issuer, w.server, cloudtest.Ann, "/")

	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{"satelle.toml": settings("trial", "items = 1\nwork_grace = \"0s\""),
		"workflows/roles.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\n"})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	leads, works := person.keyOf("trial", "leads"), person.keyOf("trial", "works", "--work")
	prime := w.container("prime", leads, "SATELLE_CAN_RUN=orchestrator")
	w.await("the container that leads is prime", func() bool { return prime.status().prime() })

	startsWith("SATELLE_SERVER_BASE_URL="+pages.URL, "SATELLE_SERVER_FORMER_URLS="+front.URL)
	healthy, there := w.browser.Open(pages.URL+"/healthz"), w.browser.Open(front.URL+"/healthz")
	if there.Status != http.StatusOK || there.Body != healthy.Body {
		t.Errorf("/healthz at the former address is answered %d %s, and at the main one %s", there.Status, there.Body, healthy.Body)
	}
	if keys := person.ok("key", "ls"); !strings.Contains(keys, "works") {
		t.Errorf("the machine that was signed in lists the keys\n%s", keys)
	}
	w.issuer.SignIn(oidctest.Identity{Subject: cloudtest.Ann.Subject, Email: cloudtest.Ann.Email, EmailVerified: true})
	leadsTo := func(path string) {
		t.Helper()
		if page := w.browser.Follow(w.browser.Open(front.URL + path)); page.Status != http.StatusOK || page.URL.String() != pages.URL+path {
			t.Errorf("the link to %s ends at %s with %d:\n%s", path, page.URL, page.Status, page.Body)
		}
	}
	leadsTo("/f/trial/")
	w.server = pages.URL

	next := w.container("next", works, "SATELLE_CAN_RUN=worker", "SATELLE_SERVER="+front.URL)
	id := w.client().raises(map[string]any{"key": "one", "title": "one", "text": "Do it\nmake one made | changed", "repository": "trial"})
	w.await("the story ends", func() bool { return prime.ended(id) })
	if did := prime.doers(id); len(did) == 0 || slices.ContainsFunc(did, func(d string) bool { return !strings.HasSuffix(d, " on "+next.worker()) }) {
		t.Errorf("of the story these were started: %q, and not all on %s", did, next.worker())
	}
	leadsTo("/f/trial/stories/" + id)
}
