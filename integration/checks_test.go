package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestACheckSignsInWithItsPrivateKeyAndReadsAFactoryUntilItsKeyIsTakenOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	check := cloudtest.NewCheck(t)
	w.check = &check
	w.serveThePages()
	server, hub := w.services[0], w.services[1]
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	id := m.raise("A lamp for the hall", "Do it\nmake one made | changed")

	b := browsertest.New(t, nil)
	came := b.Follow(check.SignIn(t, b, w.server))
	if came.Status != http.StatusOK || came.URL.Path != "/f/trial/" {
		t.Fatalf("the private key leads to %s, which answers %d\n%s", came.URL, came.Status, came.Body)
	}
	story := "/f/trial/stories/" + id
	w.await("the check sees the story", func() bool {
		page := b.Open(w.server + story)
		return page.Status == http.StatusOK && strings.Contains(shown(page.Body), "A lamp for the hall")
	})
	session := b.Cookie(w.server, "satelle-session").Value
	head := func() (status int, head struct {
		Sequence uint64
		Hash     string
	}) {
		t.Helper()
		ask, err := http.NewRequest(http.MethodGet, hub.URL+"/v1/head?factory=trial", nil)
		if err != nil {
			t.Fatal(err)
		}
		ask.Header.Set("Authorization", "Bearer "+session)
		answer, err := http.DefaultClient.Do(ask)
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		if err := json.NewDecoder(answer.Body).Decode(&head); err != nil {
			t.Fatal(err)
		}
		return answer.StatusCode, head
	}
	if status, head := head(); status != http.StatusOK || head.Sequence == 0 || head.Hash == "" {
		t.Errorf("the hub answers the check %d %+v", status, head)
	}

	said := server.program.Said()
	server.kill()
	server.env = slices.DeleteFunc(server.env, func(set string) bool { return strings.HasPrefix(set, "SATELLE_SERVER_CHECK_") })
	server.start()
	if page := b.Open(w.server + story); page.Status != http.StatusSeeOther || !strings.HasPrefix(page.Header.Get("Location"), "/auth/login") {
		t.Errorf("after its key was taken out the check is answered %d\n%s", page.Status, page.Body)
	}
	if status, _ := head(); status != http.StatusUnauthorized {
		t.Errorf("after its key was taken out the hub answers the check %d", status)
	}
	if page := check.SignIn(t, browsertest.New(t, nil), w.server); page.Status != http.StatusForbidden {
		t.Errorf("after its key was taken out the check signs in: %d", page.Status)
	}
	for _, s := range w.services {
		said += s.program.Said()
	}
	_, secret, _ := strings.Cut(session, ".")
	if !strings.Contains(said, check.Fingerprint()) || strings.Contains(said, check.Secret()) || strings.Contains(said, secret) {
		t.Errorf("the services do not name the key, or name its private half or the session:\n%s", said)
	}
}
