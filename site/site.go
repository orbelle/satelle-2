package site

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/orbelle/satelle/v2/web/assets"
)

// ServerSetting names the server's origin in satelle-site's environment.
const ServerSetting = "SATELLE_SITE_SERVER_URL"

const MachineSetting = "FLY_MACHINE_ID"

const HealthzPath = "/healthz"

type Healthz struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Machine string `json:"machine,omitempty"`
}

// InstallCommand installs the satelle CLI (the module's tags, Appendix J).
const InstallCommand = "go install github.com/orbelle/satelle/v2/cmd/satelle@latest"

// Repository is the source repository; DocsURL is its docs/ directory on
// the default branch.
const (
	Repository = assets.Repository
	DocsURL    = Repository + "/blob/main/docs/"
)

// CSP is every response's Content-Security-Policy: only same-origin
// scripts, styles, fonts and images, no form and no framing.
const CSP = assets.CSP + "; form-action 'none'"

func ServerURL(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%s is not set: give the server's origin, e.g. https://app.satelle.dev", ServerSetting)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%s %q must be an origin (scheme, host, optional port; no path)", ServerSetting, raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(u.Hostname())
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("%s %q must use HTTPS", ServerSetting, raw)
		}
	default:
		return "", fmt.Errorf("%s %q must use HTTPS", ServerSetting, raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// Config is satelle-site's configuration.
type Config struct {
	Server  string // SATELLE_SITE_SERVER_URL, checked by ServerURL
	Version string // the footer's version stamp
	Commit  string
	Machine string
}

// Paths returns the path of every page the site serves, in nav order.
func Paths() []string { return []string{"/", "/product", "/docs"} }

// page is one rendered page.
type page struct {
	status int
	body   []byte
}

func New(cfg Config) (http.Handler, error) {
	server, err := ServerURL(cfg.Server)
	if err != nil {
		return nil, err
	}
	pages := map[string]page{}
	render := func(path string, status int, t *template.Template, active, title string, data map[string]any) error {
		data["Layout"] = layout(server, cfg.Version, active, title)
		data["Server"] = server
		var b bytes.Buffer
		if err := t.Execute(&b, data); err != nil {
			return fmt.Errorf("render %s: %w", path, err)
		}
		pages[path] = page{status: status, body: b.Bytes()}
		return nil
	}
	if err := errors.Join(
		render("/", http.StatusOK, landingPage, "", "Satelle: stop vibe coding at industrial scale", map[string]any{
			"Install": InstallCommand, "MCP": server + "/mcp", "SignIn": server + "/sign-in", "Repository": Repository,
		}),
		render("/product", http.StatusOK, productPage, "/product", "Satelle: how a factory works", map[string]any{}),
		render("/docs", http.StatusOK, docsPage, "/docs", "Satelle: docs", map[string]any{"DocsURL": DocsURL, "Docs": repoDocs}),
		render("", http.StatusNotFound, notFoundPage, "", "Satelle: not found", map[string]any{}),
	); err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	health, err := json.Marshal(Healthz{Status: "ok", Name: "satelle-site", Version: cfg.Version, Commit: cfg.Commit, Machine: strings.TrimSpace(cfg.Machine)})
	if err != nil {
		return nil, err
	}
	health = append(health, '\n')
	mux.HandleFunc("GET "+HealthzPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(health)
	})
	mux.Handle("GET "+assets.Prefix, assets.Handler())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p, ok := pages[r.URL.Path]
		if !ok {
			p = pages[""]
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=300")
		h.Set("Content-Length", fmt.Sprint(len(p.body)))
		w.WriteHeader(p.status)
		if r.Method == http.MethodGet {
			_, _ = w.Write(p.body)
		}
	})
	return secure(mux), nil
}

// secure sets the headers every response carries, pages, files and
// /healthz alike.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", CSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// layout is the shared header and footer's data for a page; active is the
// nav link the page belongs to.
func layout(server, version, active, title string) assets.Layout {
	nav := []assets.Link{
		{Href: "/product", Label: "Product"},
		{Href: "/docs", Label: "Docs"},
		{Href: Repository, Label: "GitHub"},
		{Href: server + "/sign-in", Label: "Sign in"},
	}
	for i := range nav {
		nav[i].Active = nav[i].Href == active
	}
	return assets.Layout{Title: title, Home: "/", Nav: nav, Version: version}
}

// repoDocs are the repository documents the docs pages link.
var repoDocs = []struct{ File, About string }{
	{"RUN.md", "running a factory, installing a release and publishing one"},
	{"HOSTING.md", "hosting the server, the hub and the site"},
	{"SPEC.md", "the specification: the behaviours Satelle must show"},
}
