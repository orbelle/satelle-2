package pages

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/store"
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
	Live(ctx context.Context, factory string, dated bool, shown string) (*store.Live, error)
	Asked(ctx context.Context, factory string, q *query.Question, own *string) (*store.Live, error)
	Sent(l *store.Live, about ...string) ([]cloud.Act, error)
	HostsIn(l *store.Live) ([]cloud.Host, error)
	Stamps(ctx context.Context) ([]store.Stamp, error)
	Settings(ctx context.Context, factory string) (applied ledger.Event, found bool, err error)
	Hosts(ctx context.Context, factory string) ([]cloud.Host, error)
	Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error)
	Send(ctx context.Context, factory string, a cloud.Act) error
	Files(ctx context.Context) []ledger.Attachment
	Keep(ctx context.Context, factory string) error
	DetachedIn(l *store.Live) []cloud.Detached
	Shell(ctx context.Context, factory, item string) *store.Shell
	Detach(ctx context.Context, factory string, a cloud.Act, act string, n int, sum string) error
	TakeBack(ctx context.Context, factory, act string) error
	Look(ctx context.Context, factory string) func(ctx context.Context, sections ...string) (Seen, error)
	LookAll(ctx context.Context) func(ctx context.Context, sections ...string) (Seen, error)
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

var (
	ErrNotFound = errors.New("there is no such page")
	errReading  = cloud.Refuse(http.StatusServiceUnavailable, "This factory is being read. Ask again in a moment.")
)

//go:embed pages.html
var text string

var templates = assets.Page("pages", text)

const (
	Root = "/f/"

	anyRight = ""

	rows  = 100
	some  = 25
	brief = 300
	limit = 300 << 10

	longIn = 1000
)

type Pages struct {
	source  Source
	site    Site
	mux     *http.ServeMux
	firsts  map[string]bool
	watches watches
}

type page struct {
	assets.Layout
	kept    *kept
	Name    string
	Base    string
	Mark    string
	Ask     string
	Silent  bool
	Parts   pieces
	Status  status
	Hosts   []cloud.Host
	Content any
	Lines   []notice
	applied engine.Applied
	state   engine.State
	settled map[string]ledger.Event
	acts    []cloud.Act
	views   []folder
	menu    menu
	tags    labels
	who     engine.Actor
	named   bool
	access  Access
	query   url.Values
	from    *address
	within  *address
	person  string
	now     time.Time
	files   bool
	away    map[string]cloud.Detached
	sending []string

	Item    *item
	Inquiry *inquiry
}

func (p page) works(it *engine.Item) bool { return p.named && p.applied.MayWork(p.who, it) == nil }

func (p page) may(right string) bool { return p.named && p.applied.May(p.who, right) == nil }

func (p page) Title(id string) string {
	if it := p.kept.small(id); it != nil && it.Title != "" {
		return it.Title
	}
	return id
}

func (p page) Behind() string {
	if _, is := p.Content.(*list); is && p.kept.live != nil {
		return p.kept.live.Lags("This list")
	}
	return p.kept.behind()
}

func (k *kept) behind() string {
	if k == nil || k.live == nil {
		return ""
	}
	return k.live.Lags("This page")
}

func (p page) Unread() bool { return p.kept.unread }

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

