package web_test

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const old = "https://old.satelle.example"

type front struct {
	t  *testing.T
	to string
}

func (f front) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Host, ".satelle.example") {
		to, err := url.Parse(f.to)
		if err != nil {
			return nil, err
		}
		name := r.URL.Host
		r = r.Clone(r.Context())
		r.Host, r.URL.Scheme, r.URL.Host = name, to.Scheme, to.Host
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (f front) asks(r *http.Request) (status int, header http.Header, body string) {
	f.t.Helper()
	answer, err := f.RoundTrip(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return answer.StatusCode, answer.Header, string(text)
}

func TestAMachineGoesOnAtAFormerAddressWithItsSignIn(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	before := s.StartServer(cloudtest.Ann, hub).URL
	machine := signedIn(t, before, hub, s.SignIn(before, cloudtest.Ann))
	joined(t, machine, "north")
	s.Former = []string{old}
	server := s.StartServer(cloudtest.Ann, hub).URL
	f := front{t, server}
	for _, c := range []struct {
		method, path, token string
		status              int
		changes             bool
	}{
		{http.MethodGet, cloud.AddressPath, machine.Token, http.StatusOK, false},
		{http.MethodGet, cloud.KeysPath, machine.Token, http.StatusOK, false},
		{http.MethodGet, cloud.KeysPath, "", http.StatusUnauthorized, false},
		{http.MethodGet, cloud.HeadPath + "?factory=north", machine.Token, http.StatusMisdirectedRequest, false},
		{http.MethodGet, cloud.ServicesPath + "?factory=north", machine.Token, http.StatusOK, true},
		{http.MethodGet, "/v1/nothing", machine.Token, http.StatusNotFound, false},
		{http.MethodPost, cloud.DevicePath, "", http.StatusOK, true},
	} {
		asks := func(at string) (int, http.Header, string) {
			return f.asks(asksWith(c.method, at+c.path, `{"machine":"nut"}`, "Authorization", "Bearer "+c.token, "Content-Type", "application/json"))
		}
		wanted, _, want := asks(server)
		status, header, got := asks(old)
		if wanted != c.status || status != c.status || header.Get("Location") != "" || got != want && !c.changes {
			t.Errorf("%s %s is answered %d %s at the former address, and %d %s at the main one", c.method, c.path, status, got, wanted, want)
		}
		if c.path == cloud.AddressPath && !strings.Contains(got, hub) {
			t.Errorf("a machine at the former address is told %s, and not %s", got, hub)
		}
	}
}

func TestALinkToAFormerAddressLeadsToTheSamePageAtTheMainOne(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Former = []string{old}
	c := newClub(t, s)
	f := front{t, c.server}
	for _, path := range []string{"/", "/about", "/f/north/stories?q=rain", "/f/a%20b%2Fc/now", "/settings", "/auth/login?to=%2Ff%2F", "/nothing"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, header, _ := f.asks(asksWith(method, old+path, ""))
			if status != http.StatusTemporaryRedirect || header.Get("Location") != c.server+path || header.Get("Set-Cookie") != "" {
				t.Errorf("%s %s at the former address is answered %d %v", method, path, status, header)
			}
			for _, at := range []string{c.server, "https://other.satelle.example"} {
				if status, header, _ := f.asks(asksWith(method, at+path, "")); status == http.StatusTemporaryRedirect || strings.HasPrefix(header.Get("Location"), c.server) {
					t.Errorf("%s %s at %s is answered %d and leads to %s", method, path, at, status, header.Get("Location"))
				}
			}
		}
	}
	const story = "/f/north/stories/sto_1"
	b := browsertest.New(t, f)
	c.Issuer.SignIn(annIdentity)
	if page := b.Follow(b.Open(old + story)); page.Status != http.StatusOK || page.URL.String() != c.server+story || !strings.Contains(page.Body, "Ode to rain") {
		t.Errorf("the link to a story ends at %s with %d\n%s", page.URL, page.Status, page.Body)
	}
}

func TestSignedCallsOfOtherServicesAreTakenAtAFormerAddress(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Former, s.Mail, s.Slack, s.GitHub = []string{old}, posttest.New(t), slacktest.New(t), githubtest.New(t)
	c := newClub(t, s)
	f := front{t, c.server}
	c.switchesOn()
	c.Slack.Channel(wishes, true)
	c.opens()
	bo := c.joinsSlack("bo", "user")
	c.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 71, Name: "acme/North"})
	c.GitHub.SignsIn("mo-at-github")
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	c.GitHub.Permits("acme/North", "mo-at-github", "write")
	c.carriesOut()

	mail, issue := c.Mail.Webhook(c.toNorth(posttest.Mail{From: cloudtest.Ann.Email, Subject: "A lamp", DMARC: "pass"})), leak().Event()
	mention, stamp := slacktest.Event(wishes, bo, "", "1.000001", named+"I want a bell"), strconv.FormatInt(time.Now().Unix(), 10)
	signs := func(good bool, signature string) string {
		if good {
			return signature
		}
		return signature[:len(signature)-4] + "AAA="
	}
	calls := map[string]func(at string, good bool) *http.Request{
		"mail": func(at string, good bool) *http.Request {
			r := asksWith(http.MethodPost, at+cloud.HookPath, string(mail))
			r.Header = c.Mail.Sign(mail, time.Now())
			r.Header.Set("svix-signature", signs(good, r.Header.Get("svix-signature")))
			return r
		},
		"issue": func(at string, good bool) *http.Request {
			return asksWith(http.MethodPost, at+cloud.GitHubHookPath, string(issue), "Content-Type", "application/json", "X-GitHub-Event", "issues",
				"X-Hub-Signature-256", signs(good, githubtest.Sign(c.GitHub.WebhookSecret, issue)))
		},
		"mention": func(at string, good bool) *http.Request {
			return asksWith(http.MethodPost, at+cloud.SlackEventsPath, mention, "Content-Type", "application/json", "X-Slack-Request-Timestamp", stamp,
				"X-Slack-Signature", signs(good, slack.Sign(slacktest.SigningSecret, stamp, []byte(mention))))
		},
	}
	kept := func() int { return c.number("SELECT count(*) FROM cloud.acts") }
	acts := kept()
	for what, call := range calls {
		for _, at := range []string{c.server, old} {
			if status, _, _ := f.asks(call(at, false)); status != http.StatusUnauthorized {
				t.Errorf("the %s with a wrong signature is answered %d at %s", what, status, at)
			}
		}
	}
	if n := kept(); n != acts || len(c.items()) != 0 {
		t.Errorf("calls with a wrong signature left %d acts and %d requests from Slack", n-acts, len(c.items()))
	}
	for what, want := range map[string]int{"mail": http.StatusNoContent, "issue": http.StatusNoContent, "mention": http.StatusOK} {
		if status, _, body := f.asks(calls[what](old, true)); status != want {
			t.Fatalf("the %s at the former address is answered %d %s", what, status, body)
		}
	}
	if n := c.number("SELECT count(*) FROM cloud.acts WHERE act->'story'->>'title' = 'A lamp'"); n != 1 {
		t.Errorf("the mail makes %d requests", n)
	}
	if all := c.fromGitHub(); len(all) != 1 || all[0].Title != "The roof leaks" {
		t.Errorf("the issue makes the requests %+v", all)
	}
	c.until("the mention is a request", func() bool { return len(c.items()) == 1 })
}
