package web

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"html/template"
	"net/http"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blog"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	aboutPath   = "/about"
	installPath = "/install"
	docsPath    = "/docs"
	blogPath    = "/blog"
	feedPath    = "/blog/feed.xml"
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
	Posts      []blog.Post
	Post       blog.Post
	Text       template.HTML
}

func (public) InstallPage() string { return installPath }

func (public) BlogPage() string { return blogPath }

func (public) FeedPage() string { return feedPath }

func posts() []blog.Post {
	found, err := blog.Posts()
	if err != nil {
		panic(err)
	}
	return found
}

func at(p blog.Post) string { return blogPath + "/" + p.Slug }

type leaf struct{ before, header, after []byte }

func (w *web) newPublic() map[string]leaf {
	made := map[string]leaf{}
	type shown struct {
		path, canonical, title, description string
		post                                blog.Post
	}
	all := posts()
	list := []shown{
		{aboutPath, "/", "Satelle: you raise the story, satelle holds the gates", "Satelle runs a software factory from your own git repository. You write the workflow, agents or scripts do the work, and a story moves on only when its gates have passed.", blog.Post{}},
		{installPath, installPath, "Install Satelle", "Install Satelle on Linux or macOS or build it from source, update it, connect an AI client, and take a first story from satelle init to done.", blog.Post{}},
		{docsPath, docsPath, "Satelle documentation", "Where to read about Satelle: running a factory, the files it is made of, hosting a server, and the principles that define it.", blog.Post{}},
		{blogPath, blogPath, "Satelle blog", "What the makers of Satelle learned while building it and building with it.", blog.Post{}},
	}
	for _, p := range all {
		list = append(list, shown{at(p), at(p), p.Title + " — Satelle blog", p.Summary, p})
	}
	for _, p := range list {
		l := w.publicLayout(nil)
		l.Title, l.Description, l.Canonical, l.Picture = p.title, p.description, w.Base+p.canonical, w.Base+assets.Path("img/satelle.png")
		if p.path == blogPath || p.post.Slug != "" {
			l.Feed = w.Base + feedPath
		}
		var header, body bytes.Buffer
		if err := errors.Join(
			publicPages.ExecuteTemplate(&header, "header", l),
			publicPages.Execute(&body, public{p.path, installCommand, w.Base + mcpPath, assets.Repository, l, all, p.post, pages.Markdown(p.post.Text)}),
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
	paths := []string{"/", installPath, docsPath, blogPath}
	for _, p := range posts() {
		paths = append(paths, at(p))
	}
	for _, path := range paths {
		text += "<url><loc>" + w.Base + path + "</loc></url>\n"
	}
	return text + "</urlset>\n"
}

type feedLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

type feedEntry struct {
	Title   string   `xml:"title"`
	ID      string   `xml:"id"`
	Link    feedLink `xml:"link"`
	Updated string   `xml:"updated"`
	Summary string   `xml:"summary"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Links   []feedLink  `xml:"link"`
	Author  string      `xml:"author>name"`
	Updated string      `xml:"updated"`
	Entries []feedEntry `xml:"entry"`
}

func (w *web) feed() string {
	f := atomFeed{Title: "Satelle blog", ID: w.Base + blogPath, Author: "Satelle",
		Links: []feedLink{{"self", w.Base + feedPath}, {"alternate", w.Base + blogPath}}}
	for _, p := range posts() {
		address := w.Base + at(p)
		f.Entries = append(f.Entries, feedEntry{p.Title, address, feedLink{"alternate", address}, p.Date + "T00:00:00Z", p.Summary})
	}
	f.Updated = f.Entries[0].Updated
	text, err := xml.MarshalIndent(f, "", " ")
	if err != nil {
		panic(err)
	}
	return xml.Header + string(text) + "\n"
}
