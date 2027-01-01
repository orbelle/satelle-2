package integration

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAnOperatorTestsTheServicesWithOneCommandAndReadsWhatEachPageTook(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	check := cloudtest.NewCheck(t)
	w.check = &check
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	id := m.raise("A lamp for the hall", "Do it\nmake one made | changed")
	w.await("the story ends", func() bool { return m.ended(id) })
	w.stop(m.serving)

	b := browsertest.New(t, nil)
	check.SignIn(t, b, w.server)
	for _, path := range []string{"", "stories?ended=1", "machines", "stories/" + id} {
		w.await("the page "+path+" shows all that the machine sent", func() bool {
			page := b.Open(w.server + "/f/trial/" + path)
			return page.Status == http.StatusOK && !strings.Contains(page.Body, "is behind") && !strings.Contains(page.Body, "being read") &&
				(!strings.HasPrefix(path, "stories") || strings.Contains(shown(page.Body), "A lamp for the hall"))
		})
	}

	smoke := toolchainCommand(shelf+"/smoke", "-server", w.server, "-hub", w.services[1].URL, "-factory", "trial", "-limit", "0")
	smoke.Env = append(smoke.Env, "SATELLE_TEST_CHECK_KEY="+check.PEM(t))
	ran := w.run(smoke)
	w.endsWell(ran)
	said := ran.Said()
	for _, want := range []string{`satelle-server answers well`, `satelle-hub answers well`, `how the services do is told by satelle-server`, `satelle-hub for satelle-server answers`,
		`every copy of satelle-server that is heard has a database that answers`, `every copy of satelle-hub that is heard has a database that answers`, `the live rows of trial hold every event`, `the head of trial at satelle-hub is there`,
		`Active \S+s`, `Stories \S+s`, `Machines \S+s`, `the page of a story \S+s`} {
		if !regexp.MustCompile(`(?m)^` + want + `$`).MatchString(said) {
			t.Errorf("the command does not say %q:\n%s", want, said)
		}
	}
}
