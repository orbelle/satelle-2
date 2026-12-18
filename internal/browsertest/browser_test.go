package browsertest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestRequestOriginFollowsTheFetchStandardAC1(t *testing.T) {
	page := mustURL(t, "https://hub.example/device")
	same := mustURL(t, "https://hub.example/device")
	other := mustURL(t, "https://other.example/post")
	plain := mustURL(t, "http://hub.example/device")
	for _, c := range []struct {
		policy string
		target *url.URL
		want   string
	}{
		{"no-referrer", same, "null"},
		{"same-origin", same, "https://hub.example"},
		{"same-origin", other, "null"},
		{"strict-origin-when-cross-origin", same, "https://hub.example"},
		{"strict-origin-when-cross-origin", other, "https://hub.example"},
		{"strict-origin-when-cross-origin", plain, "null"},
		{"strict-origin", plain, "null"},
		{"no-referrer-when-downgrade", plain, "null"},
		{"origin", plain, "https://hub.example"},
		{"unsafe-url", other, "https://hub.example"},
	} {
		if got := RequestOrigin(c.policy, page, c.target); got != c.want {
			t.Errorf("AC1: Origin under %s to %s = %q, want %q", c.policy, c.target, got, c.want)
		}
	}
}

func TestReferrerPolicyTakesTheLastKnownTokenAC1(t *testing.T) {
	for raw, want := range map[string]string{
		"":                           DefaultReferrerPolicy,
		"no-referrer":                "no-referrer",
		"Same-Origin":                "same-origin",
		"no-referrer, same-origin":   "same-origin",
		"same-origin, made-up":       "same-origin",
		"made-up":                    DefaultReferrerPolicy,
		"unsafe-url,  strict-origin": "strict-origin",
	} {
		h := http.Header{}
		if raw != "" {
			h.Set("Referrer-Policy", raw)
		}
		if got := ReferrerPolicy(h); got != want {
			t.Errorf("AC1: Referrer-Policy %q = %q, want %q", raw, got, want)
		}
	}
}

func TestFetchSiteAC1(t *testing.T) {
	hub, issuer := mustURL(t, "https://127.0.0.1:8443/device"), mustURL(t, "http://127.0.0.1:9000/authorize")
	sibling := mustURL(t, "https://127.0.0.1:9443/x")
	for _, c := range []struct {
		initiator string
		chain     []*url.URL
		want      string
	}{
		{"", []*url.URL{hub}, "none"},
		{"https://127.0.0.1:8443", []*url.URL{hub}, "same-origin"},
		{"https://127.0.0.1:8443", []*url.URL{sibling}, "same-site"},
		{"https://127.0.0.1:8443", []*url.URL{issuer, hub}, "cross-site"},
	} {
		if got := FetchSite(c.initiator, c.chain); got != c.want {
			t.Errorf("AC1: Sec-Fetch-Site from %q via %v = %q, want %q", c.initiator, c.chain, got, c.want)
		}
	}
}

