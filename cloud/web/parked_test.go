package web_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	www    = "https://www.satelle.example"
	oldAPI = "https://api.satelle.example"
)

func TestAnAddressOfVersionOneLeadsToTheSamePathAtTheMainOne(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	plain := s.StartServer(cloudtest.Ann, "").URL
	s.Leads = []string{www}
	server := s.StartServer(cloudtest.Ann, "").URL
	for _, path := range []string{"/", "/docs", "/f/a%20b%2Fc/now?q=rain", "/v1/address", "/mcp", "/nothing"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			for _, name := range []string{"www.satelle.example", "WWW.Satelle.Example:443"} {
				asks := func(at string) (int, string) {
					r := asksWith(method, at+path, "")
					r.Host = name
					status, header, _ := front{t, at}.asks(r)
					return status, header.Get("Location")
				}
				if status, to := asks(server); status != http.StatusFound || to != server+path {
					t.Errorf("%s %s at %s is answered %d and leads to %q", method, path, name, status, to)
				}
				if status, to := asks(plain); status == http.StatusFound || strings.HasPrefix(to, plain) {
					t.Errorf("without the setting %s %s at %s is answered %d and leads to %q", method, path, name, status, to)
				}
			}
		}
	}
	b := browsertest.New(t, front{t, server})
	s.Issuer.SignIn(annIdentity)
	if page := b.Follow(b.Open(www + "/login")); page.Status != http.StatusOK || !strings.HasPrefix(page.URL.String(), server+"/") || !strings.Contains(page.Body, `aria-label="Account of ann"`) {
		t.Errorf("the sign-in from www ends at %s with %d\n%s", page.URL, page.Status, page.Body)
	}
}

func TestAnEndedAddressOfVersionOneSaysThatItIsParked(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	plain := front{t, s.StartServer(cloudtest.Ann, "").URL}
	s.Ended = []string{oldAPI}
	server := front{t, s.StartServer(cloudtest.Ann, "").URL}
	for _, path := range []string{"/", "/docs", "/v1/address", "/mcp", "/satelle.v1.ItemService/GetItem"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
			status, header, body := server.asks(asksWith(method, oldAPI+path, ""))
			if status != http.StatusGone || header.Get("Cache-Control") != "no-store" || method != http.MethodHead && !strings.Contains(body, "Satelle 1.x is parked") {
				t.Errorf("%s %s at the ended address is answered %d %v %s", method, path, status, header, body)
			}
			if status, _, _ := plain.asks(asksWith(method, oldAPI+path, "")); status == http.StatusGone {
				t.Errorf("without the setting %s %s is answered %d", method, path, status)
			}
		}
	}
}

func TestOldPathsOfVersionOneAreAnsweredAndNoOtherPathChanges(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Mail, s.Slack, s.GitHub = posttest.New(t), slacktest.New(t), githubtest.New(t)
	plain := s.StartServer(cloudtest.Ann, "").URL
	served := slices.Concat(web.RoutesOf(s.Site), web.Calls())
	s.Former, s.Ended = []string{old}, []string{oldAPI}
	server := s.StartServer(cloudtest.Ann, "").URL
	f := front{t, server}
	for _, c := range []struct{ path, to, ended string }{
		{"/app", "/", ""},
		{"/app/", "/", ""},
		{"/app/f/north?q=rain", "/", ""},
		{"/app/github/installed/x", "/", ""},
		{"/app/github/installed?installation_id=7", "", "the page that its GitHub App led to has ended."},
		{"/login", "/auth/login", ""},
		{"/logout", "/", ""},
		{"/github/webhook", "", "its GitHub webhook has ended."},
		{"/d/", "", "its links to shared documents have ended."},
		{"/d/abc/def", "", "its links to shared documents have ended."},
		{"/invites/", "", "its invitations have ended."},
		{"/invites/abc/accept", "", "its invitations have ended."},
		{"/.well-known/oauth-protected-resource/api", "", "its API has ended."},
		{"/satelle.v1.ItemService/GetItem", "", "the calls of its program have ended."},
		{"/satelleserver.v1.AuthService/Login", "", "the calls of its program have ended."},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
			status, header, body := f.asks(asksWith(method, server+c.path, ""))
			if c.to != "" && (status != http.StatusFound || header.Get("Location") != server+c.to) {
				t.Errorf("%s %s is answered %d and leads to %q", method, c.path, status, header.Get("Location"))
			}
			if c.ended != "" && (status != http.StatusGone || header.Get("Cache-Control") != "no-store" || method != http.MethodHead && body != "Satelle 1.x is parked, and "+c.ended+"\n") {
				t.Errorf("%s %s is answered %d %v %s", method, c.path, status, header, body)
			}
			if status, _, _ := f.asks(asksWith(method, plain+c.path, "")); status != http.StatusNotFound {
				t.Errorf("without the setting %s %s is answered %d", method, c.path, status)
			}
		}
	}
	if status, header, _ := f.asks(asksWith(http.MethodGet, old+"/app", "")); status != http.StatusTemporaryRedirect || header.Get("Location") != server+"/app" {
		t.Errorf("/app at the former address is answered %d and leads to %q", status, header.Get("Location"))
	}

	type answer struct {
		status   int
		kind, to string
	}
	alike := func(method, path string) {
		asks := func(at string) answer {
			status, header, _ := f.asks(asksWith(method, at+path, ""))
			to, _, _ := strings.Cut(header.Get("Location"), "?")
			return answer{status, header.Get("Content-Type"), strings.TrimPrefix(to, at)}
		}
		if was, is := asks(plain), asks(server); is != was {
			t.Errorf("%s %s is answered %+v, and without the setting %+v", method, path, is, was)
		}
	}
	for _, path := range []string{"/apple", "/d", "/invites", "/login/x", "/satelle", "/github/webhook/x"} {
		alike(http.MethodGet, path)
		alike(http.MethodPost, path)
	}
	wild := regexp.MustCompile(`\{[^}]+\}`)
	for _, pattern := range served {
		method, path, one := strings.Cut(pattern, " ")
		if !one {
			method, path = http.MethodGet, pattern
			alike(http.MethodPost, path)
		}
		alike(method, wild.ReplaceAllString(strings.ReplaceAll(path, "{$}", ""), "x"))
	}
}
