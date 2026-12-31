package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

type counter struct {
	*cloudtest.Stage
	t       *testing.T
	server  string
	browser *browsertest.Browser
	factory *factory
}

func newCounter(t *testing.T) *counter {
	t.Helper()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	withoutOldState(t, s.Owner)
	return counterAt(t, s, server, hub)
}

func counterAt(t *testing.T, s *cloudtest.Stage, server, hub string) *counter {
	t.Helper()
	c := &counter{Stage: s, t: t, server: server}
	c.browser = s.SignIn(c.server, cloudtest.Ann)
	c.factory = joined(t, signedIn(t, c.server, hub, c.browser), "north")
	set, err := engine.Load("../pages/testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	set.Requests = &engine.Requests{Workflow: "essay", Branches: map[string][]string{"attic": {"https://forge.example/*/attic.git"}}}
	set.People = map[string][]string{"ann": {"patron"}}
	if _, err := c.factory.book.Apply(set, patron); err != nil {
		t.Fatal(err)
	}
	c.factory.story("sto_1", "Ode to rain")
	c.factory.send()
	return c
}

func (c *counter) stored() (n int) {
	c.t.Helper()
	conn, err := pgx.Connect(c.t.Context(), c.Owner)
	if err != nil {
		c.t.Fatal(err)
	}
	defer conn.Close(c.t.Context())
	if err := conn.QueryRow(c.t.Context(), "SELECT count(*) + count(back) FROM cloud.acts").Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return n
}

func (c *counter) story() (page *browsertest.Page, action string) {
	c.t.Helper()
	page = c.browser.Open(c.server + "/f/north/stories/sto_1")
	m := regexp.MustCompile(`action="(/f/north/acts/act_[0-9a-f]+)"`).FindStringSubmatch(page.Body)
	if m == nil {
		c.t.Fatalf("the story has no form:\n%s", page.Body)
	}
	return page, m[1]
}

func TestAC5WithNoMachineThePageSaysSinceWhenItWaitsAndTakesItBack(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
	page, action := c.story()
	sent := c.browser.Submit(page, action, url.Values{"reason": {"no more"}})
	const at = "/f/north/stories/sto_1"
	now := c.browser.Follow(sent)
	if now.URL.Path != at || !regexp.MustCompile(`<time datetime="20[^>]+>[^<]+</time></a></p>\s*<p class="text">no more</p>\s*<p class="quiet">waits for the orchestrator\. No machine of the factory answers now`).MatchString(now.Body) {
		t.Errorf("after it was sent the person is at %s:\n%s", now.URL, now.Body)
	}
	waits := c.browser.Open(c.server + action)
	if sent.Status != http.StatusSeeOther || waits.URL.Path != action || !strings.Contains(waits.Body, `<noscript><meta http-equiv="refresh" content="2"></noscript>`) || waits.Header.Get("Refresh") != "" ||
		!regexp.MustCompile(`waits</span>, since <time datetime="20[^>]+>[^<]+</time>\. No machine of the factory answers now`).MatchString(waits.Body) {
		t.Fatalf("AC5: %d, and then %s with %v:\n%s", sent.Status, waits.URL, waits.Header, waits.Body)
	}
	if again := c.browser.Submit(page, action, url.Values{"reason": {"again"}}); again.Header.Get("Location") != at+"#messages" || c.stored() != 1 {
		t.Errorf("AC4: a form that is sent twice leads to %s, and %d acts are stored", again.Header.Get("Location"), c.stored())
	}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.server+action, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(c.browser.Cookie(c.server, "satelle-session"))
	r.Header.Set("If-None-Match", waits.Header.Get("ETag"))
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	if answer.StatusCode != http.StatusNotModified {
		t.Errorf("AC5: the page that waits and has not changed answers %d with %v", answer.StatusCode, answer.Header)
	}
	if story, _ := c.story(); !strings.Contains(story.Body, "No machine of the factory answers now") {
		t.Errorf("AC5: the story does not say that the act waits:\n%s", story.Body)
	}
	back := c.browser.Follow(c.browser.Submit(waits, action+"/back", nil))
	if !strings.Contains(back.Body, "It was taken back.") || strings.Contains(back.Body, "Take back") || strings.Contains(back.Body, "http-equiv") {
		t.Errorf("AC5: after it was taken back:\n%s", back.Body)
	}
}

func TestAC6AnActNeedsThePagesFormAndThePersonsSignIn(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	page, action := c.story()
	form, _ := page.Form(action)
	form.Set("reason", "Hold it")
	other := c.SignIn(c.server, cloudtest.Ann)
	stolen := other.Open(c.server + "/f/north/").Field("form")
	m := maker{t: t, server: c.server, browser: c.browser, at: c.factory.at}
	private, _ := m.key("ci", "north")
	keyed := m.signIn(private).Token
	refused := func(path string, held int) {
		t.Helper()
		for name, token := range map[string]string{"none": "", "a wrong one": "x", "one of another session": stolen} {
			f := url.Values{}
			for k, v := range form {
				f[k] = v
			}
			f.Set("form", token)
			if got := c.browser.Post(page, path, f); got.Status != http.StatusForbidden {
				t.Errorf("AC6: %s with %s answers %d", path, name, got.Status)
			}
		}
		outside := browsertest.New(t, nil)
		if got := outside.Post(page, path, form); got.Status != http.StatusSeeOther || !strings.HasPrefix(got.Header.Get("Location"), "/auth/login") {
			t.Errorf("AC6: %s with no sign-in answers %d", path, got.Status)
		}
		for name, set := range map[string]func(*http.Request){
			"as a bearer":           func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+c.factory.at.Token) },
			"and a key as a bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+keyed) },
			"and a key as a cookie": func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "satelle-session", Value: keyed}) },
			"as a cookie": func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "satelle-session", Value: c.factory.at.Token})
			},
		} {
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, c.server+path, strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			set(r)
			answer, err := http.DefaultTransport.RoundTrip(r)
			if err != nil {
				t.Fatal(err)
			}
			answer.Body.Close()
			if !strings.HasPrefix(answer.Header.Get("Location"), "/auth/login") {
				t.Errorf("AC6: %s with the sign-in of a machine %s answers %d", path, name, answer.StatusCode)
			}
		}
		if n := c.stored(); n != held {
			t.Errorf("AC6: %s was refused, and %d things are stored and not %d", path, n, held)
		}
	}
	refused(action, 0)
	if got := c.browser.Post(page, action, form); got.Status != http.StatusSeeOther || c.stored() != 1 {
		t.Fatalf("AC6: the form of the page answers %d, and %d are stored", got.Status, c.stored())
	}
	refused(action+"/back", 1)
	if got := c.browser.Post(page, action+"/back", form); got.Status != http.StatusSeeOther || c.stored() != 2 {
		t.Errorf("AC6: taking back from the page answers %d, and %d are stored", got.Status, c.stored())
	}
}

