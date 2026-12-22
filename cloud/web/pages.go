package web

import (
	"bytes"
	"net/http"
	"net/url"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/web/assets"
)

type view struct {
	Page      string
	Session   *session
	Text      string
	Factories []cloud.Factory
	Machine   string
	Word      string
	Approved  bool

	Layout assets.Layout
}

func (v view) Form() string { return v.Session.form() }

func (view) SignIn() string { return signInPath }

func (view) SignOut() string { return signOutPath }

func (view) Device() string { return devicePath }

func (view) Events(factory string) string {
	return eventsPath + "?" + url.Values{"factory": {factory}}.Encode()
}

func (view) Time(at time.Time) string {
	if at.IsZero() {
		return "not known"
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

var pages = assets.Page("page", `{{template "head" .Layout}}
<body class="server">
{{template "header" .Layout}}
<main class="page">
{{if eq .Page "out"}}<h1>Satelle</h1>
<p>Sign in to see your factories.</p>
<p><a class="button primary" href="{{.SignIn}}">Sign in</a></p>
{{else if eq .Page "fault"}}<h1>That did not work</h1>
<p>{{.Text}}</p>
<p><a href="/">Start page</a> <a href="{{.SignIn}}">Sign in</a></p>
{{else if eq .Page "factories"}}<h1>Factories</h1>
{{if .Factories}}<div class="table-scroll"><table>
<thead><tr><th>Factory</th><th>Last event</th><th>Events</th></tr></thead>
<tbody>{{range .Factories}}<tr><td>{{.Name}}</td><td>{{$.Time .Last}}</td><td><a href="{{$.Events .Name}}">{{.Events}}</a></td></tr>
{{end}}</tbody></table></div>
{{else}}<p>No factory has joined yet. In a factory, run <code>satelle join</code>.</p>
{{end}}{{else if eq .Page "device"}}<h1>Sign a machine in</h1>
<form method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}">
<p><label>The code that the machine shows <input name="user_code" autocomplete="off" autofocus required></label></p>
<button type="submit">Go on</button></form>
{{else if eq .Page "confirm"}}<h1>Sign {{.Machine}} in?</h1>
<p>The machine <strong>{{.Machine}}</strong> asks to act for {{.Session.Principal}}. Approve it only if you started this yourself.</p>
<form method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}"><input type="hidden" name="user_code" value="{{.Word}}">
<button type="submit" name="decision" value="approve">Approve</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{else if eq .Page "decided"}}<h1>{{if .Approved}}{{.Machine}} is signed in{{else}}{{.Machine}} was refused{{end}}</h1>
<p>You can close this page.</p>
{{end}}{{with .Session}}<form method="post" action="{{$.SignOut}}"><input type="hidden" name="form" value="{{$.Form}}">
<p>Signed in as {{.Principal}}. <button type="submit">Sign out</button></p></form>
{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func (w *web) show(out http.ResponseWriter, status int, v view) error {
	v.Layout = assets.Layout{Title: "Satelle", Home: "/", Nav: []assets.Link{{Href: w.Site, Label: "About"}}, Version: w.Version, Styles: []string{"css/server.css"}}
	var body bytes.Buffer
	if err := pages.Execute(&body, v); err != nil {
		return err
	}
	h := out.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", assets.CSP+"; form-action 'self'")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if w.secure() {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	out.WriteHeader(status)
	out.Write(body.Bytes())
	return nil
}

func (w *web) fault(out http.ResponseWriter, _ *http.Request, f cloud.Fault) {
	if err := w.show(out, f.Status, view{Page: "fault", Text: f.Text}); err != nil {
		w.Log.Print(err)
	}
}
