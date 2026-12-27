package pages

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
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
	Ledger(ctx context.Context, factory string, span ledger.Span, most int, each func(ledger.Event) bool) error
	Picked(ctx context.Context, factory string, sequences []uint64) ([]ledger.Event, error)
	Hosts(ctx context.Context, factory string) ([]cloud.Host, error)
	Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error)
	Send(ctx context.Context, factory string, a cloud.Act) error
	Files(ctx context.Context) []ledger.Attachment
	Keep(ctx context.Context, factory string) error
	Detached(ctx context.Context, factory string) ([]cloud.Detached, error)
	Detach(ctx context.Context, factory string, a cloud.Act, act string, n int, sum string) error
	TakeBack(ctx context.Context, factory, act string) error
	Look(ctx context.Context, factory string) func(context.Context) (Seen, error)
	LookAll(ctx context.Context) func(context.Context) (Seen, error)
	Who(ctx context.Context, factory string) (client, person string)
	Account(ctx context.Context) string
	Access(ctx context.Context, factory string) Access
	SendFor(ctx context.Context, factory string, a cloud.Act, proposed bool) error
	TakeBackFor(ctx context.Context, factory, act string) error
	Crew(ctx context.Context, factory string) (cloud.Crew, error)
	HeldSender(ctx context.Context, factory string, mail int64) (address string, err error)
	ChangeCrew(ctx context.Context, factory string, c cloud.CrewChange) (secret string, err error)
	Remove(ctx context.Context, factory string, host int64) error
	Slack(ctx context.Context, factory string) (cloud.SlackLink, error)
	ChangeSlack(ctx context.Context, factory string, c cloud.SlackChange) error
	GitHub(ctx context.Context, factory string) (cloud.GitHubLink, error)
	ChangeGitHub(ctx context.Context, factory string, c cloud.GitHubChange) error
	Post(ctx context.Context, head uint64, place func(held []cloud.Act, notice bool) (cloud.Act, error)) (request string, wait time.Duration, err error)
	Posts(ctx context.Context, request string) ([]cloud.Act, error)
	Issue(ctx context.Context, factory, id string) (cloud.Issue, error)
	Clear(ctx context.Context, factory string, event uint64) error
}

type Site struct {
	Base   string
	Files  bool
	Layout func(r *http.Request) assets.Layout
	Fault  func(w http.ResponseWriter, r *http.Request, err error)
}

var ErrNotFound = errors.New("there is no such page")

//go:embed pages.html
var text string

var templates = assets.Page("pages", text)

const (
	Root = "/f/"

	anyRight = ""

	Kept = 384 << 20

	rows  = 100
	some  = 25
	brief = 300
	batch = 500
	life  = 30 * time.Minute
	limit = 300 << 10
	tags  = 1000

	longIn = 1000
)

type Pages struct {
	source  Source
	site    Site
	most    int64
	mu      sync.Mutex
	kept    map[Factory]*kept
	turn    uint64
	mux     *http.ServeMux
	watches watches
	clock   clock
}

type page struct {
	assets.Layout
	kept    *kept
	Name    string
	Base    string
	Mark    string
	Ask     string
	Status  status
	Hosts   []cloud.Host
	Content any
	Lines   []notice
	applied engine.Applied
	state   engine.State
	settled map[string]ledger.Event
	acts    []cloud.Act
	views   []folder
	menu    labels
	who     engine.Actor
	named   bool
	offers  offers
	access  Access
	query   url.Values
	from    *address
	within  *address
	person  string
	now     time.Time
	files   bool
	away    map[string]cloud.Detached

	Item    *item
	Inquiry *inquiry

	machines, agents int
}

func (p page) works(it *engine.Item) bool { return p.named && p.applied.MayWork(p.who, it) == nil }

func (p page) may(right string) bool { return p.named && p.applied.May(p.who, right) == nil }

func (p page) Title(id string) string {
	if it := p.state.Items[id]; it != nil && it.Title != "" {
		return it.Title
	}
	return id
}

func (p page) Unread() bool { return p.kept.reader.err != nil }

func (p page) On(worker string) string {
	return p.kept.called(worker)
}

func (p page) Who(l line) string { return p.kept.whoOf(l) }

func (k *kept) whoOf(l line) string { return l.Who + "@" + k.short(l.Where) }

