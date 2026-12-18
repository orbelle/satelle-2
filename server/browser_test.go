package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func (e *env) browser(session *http.Cookie) *browsertest.Browser {
	e.t.Helper()
	b := browsertest.New(e.t, nil)
	if session != nil {
		b.SetCookie(e.ts.URL, session)
	}
	return b
}

func (e *env) open(session *http.Cookie, page string) (*browsertest.Browser, *browsertest.Page) {
	e.t.Helper()
	b := e.browser(session)
	p := b.Open(e.ts.URL + page)
	if p.Status != http.StatusOK {
		e.t.Fatalf("GET %s: %d\n%s", page, p.Status, p.Body)
	}
	return b, p
}

func (e *env) submit(session *http.Cookie, page, action string, form url.Values) (*http.Response, string) {
	e.t.Helper()
	b, p := e.open(session, page)
	sent := b.Submit(p, action, form)
	return sent.Response(), sent.Body
}

func (e *env) signInAt(id oidctest.Identity, page string) (*browsertest.Browser, *browsertest.Page, *http.Cookie) {
	e.t.Helper()
	e.iss.SignIn(id)
	b := browsertest.New(e.t, nil)
	out := b.Open(e.ts.URL + page)
	if out.Status != http.StatusOK {
		e.t.Fatalf("GET %s signed out: %d\n%s", page, out.Status, out.Body)
	}
	back := b.Follow(b.Click(out, "Sign in"))
	session := b.Cookie(e.ts.URL, auth.SessionCookie)
	if back.URL.String() != e.ts.URL+page || back.Status != http.StatusOK || session == nil {
		e.t.Fatalf("sign-in from %s ended at %s: %d\n%s", page, back.URL, back.Status, e.logs.String())
	}
	return b, back, session
}

func TestSubmitDerivesOriginFromThePageAC3(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	b, _, _ := e.signInAt(bob, auth.InvitePath)
	page := b.Open(e.ts.URL + auth.SignOutPath)
	if got := browsertest.ReferrerPolicy(page.Header); got != "same-origin" {
		t.Errorf("AC3: /sign-out sends Referrer-Policy %q", got)
	}
	sent := b.Submit(page, auth.SignOutPath, nil)
	if sent.Sent.Get("Origin") != e.ts.URL || sent.Sent.Get("Sec-Fetch-Site") != "same-origin" || sent.Status != http.StatusSeeOther {
		t.Errorf("AC3: sign-out from its page sent %v: %d", sent.Sent, sent.Status)
	}
	if b.Cookie(e.ts.URL, auth.SessionCookie) != nil {
		t.Error("AC3: sign-out left the session cookie in the browser")
	}
}
