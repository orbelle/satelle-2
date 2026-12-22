package pages

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
<<<<<<< HEAD
	"fmt"
=======
	"html/template"
>>>>>>> main
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type Factory struct {
	ID        string
	Name      string
	Owner     string
	Principal string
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

<<<<<<< HEAD
	rows    = 100
	some    = 25
	brief   = 300
	glimpse = 120
	batch   = 500
	life    = 30 * time.Minute
=======
	rows  = 100
	some  = 25
	brief = 300
	batch = 500
	life  = 30 * time.Minute
	limit = 300 << 10
	tags  = 1000
>>>>>>> main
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
<<<<<<< HEAD
	Content any
	view    *view
=======
	Hosts   []machine
	Agents  []agent
	Content any
	applied engine.Applied
	state   engine.State
	settled map[string]ledger.Event
	acts    []cloud.Act
	who     engine.Actor
	named   bool
	offers  offers
}

type machine struct {
	cloud.Host
	Role    string
	Program cloud.Compared
	Runs    []line
}

type agent struct {
	cloud.Agent
	On []on
}

type on struct {
	Machine string
	cloud.Agent
}

func machines(hosts []cloud.Host, runs []line) (all []machine) {
	for _, h := range hosts {
		m := machine{Host: h, Role: "stands by", Program: h.Compared(hosts)}
		switch {
		case h.Gone:
			m.Role = "gone"
		case h.Prime:
			m.Role = "orchestrates and works"
		case h.Serves:
			m.Role = "works"
		}
		for _, run := range runs {
			if !h.Gone && run.Worker == h.Worker() && !slices.ContainsFunc(m.Runs, func(l line) bool { return l.Item == run.Item }) {
				m.Runs = append(m.Runs, run)
			}
		}
		all = append(all, m)
	}
	return all
}

func agents(hosts []cloud.Host, now time.Time) (all []agent) {
	var from cloud.Host
	for _, h := range hosts {
		if h.Agents != nil && (from.Agents == nil || h.Prime || !from.Prime && h.Seen.After(from.Seen)) {
			from = h
		}
	}
	for _, a := range from.Agents {
		shown := agent{Agent: a}
		for _, h := range hosts {
			shown.On = append(shown.On, on{h.Name(), state(h, a, now)})
		}
		all = append(all, shown)
	}
	return all
}

func state(h cloud.Host, a cloud.Agent, now time.Time) cloud.Agent {
	i := slices.IndexFunc(h.Agents, func(n cloud.Agent) bool { return n.Name == a.Name })
	if i < 0 {
		return cloud.Agent{State: cloud.Unchecked}
	}
	n := h.Agents[i]
	if h.Gone || n.Program != a.Program || n.Model != a.Model || n.State == cloud.AtLimit && !n.Until.After(now) {
		return cloud.Agent{State: cloud.Unchecked, Checked: n.Checked}
	}
	return n
>>>>>>> main
}

func (p page) Title(id string) string { return p.view.title(id) }

func (p page) Story(id string) string { return p.view.story(id) }

type view struct {
	*kept
	base      string
	principal string
	item      string
	query     url.Values
	now       time.Time
	hosts     func() []cloud.Host
}

func (v *view) title(id string) string {
	if it := v.state.Items[id]; it != nil && it.Title != "" {
		return it.Title
	}
	return id
}

func (v *view) story(id string) string { return v.base + "stories/" + url.PathEscape(id) }

func (v *view) on(worker string) string {
	var id int64
	if _, err := fmt.Sscanf(worker, "host %d", &id); err != nil {
		return worker
	}
	return cloud.NameOf(v.hosts(), id)
}

<<<<<<< HEAD
type build func(v *view) (title string, content any, found bool)
=======
func (page) Markdown(text string) template.HTML { return markdown(text) }

func (p page) Story(id string) string { return p.Base + "stories/" + url.PathEscape(id) }

type build func(k *kept, r *http.Request) (title string, content any, found bool)
>>>>>>> main

