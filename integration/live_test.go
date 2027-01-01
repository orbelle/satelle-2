package integration

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	lastWithTheOldTables = "22b5ff0010a0cb402dbb2762c530842eaf129951"

	buildTheReleaseBefore = `
git cat-file -e "$1^{commit}" || { echo "the commit $1, which has an earlier hub, is not in this clone" >&2; exit 1; }
git archive -o "$2/source.tar" "$1"
mkdir "$2/source"
tar -xf "$2/source.tar" -C "$2/source"
cd "$2/source"
go build -o "$2/" ./cmd/satelle-hub ./cmd/satelle-server
`
)

func releaseBefore(t *testing.T, commit string) string {
	t.Helper()
	before, err := os.MkdirTemp(shelf, "before-")
	if err != nil {
		t.Fatal(err)
	}
	build := toolchainCommand("sh", "-euc", buildTheReleaseBefore, "sh", commit, before)
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return filepath.Base(before)
}

func TestBothReleasesShowEveryPageWithWhatEitherStoresWhileTheyRunTogether(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.from = releaseBefore(t, lastWithTheOldTables)
	w.serveThePages()
	hub := w.services[1]
	older, newer := hub.name, filepath.Base(hub.name)
	servers := map[string]string{"the release before": w.server}
	goOn := w.pauses("first")
	defer goOn()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	raised := 0
	stores := func(release string) {
		t.Helper()
		title := "A story for " + release
		id := m.raise(title, "Do it\nmake away made | changed")
		raised++
		w.await("the event is stored by "+release, func() bool { return m.status().Joined.Unsent == 0 })
		for of, server := range servers {
			for _, path := range []string{"", "needs", "inbox", "machines", "agents", "performance", "workflows", "tasks", "status", "members", "stories?ended=1&q=" + id, "stories/" + id} {
				page := w.browser.Open(server + "/f/trial/" + path)
				text := shown(page.Body)
				if page.Status != http.StatusOK || !strings.Contains(text, fmt.Sprintf("Stories %d ", raised)) || strings.Contains(text, "is behind") || strings.Contains(text, "being read") {
					t.Errorf("after %s stored an event, /%s of %s answers %d and does not count %d stories:\n%s", release, path, of, page.Status, raised, text)
				}
				if strings.Contains(path, id) && !strings.Contains(text, title) {
					t.Errorf("after %s stored an event, /%s of %s does not show %q:\n%s", release, path, of, title, text)
				}
			}
		}
	}
	w.await("the pages have read the factory", func() bool {
		page := w.browser.Open(w.server + "/f/trial/workflows")
		return page.Status == http.StatusOK && !strings.Contains(page.Body, "being read")
	})
	stores("the hub before, alone")
	w.from = ""
	beside := w.pages(hub)
	beside.start()
	w.browser.SetCookie(beside.URL, w.browser.Cookie(w.server, "satelle-session"))
	servers["the new release"] = beside.URL
	stores("the hub before, beside the new server")
	for _, next := range []struct{ release, program string }{{"the new hub", newer}, {"the hub before, once more", older}} {
		hub.kill()
		hub.name = next.program
		hub.start()
		stores(next.release)
	}
}