func New(source Source, site Site) *Pages {
	mux := http.NewServeMux()
	h := &Pages{source: source, site: site, mux: mux, firsts: map[string]bool{}, watches: watches{of: map[watched]*watch{}}}
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"changes", h.changesOfList)
	mux.HandleFunc("GET "+Root+"switch", h.switching)
	mux.HandleFunc("GET "+Root+"{factory}/to/{page}", h.toPage)
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/{$}"), h.front(h.either(h.first("now", h.page("now", active)), h.own("own", engine.RightFollow, h.ownList))))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atNow), h.first("now", h.page("now", active)))
	mux.HandleFunc("GET "+Root+"{factory}/"+atIssues, h.toActions)
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atIssues+"/{issue}"), h.first("item", h.issue))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atInbox), h.first("inbox", h.page("inbox", inbox)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atProcess), h.first("process", h.page("process", process)))
	mux.HandleFunc("GET "+Root+"{factory}/changes", h.changes)
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atActions), h.first("view", h.page("view", actions)))
	for _, kind := range []string{engine.InRunning, engine.InStopped, engine.InHold, engine.InWaiting} {
		mux.HandleFunc("GET "+Root+"{factory}/"+kind, h.toFilter(kind))
	}
	for _, kind := range []string{engine.InBefore, engine.InStart} {
		mux.HandleFunc("GET "+Root+"{factory}/"+kind+"/{name}", h.toFilter(kind))
	}
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atActions+"/{item}"), h.first("item", h.demand))
	mux.HandleFunc("POST "+Root+"{factory}/"+atActions+"/{item}/clear", h.clear)
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atActions+"/{item}/{number}"), h.first("asking", h.page("asking", asks)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atQueues+"/{name}"), h.first("item", h.page("item", queueView)))
	for _, at := range []string{atAgents, atEpics, atPerformance, atWorkflows, atTasks} {
		mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+at+"/{key}"), h.first("item", h.page("item", views(at))))
	}
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atMachines+"/{key}"), h.toTask(h.first("item", h.page("item", views(atMachines)))))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSchedules+"/{key}", h.toTask(func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) }))
	mux.HandleFunc("POST "+Root+"{factory}/"+atMachines+"/{key}/remove", h.manages(h.remove))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atMembers+"/{key}"), h.first("item", h.managed(h.members)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atSlack+"/{key}"), h.first("item", h.manages(h.slack)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atMachines), h.first("machines", h.page("machines", plants)))
	mux.HandleFunc("GET "+Root+"{factory}/"+atSchedules, h.toTasks)
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atAgents), h.first("agents", h.page("agents", crew)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atMembers), h.first("members", h.managed(h.members)))
	mux.HandleFunc("POST "+Root+"{factory}/"+atMembers, h.managed(h.changeMembers))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atSlack), h.first("slack", h.manages(h.slack)))
	mux.HandleFunc("POST "+Root+"{factory}/"+atSlack, h.manages(h.changeSlack))
	mux.HandleFunc("GET "+Root+"{factory}/"+atGitHub, h.manages(h.github))
	mux.HandleFunc("POST "+Root+"{factory}/"+atGitHub, h.manages(h.changeGitHub))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atStatus), h.first("status", h.page("status", health)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atEpics), h.first("epics", h.page("epics", aims)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atPerformance), h.first("performance", h.page("performance", performance)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atWorkflows), h.first("workflows", h.page("workflows", workflows)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/"+atTasks), h.first("tasks", h.page("tasks", tasks)))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/stories"), h.search(h.first("stories", h.page("stories", h.stories))))
	mux.HandleFunc(h.comesFirst("GET "+Root+"{factory}/stories/{item}"), h.either(h.first("story", h.page("story", story)), h.own("own-story", engine.RightFollow, h.ownStory)))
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
	w.Header().Set("Vary", Sections+", "+Refreshes)
	if !h.asWhole(w, r) {
		h.mux.ServeHTTP(w, r)
	}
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
			h.unread(w, r, "item", err)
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
		k, seen, unseen, err := h.starts(r, f, template)
		marks := func(all, less, late bool, now time.Time) string {
			if unseen != nil {
				return ""
			}
			return mark(seen, all, less, late, now)
		}
		var body []byte
		var tag string
		asked, inPart := inParts(r)
		if err == nil && asked.NoContent {
			body, err = h.menuOf(k, f, all, template, w, r)
			k.closes()
		} else if err == nil {
			body, tag, err = h.show(k, f, all, template, build, w, r, marks)
			k.closes()
		}
		if template == "story" && errors.Is(err, errNoHistory) && r.Context().Err() == nil {
			if k, seen, unseen, err = h.starts(r, f, template); err == nil {
				k.unread = true
				body, tag, err = h.show(k, f, all, template, build, w, r, marks)
				k.closes()
			}
		}
		if far := (underway{}); errors.As(err, &far) {
			last := ""
			if !seen.Reached.Filled {
				last = marks(false, false, true, time.Now())
			}
			body, tag, err = h.reading(w, r, f, all, template, far, last, nil)
		}
		if err != nil {
			h.fault(w, r, err)
			return
		}
		if inPart {
			tag = tagOf(body)
			w.Header().Set("Cache-Control", "no-store")
		}
		answer(w, r, body, tag)
	}
}

