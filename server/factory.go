package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/mcp"
	"github.com/orbelle/satelle/v2/server/web"
)

const FactorySetting = "SATELLE_SERVER_FACTORY"

const maxSlug = 63

var validSlug = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

func CheckSlug(v string) error {
	if !validSlug.MatchString(v) {
		return fmt.Errorf("%s %q must be 1 to %d lower-case letters, digits and hyphens", FactorySetting, v, maxSlug)
	}
	return nil
}

func Slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= maxSlug {
			break
		}
	}
	return b.String()
}

type factoryPages struct {
	cmd    hub.Server
	signIn *auth.SignIn
	store  *auth.Store
	hub    hub.Server
	claim  *hub.Claim
	slug   string
	poll   time.Duration
	index  *frame.Index
}

func (p *factoryPages) prime(logger interface{ Printf(string, ...any) }) {
	began := time.Now()
	s, err := p.hub.Current()
	if err != nil {
		logger.Printf("factory pages: the snapshot is not loaded at start: %v", err)
		return
	}
	loaded := time.Since(began)
	p.index.Sync(s, time.Now())
	logger.Printf("factory pages: snapshot verified at sequence %d in %s, story index built in %s", s.Sequence,
		loaded.Round(time.Millisecond), (time.Since(began) - loaded).Round(time.Millisecond))
	logger.Printf("factory pages: full chain check: %s", p.verifyChain(time.Now()).Line())
}

func (p *factoryPages) resolve() (string, *factory.State, string, error) {
	slug, s, cause, stale, err := p.resolveStale()
	return slug, s, cause, cmp.Or(err, stale)
}

func (p *factoryPages) resolveStale() (string, *factory.State, string, error, error) {
	if p.claim != nil && !p.claim.Ready() {
		return "", nil, web.AwaitingOwner, nil, nil
	}
	s, stale := p.hub.Verified()
	if s == nil {
		return "", nil, "", nil, stale
	}
	slug, s, cause, err := p.named(s)
	return slug, s, cause, stale, err
}

func (p *factoryPages) named(s *factory.State) (string, *factory.State, string, error) {
	if p.slug != "" {
		return p.slug, s, "", nil
	}
	if s.Policy == nil {
		return "", s, web.NoPolicy, nil
	}
	slug := Slug(cmp.Or(s.Policy.Name, s.Config.Name))
	if slug == "" {
		return "", s, web.NoPolicy, nil
	}
	return slug, s, "", nil
}

func (p *factoryPages) member(account string, s *factory.State) (string, bool, error) {
	b, ok, err := p.store.Binding(account)
	if err != nil || !ok {
		return "", false, err
	}
	if _, ok := s.Authority[b.Principal]; !ok {
		return "", false, nil
	}
	return b.Principal, true, nil
}

func (p *factoryPages) factory() (string, error) {
	slug, _, cause, err := p.resolve()
	if err != nil || cause != "" {
		return "", err
	}
	return slug, nil
}

func (p *factoryPages) personFactories(account string) ([]string, error) {
	slug, s, cause, err := p.resolve()
	if err != nil || cause != "" {
		return nil, err
	}
	principal, ok, err := p.member(account, s)
	if err != nil || !ok || !s.Authority[principal].Person {
		return nil, err
	}
	return []string{slug}, nil
}

// reach is the MCP's place of account in this factory: as the principal
// the account is bound to here, and only while it stays bound.
func (p *factoryPages) reach(slug, account string) (mcp.Place, error) {
	served, s, cause, err := p.resolve()
	switch {
	case err != nil:
		return mcp.Place{}, fmt.Errorf("factory %q is unavailable: %w", slug, err)
	case cause != "":
		return mcp.Place{}, fmt.Errorf("factory %q is unavailable: %s", slug, cause)
	case served != slug:
		return mcp.Place{}, fmt.Errorf("factory %q is not served here", slug)
	}
	principal, member, err := p.member(account, s)
	if err != nil {
		return mcp.Place{}, fmt.Errorf("factory %q is unavailable: %w", slug, err)
	}
	pr, ok := s.Authority[principal]
	if !member || !ok || !pr.Person {
		return mcp.Place{}, fmt.Errorf("your account is not bound to a person in factory %q", slug)
	}
	return mcp.Place{Factory: slug, Principal: principal, Roles: slices.Clone(pr.Roles), State: s, Blob: p.hub.Factory.Blob, Index: p.index,
		Apply: p.cmd.Local, Current: p.hub.Current, Bound: func() error { return p.store.BoundLive(account, principal) }}, nil
}

func getOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func (p *factoryPages) unavailable(w http.ResponseWriter, err error) {
	p.signIn.Log.Printf("factory pages: %v", err)
	http.Error(w, "factory unavailable: "+err.Error(), http.StatusServiceUnavailable)
}

func (p *factoryPages) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !getOnly(w, r) {
		return
	}
	account, signedIn := p.signIn.Account(r)
	slug, s, cause, err := p.resolve()
	if err != nil {
		p.unavailable(w, err)
		return
	}
	if cause != "" {
		web.Factories(w, http.StatusOK, web.FactoriesView{Waiting: cause, Next: web.NextStep(cause), SignedIn: signedIn})
		return
	}
	if !signedIn {
		http.Redirect(w, r, auth.SignInFor(web.FactoriesPath), http.StatusFound)
		return
	}
	view := web.FactoriesView{SignedIn: true}
	link, ok, err := p.linkOf(account, slug, s)
	if err != nil {
		p.unavailable(w, err)
		return
	}
	if ok {
		view.Principal = link.Principal
		view.Factories = []web.FactoryLink{link}
	}
	web.Factories(w, http.StatusOK, view)
}

// link is the factory's entry on the account's factory list; false when the
// account is no member of it or it awaits its owner or a policy.
func (p *factoryPages) link(account string) (web.FactoryLink, bool, error) {
	slug, s, cause, err := p.resolve()
	if err != nil || cause != "" {
		return web.FactoryLink{}, false, err
	}
	return p.linkOf(account, slug, s)
}

func (p *factoryPages) linkOf(account, slug string, s *factory.State) (web.FactoryLink, bool, error) {
	principal, ok, err := p.member(account, s)
	if err != nil || !ok {
		return web.FactoryLink{}, false, err
	}
	f := frame.Build(s, frame.Settings{Now: time.Now()})
	return web.FactoryLink{Slug: slug, Href: web.FactoryPath(slug), Principal: principal,
		Roles: roles(s.Authority[principal]), Counts: web.Badges(f.Counts)}, true, nil
}

func roles(p kernel.Principal) string {
	return strings.Join(p.Roles, ", ")
}

func (p *factoryPages) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, wanted, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, web.FactoriesPath+"/"), "/")
	posted := r.Method == http.MethodPost && actionPage(wanted)
	if !posted && !getOnly(w, r) {
		return
	}
	var browser auth.Browser
	if posted {
		b, ok := p.signIn.Posted(w, r, "web action", MaxActionForm)
		if !ok {
			return
		}
		browser = b
	}
	slug, s, cause, stale, err := p.resolveStale()
	if stale != nil && !servesStale(r.URL.Path) {
		err = stale
	}
	if err != nil {
		p.unavailable(w, err)
		return
	}
	if cause != "" {
		http.Error(w, "factory "+cause+": "+web.NextStep(cause), http.StatusServiceUnavailable)
		return
	}
	if !posted {
		b, signedIn := p.signIn.Browser(r)
		if !signedIn {
			http.Redirect(w, r, auth.SignInFor(auth.ReturnPath(r.URL.RequestURI())), http.StatusFound)
			return
		}
		browser = b
	}
	principal, ok, err := p.member(browser.Account, s)
	if err != nil {
		p.unavailable(w, err)
		return
	}
	if !ok {
		http.Error(w, web.NotMember, http.StatusForbidden)
		return
	}
	asked, page, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, web.FactoriesPath+"/"), "/")
	if asked != slug {
		http.NotFound(w, r)
		return
	}
	switch page {
	case "":
		p.home(w, slug, s)
	case "members":
		p.members(w, slug, s, principal)
	case "stories", "stories/":
		p.stories(w, r, slug, s, principal, stale)
	case "head":
		p.head(w, r, s)
	case "ledger":
		p.ledgerPage(w, r, slug, s, stale)
	case "ledger/verify":
		p.verifyNow(w, r, slug, s, stale)
	case "ledger.jsonl":
		p.export(w, r, s)
	default:
		if id, ok := strings.CutPrefix(page, "requests/"); ok && id != "" && !strings.Contains(id, "/") {
			p.request(w, r, slug, s, principal, browser, id)
			return
		}
		if name, ok := strings.CutPrefix(page, "blobs/"); ok {
			p.blob(w, r, s, name)
			return
		}
		id, sub, ok := storyPage(page)
		switch {
		case !ok:
			http.NotFound(w, r)
		case sub == "events":
			p.itemEvents(w, r, slug, s, id)
		case sub == "body" || sub == "intent":
			p.itemText(w, s, id, sub)
		case sub == "revise":
			p.revise(w, r, slug, s, principal, browser, id)
		case sub == "confirm":
			p.confirm(w, r, slug, s, principal, browser, id)
		default:
			p.item(w, slug, s, id, principal, browser)
		}
	}
}

