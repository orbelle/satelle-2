package integration

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAReaderOpensTheLivePagesOfAFactoryUntilItIsTakenOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	id := m.raise("A lamp for the hall", "Do it\nmake one made | changed")

	const members, signIn = "/f/trial/members", "/auth/key"
	key := ""
	w.await("ann adds a reader", func() bool {
		page := w.browser.Open(w.server + members)
		if !strings.Contains(page.Body, "Add a reader") {
			return false
		}
		key = keyOn(t, w.browser.Submit(page, members, url.Values{"do": {"reader"}, "name": {"looker"}}))
		return true
	})
	check := *w
	check.browser = browsertest.New(t, nil)
	came := check.browser.Follow(check.browser.Submit(check.browser.Open(w.server+signIn), signIn, url.Values{"key": {key}}))
	if came.Status != http.StatusOK || came.URL.Path != "/f/trial/" {
		t.Fatalf("the key leads to %s, which answers %d\n%s", came.URL, came.Status, came.Body)
	}
	for path, want := range map[string]string{"now": "Active", "stories?ended=1": "A lamp for the hall", "stories/" + id: "A lamp for the hall"} {
		w.await("the reader sees "+want+" at "+path, func() bool {
			page := check.browser.Open(w.server + "/f/trial/" + path)
			return page.Status == http.StatusOK && strings.Contains(shown(page.Body), want)
		})
	}
	w.await("the reader sees the machine", func() bool { return len(check.machinesShown()) == 1 })

	sure := w.browser.Submit(w.item(members+"?open=member-looker"), members, url.Values{"do": {"out"}, "name": {"looker"}})
	if !strings.Contains(sure.Body, "Take looker out of trial?") {
		t.Fatalf("nobody is asked once more: %d\n%s", sure.Status, sure.Body)
	}
	if done := w.browser.Submit(sure, members, url.Values{"do": {"out"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the reader is not taken out: %d\n%s", done.Status, done.Body)
	}
	if page := check.browser.Open(w.server + "/f/trial/now"); page.Status != http.StatusSeeOther || !strings.HasPrefix(page.Header.Get("Location"), "/auth/login") {
		t.Errorf("after the reader was taken out its browser is answered %d\n%s", page.Status, page.Body)
	}
	w.await("satelle log names both changes", func() bool {
		log := m.ok("log")
		return !slices.ContainsFunc([]string{"member.joined looker", "member.left looker"}, func(want string) bool { return !strings.Contains(log, want) })
	})
	said := m.ok("log", "--json")
	for _, s := range w.services {
		said += s.program.Said()
	}
	if strings.Contains(said, key) {
		t.Error("the ledger or the log of a service holds the key")
	}
}
