package integration

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestTheServerIsAwayAndComesBackAndNoWorkIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	prime, other := w.shared(w.newer, "items = 1")
	goOn := w.pauses("first")
	ids := prime.raises(2)
	w.await("an agent works on each machine, and the server knows of it", func() bool {
		s := prime.status()
		return s.workers() == 2 && s.Joined.Unsent == 0
	})

	for _, s := range slices.Backward(w.services) {
		s.kill()
	}
	w.await("the time of the prime has ended", func() bool { return strings.Contains(prime.ok("status"), "its time as orchestrator ended at ") })
	ids = append(ids, prime.raise("while the server is away", "Do it\nmake away made | changed"))
	goOn()
	for _, s := range w.services {
		s.start()
	}
	end := func(when string) {
		t.Helper()
		w.await("every story ends "+when, func() bool { return prime.ended(ids...) })
		w.await("every event is sent "+when, func() bool { return prime.status().Joined.Unsent == 0 && other.status().Joined.Unsent == 0 })
	}
	end("once both services are back")

	pages, hub := w.services[0], w.services[1]
	pages.kill()
	without := []string{prime.raise("without the pages", "Do it\nmake one-more made | changed"), prime.raise("still without the pages", "Do it\nmake another made | changed")}
	ids = append(ids, without...)
	end("while only the pages are away")
	pages.start()
	const listed = "/f/trial/stories?ended=1"
	lists := func(page string) bool {
		return !slices.ContainsFunc(without, func(id string) bool { return !strings.Contains(page, id) })
	}
	w.await("the pages show what ended while they were away", func() bool { return lists(w.open(listed)) })

	healthy := w.open("/healthz")
	hub.kill()
	for _, path := range []string{"/f/trial/", "/f/trial/machines", listed, "/healthz"} {
		got := w.browser.Open(w.server + path)
		if got.Status != http.StatusOK || path == listed && !lists(got.Body) || path == "/healthz" && got.Body != healthy {
			t.Errorf("while the hub is away %s is answered %d:\n%s", path, got.Status, got.Body)
		}
	}
	hub.start()
	ids = append(ids, prime.raise("after the hub", "Do it\nmake last made | changed"))
	end("once the hub is back")
	w.endedOnce(prime.log(), ids...)
}