func servesStale(path string) bool {
	_, page, _ := strings.Cut(strings.TrimPrefix(path, web.FactoriesPath+"/"), "/")
	switch strings.TrimSuffix(page, "/") {
	case "stories", "ledger", "ledger/verify":
		return true
	}
	return false
}

func (p *factoryPages) home(w http.ResponseWriter, slug string, s *factory.State) {
	now := time.Now()
	web.Factory(w, http.StatusOK, web.FactoryOf(slug, frame.Build(s, frame.Settings{Now: now}), now))
}

func (p *factoryPages) stories(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, principal string, stale error) {
	now := time.Now()
	q, err := frame.ParseQuery(web.FilterQuery(r.URL.Query()), principal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.index.Sync(s, now)
	page, err := p.index.List(q, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	fault := ""
	if stale != nil {
		fault = stale.Error()
	}
	if r.URL.Query().Get("format") == "json" {
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(struct {
			frame.Page
			Stale string `json:"stale,omitempty"`
		}{page, fault})
		return
	}
	web.Stories(w, http.StatusOK, web.StoriesOf(slug, q, page, fault))
}

type Head struct {
	Seq  uint64 `json:"seq"`
	Head string `json:"head"`
}

func (p *factoryPages) head(w http.ResponseWriter, r *http.Request, s *factory.State) {
	if raw := r.URL.Query().Get("after"); raw != "" {
		after, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "expected after=N", http.StatusBadRequest)
			return
		}
		if after == s.Sequence {
			if s, err = p.hub.WaitHead(r.Context(), after, time.Now().Add(p.poll)); err != nil {
				return
			}
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	seq, head := ledger.Head(s.Events)
	_ = json.NewEncoder(w).Encode(Head{Seq: seq, Head: head})
}

func (p *factoryPages) members(w http.ResponseWriter, slug string, s *factory.State, principal string) {
	view := web.MembersView{Slug: slug, Home: web.FactoryPath(slug), NoPolicy: s.Policy == nil,
		Owner: kernel.Require(s.Authority, principal, "owner") == nil}
	if s.Policy != nil {
		for _, name := range sortedKeys(s.Policy.Members) {
			view.Members = append(view.Members, web.MemberRow{Name: name, Origin: cmp.Or(s.Policy.Origins[name], web.NotRecorded), Control: name == "self"})
		}
	}
	bound := map[string]bool{}
	if view.Owner {
		bs, err := p.store.Bindings()
		if err != nil {
			p.unavailable(w, err)
			return
		}
		for _, b := range bs {
			bound[b.Principal] = true
		}
	}
	for _, name := range sortedKeys(s.Authority) {
		pr := s.Authority[name]
		kind := "agent"
		if pr.Person {
			kind = "person"
		}
		view.Principals = append(view.Principals, web.PrincipalRow{Name: name, Kind: kind, Roles: roles(pr), Bound: bound[name]})
	}
	web.Members(w, http.StatusOK, view)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func newIndex() *frame.Index { return &frame.Index{} }
