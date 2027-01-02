package integration

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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
	stores := func(release string) {
		t.Helper()
		title := "A story for " + release
		id := m.raise(title, "Do it\nmake away made | changed")
		raised++
		ids = append(ids, id)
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
			w.goesOnAt(of, server, servers, title)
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
	m.takesAfterItsReleaseBefore(w.newer, ids)
	for _, next := range []struct{ release, program string }{{"the new hub", newer}, {"the hub before, once more", older}} {
		hub.kill()
		hub.name = next.program
		hub.start()
		stores(next.release)
	}
}

func (w *world) goesOnAt(release, server string, servers map[string]string, title string) {
	w.t.Helper()
	gets := func(at string, header ...string) (int, string) {
		w.t.Helper()
		r, err := http.NewRequestWithContext(w.t.Context(), http.MethodGet, at, nil)
		if err != nil {
			w.t.Fatal(err)
		}
		r.AddCookie(w.browser.Cookie(w.server, "satelle-session"))
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		answer, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.t.Fatal(err)
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			w.t.Fatal(err)
		}
		return answer.StatusCode, string(body)
	}
	const list, refresh, sections = "/f/trial/stories?ended=1", "Satelle-Refresh", "Satelle-Sections"
	_, page := gets(server+list, sections, "content,menu")
	ask := regexp.MustCompile(`data-ask="([^"]*)"`).FindStringSubmatch(page)
	if ask == nil {
		w.t.Fatalf("a page of %s does not say where it asks:\n%s", release, page)
	}
	asks := html.UnescapeString(ask[1])
	if menu := regexp.MustCompile(`class="views"[^>]* data-version="([^"]*)"`).FindStringSubmatch(page); menu != nil {
		asks += "?menu=" + menu[1]
	}
	for other, server := range servers {
		if code, said := gets(server + asks); code != http.StatusOK || !strings.Contains(said, `"mark":"`) {
			w.t.Errorf("a page of %s asks %s what has changed, and is answered %d %s", release, other, code, said)
		}
		for _, header := range [][]string{{refresh, "1"}, {sections, "content,menu"}, {sections, "content", refresh, "1"}} {
			if code, got := gets(server+list, header...); code != http.StatusOK || !strings.Contains(got, title) || strings.Contains(got, "data-loading") {
				w.t.Errorf("a page of %s asks %s for %q, and is answered %d:\n%s", release, other, header, code, got)
			}
		}
	}
}

func (m *machine) takesAfterItsReleaseBefore(r release, ids []string) {
	t := m.w.t
	t.Helper()
	m.w.stop(m.serving)
	says := func() (all []string) {
		t.Helper()
		asks := [][]string{{"story", "ls", "--json"}, {"log", "--json"}}
		for _, id := range ids {
			asks = append(asks, []string{"story", "show", id, "--json"})
		}
		for _, args := range asks {
			all = append(all, m.ok(args...))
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
