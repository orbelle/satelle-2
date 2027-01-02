package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
git init -q -b main
git add -A
git commit -q -m before
go run ./cmd/dist -release -only "$3" -out "$2/release"
mv "$2/release/satelle-"* "$2/satelle"
`
)

func releaseBefore(t *testing.T, commit string) string {
	t.Helper()
	before, err := os.MkdirTemp(shelf, "before-")
	if err != nil {
		t.Fatal(err)
	}
	build := toolchainCommand("sh", "-euc", buildTheReleaseBefore, "sh", commit, before, runtime.GOOS+"/"+runtime.GOARCH)
	build.Dir, build.Env = "..", toolchainEnv(fixtureNamed()...)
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
	m := w.machine("laptop", release{program: filepath.Join(shelf, w.from, "satelle")})
	m.makeFactory("trial", nil)
	m.works()
	raised := 0
	var ids []string
	shows := func(when, id, title string) {
		t.Helper()
		for of, server := range servers {
			for _, path := range []string{"", "needs", "inbox", "machines", "agents", "performance", "workflows", "tasks", "status", "members", "stories?ended=1&q=" + id, "stories/" + id} {
				page := w.browser.Open(server + "/f/trial/" + path)
				text := shown(page.Body)
				if page.Status != http.StatusOK || !strings.Contains(text, fmt.Sprintf("Stories %d ", raised)) || strings.Contains(text, "is behind") || strings.Contains(text, "being read") {
					t.Errorf("%s, /%s of %s answers %d and does not count %d stories:\n%s", when, path, of, page.Status, raised, text)
				}
				if strings.Contains(path, id) && !strings.Contains(text, title) {
					t.Errorf("%s, /%s of %s does not show %q:\n%s", when, path, of, title, text)
				}
			}
		}
	}
	last := ""
	stores := func(release string) {
		t.Helper()
		if last != "" {
			shows("before "+release+" stores an event", ids[len(ids)-1], last)
		}
		last = "A story for " + release
		ids = append(ids, m.raise(last, "Do it\nmake away made | changed"))
		raised++
		w.await("the event is stored by "+release, func() bool { return m.status().Joined.Unsent == 0 })
		shows("after "+release+" stored an event", ids[len(ids)-1], last)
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
	m.takesAfterItsReleaseBefore(w.newer, ids)
	for _, next := range []struct{ release, program string }{{"the new hub", newer}, {"the hub before, once more", older}} {
		hub.kill()
		hub.name = next.program
		hub.start()
		stores(next.release)
	}
}

func (m *machine) takesAfterItsReleaseBefore(r release, ids []string) {
	t := m.w.t
	t.Helper()
	m.w.stop(m.serving)
	says := func() (all []string) {
		t.Helper()
		all = []string{m.ok("story", "ls", "--json"), m.ok("log", "--json")}
		for _, id := range ids {
			all = append(all, withoutWhatMovesIt(t, m.ok("story", "show", id, "--json")))
		}
		return all
	}
	says()
	remade := filepath.Join(m.factory, ".satelle", "runtime", "remade")
	if err := os.RemoveAll(remade); err != nil {
		t.Fatal(err)
	}
	before, had := says(), m.ok("version", "--state")
	if again, _ := os.ReadDir(remade); len(again) != 0 {
		t.Fatalf("the release before does not go on from the state.db that it wrote: %v", again)
	}
	program := filepath.Join(m.bin, "satelle")
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(r.program, program); err != nil {
		t.Fatal(err)
	}
	if after := says(); !slices.Equal(after, before) {
		t.Errorf("from the state.db of the release before the new one says\n%s\nand the release before said\n%s", after, before)
	}
	again, _ := filepath.Glob(filepath.Join(remade, "*.line"))
	want := fmt.Sprintf("it has %q, and this program has %q", had, m.ok("version", "--state"))
	if len(again) != 1 || !strings.Contains(readIf(t, again[0]), want) {
		t.Errorf("the new release made the state again %d times, and not once because %s", len(again), want)
	}
	m.serve()
}

func withoutWhatMovesIt(t *testing.T, story string) string {
	t.Helper()
	var said map[string]any
	if err := json.Unmarshal([]byte(story), &said); err != nil {
		t.Fatal(err)
	}
	delete(said, "Next")
	rest, err := json.MarshalIndent(said, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(rest)
}
