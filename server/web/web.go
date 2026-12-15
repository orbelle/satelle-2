// Package web is satelle-dev's public landing page (SPEC 17.3). It holds
// no other web UI.
package web

import (
	"html/template"
	"net/http"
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
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(http.StatusOK)
		_ = landing.Execute(w, data)
	})
}
