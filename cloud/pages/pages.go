package pages

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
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
	State(ctx context.Context, factory, form string) (*store.State, error)
	CatchUp(ctx context.Context, factory string) error
	Live(ctx context.Context, factory string, dated bool) (*store.Live, error)
	Sent(l *store.Live, about ...string) ([]cloud.Act, error)
	HostsIn(l *store.Live) ([]cloud.Host, error)
	Stamps(ctx context.Context) ([]store.Stamp, error)
	Around(o *store.State) Around
	Numbers(ctx context.Context, form string) ([]store.Numbers, error)
	Ledger(ctx context.Context, factory string, span ledger.Span, most int, each func(ledger.Event) bool) error
	Picked(ctx context.Context, factory string, sequences []uint64) ([]ledger.Event, error)
	Settings(ctx context.Context, factory string) (applied ledger.Event, found bool, err error)
	Hosts(ctx context.Context, factory string) ([]cloud.Host, error)
	Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error)
	Send(ctx context.Context, factory string, a cloud.Act) error
	Files(ctx context.Context) []ledger.Attachment
	Keep(ctx context.Context, factory string) error
	Detached(ctx context.Context, factory string) ([]cloud.Detached, error)
	Detach(ctx context.Context, factory string, a cloud.Act, act string, n int, sum string) error
	TakeBack(ctx context.Context, factory, act string) error
	Look(ctx context.Context, factory, form string) func(context.Context) (Seen, error)
	LookAll(ctx context.Context, form string) func(context.Context) (Seen, error)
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
	AddGitHub(ctx context.Context, factory string, to cloud.GitHubInstallation, chosen []cloud.GitHubRepository) error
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

	Version string
	Form    string
	Folded  func(events int)
	Shown   func(why string)
}

func (s Site) folded(events int) {
	if s.Folded != nil {
		s.Folded(events)
	}
}

func (s Site) shown(why string) {
	if s.Shown != nil {
		s.Shown(why)
	}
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
	batch = 500
	limit = 300 << 10

	longIn = 1000
)

type Pages struct {
	source  Source
	site    Site
	mux     *http.ServeMux
	watches watches

	described atomic.Bool
}

type page struct {
	assets.Layout
	kept    *kept
	Name    string
	Base    string
	Mark    string
	Ask     string
	Silent  bool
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

func (p page) Unread() bool { return p.kept.reader.err != nil }

func (p page) Behind() string {
	content, menu := p.kept.lags(), ""
	if l, ok := p.Content.(*list); ok && l.live != nil {
		if content = l.lags(); l.live != p.kept && !l.live.live.Ready {
			menu = strings.Replace(p.kept.lags(), "This page", "The menu", 1)
		}
	} else if p.kept.live != nil {
		content = p.kept.live.Lags("This page")
	} else if l := p.kept.rows; l != nil {
		menu = l.live.Lags("The menu")
	}
	if content != "" && menu != "" {
		content = strings.TrimSuffix(content, ".") + ". "
	}
	return content + menu
}

func (k *kept) lags() string {
	switch {
	case k == nil || k.behind == nil:
		return ""
	case k.behind.stuck != 0 && k.behind.stuck != k.behind.event:
		return fmt.Sprintf("This page is behind: the events from %d on are not shown, because event %d cannot be read. %s", k.behind.event, k.behind.stuck, k.behind.why)
	case k.behind.why != "":
		return fmt.Sprintf("This page is behind: event %d cannot be read, and nothing after it is shown. %s", k.behind.event, k.behind.why)
	}
	return fmt.Sprintf("This page is behind: the events from %d on are still being read.", k.behind.event)
}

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
	h := &Pages{source: source, site: site, mux: mux, watches: watches{of: map[watched]*watch{}}}
	mux.HandleFunc(Root, func(w http.ResponseWriter, r *http.Request) { site.Fault(w, r, ErrNotFound) })
	mux.HandleFunc("GET "+Root+"{$}", h.factories)
	mux.HandleFunc("GET "+Root+"changes", h.changesOfList)
	mux.HandleFunc("GET "+Root+"switch", h.switching)
	mux.HandleFunc("GET "+Root+"{factory}/to/{page}", h.toPage)
	mux.HandleFunc("GET "+Root+"{factory}/{$}", h.front(h.either(h.page("now", active), h.own("own", engine.RightFollow, h.ownList))))
	mux.HandleFunc("GET "+Root+"{factory}/"+atNow, h.page("now", active))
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

func (h *Pages) meets(ctx context.Context, k *kept) error {
	hosts, err := h.source.Hosts(ctx, k.id)
	if err != nil {
		return err
	}
	k.meet(hosts)
	_, _, err = k.hears(ctx)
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
		k := h.begin(r.Context(), f)
		k.lively = template == "stories"
		seen, unseen, err := h.starts(r, k, template)
		marks := func(all, less, late bool, now time.Time) string {
			if unseen != nil {
				return ""
			}
			return mark(seen, all, less, late, now)
		}
		var body []byte
		var tag string
		if err == nil {
			body, tag, err = h.show(k, f, all, template, build, w, r, marks)
		}
		err = k.mended(err)
		k.closes()
		if far := (underway{}); errors.As(err, &far) {
			last := ""
			if !seen.Reached.Made {
				last = marks(false, false, true, time.Now())
			}
			body, tag, err = h.reading(w, r, f, all, template, far, last)
		}
		if err != nil {
			h.fault(w, r, err)
			return
		}
		answer(w, r, body, tag)
	}
}

