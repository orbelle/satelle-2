package pages_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) long(n int) {
	w.t.Helper()
	w.create("sto_1", engine.Created{Title: "Ode"})
	for i := len(w.source.events["fac_1"]); i < n; i++ {
		w.must(w.book.Describe("sto_1", "verse", []string{strings.Repeat("x", 900), fmt.Sprint(i)}, patron))
	}
}

var storyLink = regexp.MustCompile(`href="/f/fac_1/stories/([^"]+)"`)

func linked(body string) []string {
	var ids []string
	for _, m := range storyLink.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func TestEveryLongListOfStoriesIsCutAndLinksToTheRestAC4(t *testing.T) {
	t.Parallel()
	const all = 130
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	monday := set.Queues["monday"]
	monday.Max = 0
	set.Queues["monday"] = monday
	_, err = w.book.Apply(set, patron)
	w.must(err)
	for i := range all {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{Tags: []string{"like:" + id}})
		switch {
		case i < 30:
			w.finish(w.toPatron(id), engine.Passed, "", patron)
			w.start(id)
		case i < 60:
			w.toPatron(id)
		case i < 90:
			w.toInking(id)
		}
	}
	b, start := w.browse("/f/fac_1/")
	for path, want := range map[string]int{"/f/fac_1/": 100, "/f/fac_1/needs": 60, "/f/fac_1/stories": all} {
		seen, visited := map[string]bool{}, map[string]bool{}
		for todo := []string{start.URL.Scheme + "://" + start.URL.Host + path}; len(todo) != 0; todo = todo[1:] {
			if visited[todo[0]] {
				continue
			}
			visited[todo[0]] = true
			page := b.Open(todo[0])
			ids := linked(page.Body)
			if len(ids) > 100 {
				t.Errorf("AC4: %s holds %d stories", page.URL, len(ids))
			}
			for _, id := range ids {
				seen[id] = true
			}
			for _, m := range regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindAllStringSubmatch(page.Body, -1) {
				next, err := page.URL.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
				w.must(err)
				todo = append(todo, next.String())
			}
		}
		if len(seen) != want {
			t.Errorf("AC4: %s and the pages after it lead to %d stories, and not %d", path, len(seen), want)
		}
	}
	body := w.page("/f/fac_1/stories?tag=like:sto_129")
	if n := strings.Count(body, `<option value="like:`); n != 101 || !strings.Contains(body, `<option value="like:sto_129" selected>`) {
		t.Errorf("AC4: the filter offers %d tags", n)
	}
}

func TestALongReasonIsWholeOnlyInTheOpenedEventAC4(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{})
	w.toInking("sto_1")
	w.work("sto_1")
	w.finish(w.start("sto_1"), engine.Failed, strings.Repeat("é", 299)+"abc", machine)
	last := len(w.source.events["fac_1"])
	_, held, _ := strings.Cut(w.page("/f/fac_1/stories/sto_1"), `id="ledger"`)
	if !strings.Contains(held, "éa…</td>") || strings.Contains(held, "éab") {
		t.Errorf("AC4: the ledger does not cut a long reason:\n%s", held)
	}
	if _, held, _ = strings.Cut(w.page(fmt.Sprintf("/f/fac_1/stories/sto_1?event=%d", last)), `id="ledger"`); !strings.Contains(held, "éabc</td>") {
		t.Errorf("AC4: the opened event does not show its reason:\n%s", held)
	}
}

func TestARequestThatEndsEarlyLeavesWhatItReadAC3(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.long(3000)
	ctx, stop := context.WithCancel(t.Context())
	w.source.stopAt, w.source.stop = 1700, stop
	w.handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/f/fac_1/", nil))
	if w.source.read != 1700 {
		t.Fatalf("AC3: the request that ended read %d events", w.source.read)
	}
	w.shows("/f/fac_1/stories/sto_1", "Ledger 2999")
	if w.source.read > 3001 {
		t.Errorf("AC3: two requests read %d events of a ledger of 3000", w.source.read)
	}
}

func (w *world) factories(n int) (paths []string) {
	w.source.factories = nil
	for i := range n {
		id := fmt.Sprintf("many_%d", i)
		w.source.factories = append(w.source.factories, pages.Factory{ID: id, Name: id})
		w.source.events[id] = w.source.events["fac_1"]
		paths = append(paths, "/f/"+id+"/")
	}
	return paths
}

func (w *world) reads(path string) int {
	w.t.Helper()
	w.source.read = 0
	w.page(path)
	return w.source.read
}

func heap() int64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestWhatIsKeptHasALimitAndTheOneUsedLongestAgoGoesFirstAC6(t *testing.T) {
	const all, most = 4000, 32 << 20
	w := newWorld(t)
	w.long(all)
	paths := w.factories(10)
	w.handler = pages.New(w.source, site, most)
	before := heap()
	for _, path := range paths {
		if n := w.reads(path); n != all {
			t.Fatalf("AC6: the first page of %s read %d events", path, n)
		}
	}
	if held := heap() - before; held > most || held < most/3 {
		t.Errorf("AC6: with a limit of %d bytes, %d are held", most, held)
	}
	for _, c := range []struct{ factory, read int }{{8, 0}, {0, all}, {8, 0}, {1, all}, {8, 0}, {9, all}} {
		if n := w.reads(paths[c.factory]); n != c.read {
			t.Errorf("AC6: the page of factory %d read %d events, and not %d", c.factory, n, c.read)
		}
	}
}

func TestAFactoryLargerThanTheLimitIsShownAndNotKeptAC6(t *testing.T) {
	w := newWorld(t)
	w.long(1000)
	w.handler = pages.New(w.source, site, 1<<20)
	for range 2 {
		if n := w.reads("/f/fac_1/"); n != 1000 {
			t.Errorf("AC6: a page of a factory that is too large read %d events", n)
		}
	}
}
