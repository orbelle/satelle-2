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
	withoutLiveRows = "70b1cc6c4e21b3a23b87dff3669e84cfa141a319"
	withoutTurns    = "f0ed3c3d2f7c7d70e5474fa0cb708b5977e44143"
	withTheOldState = "cbbee4ddf288d3aa28158c153b32226f29f59196"

	buildTheReleaseBefore = `
git cat-file -e "$1^{commit}" || { echo "the commit $1, which has an earlier hub, is not in this clone" >&2; exit 1; }
git archive -o "$2/source.tar" "$1"
mkdir "$2/source"
tar -xf "$2/source.tar" -C "$2/source"
cd "$2/source"
go build -o "$2/" ./cmd/satelle-hub ./cmd/satelle-server
`
)

func TestAnEventStoredByTheReleaseBeforeIsOnTheNextLoadOfTheList(t *testing.T) {
	t.Parallel()
	for name, commit := range map[string]string{"which writes no live rows": withoutLiveRows, "whose live rows lack what the menu needs": withoutTurns} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			storesBeside(t, commit)
		})
	}
}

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
	before := releaseBefore(t, withTheOldState)
	w.serveThePages()
	hub := w.services[1]
	newer, older := hub.name, filepath.Join(before, hub.name)
	last := w.pages(hub)
	last.name = filepath.Join(before, last.name)
	last.start()
	w.browser.SetCookie(last.URL, w.browser.Cookie(w.server, "satelle-session"))
	servers := map[string]string{"the release before": last.URL, "the new release": w.server}
	goOn := w.pauses("first")
	defer goOn()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	raised := 0
	for _, stores := range []struct{ release, program string }{{"the new hub", newer}, {"the hub before", older}, {"the new hub again", newer}} {
		hub.kill()
		hub.name = stores.program
		hub.start()
		title := "A story for " + stores.release
		id := m.raise(title, "Do it\nmake away made | changed")
		raised++
		w.await("the event is stored by "+stores.release, func() bool { return m.status().Joined.Unsent == 0 })
		for release, server := range servers {
			if raised == 1 {
				w.await("the pages of "+release+" have read the factory", func() bool {
					return !strings.Contains(w.browser.Open(server+"/f/trial/workflows").Body, "being read")
				})
			}
			for _, path := range []string{"", "needs", "inbox", "process", "machines", "agents", "epics", "performance", "workflows", "tasks", "status", "members", "stories?ended=1&q=" + id, "stories/" + id} {
				page := w.browser.Open(server + "/f/trial/" + path)
				text := shown(page.Body)
				if page.Status != http.StatusOK || !strings.Contains(text, fmt.Sprintf("Stories %d ", raised)) || strings.Contains(text, "is behind") || strings.Contains(text, "being read") {
					t.Errorf("after %s stored an event, /%s of %s answers %d and does not count %d stories:\n%s", stores.release, path, release, page.Status, raised, text)
				}
				if strings.Contains(path, id) && !strings.Contains(text, title) {
					t.Errorf("after %s stored an event, /%s of %s does not show %q:\n%s", stores.release, path, release, title, text)
				}
			}
		}
	}
}

func storesBeside(t *testing.T, commit string) {
	w := newWorld(t)
	before := releaseBefore(t, commit)
	w.serveThePages()
	hub := w.services[1]
	newer, older := hub.name, filepath.Join(before, hub.name)
	runs := func(program string) {
		t.Helper()
		hub.kill()
		hub.name = program
		hub.start()
	}
	runs(older)
	goOn := w.pauses("first")
	defer goOn()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	const listed = "/f/trial/stories"
	raised := 0
	list := func(when, id, title string) {
		t.Helper()
		if page := w.open(listed + "?ended=1&q=" + id); !strings.Contains(page, title) || strings.Contains(page, "This list is behind") {
			t.Errorf("the next load of the list does not show the story that was raised %s:\n%s", when, page)
		}
	}
	active := func(when, _, _ string) {
		t.Helper()
		if page := shown(w.open("/f/trial/")); !strings.Contains(page, fmt.Sprintf("Stories %d ", raised)) || strings.Contains(page, "is behind") || strings.Contains(page, "being read") {
			t.Errorf("the menu of the next load of Active does not count the %d stories, of which the last was raised %s:\n%s", raised, when, page)
		}
	}
	raises := func(when, title string) {
		t.Helper()
		for _, loads := range [][]func(when, id, title string){{active, list}, {list, active}} {
			raised++
			id := m.raise(title, "Do it\nmake away made | changed")
			w.await("the event is stored "+when, func() bool { return m.status().Joined.Unsent == 0 })
			for _, load := range loads {
				load(when, id, title)
			}
		}
	}
	w.await("the list has live rows", func() bool {
		page := w.browser.Open(w.server + listed).Body
		return strings.Contains(page, "<h1>Stories</h1>") && !strings.Contains(page, "late=1")
	})
	raises("while only the release before stores events", "A story for the old hub")
	raises("while only the release before stores events, once more", "Another for the old hub")
	runs(newer)
	raises("after the release that writes them came", "A story for the new hub")
	runs(older)
	raises("after the release before came back", "One more for the old hub")
}