func formServer(t *testing.T, policy string) (*httptest.Server, *http.Header, *url.Values) {
	t.Helper()
	var posted http.Header
	var form url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /page", func(w http.ResponseWriter, r *http.Request) {
		if policy != "" {
			w.Header().Set("Referrer-Policy", policy)
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "s1", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		fmt.Fprint(w, `<p><a href="/next?x=1&amp;y=2">Go <b>on</b></a></p>
<form method="get" action="/do"><input type="hidden" name="csrf" value="wrong"></form>
<form method="post" action="/do">
<input type="hidden" name="csrf" value="tok&amp;1">
<input type="hidden" name="code" value="ABCD">
<input name="typed">
<button type="submit" name="decision" value="approve">Approve</button>
</form>`)
	})
	mux.HandleFunc("GET /next", func(w http.ResponseWriter, r *http.Request) {
		posted = r.Header.Clone()
		fmt.Fprint(w, r.URL.RawQuery)
	})
	mux.HandleFunc("POST /do", func(w http.ResponseWriter, r *http.Request) {
		posted = r.Header.Clone()
		_ = r.ParseForm()
		form = r.PostForm
		http.Redirect(w, r, "/next?done=1", http.StatusSeeOther)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, &posted, &form
}

func TestSubmitSendsTheHeadersABrowserSendsAC1(t *testing.T) {
	for policy, origin := range map[string]string{"no-referrer": "null", "same-origin": "", "": ""} {
		ts, posted, form := formServer(t, policy)
		if origin == "" {
			origin = ts.URL
		}
		b := New(t, nil)
		page := b.Open(ts.URL + "/page")
		if page.Sent.Get("Sec-Fetch-Site") != "none" || page.Sent.Get("Origin") != "" {
			t.Errorf("AC1: a typed URL sent %v", page.Sent)
		}
		done := b.Submit(page, "/do", url.Values{"decision": {"approve"}, "typed": {"x"}})
		if got := (*posted).Get("Origin"); got != origin {
			t.Errorf("AC1: under Referrer-Policy %q the form post sent Origin %q, want %q", policy, got, origin)
		}
		if got := (*posted).Get("Sec-Fetch-Site"); got != "same-origin" {
			t.Errorf("AC1: under Referrer-Policy %q the form post sent Sec-Fetch-Site %q", policy, got)
		}
		if (*posted).Get("Cookie") != "session=s1" {
			t.Errorf("AC1: a Secure cookie set on loopback was not sent back: %q", (*posted).Get("Cookie"))
		}
		want := url.Values{"csrf": {"tok&1"}, "code": {"ABCD"}, "decision": {"approve"}, "typed": {"x"}}
		if fmt.Sprint(*form) != fmt.Sprint(want) {
			t.Errorf("AC1: posted form %v, want %v", *form, want)
		}
		if done.Status != http.StatusSeeOther || done.Header.Get("Location") != "/next?done=1" {
			t.Errorf("AC1: submit followed the redirect itself: %d", done.Status)
		}
		if r := done.Response(); r.StatusCode != http.StatusSeeOther || r.Status != "303 See Other" || r.Header.Get("Location") != "/next?done=1" {
			t.Errorf("AC1: the submit's response: %v", r)
		}
		after := b.Follow(done)
		if after.Status != 200 || after.Body != "done=1" || after.Sent.Get("Sec-Fetch-Site") != "same-origin" || after.Sent.Get("Origin") != "" {
			t.Errorf("AC1: following the 303: %d %q %v", after.Status, after.Body, after.Sent)
		}
		if got := b.Click(page, "Go on"); got.Body != "x=1&y=2" || got.Sent.Get("Sec-Fetch-Site") != "same-origin" {
			t.Errorf("AC1: clicking the link: %q %v", got.Body, got.Sent)
		}
	}
}

func TestPostSendsTheSameHeadersWithoutAFormAC1(t *testing.T) {
	ts, posted, form := formServer(t, "same-origin")
	b := New(t, nil)
	page := b.Open(ts.URL + "/page")
	if _, ok := page.Form("/elsewhere"); ok {
		t.Error("AC1: a form posting elsewhere was found")
	}
	if hidden, ok := page.Form("/do"); !ok || hidden.Get("csrf") != "tok&1" || hidden.Has("typed") {
		t.Errorf("AC1: the page's form: %v", hidden)
	}
	b.Post(page, "/do", url.Values{"only": {"this"}})
	if (*posted).Get("Origin") != ts.URL || (*posted).Get("Sec-Fetch-Site") != "same-origin" || fmt.Sprint(*form) != "map[only:[this]]" {
		t.Errorf("AC1: Post sent %v with %v", *posted, *form)
	}
}

func TestABrowserWithoutFetchMetadataSendsOnlyOriginAC1(t *testing.T) {
	ts, posted, _ := formServer(t, "no-referrer")
	b := New(t, nil)
	b.OmitsFetchMetadata = true
	b.Submit(b.Open(ts.URL+"/page"), "/do", nil)
	if (*posted).Get("Origin") != "null" || (*posted).Get("Sec-Fetch-Site") != "" {
		t.Errorf("AC1: a browser without Fetch Metadata sent %v", *posted)
	}
}

func TestLinkIsThePagesOwnBeforeTheHeadersAC2(t *testing.T) {
	page := &Page{URL: mustURL(t, "https://hub.example/device"), Body: `<header><a href="/sign-in">Sign in</a></header>
<main><p><a href="/auth/login?next=/device">Sign in</a></p></main>`}
	if u, ok := page.Link("Sign in"); !ok || u.String() != "/auth/login?next=/device" {
		t.Errorf("AC2: the page's own sign-in link = %v", u)
	}
	bare := &Page{URL: page.URL, Body: `<a href="/one">One</a>`}
	if u, ok := bare.Link("One"); !ok || u.String() != "/one" {
		t.Errorf("AC2: a page without main: %v", u)
	}
	if _, ok := bare.Link("Two"); ok {
		t.Error("AC2: a missing link was found")
	}
}

func TestCookieAndSetCookieAC1(t *testing.T) {
	ts, posted, _ := formServer(t, "same-origin")
	b := New(t, nil)
	b.SetCookie(ts.URL, &http.Cookie{Name: "session", Value: "given", Path: "/"})
	b.Click(&Page{URL: mustURL(t, ts.URL+"/"), Body: `<a href="/next">n</a>`}, "n")
	if (*posted).Get("Cookie") != "session=given" {
		t.Errorf("AC1: SetCookie: %q", (*posted).Get("Cookie"))
	}
	b.Open(ts.URL + "/page")
	if c := b.Cookie(ts.URL, "session"); c == nil || c.Value != "s1" {
		t.Errorf("AC1: Cookie: %v", c)
	}
}