func (k *kept) called(worker string) string { return cloud.Called(k.state.Named(worker), k.hosts) }

func (k *kept) short(worker string) string { return cloud.Short(k.state.Named(worker), k.hosts) }

func (p page) Says(l line) string { return p.kept.says(l) }

func (page) Markdown(text string) template.HTML { return Markdown(text) }

func (p page) Story(id string) string { return p.Base + cloud.StoryAt(id) }

type build func(k *kept, r *http.Request) (title string, content any, found bool)

func New(source Source, site Site, most int64) *Pages {
	mux := http.NewServeMux()
	h := &Pages{source: source, site: site, most: most, kept: map[Factory]*kept{}, mux: mux, watches: watches{of: map[watched]*watch{}}}
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"changes", h.changesOfList)
	mux.HandleFunc("GET "+Root+"switch", h.switching)
	mux.HandleFunc("GET "+Root+"{factory}/to/{page}", h.toPage)
	mux.HandleFunc("GET "+Root+"{factory}/{$}", h.front(h.either(h.page("now", now), h.own("own", engine.RightFollow, h.ownList))))
	mux.HandleFunc("GET "+Root+"{factory}/"+atNow, h.page("now", now))
	mux.HandleFunc("GET "+Root+"{factory}/"+atIssues, h.toActions)
	mux.HandleFunc("GET "+Root+"{factory}/"+atIssues+"/{issue}", h.issue)
	mux.HandleFunc("GET "+Root+"{factory}/"+atInbox, h.page("inbox", inbox))
	mux.HandleFunc("GET "+Root+"{factory}/"+atProcess, h.page("process", process))
	mux.HandleFunc("GET "+Root+"{factory}/changes", h.changes)
	mux.HandleFunc("GET "+Root+"{factory}/"+atActions, h.page("view", actions))
	for _, kind := range []string{engine.InRunning, engine.InStopped, engine.InHold, engine.InWaiting} {
		mux.HandleFunc("GET "+Root+"{factory}/"+kind, h.toFilter(kind))
	}
	for _, kind := range []string{engine.InBefore, engine.InStart} {
		mux.HandleFunc("GET "+Root+"{factory}/"+kind+"/{name}", h.toFilter(kind))
	}
	mux.HandleFunc("GET "+Root+"{factory}/"+atActions+"/{item}", h.demand)
	mux.HandleFunc("POST "+Root+"{factory}/"+atActions+"/{item}/clear", h.clear)
	mux.HandleFunc("GET "+Root+"{factory}/"+atActions+"/{item}/{number}", h.page("asking", asks))
	mux.HandleFunc("GET "+Root+"{factory}/"+atQueues+"/{name}", h.page("item", queueView))
	for _, at := range []string{atAgents, atEpics, atPerformance, atWorkflows, atTasks} {
		mux.HandleFunc("GET "+Root+"{factory}/"+at+"/{key}", h.page("item", views(at)))
	}
	mux.HandleFunc("GET "+Root+"{factory}/"+atMachines+"/{key}", h.toTask(h.page("item", views(atMachines))))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSchedules+"/{key}", h.toTask(func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) }))
	mux.HandleFunc("POST "+Root+"{factory}/"+atMachines+"/{key}/remove", h.manages(h.remove))
	mux.HandleFunc("GET "+Root+"{factory}/"+atMembers+"/{key}", h.managed(h.members))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSlack+"/{key}", h.manages(h.slack))
	mux.HandleFunc("GET "+Root+"{factory}/"+atMachines, h.page("machines", plants))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSchedules, h.toTasks)
	mux.HandleFunc("GET "+Root+"{factory}/"+atAgents, h.page("agents", crew))
	mux.HandleFunc("GET "+Root+"{factory}/"+atMembers, h.managed(h.members))
	mux.HandleFunc("POST "+Root+"{factory}/"+atMembers, h.managed(h.changeMembers))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSlack, h.manages(h.slack))
	mux.HandleFunc("POST "+Root+"{factory}/"+atSlack, h.manages(h.changeSlack))
	mux.HandleFunc("GET "+Root+"{factory}/"+atGitHub, h.manages(h.github))
	mux.HandleFunc("POST "+Root+"{factory}/"+atGitHub, h.manages(h.changeGitHub))
	mux.HandleFunc("GET "+Root+"{factory}/"+atStatus, h.page("status", health))
	mux.HandleFunc("GET "+Root+"{factory}/"+atEpics, h.page("epics", aims))
	mux.HandleFunc("GET "+Root+"{factory}/"+atPerformance, h.page("performance", performance))
	mux.HandleFunc("GET "+Root+"{factory}/"+atWorkflows, h.page("workflows", workflows))
	mux.HandleFunc("GET "+Root+"{factory}/"+atTasks, h.page("tasks", tasks))
	mux.HandleFunc("GET "+Root+"{factory}/stories", h.search(h.page("stories", h.stories)))
	mux.HandleFunc("GET "+Root+"{factory}/stories/{item}", h.either(h.page("story", story), h.own("own-story", engine.RightFollow, h.ownStory)))
	mux.HandleFunc("POST "+Root+"{factory}/stories/{item}", h.write("story", story))
	mux.HandleFunc("GET "+Root+"{factory}/acts/{act}", h.either(h.page("act", act), h.own("own-act", engine.RightFollow, h.ownAct)))
	mux.HandleFunc("POST "+Root+"{factory}/acts/{act}", h.change(h.send))
	mux.HandleFunc("POST "+Root+"{factory}/acts/{act}/back", h.change(h.takeBack))
	if site.Files {
		mux.HandleFunc("POST "+Root+"{factory}/acts/{act}/"+AtFiles+"/{n}/away", h.takeAway)
	}
	return h
}

