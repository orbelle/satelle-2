package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

type answered struct {
	Request, State, Step, Fault string
	Count                       int
	Resolved                    time.Time
	Messages                    []struct {
		Text string
		At   time.Time
	}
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

func keyOn(t *testing.T, page *browsertest.Page) string {
	t.Helper()
	key := regexp.MustCompile(`<code class="invitation">([\w-]+)</code>`).FindStringSubmatch(page.Body)
	if key == nil {
		t.Fatalf("no key is shown: %d\n%s", page.Status, page.Body)
	}
	return key[1]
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
		key = keyOn(w.t, made)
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
		page := shown(w.item("/f/trial/inbox?open=" + id).Body)
		return strings.Contains(page, "The disk is full") && strings.Contains(page, "2 times, last at") && strings.Contains(page, "Resolved")
	})
	w.await("satelle story show does so too", func() bool {
		out := m.ok("story", "show", id)
		return regexp.MustCompile(`(?m)^ *alerted +2, last .*: The disk is full$`).MatchString(out) && regexp.MustCompile(`(?m)^ *resolved +\S`).MatchString(out) && regexp.MustCompile(`(?m)^ *step +inbox$`).MatchString(out)
	})
	question := posts(`{"title":"Which disk?","text":"May it be cleared?","kind":"question","mark":"disk"}`)
	w.await("satelle story show says that it is a question", func() bool {
		out, err := m.satelle("story", "show", question)
		return err == nil && regexp.MustCompile(`(?m)^ *question +with the mark disk$`).MatchString(out)
	})
	var kept struct{ Alerts struct{ Question bool } }
	if m.reads(&kept, "story", "show", question); !kept.Alerts.Question {
		t.Error("satelle story show --json does not say that it is a question")
	}
	m.ok("message", "write", question, "The one in the hall")
	w.await("the service reads the answer to its question", func() bool {
		_, a := w.keyed(http.MethodGet, "/v1/requests/"+question, key, "")
		return len(a.Messages) == 1 && a.Messages[0].Text == "The one in the hall" && !a.Messages[0].At.IsZero()
	})
	const members = "/f/trial/members"
	row := func() *browsertest.Page {
		t.Helper()
		return w.item(members + "?open=member-monitor")
	}
	page := row()
	if says := shown(page.Body); !strings.Contains(says, "Kind kind :service") || !strings.Contains(says, "Last posted 2") {
		t.Errorf("Members does not show the service and when it last posted:\n%s", says)
	}
	asked := w.browser.Submit(page, members, url.Values{"do": {"rekey"}, "name": {"monitor"}})
	if !strings.Contains(asked.Body, "Replace the key of monitor in trial?") {
		t.Fatalf("nobody is asked before the key is replaced: %d\n%s", asked.Status, asked.Body)
	}
	first := key
	key = keyOn(t, w.browser.Submit(asked, members, url.Values{"do": {"rekey"}}))
	if status, a := w.keyed(http.MethodPost, "/v1/requests", first, full); status != http.StatusUnauthorized {
		t.Errorf("after it was replaced the old key is answered %d %+v", status, a)
	}
	if again := posts(full); again != id {
		t.Errorf("with the new key the alert is in %s, and not in %s", again, id)
	}
	at := filepath.Join(m.factory, ".satelle", "satelle.toml")
	described, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	without, _, found := strings.Cut(string(described), "[roles]\n")
	if !found {
		t.Fatalf("the settings describe no role:\n%s", described)
	}
	writeFile(t, at, without)
	git(t, m.factory, "commit", "-q", "-am", "Give up the roles")
	git(t, m.factory, "push", "-q", "origin", "main")
	m.ok("apply")
	w.await("Members says that no role is described", func() bool {
		return strings.Contains(shown(w.open(members)), "describe no role, so nobody can be invited")
	})
	if again := posts(full); again != id {
		t.Errorf("without roles the alert is in %s, and not in %s", again, id)
	}
	second := keyOn(t, w.browser.Submit(w.browser.Open(w.server+members), members, url.Values{"do": {"service"}, "name": {"sensor"}}))
	status, other := w.keyed(http.MethodPost, "/v1/requests", second, `{"title":"The queue is long","text":"900 wait","mark":"queue"}`)
	if status != http.StatusOK || other.Request == "" || other.Request == id {
		t.Fatalf("a service without a role is answered %d %+v", status, other)
	}
	w.await("each service reads the step of its own request", func() bool {
		_, first := w.keyed(http.MethodGet, "/v1/requests/"+id, key, "")
		_, own := w.keyed(http.MethodGet, "/v1/requests/"+other.Request, second, "")
		return first.State == "open" && first.Count == 4 && own.State == "open" && own.Step == "inbox" && own.Count == 1
	})
	if status, a := w.keyed(http.MethodGet, "/v1/requests/"+id, second, ""); status != http.StatusNotFound {
		t.Errorf("a service without a role reads of the request of another %d %+v", status, a)
	}
	sure := w.browser.Submit(row(), members, url.Values{"do": {"out"}, "name": {"monitor"}})
	if !strings.Contains(sure.Body, "Take monitor out of trial?") {
		t.Fatalf("nobody is asked once more: %d\n%s", sure.Status, sure.Body)
	}
	if done := w.browser.Submit(sure, members, url.Values{"do": {"out"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the service is not taken out: %d\n%s", done.Status, done.Body)
	}
	if status, a := w.keyed(http.MethodPost, "/v1/requests", key, full); status != http.StatusUnauthorized {
		t.Errorf("after it was taken out the service is answered %d %+v", status, a)
	}
	if slices.ContainsFunc(m.stories(), func(s story) bool { return s.ID != id && s.ID != question && s.ID != other.Request }) {
		t.Errorf("one fault made the stories %+v", m.stories())
	}
	if log := m.ok("log", "--json"); strings.Contains(log, first) || strings.Contains(log, key) || strings.Contains(log, second) {
		t.Error("the ledger holds a key")
	}
}
