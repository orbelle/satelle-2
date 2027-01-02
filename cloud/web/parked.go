package web

import (
	"io"
	"net/http"
	"strings"
)

const isParked = "Satelle 1.x is parked, and "

func (s Site) Elsewhere(name string) bool {
	return among(s.web.Leads, secured(name)) || among(s.web.Ended, secured(name))
}

func (w *web) wasOne() bool { return len(w.Leads)+len(w.Ended) != 0 }

func (w *web) parked(next http.Handler) http.Handler {
	if !w.wasOne() {
		return next
	}
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		switch at := secured(r.Host); {
		case among(w.Leads, at):
			http.Redirect(out, r, w.Base+r.URL.RequestURI(), http.StatusFound)
		case among(w.Ended, at):
			gone(out, "this address has ended.")
		default:
			next.ServeHTTP(out, r)
		}
	})
}

func (w *web) past(next http.Handler) http.Handler {
	if !w.wasOne() {
		return next
	}
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		leads := func(path string) { http.Redirect(out, r, w.Base+path, http.StatusFound) }
		path := r.URL.Path
		begins := func(with string) bool { return strings.HasPrefix(path, with) }
		switch {
		case path == "/app/github/installed":
			gone(out, "the page that its GitHub App led to has ended.")
		case path == "/app", begins("/app/"), path == "/logout":
			leads(homePath)
		case path == "/login":
			leads(signInPath)
		case path == "/github/webhook":
			gone(out, "its GitHub webhook has ended.")
		case begins("/d/"):
			gone(out, "its links to shared documents have ended.")
		case begins("/invites/"):
			gone(out, "its invitations have ended.")
		case path == resourcePath+"/api":
			gone(out, "its API has ended.")
		case begins("/satelle."), begins("/satelleserver."):
			gone(out, "the calls of its program have ended.")
		default:
			next.ServeHTTP(out, r)
		}
	})
}

func gone(out http.ResponseWriter, what string) {
	out.Header().Set("Content-Type", "text/plain; charset=utf-8")
	out.Header().Set("X-Content-Type-Options", "nosniff")
	out.Header().Set("Cache-Control", "no-store")
	out.WriteHeader(http.StatusGone)
	io.WriteString(out, isParked+what+"\n")
}