func (h *Pages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", assets.CSP+"; connect-src 'self'; form-action 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, no-cache")
	h.mux.ServeHTTP(w, r)
}

func (h *Pages) keep(f Factory) *kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.kept[f]
	if k == nil {
		k = newKept(f.ID, f.Name, &h.clock)
		k.idle = time.AfterFunc(life, func() { h.drop(f, k) })
		h.kept[f] = k
	}
	k.idle.Reset(life)
	h.turn++
	k.used = h.turn
	k.users++
	return k
}

func (h *Pages) release(k *kept) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k.users--
	h.trim()
}

func (h *Pages) grow(k *kept) func(int64) {
	return func(size int64) {
		h.mu.Lock()
		defer h.mu.Unlock()
		k.size = size
		h.trim()
	}
}

func (h *Pages) trim() {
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

func (h *Pages) drop(f Factory, k *kept) {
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

func (h *Pages) listed(ctx context.Context, f Factory) listed {
	k := h.keep(f)
	defer h.release(k)
	defer k.begin(ctx, h.source)()
	err := k.refresh(ctx, h.source, h.grow(k))
	if err == nil && len(k.asks) != 0 {
		err = h.meets(ctx, k)
	}
	return listed{f, Address(f.ID), k.status.Needs(), err != nil}
}

func (h *Pages) hear(ctx context.Context, k *kept, about ...string) (acts []cloud.Act, changed bool, err error) {
	if names := slices.Concat(k.asks, about); len(names) != 0 {
		if acts, err = h.source.Acts(ctx, k.id, names...); err != nil {
			return nil, false, err
		}
	}
	return acts, k.heed(acts), nil
}

func (h *Pages) meets(ctx context.Context, k *kept) error {
	hosts, err := h.source.Hosts(ctx, k.id)
	if err != nil {
		return err
	}
	k.meet(hosts)
	_, _, err = h.hear(ctx, k)
	return err
}

func (h *Pages) find(ctx context.Context, name, right string) (Factory, error) {
	f, _, err := h.locate(ctx, name, right)
	return f, err
}

func (h *Pages) locate(ctx context.Context, name, right string) (f Factory, list []Factory, err error) {
	if a := h.source.Access(ctx, name); len(a.Rights) == 0 || right != anyRight && !a.May(right) {
		return Factory{}, nil, ErrNotFound
	}
	if list, err = h.source.Factories(ctx); err != nil {
		return Factory{}, nil, err
	}
	i := slices.IndexFunc(list, func(f Factory) bool { return f.ID == name })
	if i < 0 {
		return Factory{}, nil, ErrNotFound
	}
	return list[i], list, nil
}

func (h *Pages) toFilter(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := h.find(r.Context(), r.PathValue("factory"), engine.RightSee)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		q, name := r.URL.Query(), r.PathValue("name")
		q.Del("page")
		q.Set("show", cloud.ViewAt(kind, name))
		http.Redirect(w, r, Address(f.ID)+atStories+"?"+q.Encode(), http.StatusFound)
	}
}

func (h *Pages) toTasks(w http.ResponseWriter, r *http.Request) {
	f, err := h.find(r.Context(), r.PathValue("factory"), engine.RightSee)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	http.Redirect(w, r, Address(f.ID)+address{atTasks, r.URL.Query()}.String(), http.StatusFound)
}

func (h *Pages) taskOf(ctx context.Context, factory, schedule string) (path string, err error) {
	_, err = h.read(ctx, factory, engine.RightSee, func(f Factory, k *kept) (Answer, error) {
		path = Address(f.ID) + cmp.Or(k.flowAt(scheduleKey(schedule)), atTasks)
		return Answer{}, nil
	})
	return path, err
}

func (h *Pages) toTask(other http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		schedule, ok := strings.CutPrefix(r.PathValue("key"), scheduleKey(""))
		if !ok {
			other(w, r)
			return
		}
		path, err := h.taskOf(r.Context(), r.PathValue("factory"), schedule)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		http.Redirect(w, r, path, http.StatusFound)
	}
}