func TestAC2ALongStoryIsTakenAndATooLongOneIsRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	const at = "/f/north/stories/sto_1"
	page := c.browser.Open(c.server + at)
	text := strings.Repeat("語", 100_000)
	sent := c.browser.Submit(page, at, url.Values{"do": {"send"}, "title": {"Long"}, "text": {text}})
	if sent.Status != http.StatusSeeOther || c.stored() != 1 {
		t.Fatalf("AC2: a story of 100000 characters answers %d, and %d are stored", sent.Status, c.stored())
	}
	if seen := c.browser.Follow(sent); !strings.Contains(seen.Body, "change of the story") {
		t.Errorf("AC2: the page of the act is\n%s", seen.Body)
	}
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	held := ""
	if err := conn.QueryRow(t.Context(), "SELECT act->'story'->>'text' FROM cloud.acts").Scan(&held); err != nil || held != text {
		t.Errorf("AC2: %d bytes of the text are stored: %v", len(held), err)
	}
	over := c.browser.Submit(page, at, url.Values{"do": {"send"}, "title": {"Longer"}, "text": {strings.Repeat("a", 1<<20)}})
	if over.Status != http.StatusRequestEntityTooLarge || !strings.Contains(over.Body, "larger than 1024 KiB") || c.stored() != 1 {
		t.Errorf("AC2: a story that is too long answers %d:\n%s", over.Status, over.Body)
	}
	if other := c.browser.Submit(c.browser.Open(c.server+"/device"), "/device", url.Values{"user_code": {strings.Repeat("a", 16<<10)}}); other.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("AC2: another form of more than 16 KiB answers %d", other.Status)
	}
}
