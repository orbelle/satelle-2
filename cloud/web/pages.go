package web

import (
	"bytes"
	"net/http"
	"net/url"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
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
	AsDevice  bool

	Layout assets.Layout
}

func (v view) Form() string { return v.Session.form() }

func (view) SignIn() string { return signInPath }

func (view) Device() string { return devicePath }

func (view) Address(factory string) string { return pages.Address(factory) }

func (view) Events(factory string) string {
	return eventsPath + "?" + url.Values{"factory": {factory}}.Encode()
}

func (view) Time(at time.Time) string {
	if at.IsZero() {
		return "not known"
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

var templates = assets.Page("page", `{{template "top" .}}
{{if eq .Page "out"}}<h1>Satelle</h1>
<p>Sign in to see your factories.</p>
<p><a class="button primary" href="{{.SignIn}}">Sign in</a></p>
{{else if eq .Page "fault"}}<h1>That did not work</h1>
<p>{{.Text}}</p>
<p><a href="/">Start page</a>{{if not .Session}} <a href="{{.SignIn}}">Sign in</a>{{end}}</p>
{{else if eq .Page "factories"}}<h1>Factories</h1>
{{if .Factories}}<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Factory</th><th scope="col">Last event</th><th scope="col">Events</th></tr></thead>
<tbody>{{range .Factories}}<tr><td><a href="{{$.Address .Name}}">{{.Name}}</a></td><td data-label="Last event">{{$.Time .Last}}</td><td data-label="Events"><a href="{{$.Events .Name}}">{{.Events}}</a></td></tr>
{{end}}</tbody></table></section>
{{else}}<p>No factory has joined yet. In a factory, run <code>satelle join</code>.</p>
{{end}}{{else if eq .Page "device"}}<h1>Sign a machine in</h1>
<form class="filters" method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}">
<label>The code that the machine shows <input name="user_code" autocomplete="off" autofocus required></label>
<button type="submit">Go on</button></form>
{{else if eq .Page "confirm"}}<h1>Sign {{.Machine}} in?</h1>
<p>The machine <strong>{{.Machine}}</strong> asks to act for {{.Session.Principal}}{{if .AsDevice}}, as a device that is only there to work{{end}}. Approve it only if you started this yourself.</p>
<form method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}"><input type="hidden" name="user_code" value="{{.Word}}">
<button type="submit" name="decision" value="approve">Approve</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{else if eq .Page "decided"}}<h1>{{if .Approved}}{{.Machine}} is signed in{{else}}{{.Machine}} was refused{{end}}</h1>
<p>You can close this page.</p>
{{end}}{{template "bottom" .}}`)

func (w *web) layout(s *session) assets.Layout {
	l := assets.Layout{Title: "Satelle", Home: "/", Nav: []assets.Link{{Href: "/", Label: "Start page"}, {Href: w.Site, Label: "About"}}, Version: w.Version, Styles: []string{"css/pages.css"}}
	if s != nil {
		l.Account = &assets.Account{Name: s.Principal, SignOut: signOutPath, Form: s.form()}
	}
	return l
}

func (w *web) strict(out http.ResponseWriter) {
	if w.secure() {
		out.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
}

func (w *web) show(out http.ResponseWriter, status int, v view) error {
	v.Layout = w.layout(v.Session)
	var body bytes.Buffer
	if err := templates.Execute(&body, v); err != nil {
		return err
	}
	h := out.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", assets.CSP+"; form-action 'self'")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.strict(out)
	out.WriteHeader(status)
	out.Write(body.Bytes())
	return nil
}

func (w *web) fault(out http.ResponseWriter, r *http.Request, f cloud.Fault) {
	if err := w.show(out, f.Status, view{Page: "fault", Session: sessionOf(r.Context()), Text: f.Text}); err != nil {
		w.Log.Print(err)
	}
}
