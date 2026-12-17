package web

import (
	"net/http"

	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	InviteSignIn = "signin"
	InviteEnter  = "enter"
	InviteDone   = "done"
	InviteError  = "error"
)

type InviteView struct {
	Step      string
	Action    string
	SignIn    string
	Principal string
	CSRF      string
	Message   string
}

var invite = assets.Page("invite", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Join a factory</h1>
{{if eq .Step "signin"}}<p>Sign in with your own account, then enter the invitation code the owner gave you.</p>
<p><a href="{{.SignIn}}">Sign in</a></p>
{{else}}{{if .Principal}}<p>Signed in as <strong>{{.Principal}}</strong>.</p>
{{else}}<p>Signed in. This account is not yet a member of this factory.</p>
{{end}}{{if .Message}}<p role="status">{{.Message}}</p>
{{end}}{{if eq .Step "enter"}}<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>Invitation code <input name="code" autocomplete="off" autofocus required></label>
<button type="submit">Join</button>
</form>
{{end}}{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

var inviteLayout = assets.Layout{Title: "Satelle: join a factory", Home: "/"}

func Invite(w http.ResponseWriter, status int, v InviteView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = invite.Execute(w, struct {
		Layout assets.Layout
		InviteView
	}{inviteLayout, v})
}
