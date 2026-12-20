package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	InfoPath       = "/v1/info"
	HubName        = "satelle-hub"
	CommitHeader   = "Satelle-Commit"
	CommandsHeader = "Satelle-Commands"
)

func serveHealth(b web.Build) http.HandlerFunc {
	commands := strconv.Itoa(hub.CommandSet)
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set(CommitHeader, b.Commit)
		h.Set(CommandsHeader, commands)
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	}
}

type Info struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

func serveInfo(name string, b web.Build) http.HandlerFunc {
	body, _ := json.Marshal(Info{Name: name, Version: b.Version, Commit: b.Commit})
	body = append(body, '\n')
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)
	}
}