func New(source Source, site Site, most int64) http.Handler {
	h := &handler{source: source, site: site, most: most, kept: map[Factory]*kept{}}
	mux := http.NewServeMux()
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"{factory}/{$}", h.page("overview", overview))
	mux.HandleFunc("GET "+Root+"{factory}/needs", h.page("needs", needs))
	mux.HandleFunc("GET "+Root+"{factory}/stories", h.page("stories", stories))
	mux.HandleFunc("GET "+Root+"{factory}/stories/{item}", h.page("story", story))
	mux.HandleFunc("POST "+Root+"{factory}/stories/{item}", h.write("story", story))
	mux.HandleFunc("GET "+Root+"{factory}/new", h.page("new", blank))
	mux.HandleFunc("POST "+Root+"{factory}/new", h.write("new", blank))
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
	f.Principal = ""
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
	answer(w, r, body, tagOf(body))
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
		body, tag, waits, err := k.page(h, f, template, build, r)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		if template == "act" && waits {
			w.Header().Set("Refresh", again)
		}
		answer(w, r, body, tag)
	}
}

func (k *kept) page(h *handler, f Factory, template string, build build, r *http.Request) (body []byte, tag string, waits bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
		return nil, "", false, err
	}
<<<<<<< HEAD
	var fault error
	v := &view{kept: k, base: Address(f.ID), principal: f.Principal, item: r.PathValue("item"), query: r.URL.Query(), now: time.Now(),
		hosts: sync.OnceValue(func() (hosts []cloud.Host) {
			hosts, fault = h.source.Hosts(r.Context(), f.ID)
			return hosts
		})}
	title, content, found := build(v)
	if fault != nil || !found {
		return nil, false, fault
	}
	p := page{Layout: h.layout(r, title+" · "+f.Name), Name: f.Name, Base: v.base, Status: k.status, Content: content, view: v}
=======
	l := h.layout(r, "")
	var hosts []cloud.Host
	if template == "overview" || template == "stories" {
		if hosts, err = h.source.Hosts(r.Context(), f.ID); err != nil {
			return nil, "", false, err
		}
	}
	asked, err := keyOf(l, r, hosts)
	if err != nil {
		return nil, "", false, err
	}
	if tag := k.sent[asked]; tag != "" && template == "stories" && holds(r, tag) {
		return nil, tag, false, nil
	}
	var title string
	var content any
	var acts []cloud.Act
	for {
		var found bool
		if title, content, found = build(k, r); !found {
			return nil, "", false, ErrNotFound
		}
		if on, ok := content.(interface{ about() []string }); ok {
			if acts, err = h.source.Acts(r.Context(), f.ID, on.about()...); err != nil {
				return nil, "", false, err
			}
			if template == "act" && len(acts) == 0 {
				return nil, "", false, ErrNotFound
			}
		}
		head := k.head
		if !later(acts, head) {
			break
		}
		if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
			return nil, "", false, err
		}
		if k.head == head {
			break
		}
	}
	l.Title = title + " · " + f.Name
	p := page{Layout: l, Name: f.Name, Base: Address(f.ID), Status: k.status, Content: content,
		applied: k.applied, state: k.state, settled: k.acts, acts: acts, offers: k.known}
	if p.Account != nil {
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	if waits = p.waits(); waits {
		if hosts, err = h.source.Hosts(r.Context(), f.ID); err != nil {
			return nil, "", false, err
		}
	}
	p.Hosts, p.Agents = machines(hosts, k.status.Runs), agents(hosts, time.Now())
>>>>>>> main
	count := "none"
	if n := len(k.status.Person); n != 0 {
		count = strconv.Itoa(n)
	}
	p.Nav = append([]assets.Link{
		{Href: p.Base, Label: "Overview", Active: template == "overview"},
		{Href: p.Base + "needs", Label: "Needs You: " + count, Active: template == "needs"},
		{Href: p.Base + "stories", Label: "Stories", Active: template == "stories" || template == "new"},
	}, p.Nav...)
	body, err = render(template, p)
	if l, ok := content.(*list); ok && err == nil && len(body) > limit {
		l.Short = true
		body, err = render(template, p)
	}
	if err != nil {
		return nil, "", false, err
	}
	tag = tagOf(body)
	if template == "stories" {
		if len(k.sent) >= tags {
			clear(k.sent)
		}
		k.sent[asked] = tag
	}
	return body, tag, waits, nil
}

func keyOf(l assets.Layout, r *http.Request, hosts []cloud.Host) ([32]byte, error) {
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = h.Name()
	}
	data, err := json.Marshal([]any{l, r.URL.Path, r.URL.RawQuery, names})
	return sha256.Sum256(data), err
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

func tagOf(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func holds(r *http.Request, tag string) bool {
	return strings.Contains(r.Header.Get("If-None-Match"), tag)
}

func answer(w http.ResponseWriter, r *http.Request, body []byte, tag string) {
	w.Header().Set("ETag", tag)
	if holds(r, tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(body)
}
