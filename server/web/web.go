// Package web is satelle-server's pages (SPEC 17.3, 17.4.2): the signed-out
// page, sign-out, the account's connections, and the /device and /invite
// pages, all rendered with the layout partials shared with satelle-site
// (web/assets); Static serves their files.
package web

import (
	"html/template"
	"net/http"

	"github.com/orbelle/satelle/v2/web/assets"
)

const ServerStyles = "css/server.css"

const (
	frameStart = `{{template "head" .Layout}}
<body class="server">
{{template "header" .Layout}}
<main class="page"{{template "main-data" .}}>
`
	frameEnd = `</main>
{{template "footer" .Layout}}
</body>
</html>
{{define "main-data"}}{{end}}{{define "value"}}{{if .}}{{.}}{{else}}<span class="empty">-</span>{{end}}{{end}}`
)

func page(name, text string) *template.Template {
	return assets.Page(name, frameStart+text+frameEnd)
}

func headers(w http.ResponseWriter, csp string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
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
	SignedIn  bool
	Action    string // the form's action: the /device path
	SignIn    string // the sign-in URL, which returns to /device
	Principal string // the signed-in principal
	CSRF      string // the session's CSRF token
	UserCode  string // the code entered, carried to the confirm form
	Host      string // the device's host label
	Asked     string // the principal the device asks for
	Message   string
}

var device = page("device", `<h1>Sign in a device</h1>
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
{{end}}{{end}}`)

// Device renders the /device page with status.
func Device(w http.ResponseWriter, status int, v DeviceView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = device.Execute(w, struct {
		Layout assets.Layout
		DeviceView
	}{layout(w, "Satelle: sign in a device", v.SignedIn, ""), v})
}

// Static serves the shared assets under /static/ (assets.Handler).
func Static() http.Handler { return assets.Handler() }
