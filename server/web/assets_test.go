package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/web/assets"
)

// TestDeviceUsesSharedLayout is AC7 (sto_eb06a162): the /device page renders
// with the layout partials of web/assets (the same head, header and footer
// as satelle-site), and its CSP admits exactly the same-origin files they
// load.
func TestDeviceUsesSharedLayout(t *testing.T) {
	rec := httptest.NewRecorder()
	Device(rec, 200, DeviceView{Step: DeviceEnter, Action: "/device", Principal: "bob", CSRF: "tok"})
	body := rec.Body.String()
	for _, want := range []string{
		`href="` + assets.Path("css/tokens.css") + `"`,
		`<script src="` + assets.Path("js/site.js") + `"></script>`,
		`<header class="site-header">`, `<footer class="site-footer">`,
		`<h1>Sign in a device</h1>`, `name="csrf" value="tok"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC7: /device lacks %q:\n%s", want, body)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self'", "style-src 'self'", "font-src 'self'", "form-action 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("AC7: /device CSP %q lacks %q", csp, want)
		}
	}
	rec = httptest.NewRecorder()
	Static().ServeHTTP(rec, httptest.NewRequest("GET", assets.Path("css/tokens.css"), nil))
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != assets.CacheControl {
		t.Errorf("AC7: satelle-server's /static/ = %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}
