package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type answered struct {
	Request, State, Step, Fault string
	Count                       int
	Resolved                    time.Time
}

func (w *world) keyed(method, path, key, body string) (status int, a answered) {
	w.t.Helper()
	r, err := http.NewRequestWithContext(w.t.Context(), method, w.server+path, strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		w.t.Fatalf("%s %s is answered %d and no JSON: %v", method, path, resp.StatusCode, err)
	}
	return resp.StatusCode, a
}

func (w *world) watched() (m *machine, key string) {
	w.t.Helper()
	u, err := user.Current()
	if err != nil {
		w.t.Fatal(err)
	}
	w.serveThePages()
	m = w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nservice = [\"ask\", \"follow\"]\n", u.Username), 1),
		"workflows/wish.toml": "name = \"wish\"\nstart = \"inbox\"\n[steps.inbox]\n[steps.closed]\nend = true\n[[route]]\nfrom = [\"inbox\"]\nto = \"closed\"\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"wish\"\n[inbox]\nworkflow = \"wish\"\n" +
			"[[inbox.status]]\nname = \"new\"\nsteps = [\"inbox\"]\nnew = true\n[[inbox.status]]\nname = \"closed\"\nsteps = [\"closed\"]\n",
	})
	m.works()
	const members = "/f/trial/members"
	w.await("ann adds a service", func() bool {
		page := w.browser.Open(w.server + members)
		if !strings.Contains(page.Body, "Add a service") {
			return false
		}
		made := w.browser.Submit(page, members, url.Values{"do": {"service"}, "name": {"monitor"}, "role": {"service"}})
		shown := regexp.MustCompile(`<code class="invitation">([\w-]+)</code>`).FindStringSubmatch(made.Body)
		if shown == nil {
			w.t.Fatalf("no key is shown: %d\n%s", made.Status, made.Body)
		}
		key = shown[1]
		return true
	})
	return m, key
}

func TestAMonitoringServicePutsItsAlertIntoTheInboxOfAFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m, key := w.watched()
	posts := func(body string) (request string) {
		t.Helper()
		status, a := w.keyed(http.MethodPost, "/v1/requests", key, body)
		if status != http.StatusOK || a.Request == "" {
			t.Fatalf("%s is answered %d %+v", body, status, a)
		}
		return a.Request
	}
	const full = `{"title":"The disk is full","text":"95 % is used","mark":"disk","link":"https://watch.example/1"}`
	id := posts(full)
	w.await("the service reads the step of its request", func() bool {
		status, a := w.keyed(http.MethodGet, "/v1/requests/"+id, key, "")
		return status == http.StatusOK && a.State == "open" && a.Step == "inbox" && a.Count == 1
	})
	if again := posts(full); again != id {
		t.Errorf("the repeated alert is in %s, and not in %s", again, id)
	}
	posts(`{"title":"The disk has room","text":"40 % is used","kind":"resolved","mark":"disk"}`)
	w.await("the inbox shows how often it alerted and that it is resolved", func() bool {
		page := shown(w.open("/f/trial/inbox?open=" + id))
		return strings.Contains(page, "The disk is full") && strings.Contains(page, "2 times, last at") && strings.Contains(page, "Resolved")
	})
	w.await("satelle story show does so too", func() bool {
		out := m.ok("story", "show", id)
		return regexp.MustCompile(`(?m)^ *alerted +2, last .*: The disk is full$`).MatchString(out) && regexp.MustCompile(`(?m)^ *resolved +\S`).MatchString(out) && regexp.MustCompile(`(?m)^ *step +inbox$`).MatchString(out)
	})
	const members = "/f/trial/members"
	sure := w.browser.Submit(w.browser.Open(w.server+members+"?open=member-monitor"), members, url.Values{"do": {"out"}, "name": {"monitor"}})
	if !strings.Contains(sure.Body, "Take monitor out of trial?") {
		t.Fatalf("nobody is asked once more: %d\n%s", sure.Status, sure.Body)
	}
	if done := w.browser.Submit(sure, members, url.Values{"do": {"out"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the service is not taken out: %d\n%s", done.Status, done.Body)
	}
	if status, a := w.keyed(http.MethodPost, "/v1/requests", key, full); status != http.StatusUnauthorized {
		t.Errorf("after it was taken out the service is answered %d %+v", status, a)
	}
	if slices.ContainsFunc(m.stories(), func(s story) bool { return s.ID != id }) {
		t.Errorf("one fault made the stories %+v", m.stories())
	}
	if strings.Contains(m.ok("log", "--json"), key) {
		t.Error("the ledger holds the key")
	}
}
