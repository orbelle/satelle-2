package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLanding(t *testing.T) {
	cases := []struct {
		name      string
		method    string
		path      string
		principal func(*http.Request) string
		status    int
		contains  []string
		absent    []string
	}{
		{name: "anonymous visitor is offered sign-in", method: "GET", path: "/", status: 200,
			contains: []string{"Sign in", `href="/auth/login"`}, absent: []string{"Signed in as"}},
		{name: "empty principal is anonymous", method: "GET", path: "/", principal: func(*http.Request) string { return "" }, status: 200,
			contains: []string{"Sign in"}, absent: []string{"Signed in as"}},
		{name: "signed-in visitor sees the principal", method: "GET", path: "/", principal: func(*http.Request) string { return "bob" }, status: 200,
			contains: []string{"Signed in as", "<strong>bob</strong>"}, absent: []string{"Sign in</a>"}},
		{name: "principal is escaped", method: "GET", path: "/", principal: func(*http.Request) string { return "<script>x</script>" }, status: 200,
			contains: []string{"&lt;script&gt;"}, absent: []string{"<script>"}},
		{name: "HEAD is allowed", method: "HEAD", path: "/", status: 200},
		{name: "POST is refused", method: "POST", path: "/", status: 405},
		{name: "any other path is not found", method: "GET", path: "/other", status: 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Landing("/auth/login", c.principal).ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d", rec.Code, c.status)
			}
			body := rec.Body.String()
			for _, s := range c.contains {
				if !strings.Contains(body, s) {
					t.Errorf("body lacks %q:\n%s", s, body)
				}
			}
			for _, s := range c.absent {
				if strings.Contains(body, s) {
					t.Errorf("body has %q", s)
				}
			}
		})
	}
}

func TestLandingSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	Landing("/auth/login", nil).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	want := map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Cache-Control":           "no-store",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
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
