package web

import (
	"net/http"

	"github.com/orbelle/satelle/v2/web/assets"
)

type ConsentView struct {
	Action       string
	CSRF         string
	Consent      string
	Client       string
	ClientID     string
	RedirectHost string
	Scopes       []string
	Factories    []string
}

var consent = assets.Page("consent", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Allow an AI client</h1>
<p>The client <strong>{{if .Client}}{{.Client}}{{else}}{{.ClientID}}{{end}}</strong> (unverified) asks to reach your factories. It returns to <strong>{{.RedirectHost}}</strong> (unverified): allow it only if you started this connection from that client.</p>
<p>Client id: <code>{{.ClientID}}</code></p>
<p>Scope: {{range $i, $s := .Scopes}}{{if $i}}, {{end}}<code>{{$s}}</code>{{end}}</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="consent" value="{{.Consent}}">
{{if .Factories}}<fieldset>
<legend>Factories it may reach</legend>
{{range .Factories}}<label><input type="checkbox" name="factory" value="{{.}}"> {{.}}</label>
{{end}}</fieldset>
<button type="submit" name="decision" value="allow">Allow</button>
{{else}}<p>This account is bound in no factory as a person, so nothing can be granted.</p>
{{end}}<button type="submit" name="decision" value="deny">Deny</button>
</form>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func Consent(w http.ResponseWriter, status int, redirectOrigin string, v ConsentView) {
	csp := assets.CSP + "; form-action 'self'"
	if redirectOrigin != "" {
		csp += " " + redirectOrigin
	}
	headers(w, csp)
	w.WriteHeader(status)
	_ = consent.Execute(w, struct {
		Layout assets.Layout
		ConsentView
	}{layout("Satelle: allow an AI client", true, ""), v})
}

var oauthError = assets.Page("oauth-error", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Authorization refused</h1>
<p role="alert">{{.Message}}</p>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func OAuthError(w http.ResponseWriter, status int, message string) {
	headers(w, assets.CSP)
	w.WriteHeader(status)
	_ = oauthError.Execute(w, struct {
		Layout  assets.Layout
		Message string
	}{layout("Satelle: authorization refused", false, ""), message})
}
