package web

import (
	"net/http"

	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	SignInPath      = "/sign-in"
	SignOutPath     = "/sign-out"
	ConnectionsPath = "/account/connections"
	FactoriesPath   = "/f"
)

func Nav(signedIn bool, active string) []assets.Link {
	if !signedIn {
		return []assets.Link{{Href: SignInPath, Label: "Sign in", Active: active == SignInPath}}
	}
	return []assets.Link{
		{Href: FactoriesPath, Label: "Factories", Active: active == FactoriesPath},
		{Href: ConnectionsPath, Label: "Connections", Active: active == ConnectionsPath},
		{Href: SignOutPath, Label: "Sign out", Active: active == SignOutPath},
	}
}

func layout(title string, signedIn bool, active string) assets.Layout {
	return assets.Layout{Title: title, Home: "/", Nav: Nav(signedIn, active)}
}

type HomeView struct {
	Site   string
	SignIn string
}

var home = assets.Page("home", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Satelle</h1>
<p>This server is the hub of a Satelle factory: people sign in here to see and act on its work.</p>
{{if .Site}}<p><a href="{{.Site}}">About Satelle</a></p>
{{end}}<p><a href="{{.SignIn}}">Sign in</a></p>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func Home(w http.ResponseWriter, status int, v HomeView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = home.Execute(w, struct {
		Layout assets.Layout
		HomeView
	}{layout("Satelle", false, ""), v})
}

type SignOutView struct {
	SignedIn bool
	Action   string
	CSRF     string
	SignIn   string
}

var signOut = assets.Page("sign-out", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Sign out</h1>
{{if .SignedIn}}<p>Sign this browser out of the server?</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit">Sign out</button>
</form>
{{else}}<p>This browser is not signed in.</p>
<p><a href="{{.SignIn}}">Sign in</a></p>
{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func SignOut(w http.ResponseWriter, status int, v SignOutView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = signOut.Execute(w, struct {
		Layout assets.Layout
		SignOutView
	}{layout("Satelle: sign out", v.SignedIn, SignOutPath), v})
}

type Connection struct {
	ID        string
	Kind      string
	Principal string
	Host      string
	Created   string
	LastUsed  string
	Client    string
	Factories string
	Scope     string
}

type ConnectionsView struct {
	Action      string
	CSRF        string
	Connections []Connection
	Confirm     *Connection
	Message     string
}

var connections = assets.Page("connections", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Your connections</h1>
{{if .Message}}<p role="status">{{.Message}}</p>
{{end}}{{with .Confirm}}<p>Revoke the {{.Kind}} connection of <strong>{{if .Client}}{{.Client}}{{else if .Host}}{{.Host}}{{else}}an unnamed host{{end}}</strong>, created {{.Created}}? Its next call is refused.</p>
<form method="post" action="{{$.Action}}">
<input type="hidden" name="csrf" value="{{$.CSRF}}">
<input type="hidden" name="grant" value="{{.ID}}">
<button type="submit">Revoke</button>
</form>
<p><a href="{{$.Action}}">Keep it</a></p>
{{else}}<p>The command-line, device and AI client sign-ins of this account. Revoking one refuses its next call.</p>
{{if .Connections}}<table>
<thead><tr><th>Kind</th><th>Host</th><th>Client</th><th>Factories</th><th>Scope</th><th>Acts as</th><th>Created</th><th>Last used</th><th></th></tr></thead>
<tbody>
{{range .Connections}}<tr><td>{{.Kind}}</td><td>{{.Host}}</td><td>{{.Client}}</td><td>{{.Factories}}</td><td>{{.Scope}}</td><td>{{.Principal}}</td><td>{{.Created}}</td><td>{{.LastUsed}}</td><td><a href="{{$.Action}}?revoke={{.ID}}">Revoke</a></td></tr>
{{end}}</tbody>
</table>
{{else}}<p>This account has no connections.</p>
{{end}}{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func Connections(w http.ResponseWriter, status int, v ConnectionsView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = connections.Execute(w, struct {
		Layout assets.Layout
		ConnectionsView
	}{layout("Satelle: your connections", true, ConnectionsPath), v})
}
