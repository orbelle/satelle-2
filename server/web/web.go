// Package web is satelle-dev's public pages (SPEC 17.3): the landing page
// and the /device code-entry page. It holds no other web UI. /device renders
// with the layout partials shared with satelle-site (web/assets, SPEC
// 17.4.2); Static serves their files.
package web

import (
	"html/template"
	"net/http"

	"github.com/orbelle/satelle/v2/web/assets"
)

var landing = template.Must(template.New("landing").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Satelle</title>
<style>body{font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem;line-height:1.5}</style>
</head>
<body>
<h1>Satelle</h1>
<p>This is the hub of a Satelle factory.</p>
{{if .Principal}}<p>Signed in as <strong>{{.Principal}}</strong>.</p>
{{else}}<p><a href="{{.SignIn}}">Sign in</a></p>
{{end}}</body>
</html>
`))

// Landing serves the landing page at exactly "/". Principal, when set,
// names the principal the browser's session is bound to ("" for none).
func Landing(signIn string, principal func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data := struct{ SignIn, Principal string }{SignIn: signIn}
		if principal != nil {
			data.Principal = principal(r)
		}
		headers(w, "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
		w.WriteHeader(http.StatusOK)
		_ = landing.Execute(w, data)
	})
}

func headers(w http.ResponseWriter, csp string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// Device steps: sign in first, enter the code, confirm the request, or the
// outcome (done, or an error with its message).
const (
	DeviceSignIn  = "signin"
	DeviceEnter   = "enter"
	DeviceConfirm = "confirm"
	DeviceDone    = "done"
	DeviceError   = "error"
)

// DeviceView is one rendering of the /device page. The user code travels
// only in form bodies, never in a URL.
type DeviceView struct {
	Step      string
	Action    string // the form's action: the /device path
	SignIn    string // the sign-in URL, which returns to /device
	Principal string // the signed-in principal
	CSRF      string // the session's CSRF token
	UserCode  string // the code entered, carried to the confirm form
	Host      string // the device's host label
	Asked     string // the principal the device asks for
	Message   string
}

var device = assets.Page("device", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Sign in a device</h1>
{{if eq .Step "signin"}}<p>Sign in to approve a device, then enter the code it shows.</p>
<p><a href="{{.SignIn}}">Sign in</a></p>
{{else}}<p>Signed in as <strong>{{.Principal}}</strong>.</p>
{{if .Message}}<p role="status">{{.Message}}</p>
{{end}}{{if eq .Step "enter"}}<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>Code shown by the device <input name="user_code" autocomplete="off" autofocus required></label>
<button type="submit">Continue</button>
</form>
{{else if eq .Step "confirm"}}<p>The machine <strong>{{.Host}}</strong> asks to act as <strong>{{.Asked}}</strong>.</p>
<p>Approve it only if you started this sign-in on that machine.</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="user_code" value="{{.UserCode}}">
<button type="submit" name="decision" value="approve">Approve</button>
<button type="submit" name="decision" value="deny">Deny</button>
</form>
{{end}}{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

// deviceLayout frames the /device page: the shared header and footer
// (web/assets), with no navigation of its own.
var deviceLayout = assets.Layout{Title: "Satelle: sign in a device", Home: "/"}

// Device renders the /device page with status.
func Device(w http.ResponseWriter, status int, v DeviceView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = device.Execute(w, struct {
		Layout assets.Layout
		DeviceView
	}{deviceLayout, v})
}

// Static serves the shared assets under /static/ (assets.Handler).
func Static() http.Handler { return assets.Handler() }