func (h *Pages) page(template string, build build) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, all, err := h.locate(r.Context(), r.PathValue("factory"), engine.RightSee)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		seen, unseen := h.seen(r.Context(), f.ID)
		k := h.keep(f)
		defer h.release(k)
		body, tag, err := k.page(h, f, all, template, build, w, r, func(all, less bool, now time.Time) string {
			if unseen != nil {
				return ""
			}
			return mark(seen, all, less, now)
		})
		if err != nil {
			h.fault(w, r, err)
			return
		}
		answer(w, r, body, tag)
	}
}

func (h *Pages) fault(w http.ResponseWriter, r *http.Request, err error) {
	if to := elsewhere(""); errors.As(err, &to) {
		http.Redirect(w, r, string(to), http.StatusFound)
		return
	}
	h.site.Fault(w, r, err)
}

func (k *kept) page(h *Pages, f Factory, factories []Factory, template string, build build, w http.ResponseWriter, r *http.Request, mark func(all, less bool, now time.Time) string) (body []byte, tag string, err error) {
	defer k.begin(r.Context(), h.source)()
	if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
		return nil, "", err
	}
	l := h.layout(r, "")
	h.heads(r, &l, f, factories)
	access := h.source.Access(r.Context(), f.ID)
	if l.Account != nil && access.Name != "" {
		account := *l.Account
		account.Name = access.Name
		l.Account = &account
	}
	hosts, err := h.source.Hosts(r.Context(), f.ID)
	if err != nil {
		return nil, "", err
	}
	k.meet(hosts)
	seen, known := len(machines(hosts, k.status.Runs, k.state)), len(query.Agents(hosts, time.Now()))
	key, err := k.keyOf(l, r, access, seen, known, k.persons(k.demands().entries))
	if err != nil {
		return nil, "", err
	}
	k.pace.rest()
	if tag := k.sent[key]; tag != "" && template == "stories" && holds(r, tag) {
		if _, changed, err := h.hear(r.Context(), k); err != nil || !changed {
			return nil, tag, err
		}
	}
	var title string
	var content any
	var acts []cloud.Act
	for {
		var found bool
		title, content, found = build(k, r)
		if template == "asking" && k.reader.err != nil {
			return nil, "", k.reader.err
		}
		if !found {
			return nil, "", ErrNotFound
		}
		k.pace.rest()
		var about []string
		if on, ok := content.(interface{ about() []string }); ok {
			about = on.about()
		}
		var changed bool
		if acts, changed, err = h.hear(r.Context(), k, about...); err != nil {
			return nil, "", err
		}
		if on, ok := content.(asked); ok {
			if _, found := actOf(acts, on.id); !found {
				return nil, "", ErrNotFound
			}
		}
		if changed {
			title, content, _ = build(k, r)
			k.pace.rest()
		}
		head := k.head
		if !slices.Contains([]string{"story", "act", "asking"}, template) || !later(acts, head) {
			break
		}
		if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
			return nil, "", err
		}
		if k.head == head {
			break
		}
	}
	p := page{Layout: l, kept: k, Name: f.Name, Base: Address(f.ID), Status: k.status, Hosts: hosts, Content: content, views: k.views, menu: k.menu, machines: seen, agents: known,
		applied: k.applied, state: k.state, settled: k.acts, acts: acts, offers: k.known, access: access, person: h.who(r.Context(), f.ID), now: time.Now(), files: h.site.Files}
	if p.away, err = h.away(r.Context(), f.ID); err != nil {
		return nil, "", err
	}
	p.comes(r)
	if p.Account != nil {
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	if err := p.opened(); err != nil {
		return nil, "", err
	}
	switch c := content.(type) {
	case thing:
		if to := k.flowAt(c.key); to != "" && to != viewAt(c.at, c.key) {
			return nil, "", elsewhere(p.Base + to)
		}
		p.Item = p.shown(c)
		title = p.Item.Title
		if waiting(p.Item.Settings) {
			p.Layout.Again = again
		}
	case question:
		p.Inquiry = p.inquires(c)
		title = p.Inquiry.Title
	case cloud.Issue:
		if to := k.turnedInto(c.Key, c.Began); c.Ended.IsZero() && to != "" {
			return nil, "", elsewhere(sought(p.keeps(to), p.query.Get("q")))
		}
	}
	p.Layout.Title = title + " · " + f.Name
	if template == "act" && p.Asked().State == stateWaits {
		p.Layout.Again = again
	}
	ids := sentBy(r)
	left := ids
	switch {
	case template == "now" && r.Header.Get(Refreshes) != "":
		p.Lines, _ = p.lines(ids, true)
	case template == "now":
		p.Lines, left = p.lines(ids, false)
	case template == "act" && slices.Contains([]string{stateRefused, stateStands}, p.Asked().State):
		left = without(ids, p.Asked().ID)
	}
	one, _ := content.(thing)
	all, less := one.kind == kindMachine, slices.Contains([]string{"now", "view", "status"}, template)
	switch p.Mark, p.Ask = mark(all, less, p.now), p.Base+"changes"; {
	case all:
		p.Ask += "?all=1"
	case less:
		p.Ask += "?less=1"
	case template == "github", template == "members" && r.Method == http.MethodPost:
		p.Ask = ""
	}
	body, err = k.pace.render(template, p)
	if l, ok := content.(*list); ok && err == nil && len(body) > limit {
		l.Short = true
		body, err = k.pace.render(template, p)
	}
	if template == "asking" {
		err = cmp.Or(err, k.reader.err)
	}
	if err != nil {
		return nil, "", err
	}
	if !slices.Equal(ids, left) {
		h.remember(w, f.ID, left)
	}
	tag = untimed(body, p.Mark)
	if template == "stories" {
		if len(k.sent) >= tags {
			clear(k.sent)
		}
		k.sent[key] = tag
	}
	return body, tag, nil
}

func (k *kept) worked(id string) bool {
	return slices.ContainsFunc(k.now[id], func(l line) bool { return l.Worker != "" })
}

func (k *kept) keyOf(l assets.Layout, r *http.Request, access Access, counts ...int) ([32]byte, error) {
	names := make([]string, len(k.hosts))
	for i, h := range k.hosts {
		names[i] = cloud.NameOf(k.hosts, h.ID)
	}
	data, err := json.Marshal([]any{l, r.URL.Path, r.URL.RawQuery, names, cloud.Shorts(k.hosts), k.led, k.waits, access, counts})
	return sha256.Sum256(data), err
}

func Address(factory string) string { return cloud.PageOf(factory) }

func (h *Pages) layout(r *http.Request, title string) assets.Layout {
	l := h.site.Layout(r)
	l.Title = title
	return l
}

func render(template string, p any) ([]byte, error) {
	return new(pace).render(template, p)
}

func tagOf(body []byte) string {
	return `"` + digest(body) + `"`
}

var seconds = regexp.MustCompile(` ?[0-9]+s</time>`)

func untimed(body []byte, mark string) string {
	return tagOf(seconds.ReplaceAll(bytes.Replace(body, []byte(mark), nil, 1), []byte("</time>")))
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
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
