package pages

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type Factory struct {
	ID   string
	Name string
}

type Source interface {
	Factories(ctx context.Context) ([]Factory, error)
	Events(ctx context.Context, factory string, after uint64) ([]ledger.Event, error)
}

//go:embed pages.html
var text string

var templates = assets.Page("pages", text)

const (
	root = "/f/"
	rows = 100
)

type handler struct {
	source Source
	mu     sync.Mutex
	kept   map[string]*kept
}

type page struct {
	assets.Layout
	Name    string
	Base    string
	Status  status
	Content any
	state   engine.State
}

type work struct {
	Page  page
	Lines []line
	Empty string
}

func (p page) Work(lines []line, empty string) work { return work{p, lines, empty} }

func (p page) Title(id string) string {
	if it := p.state.Items[id]; it != nil && it.Title != "" {
		return it.Title
	}
	return id
}

func (p page) Story(id string) string { return p.Base + "stories/" + url.PathEscape(id) }

type build func(k *kept, r *http.Request) (title string, content any, found bool)

func New(source Source) http.Handler {
	h := &handler{source: source, kept: map[string]*kept{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+root+"{$}", h.factories)
	mux.HandleFunc("GET "+root+"{factory}/{$}", h.page("overview", overview))
	mux.HandleFunc("GET "+root+"{factory}/needs", h.page("needs", needs))
	mux.HandleFunc("GET "+root+"{factory}/stories", h.page("stories", stories))
	mux.HandleFunc("GET "+root+"{factory}/stories/{item}", h.page("story", story))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", assets.CSP+"; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "private, no-cache")
		mux.ServeHTTP(w, r)
	})
}

func (h *handler) keep(id string) *kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.kept[id] == nil {
		h.kept[id] = newKept(id)
	}
	return h.kept[id]
}

type listed struct {
	Factory
	Href  string
	Needs int
	Fault bool
}

func (h *handler) factories(w http.ResponseWriter, r *http.Request) {
	list, err := h.source.Factories(r.Context())
	if err != nil {
		unreadable(w)
		return
	}
	var content []listed
	for _, f := range list {
		k := h.keep(f.ID)
		k.mu.Lock()
		err := k.refresh(r.Context(), h.source)
		content = append(content, listed{f, base(f.ID), len(k.status.Person), err != nil})
		k.mu.Unlock()
	}
	body, err := render("factories", page{Layout: layout("Factories"), Content: content})
	if err != nil {
		unreadable(w)
		return
	}
	answer(w, r, tagOf(body), body)
}

func (h *handler) page(template string, build build) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := h.source.Factories(r.Context())
		if err != nil {
			unreadable(w)
			return
		}
		i := slices.IndexFunc(list, func(f Factory) bool { return f.ID == r.PathValue("factory") })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		tag, body, found, err := h.keep(list[i].ID).page(h.source, list[i], template, build, r)
		switch {
		case err != nil:
			unreadable(w)
		case !found:
			http.NotFound(w, r)
		default:
			answer(w, r, tag, body)
		}
	}
}

func (k *kept) page(source Source, f Factory, template string, build build, r *http.Request) (tag string, body []byte, found bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(r.Context(), source); err != nil {
		return "", nil, false, err
	}
	address := f.Name + " " + r.URL.RequestURI()
	if tag := k.tags[address]; tag != "" && matches(r, tag) {
		return tag, nil, true, nil
	}
	title, content, found := build(k, r)
	if !found {
		return "", nil, false, nil
	}
	p := page{Layout: layout(title + " · " + f.Name), Name: f.Name, Base: base(f.ID), Status: k.status, Content: content, state: k.state}
	count := "none"
	if n := len(k.status.Person); n != 0 {
		count = strconv.Itoa(n)
	}
	p.Nav = []assets.Link{
		{Href: p.Base, Label: "Overview", Active: template == "overview"},
		{Href: p.Base + "needs", Label: "Needs You: " + count, Active: template == "needs"},
		{Href: p.Base + "stories", Label: "Stories", Active: template == "stories"},
	}
	if body, err = render(template, p); err != nil {
		return "", nil, false, err
	}
	tag = tagOf(body)
	k.tags[address] = tag
	return tag, body, true, nil
}

func base(factory string) string { return root + url.PathEscape(factory) + "/" }

func layout(title string) assets.Layout {
	return assets.Layout{Title: title, Home: root, Styles: []string{"css/pages.css"}}
}

func render(template string, p page) ([]byte, error) {
	var b bytes.Buffer
	err := templates.ExecuteTemplate(&b, template, p)
	return b.Bytes(), err
}

func tagOf(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func matches(r *http.Request, tag string) bool {
	return strings.Contains(r.Header.Get("If-None-Match"), tag)
}

func answer(w http.ResponseWriter, r *http.Request, tag string, body []byte) {
	w.Header().Set("ETag", tag)
	if matches(r, tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(body)
}

func unreadable(w http.ResponseWriter) {
	http.Error(w, "the ledger cannot be read now", http.StatusInternalServerError)
}
