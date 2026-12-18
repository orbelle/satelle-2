package web

import (
	"cmp"
	"net/http"
)

const ServerName = "satelle-server"

const DevVersion = "dev"

type Build struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

func (b Build) Resolved() Build {
	return Build{Version: cmp.Or(b.Version, DevVersion), Commit: b.Commit}
}

func (b Build) ShortCommit() string {
	return b.Commit[:min(len(b.Commit), 7)]
}

func (b Build) Stamp() string {
	s := ServerName + " " + b.Resolved().Version
	if c := b.ShortCommit(); c != "" {
		s += " " + c
	}
	return s
}

type buildWriter struct {
	http.ResponseWriter
	build Build
}

func (w buildWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func WithBuild(h http.Handler, b Build) http.Handler {
	r := b.Resolved()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		h.ServeHTTP(buildWriter{w, r}, req)
	})
}

func BuildOf(w http.ResponseWriter) Build {
	for {
		if bw, ok := w.(buildWriter); ok {
			return bw.build
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return Build{}.Resolved()
		}
		w = u.Unwrap()
	}
}
