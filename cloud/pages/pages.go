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
	Events(ctx context.Context, factory string, after uint64, each func(ledger.Event) error) error
	Hosts(ctx context.Context, factory string) ([]cloud.Host, error)
	Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error)
	Send(ctx context.Context, factory string, a cloud.Act) error
	TakeBack(ctx context.Context, factory, act string) error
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
	Kept = 384 << 20

	rows  = 100
	some  = 25
	brief = 300
	batch = 500
	life  = 30 * time.Minute
)

type handler struct {
	source Source
	site   Site
	most   int64
	mu     sync.Mutex
	kept   map[Factory]*kept
	turn   uint64
}

type page struct {
	assets.Layout
	Name    string
	Base    string
	Status  status
	Hosts   []cloud.Host
	Content any
	applied engine.Applied
	state   engine.State
	settled map[string]ledger.Event
	acts    []cloud.Act
	who     engine.Actor
	named   bool
}

type work struct {
	Page  page
	Empty string
	listing
}

func (p page) Work(l listing, empty string) work { return work{p, empty, l} }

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

func New(source Source, site Site, most int64) http.Handler {
	h := &handler{source: source, site: site, most: most, kept: map[Factory]*kept{}}
	mux := http.NewServeMux()
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"{factory}/{$}", h.page("overview", overview))
	mux.HandleFunc("GET "+Root+"{factory}/needs", h.page("needs", needs))
	mux.HandleFunc("GET "+Root+"{factory}/stories", h.page("stories", stories))
	mux.HandleFunc("GET "+Root+"{factory}/stories/{item}", h.page("story", story))
	mux.HandleFunc("GET "+Root+"{factory}/acts/{act}", h.page("act", act))
	mux.HandleFunc("POST "+Root+"{factory}/acts/{act}", h.change(h.send))
	mux.HandleFunc("POST "+Root+"{factory}/acts/{act}/back", h.change(h.takeBack))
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
	h.turn++
	k.used = h.turn
	k.users++
	return k
}

func (h *handler) release(k *kept) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k.users--
	h.trim()
}

func (h *handler) grow(k *kept) func(int64) {
	return func(size int64) {
		h.mu.Lock()
		defer h.mu.Unlock()
		k.size += size
		h.trim()
	}
}

func (h *handler) trim() {
	for {
		var oldest Factory
		var first *kept
		size := int64(0)
		for f, k := range h.kept {
			size += k.size
			if k.users == 0 && (first == nil || k.used < first.used) {
				oldest, first = f, k
			}
		}
		if size <= h.most || first == nil {
			return
		}
		first.idle.Stop()
		delete(h.kept, oldest)
	}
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
		content = append(content, h.listed(r, f))
	}
	body, err := render("factories", page{Layout: h.layout(r, "Factories"), Content: content})
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	answer(w, r, body)
}

func (h *handler) listed(r *http.Request, f Factory) listed {
	k := h.keep(f)
	defer h.release(k)
	k.mu.Lock()
	defer k.mu.Unlock()
	err := k.refresh(r.Context(), h.source, h.grow(k))
	return listed{f, Address(f.ID), len(k.status.Person), err != nil}
}

func (h *handler) find(r *http.Request) (Factory, error) {
	list, err := h.source.Factories(r.Context())
	if err != nil {
		return Factory{}, err
	}
	i := slices.IndexFunc(list, func(f Factory) bool { return f.ID == r.PathValue("factory") })
	if i < 0 {
		return Factory{}, ErrNotFound
	}
	return list[i], nil
}

func (h *handler) page(template string, build build) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := h.find(r)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		k := h.keep(f)
		defer h.release(k)
		body, waits, err := k.page(h, f, template, build, r)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		if template == "act" && waits {
			w.Header().Set("Refresh", again)
		}
		answer(w, r, body)
	}
}

func (k *kept) page(h *handler, f Factory, template string, build build, r *http.Request) (body []byte, waits bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var p page
	var acts []cloud.Act
	for looked := false; ; looked = true {
		if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
			return nil, false, err
		}
		title, content, found := build(k, r)
		if !found {
			return nil, false, ErrNotFound
		}
		p = page{Layout: h.layout(r, title+" · "+f.Name), Name: f.Name, Base: Address(f.ID), Status: k.status, Content: content}
		if on, ok := content.(interface{ about() []string }); ok && !looked {
			if acts, err = h.source.Acts(r.Context(), f.ID, on.about()...); err != nil {
				return nil, false, err
			}
		}
		if looked || !later(acts, k.head) {
			break
		}
	}
	p.applied, p.state, p.settled, p.acts = k.applied, k.state, k.acts, acts
	if template == "act" && len(acts) == 0 {
		return nil, false, ErrNotFound
	}
	if p.Account != nil {
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	waits = p.waits()
	if template == "overview" || waits {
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
	body, err = render(template, p)
	return body, waits, err
}

func Address(factory string) string { return cloud.PageOf(factory) }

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