func (h *Pages) starts(r *http.Request, k *kept, template string) (seen Seen, unseen, err error) {
	ctx, opens := r.Context(), r.URL.Query().Has("open")
	now := template == "now" && !opens
	late := now && !h.isWatched(ctx, k.id)
	if !late {
		seen, unseen = h.seen(ctx, k.id)
	}
	if now || k.lively && !opens {
		var ready bool
		if ready, err = h.lives(ctx, k, now, actsOf(sentBy(r))...); err != nil {
			return seen, unseen, err
		}
		if late && ready {
			h.watchesFrom(ctx, k.id, Seen{Head: k.live.Last, Hosts: k.hosts})
		}
	}
	if late {
		seen, unseen = h.seen(ctx, k.id)
	}
	return seen, unseen, nil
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
	body, tag, err := h.reading(w, r, f, all, template, far, "")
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
	late := p.kept.behind != nil || p.waitsForLive() || p.kept.rows != nil && p.kept.rows.live.Lags("") != ""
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
	if k.live == nil {
		if err := h.refresh(r.Context(), k); err != nil {
			return nil, "", err
		}
		hosts, err := h.source.Hosts(r.Context(), f.ID)
		if err != nil {
			return nil, "", err
		}
		k.meet(hosts)
	}
	hosts := k.hosts
	var title string
	var content any
	var acts []cloud.Act
	for last := uint64(math.MaxUint64); ; {
		var found bool
		title, content, found = build(k, r)
		if template == "asking" && k.reader.err != nil {
			return nil, "", k.reader.err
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
		if err := h.refresh(r.Context(), k); err != nil {
			return nil, "", err
		}
		k.meet(hosts)
	}
	p := h.framed(k, f, factories, r)
	p.Status, p.Hosts, p.Content, p.views, p.applied, p.state, p.settled, p.acts = k.status, hosts, content, k.views, k.applied, k.state, k.acts, acts
	p.person, p.now, p.files = h.who(r.Context(), f.ID), time.Now(), h.site.Files
	if err := h.menus(r.Context(), &p); err != nil {
		return nil, "", err
	}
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
	body, err = render(template, p)
	if l, ok := content.(*list); ok && err == nil && len(body) > limit {
		body, err = l.shortened(func() ([]byte, error) { return render(template, p) })
	}
	if template == "asking" {
		err = cmp.Or(err, k.reader.err)
	}
	if err = cmp.Or(err, k.faults()); err != nil {
		return nil, "", err
	}
	if !slices.Equal(ids, left) {
		h.remember(w, f.ID, left)
	}
	return body, untimed(body, p.Mark), nil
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
