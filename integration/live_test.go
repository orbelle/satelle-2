package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	withoutLiveRows = "70b1cc6c4e21b3a23b87dff3669e84cfa141a319"
	withoutTurns    = "f0ed3c3d2f7c7d70e5474fa0cb708b5977e44143"

	buildTheHubBefore = `
git cat-file -e "$1^{commit}" || { echo "the commit $1, which has an earlier hub, is not in this clone" >&2; exit 1; }
git archive -o "$2/source.tar" "$1"
mkdir "$2/source"
tar -xf "$2/source.tar" -C "$2/source"
cd "$2/source"
go build -o "$2/satelle-hub" ./cmd/satelle-hub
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

func storesBeside(t *testing.T, commit string) {
	w := newWorld(t)
	before, err := os.MkdirTemp(shelf, "before-")
	if err != nil {
		t.Fatal(err)
	}
	build := toolchainCommand("sh", "-euc", buildTheHubBefore, "sh", commit, before)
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