func (h *Pages) starts(r *http.Request, f Factory, template string) (k *kept, seen Seen, unseen, err error) {
	ctx := r.Context()
	late, named := !h.isWatched(ctx, f.ID), []string(nil)
	shown := ""
	switch template {
	case "now":
		named = actsOf(sentBy(r))
	case "story":
		shown = r.PathValue("item")
	}
	if !late {
		seen, unseen = h.seen(ctx, f.ID)
	}
	if k, err = h.opens(ctx, f, template != "stories", shown, named...); err == nil && late && k.behind() == "" {
		h.watchesFrom(ctx, f.ID, Seen{Head: k.live.Last, Hosts: k.hosts, Versions: k.live.Versions(), Reached: store.Reached{Sequence: k.live.Sequence, Filled: true}}, shown)
	} else if shown != "" {
		h.watches.notes(watched{h.source.Account(ctx), f.ID}, store.SectionOf(shown))
	}
	if late {
		seen, unseen = h.seen(ctx, f.ID)
	}
	return k, seen, unseen, err
}

func (h *Pages) unread(w http.ResponseWriter, r *http.Request, template string, err error) {
	far := underway{}
	if !errors.As(err, &far) {
		h.site.Fault(w, r, err)
		return
	}
	f, all, err := h.locate(r.Context(), r.PathValue("factory"), engine.RightSee)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	body, tag, err := h.reading(w, r, f, all, template, far, "", nil)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	answer(w, r, body, tag)
}

func (h *Pages) fault(w http.ResponseWriter, r *http.Request, err error) {
	if to := elsewhere(""); errors.As(err, &to) {
		http.Redirect(w, r, string(to), http.StatusFound)
		return
	}
	h.site.Fault(w, r, err)
}

func (h *Pages) framed(k *kept, f Factory, factories []Factory, r *http.Request) page {
	p := page{Layout: h.layout(r, ""), kept: k, Name: f.Name, Base: Address(f.ID), access: h.source.Access(r.Context(), f.ID), query: r.URL.Query()}
	h.heads(r, &p.Layout, f, factories)
	if p.Account != nil && p.access.Name != "" {
		account := *p.Account
		account.Name = p.access.Name
		p.Layout.Account = &account
	}
	return p
}

func (p *page) marks(mark func(all, less, late bool, now time.Time) string, all, less bool) {
	late := p.kept.behind() != ""
	p.Mark, p.Ask = mark(all, less, late, p.now), p.Base+"changes"
	asks := url.Values{}
	for name, is := range map[string]bool{"all": all, "less": less, "late": late} {
		if is {
			asks.Set(name, "1")
		}
	}
	if len(asks) != 0 {
		p.Ask += "?" + asks.Encode()
	}
}

