package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func TestTheOwnerRepairsTheListOfAFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	goOn := w.pauses("first")
	defer goOn()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	const right, wrong = "An ode to rain", "What a fault wrote"
	id := m.raise(right, "Do it\nmake away made | changed")
	listed := "/f/trial/stories?ended=1&q=" + id
	w.await("the list shows the story", func() bool { return strings.Contains(w.browser.Open(w.server+listed).Body, right) })
	cloudtest.Exec(t, w.db.Owner, "UPDATE cloud.live_items SET title = '"+wrong+"' WHERE id = '"+id+"'")
	if page := w.open(listed); !strings.Contains(page, wrong) {
		t.Fatalf("the list does not show the row that is wrong:\n%s", page)
	}

	at := w.browser.Click(w.browser.Open(w.server+"/settings"), "Write live rows anew")
	factory := at.Body[strings.Index(at.Body, `id="factory-`)+len(`id="factory-`):]
	factory, _, _ = strings.Cut(factory, `"`)
	if sent := w.browser.Submit(at, "/replay", map[string][]string{"factory": {factory}}); sent.Status != http.StatusSeeOther {
		t.Fatalf("the button is answered %d:\n%s", sent.Status, sent.Body)
	}
	w.await("the page says that the rows were written anew", func() bool { return strings.Contains(w.open("/replay"), "ended at ") })
	if page := w.open(listed); !strings.Contains(page, right) || strings.Contains(page, wrong) || strings.Contains(page, "This list is behind") {
		t.Errorf("after the repair the list shows:\n%s", page)
	}
}
