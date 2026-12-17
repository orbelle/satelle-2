package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/web/assets"
)

func TestHomeViewsAC1AC6(t *testing.T) {
	cases := []struct {
		name     string
		view     HomeView
		contains []string
		absent   []string
	}{
		{name: "signed out with a site", view: HomeView{Site: "https://satelle.dev", SignIn: SignInPath},
			contains: []string{`<a href="https://satelle.dev">`, `<a href="/sign-in">Sign in</a>`, "hub of a Satelle factory"},
			absent:   []string{"Signed in", ">Connections<", ">Sign out<"}},
		{name: "signed out without a site", view: HomeView{SignIn: SignInPath},
			contains: []string{`<a href="/sign-in">Sign in</a>`}, absent: []string{`href=""`, "About Satelle"}},
		{name: "signed in and bound", view: HomeView{SignedIn: true, Principal: "<b>bob</b>", SignOut: SignOutPath, CSRF: "tok"},
			contains: []string{"Signed in as <strong>&lt;b&gt;bob&lt;/b&gt;</strong>", `href="/account/connections"`, `href="/sign-out"`},
			absent:   []string{"<b>bob</b>", `href="/sign-in"`}},
		{name: "signed in and unbound", view: HomeView{SignedIn: true, SignOut: SignOutPath, CSRF: "tok"},
			contains: []string{"bound to no principal", `method="post" action="/sign-out"`, `name="csrf" value="tok"`, `href="/account/connections"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Home(rec, 200, c.view)
			body := rec.Body.String()
			for _, s := range c.contains {
				if !strings.Contains(body, s) {
					t.Errorf("body lacks %q:\n%s", s, body)
				}
			}
			for _, s := range c.absent {
				if strings.Contains(body, s) {
					t.Errorf("body has %q:\n%s", s, body)
				}
			}
			if !strings.Contains(body, "/static/css/tokens.") {
				t.Errorf("AC6: the page does not use the web/assets layout:\n%s", body)
			}
		})
	}
}

func TestPageSecurityHeadersAC6(t *testing.T) {
	render := map[string]func(*httptest.ResponseRecorder){
		"home":        func(r *httptest.ResponseRecorder) { Home(r, 200, HomeView{}) },
		"sign-out":    func(r *httptest.ResponseRecorder) { SignOut(r, 200, SignOutView{}) },
		"connections": func(r *httptest.ResponseRecorder) { Connections(r, 200, ConnectionsView{}) },
	}
	for name, f := range render {
		rec := httptest.NewRecorder()
		f(rec)
		want := map[string]string{
			"Content-Type":            "text/html; charset=utf-8",
			"Cache-Control":           "no-store",
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "no-referrer",
			"Content-Security-Policy": assets.CSP + "; form-action 'self'",
		}
		for k, v := range want {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("%s: %s = %q, want %q", name, k, got, v)
			}
		}
	}
}

func TestConnectionsViewAC4(t *testing.T) {
	rec := httptest.NewRecorder()
	Connections(rec, 200, ConnectionsView{Action: ConnectionsPath, CSRF: "tok", Connections: []Connection{{ID: "grt_0123456789abcdef", Kind: "CLI", Host: "<i>laptop</i>", Created: "c1", LastUsed: "u1"}}})
	body := rec.Body.String()
	for _, want := range []string{"&lt;i&gt;laptop&lt;/i&gt;", "c1", "u1", `href="/account/connections?revoke=grt_0123456789abcdef"`, ">Revoke<"} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: list lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<form") {
		t.Error("AC4: the list posts without a confirmation page")
	}
	rec = httptest.NewRecorder()
	Connections(rec, 200, ConnectionsView{Action: ConnectionsPath, CSRF: "tok", Confirm: &Connection{ID: "grt_0123456789abcdef", Kind: "device", Host: "nuc"}})
	body = rec.Body.String()
	for _, want := range []string{`method="post" action="/account/connections"`, `name="csrf" value="tok"`, `name="grant" value="grt_0123456789abcdef"`, "<strong>nuc</strong>"} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: confirmation lacks %q:\n%s", want, body)
		}
	}
}

// AC2 (story sto_454b688c): the confirm step shows the host label and the
// principal asked for, escaped, with Approve and Deny posting the code in
// the form body; the sign-in step offers only the sign-in link.
func TestDevicePage(t *testing.T) {
	rec := httptest.NewRecorder()
	Device(rec, 200, DeviceView{Step: DeviceConfirm, Action: "/device", Principal: "bob", CSRF: "tok", UserCode: "BCDF-GHJK", Host: "<b>box</b>", Asked: "worker"})
	body := rec.Body.String()
	for _, want := range []string{"&lt;b&gt;box&lt;/b&gt;", "<strong>worker</strong>", `value="approve"`, `value="deny"`, `name="user_code" value="BCDF-GHJK"`, `name="csrf" value="tok"`, `method="post" action="/device"`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC2: confirm page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<b>box</b>") {
		t.Error("AC2: the host label is not escaped")
	}
	rec = httptest.NewRecorder()
	Device(rec, 200, DeviceView{Step: DeviceSignIn, SignIn: "/auth/login?next=/device"})
	if body := rec.Body.String(); !strings.Contains(body, `href="/auth/login?next=/device"`) || strings.Contains(body, "<form") {
		t.Errorf("AC2: sign-in step:\n%s", body)
	}
}
