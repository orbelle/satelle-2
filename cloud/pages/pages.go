package pages

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type Factory struct {
	ID    string
	Name  string
	Owner string
}

type Source interface {
	Factories(ctx context.Context) ([]Factory, error)
	Events(ctx context.Context, factory string, after uint64) ([]ledger.Event, error)
	Hosts(ctx context.Context, factory string) ([]cloud.Host, error)
}

type Site struct {
	Layout func(r *http.Request) assets.Layout
	Fault  func(w http.ResponseWriter, r *http.Request, err error)
}

var ErrNotFound = errors.New("there is no such page")

//go:embed pages.html
var text string

var templates = assets.Page("pages", text)

const (
	Root = "/f/"
	rows = 100
	life = 30 * time.Minute
)

type handler struct {
	source Source
	site   Site
	mu     sync.Mutex
	kept   map[Factory]*kept
}

type page struct {
	assets.Layout
	Name    string
	Base    string
	Status  status
	Hosts   []cloud.Host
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

func (p page) On(worker string) string {
	for _, h := range p.Hosts {
		if h.Worker() == worker {
			return h.Name()
		}
	}
	return worker
}

func (p page) Does(h cloud.Host) []line {
	return slices.DeleteFunc(slices.Clone(p.Status.Runs), func(l line) bool { return l.Worker != h.Worker() })
}

func (p page) Story(id string) string { return p.Base + "stories/" + url.PathEscape(id) }

type build func(k *kept, r *http.Request) (title string, content any, found bool)

func New(source Source, site Site) http.Handler {
	h := &handler{source: source, site: site, kept: map[Factory]*kept{}}
	mux := http.NewServeMux()
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"{factory}/{$}", h.page("overview", overview))
	mux.HandleFunc("GET "+Root+"{factory}/needs", h.page("needs", needs))
	mux.HandleFunc("GET "+Root+"{factory}/stories", h.page("stories", stories))
	mux.HandleFunc("GET "+Root+"{factory}/stories/{item}", h.page("story", story))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", assets.CSP+"; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "private, no-cache")
		mux.ServeHTTP(w, r)
	})
}

func (h *handler) keep(f Factory) *kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.kept[f]
	if k == nil {
		k = newKept(f.ID)
		k.idle = time.AfterFunc(life, func() { h.drop(f, k) })
		h.kept[f] = k
	}
	k.idle.Reset(life)
	return k
}

func (h *handler) drop(f Factory, k *kept) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.kept[f] == k {
		delete(h.kept, f)
	}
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
		h.site.Fault(w, r, err)
		return
	}
	var content []listed
	for _, f := range list {
		k := h.keep(f)
		k.mu.Lock()
		err := k.refresh(r.Context(), h.source)
		content = append(content, listed{f, Address(f.ID), len(k.status.Person), err != nil})
		k.mu.Unlock()
	}
	body, err := render("factories", page{Layout: h.layout(r, "Factories"), Content: content})
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	answer(w, r, body)
}

func (h *handler) page(template string, build build) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := h.source.Factories(r.Context())
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		i := slices.IndexFunc(list, func(f Factory) bool { return f.ID == r.PathValue("factory") })
		if i < 0 {
			h.site.Fault(w, r, ErrNotFound)
			return
		}
		body, found, err := h.keep(list[i]).page(h, list[i], template, build, r)
		switch {
		case err != nil:
			h.site.Fault(w, r, err)
		case !found:
			h.site.Fault(w, r, ErrNotFound)
		default:
			answer(w, r, body)
		}
	}
}

func (k *kept) page(h *handler, f Factory, template string, build build, r *http.Request) (body []byte, found bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(r.Context(), h.source); err != nil {
		return nil, false, err
	}
	title, content, found := build(k, r)
	if !found {
		return nil, false, nil
	}
	p := page{Layout: h.layout(r, title+" · "+f.Name), Name: f.Name, Base: Address(f.ID), Status: k.status, Content: content, state: k.state}
	if template == "overview" {
		if p.Hosts, err = h.source.Hosts(r.Context(), f.ID); err != nil {
			return nil, false, err
		}
	}
	count := "none"
	if n := len(k.status.Person); n != 0 {
		count = strconv.Itoa(n)
	}
	p.Nav = append([]assets.Link{
		{Href: p.Base, Label: "Overview", Active: template == "overview"},
		{Href: p.Base + "needs", Label: "Needs You: " + count, Active: template == "needs"},
		{Href: p.Base + "stories", Label: "Stories", Active: template == "stories"},
	}, p.Nav...)
	if body, err = render(template, p); err != nil {
		return nil, false, err
	}
	return body, true, nil
}

func Address(factory string) string { return Root + url.PathEscape(factory) + "/" }

func (h *handler) layout(r *http.Request, title string) assets.Layout {
	l := h.site.Layout(r)
	l.Title = title
	return l
}

func render(template string, p page) ([]byte, error) {
	var b bytes.Buffer
	err := templates.ExecuteTemplate(&b, template, p)
	return b.Bytes(), err
}

func answer(w http.ResponseWriter, r *http.Request, body []byte) {
	sum := sha256.Sum256(body)
	tag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", tag)
	if strings.Contains(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(body)
}