func (h *Pages) show(k *kept, f Factory, factories []Factory, template string, build build, w http.ResponseWriter, r *http.Request, mark func(all, less, late bool, now time.Time) string) (body []byte, tag string, err error) {
	if template == "now" && !r.URL.Query().Has("open") {
		return h.now(k, f, factories, w, r, mark)
	}
	var title string
	var content any
	var acts []cloud.Act
	for last := uint64(math.MaxUint64); ; {
		var found bool
		title, content, found = build(k, r)
		if k.broke != nil {
			return nil, "", k.broke
		}
		if !found {
			return nil, "", ErrNotFound
		}
		var about []string
		if on, ok := content.(interface{ about() []string }); ok {
			about = on.about()
		}
		var changed bool
		if acts, changed, err = k.hears(r.Context(), about...); err != nil {
			return nil, "", err
		}
		if on, ok := content.(asked); ok {
			if _, found := actOf(acts, on.id); !found {
				return nil, "", ErrNotFound
			}
		}
		if changed {
			title, content, _ = build(k, r)
		}
		if k.head == last || !slices.Contains([]string{"story", "act", "asking"}, template) || !later(acts, k.head) {
			break
		}
		last = k.head
		if err := h.renews(r.Context(), k); err != nil {
			return nil, "", err
		}
	}
	p := h.framed(k, f, factories, r)
	p.Status, p.Hosts, p.Content, p.views, p.applied, p.state, p.settled, p.acts = k.status, k.hosts, content, k.views, k.applied, k.state, k.acts, acts
	p.person, p.now, p.files = h.who(r.Context(), f.ID), time.Now(), h.site.Files
	p.menus()
	p.away = h.away(k)
	p.comes(r)
	if p.Account != nil {
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	if err := p.opened(); err != nil {
		return nil, "", err
	}
	if template == "now" {
		return h.now(k, f, factories, w, r, mark)
	}
	switch c := content.(type) {
	case thing:
		if to := k.flowAt(c.key); to != "" && to != viewAt(c.at, c.key) {
			return nil, "", elsewhere(p.Base + to)
		}
		p.Item = p.shown(c)
		title = p.Item.Title
	case question:
		p.Inquiry = p.inquires(c)
		title = p.Inquiry.Title
	case cloud.Issue:
		if to := k.turnedInto(c.Key, c.Began); c.Ended.IsZero() && to != "" {
			return nil, "", elsewhere(sought(p.keeps(to), p.query.Get("q")))
		}
	}
	p.Layout.Title, p.Layout.Keep = title+" · "+f.Name, keptAs(w, r, template)
	if template == "act" {
		if s := p.Asked(); s.State == stateWaits && s.Takes == nil {
			p.Layout.Again = again
		}
	}
	ids := sentBy(r)
	left := ids
	if template == "act" && slices.Contains([]string{stateRefused, stateStands}, p.Asked().State) {
		left = without(ids, p.Asked().ID)
	}
	one, _ := content.(thing)
	p.marks(mark, one.kind == kindMachine, slices.Contains([]string{"view", "status"}, template))
	if template == "github" || template == "members" && r.Method == http.MethodPost {
		p.Ask = ""
	}
	p.versioned(template, r)
	body, err = render(template, &p)
	if l, ok := content.(*list); ok && err == nil && len(body) > limit {
		body, err = l.shortened(func() ([]byte, error) { return render(template, &p) })
	}
	if err = cmp.Or(err, k.broke); err != nil {
		return nil, "", err
	}
	if !slices.Equal(ids, left) {
		h.remember(w, f.ID, left)
	}
	return body, p.untimed(r, body), nil
}

func (k *kept) worked(id string) bool {
	return slices.ContainsFunc(k.now[id], func(l line) bool { return l.Worker != "" })
}

func Address(factory string) string { return cloud.PageOf(factory) }

func (h *Pages) layout(r *http.Request, title string) assets.Layout {
	l := h.site.Layout(r)
	l.Title = title
	return l
}

func keptAs(w http.ResponseWriter, r *http.Request, template string) string {
	if r.Method != http.MethodGet || strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		return ""
	}
	return template
}

func render(template string, p any) ([]byte, error) {
	var b bytes.Buffer
	err := templates.ExecuteTemplate(&b, template, p)
	return b.Bytes(), err
}

func tagOf(body []byte) string {
	return `"` + digest(body) + `"`
}

func (p page) untimed(r *http.Request, body []byte) string {
	if _, inPart := inParts(r); inPart {
		return ""
	}
	for _, token := range []string{p.Parts.OfContent, p.Parts.OfMenu} {
		body = bytes.Replace(body, []byte(token), nil, 1)
	}
	return untimed(body, p.Mark)
}

func untimed(body []byte, mark string) string {
	const seconds = "s</time>"
	left := bytes.Replace(body, []byte(mark), nil, 1)
	same := make([]byte, 0, len(left))
	for {
		at := bytes.Index(left, []byte(seconds))
		if at < 0 {
			return tagOf(append(same, left...))
		}
		if said := bytes.TrimRight(left[:at], "0123456789"); len(said) != at {
			same = append(append(same, bytes.TrimSuffix(said, []byte(" "))...), seconds[1:]...)
		} else {
			same = append(same, left[:at+len(seconds)]...)
		}
		left = left[at+len(seconds):]
	}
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
