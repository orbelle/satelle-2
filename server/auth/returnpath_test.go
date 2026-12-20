package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestReturnPathAC2AC8(t *testing.T) {
	cases := map[string]string{
		"/":                                 "/",
		"/f":                                "/f",
		"/f/x":                              "/f/x",
		"/f/x?tab=ledger":                   "/f/x?tab=ledger",
		"/f/x#frag":                         "/f/x",
		"/f/x?a=1#frag":                     "/f/x?a=1",
		"/device":                           "/device",
		"/invite":                           "/invite",
		"/account/connections":              "/account/connections",
		"":                                  DefaultReturn,
		"f/x":                               DefaultReturn,
		"//evil.example":                    DefaultReturn,
		"https://evil.example":              DefaultReturn,
		"/\\evil.example":                   DefaultReturn,
		"/f\\x":                             DefaultReturn,
		"/f//x":                             DefaultReturn,
		"/f/x\n":                            DefaultReturn,
		"/f/\x00":                           DefaultReturn,
		"/f/%0a":                            DefaultReturn,
		"/f/%2F%2Fevil":                     DefaultReturn,
		"/f/../oauth/authorize":             DefaultReturn,
		"/f/%2e%2e/oauth/authorize":         DefaultReturn,
		"/account/./x":                      DefaultReturn,
		"/f/x/..":                           DefaultReturn,
		"/auth/login":                       DefaultReturn,
		"/sign-in":                          DefaultReturn,
		"/sign-out":                         DefaultReturn,
		"/oauth/authorize?client_id=x":      DefaultReturn,
		"/mcp":                              DefaultReturn,
		"/v1/snapshot":                      DefaultReturn,
		"/.well-known/oauth-protected":      DefaultReturn,
		"/fx":                               DefaultReturn,
		"/devices":                          DefaultReturn,
		"/account":                          DefaultReturn,
		"javascript:alert(1)":               DefaultReturn,
		"/f/x?next=https://evil.example/#x": "/f/x?next=https://evil.example/",
	}
	for raw, want := range cases {
		if got := ReturnPath(raw); got != want {
			t.Errorf("ReturnPath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestLoginKeepsOnlyValidNextAC2(t *testing.T) {
	r := newRig(t, ownerAuthority)
	for next, want := range map[string]string{
		"//evil.example":       DefaultReturn,
		"https://evil.example": DefaultReturn,
		"/f/x":                 "/f/x",
		"/device":              "/device",
	} {
		rec := httptest.NewRecorder()
		r.si.Login(rec, httptest.NewRequest("GET", LoginPath+"?next="+url.QueryEscape(next), nil))
		if rec.Code != http.StatusFound {
			t.Fatalf("AC2: login %q: %d", next, rec.Code)
		}
		got := storedFlow(t, r, rec.Header().Get("Location")).Next
		if got != want {
			t.Errorf("AC2: /auth/login?next=%s keeps %q, want %q", next, got, want)
		}
	}
}

func TestCallbackChecksNextAgainAC2(t *testing.T) {
	r := newRig(t, ownerAuthority)
	flow, q := r.login(t)
	f := storedFlow(t, r, "?"+url.Values{"state": {q.Get("state")}}.Encode())
	f.Next = "//evil.example"
	if err := r.si.Store.PutNote(NoteFlow, stateKey(q.Get("state")), f, f.Expires, time.Now()); err != nil {
		t.Fatal(err)
	}
	rec := r.callback(q, flow)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != DefaultReturn {
		t.Fatalf("AC2: callback with a stored next //evil.example went to %q (%d)", rec.Header().Get("Location"), rec.Code)
	}
}

func storedFlow(t *testing.T, r *rig, location string) flow {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	var f flow
	if ok, err := r.si.Store.Note(NoteFlow, stateKey(u.Query().Get("state")), &f, time.Now()); err != nil || !ok {
		t.Fatalf("no flow kept for %q: %v", location, err)
	}
	return f
}
