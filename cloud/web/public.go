package web

import (
	"bytes"
	_ "embed"
	"errors"
	"net/http"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	aboutPath   = "/about"
	installPath = "/install"
	docsPath    = "/docs"
	robotsPath  = "/robots.txt"
	sitemapPath = "/sitemap.xml"

	installCommand = "curl -fsSL " + assets.Repository + "/releases/latest/download/" + release.Installer + " | sh"
)

//go:embed public.html
var publicText string

var publicPages = assets.Page("public", publicText)

type public struct {
	Page       string
	Install    string
	Client     string
	Repository string
	Layout     assets.Layout
}

func (public) InstallPage() string { return installPath }

type leaf struct{ before, header, after []byte }

func (w *web) newPublic() map[string]leaf {
	made := map[string]leaf{}
	for _, p := range []struct{ path, canonical, title, description string }{
		{aboutPath, "/", "Satelle: you raise the story, satelle holds the gates", "Satelle runs a software factory from your own git repository. You write the workflow, agents or scripts do the work, and a story moves on only when its gates have passed."},
		{installPath, installPath, "Install Satelle", "Install Satelle on Linux or macOS or build it from source, update it, connect an AI client, and take a first story from satelle init to done."},
		{docsPath, docsPath, "Satelle documentation", "Where to read about Satelle: running a factory, the files it is made of, hosting a server, and the principles that define it."},
	} {
		l := w.publicLayout(nil)
		l.Title, l.Description, l.Canonical, l.Picture = p.title, p.description, w.Base+p.canonical, w.Base+assets.Path("img/satelle.png")
		var header, body bytes.Buffer
		if err := errors.Join(
			publicPages.ExecuteTemplate(&header, "header", l),
			publicPages.Execute(&body, public{p.path, installCommand, w.Base + mcpPath, assets.Repository, l}),
		); err != nil {
			panic(err)
		}
		before, after, found := bytes.Cut(body.Bytes(), header.Bytes())
		if !found {
			panic("the page " + p.path + " does not hold its header")
		}
		made[p.path] = leaf{before, header.Bytes(), after}
	}
	return made
}

func (w *web) publicLayout(s *session) assets.Layout {
	l := w.layout(s)
	l.Styles = append(l.Styles, "css/site.css")
	if s != nil {
		l.Nav, l.GitHub, l.Last = visitorNav, true, assets.Link{Href: pages.Root, Label: "Factories"}
	}
	return l
}

func (w *web) public(path string) service.Do {
	return func(out http.ResponseWriter, r *http.Request) error {
		s, err := w.session(r)
		if err == nil {
			return w.showPublic(out, r, path, &s)
		}
		if !errors.Is(err, cloud.ErrNotFound) {
			w.Log.Printf("%s is shown as to a visitor: %v", path, err)
		}
		return w.showPublic(out, r, path, nil)
	}
}

func (w *web) showPublic(out http.ResponseWriter, r *http.Request, path string, s *session) error {
	page, cache := w.made[path], "no-store"
	if w.get(r, "session") == "" {
		cache = "private, max-age=300"
	}
	if s != nil {
		var header bytes.Buffer
		if err := publicPages.ExecuteTemplate(&header, "header", w.publicLayout(s)); err != nil {
			return err
		}
		page.header = header.Bytes()
	}
	out.Header().Set("Vary", "Cookie")
	w.send(out, http.StatusOK, "", cache, page.before, page.header, page.after)
	return nil
}

func plain(kind, text string) http.HandlerFunc {
	return func(out http.ResponseWriter, _ *http.Request) {
		out.Header().Set("Content-Type", kind)
		out.Header().Set("X-Content-Type-Options", "nosniff")
		out.Header().Set("Cache-Control", "public, max-age=300")
		out.Write([]byte(text))
	}
}

func (w *web) robots() string {
	return "User-agent: *\nAllow: /\n\nSitemap: " + w.Base + sitemapPath + "\n"
}

func (w *web) sitemap() string {
	text := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n"
	for _, path := range []string{"/", installPath, docsPath} {
		text += "<url><loc>" + w.Base + path + "</loc></url>\n"
	}
	return text + "</urlset>\n"
}
