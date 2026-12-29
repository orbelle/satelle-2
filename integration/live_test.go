package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	withoutLiveRows = "70b1cc6c4e21b3a23b87dff3669e84cfa141a319"

	buildTheHubBefore = `
git cat-file -e "$1^{commit}" || { echo "the commit $1, which has the hub that writes no live rows, is not in this clone" >&2; exit 1; }
git archive -o "$2/source.tar" "$1"
mkdir "$2/source"
tar -xf "$2/source.tar" -C "$2/source"
cd "$2/source"
go build -o "$2/satelle-hub" ./cmd/satelle-hub
`
)

func TestAnEventStoredByTheReleaseBeforeIsOnTheNextLoadOfTheList(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	before, err := os.MkdirTemp(shelf, "before-")
	if err != nil {
		t.Fatal(err)
	}
	build := toolchainCommand("sh", "-euc", buildTheHubBefore, "sh", withoutLiveRows, before)
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	w.serveThePages()
	hub := w.services[1]
	newer, older := hub.name, filepath.Join(filepath.Base(before), hub.name)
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
	raises := func(when, title string) {
		t.Helper()
		id := m.raise(title, "Do it\nmake away made | changed")
		w.await("the event is stored "+when, func() bool { return m.status().Joined.Unsent == 0 })
		if page := w.open(listed + "?ended=1&q=" + id); !strings.Contains(page, title) || strings.Contains(page, "This list is behind") {
			t.Errorf("the next load of the list does not show the story that was raised %s:\n%s", when, page)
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
