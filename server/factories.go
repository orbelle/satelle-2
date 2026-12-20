package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/intake"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/mcp"
	"github.com/orbelle/satelle/v2/server/metrics"
	"github.com/orbelle/satelle/v2/server/web"
)

// DefaultFactorySetting names the factory the bare /v1/ path and the
// deployment's own resource serve when the database holds several; unset,
// the oldest factory is the default (sto_5a4b199a).
const DefaultFactorySetting = "SATELLE_SERVER_DEFAULT_FACTORY"

// HubPrefix is the path under which every factory of the database is served
// by name: /f/<factory>/v1/... is that factory's /v1/..., where <factory>
// is its hub ID or its slug. A host addresses it with the hub URL
// <base>/f/<factory>, which is also the factory's pages.
const HubPrefix = web.FactoriesPath + "/"

// relistEvery bounds how often an unknown factory name lists the database's
// factories again.
const relistEvery = 5 * time.Second

// factorySet is every factory ledger of one database, served by one process
// (sto_5a4b199a). The default factory is assembled at start as a
// single-factory hub always was; every other factory's store, CachedLedger,
// LedgerView, hub and pages are built on the first request that addresses
// it, and its heap is measured then (satelle_factory_heap_bytes).
type factorySet struct {
	db       *ledgerpg.DB
	listener *ledgerpg.Listener
	metrics  *metrics.Metrics
	logger   *log.Logger
	cfg      Config
	base     string
	store    *auth.Store
	bucket   blobstore.Store
	several  bool // the database held more than one factory at start

	def      *served
	defStore *ledgerpg.Store
	defSlug  atomic.Pointer[string]

	signIn *auth.SignIn
	poll   time.Duration

	mu     sync.Mutex
	rows   []ledgerpg.Factory
	listed time.Time
	built  map[string]*served

	authMu      sync.Mutex
	authorities map[string]headAuthority

	// loading serialises first loads, so that each one's heap is measured
	// with no other load beside it.
	loading sync.Mutex
}

// served is one factory of the set.
type served struct {
	id, slug string
	mu       sync.Mutex
	ready    atomic.Bool
	f        *factory.Factory
	v1       http.Handler
	pages    *factoryPages
}

func (s *factorySet) defaultID() string {
	if s.defStore == nil {
		return ""
	}
	return s.defStore.ID()
}

// Several reports whether the database held more than one factory at start.
func (s *factorySet) Several() bool { return s != nil && s.several }

// errNoFactory is a name that is no factory of the database.
var errNoFactory = errors.New("no such factory is served here")

// lookup is the factory a route names, built on first use.
func (s *factorySet) lookup(name string) (*served, error) {
	if name == "" {
		return nil, errNoFactory
	}
	if s.isDefault(name) {
		return s.def, nil
	}
	id, slug, err := s.idOf(name)
	if err != nil {
		return nil, err
	}
	if id == s.defaultID() {
		return s.def, nil
	}
	s.mu.Lock()
	sv := s.built[id]
	if sv == nil {
		sv = &served{id: id, slug: slug}
		s.built[id] = sv
	}
	s.mu.Unlock()
	if sv.ready.Load() {
		return sv, nil
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if !sv.ready.Load() {
		if err := s.build(sv); err != nil {
			return nil, err
		}
		sv.ready.Store(true)
	}
	return sv, nil
}

func (s *factorySet) isDefault(name string) bool {
	if s.def == nil {
		return false
	}
	if id := s.defaultID(); id != "" && name == id {
		return true
	}
	if s.cfg.Factory != "" && name == s.cfg.Factory {
		return true
	}
	slug := s.defSlug.Load()
	return slug != nil && *slug == name
}

// idOf finds the factory a name addresses: its hub ID, or the slug of its
// name when exactly one factory has it. An unknown name lists the factories
// again, at most every relistEvery.
func (s *factorySet) idOf(name string) (string, string, error) {
	for attempt := 0; attempt < 2; attempt++ {
		s.mu.Lock()
		rows, listed := s.rows, s.listed
		s.mu.Unlock()
		var match []ledgerpg.Factory
		for _, f := range rows {
			if f.ID == name {
				return f.ID, Slug(f.Name), nil
			}
			if f.Name != "" && Slug(f.Name) == name {
				match = append(match, f)
			}
		}
		switch {
		case len(match) == 1:
			return match[0].ID, name, nil
		case len(match) > 1:
			return "", "", fmt.Errorf("%q names %d factories here: address the factory by its hub ID", name, len(match))
		}
		if attempt == 1 || time.Since(listed) < relistEvery {
			break
		}
		if err := s.relist(); err != nil {
			return "", "", err
		}
	}
	return "", "", errNoFactory
}

func (s *factorySet) relist() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rows, err := s.db.Factories(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.rows, s.listed = rows, time.Now()
	s.mu.Unlock()
	return nil
}

// ids is every factory of the database, the default first.
func (s *factorySet) ids() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	if s.def != nil {
		out = append(out, s.defaultID())
	}
	for _, f := range s.rows {
		if f.ID != s.defaultID() {
			out = append(out, f.ID)
		}
	}
	return out
}

// Loaded is the factories this process has loaded, the default first.
func (s *factorySet) Loaded() []string {
	out := []string{}
	if s.def != nil {
		out = append(out, s.defaultID())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sv := range s.built {
		if sv.ready.Load() {
			out = append(out, id)
		}
	}
	slices.Sort(out[min(1, len(out)):])
	return out
}

// build loads factory sv.id from the database and assembles its hub and
// pages, as assemble does for the default factory, measuring the heap its
// chain takes.
func (s *factorySet) build(sv *served) error {
	s.loading.Lock()
	defer s.loading.Unlock()
	began := time.Now()
	var err error
	heap := heapAround(func() { err = s.load(sv) })
	if err != nil {
		return fmt.Errorf("factory %s: %w", sv.id, err)
	}
	s.metrics.SetFactoryHeap(sv.id, heap)
	s.logger.Printf("factory %s (%s) loaded on its first request in %s: its chain takes %.1f MB of heap",
		sv.id, sv.slug, time.Since(began).Round(time.Millisecond), float64(heap)/(1<<20))
	return nil
}

func (s *factorySet) load(sv *served) error {
	store := s.db.Store(sv.id)
	f := &factory.Factory{Store: factory.NewCachedLedger(&timedLedger{Store: store, metrics: s.metrics, other: true}),
		Dir: filepath.Join(s.cfg.Data, HostedDir, sv.id)}
	if s.bucket != nil {
		f.Blobs = blobstore.Indexed{Store: s.bucket, Index: s.db.Blobs(), Factory: store.ID}
	}
	if err := checkHosted(f, sv.id, s.logger); err != nil {
		return err
	}
	pages := &factoryPages{store: s.store, slug: sv.slug, signIn: s.signIn, index: newIndex(), poll: s.poll}
	ledger := authorityOf(f)
	var files hub.Authenticator
	if s.cfg.TokenFiles {
		files = hub.TokenFiles{Dir: f.Dir}
	}
	h := hub.Server{
		Factory:    f,
		Probe:      s.cfg.HeadProbe,
		Auth:       factoryAuth{store: s.store, files: files, authority: ledger},
		Grants:     factoryGrants{FactoryGrants: auth.FactoryGrants{Store: s.store, Factory: pages.factory}, authority: ledger},
		Members:    factoryMembers{Members: auth.Members{Store: s.store, Page: s.base + auth.InvitePath}, authority: ledger},
		CheckBlobs: f.Blobs != nil,
		Intake:     loggedIntake(s.logger.Printf, sv.slug, runIntake),
		Features:   []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials},
		Storage:    hub.Storage{Ledger: hub.StorePostgres, Blobs: hub.StoreVolume},
		Changes:    func() <-chan struct{} { return s.listener.Changed(sv.id) },
	}
	if f.Blobs != nil {
		h.Storage.Blobs = hub.StoreTigris
	}
	pages.cmd, pages.hub = h, hub.Server{Factory: f, Changes: h.Changes, Probe: h.Probe}
	pages.prime(s.logger)
	sv.f, sv.pages, sv.v1 = f, pages, s.metrics.Requests(h)
	return nil
}

// heapAround is the live heap load adds: the heap after a collection, after
// load less before it.
func heapAround(load func()) int64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	before := m.HeapAlloc
	load()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc) - int64(before)
}

// authorityOf is the factory's authority as its LedgerView last loaded it,
// loading it the first time; it adds no read of the head to a request.
func authorityOf(f *factory.Factory) func() (kernel.Authority, error) {
	return func() (kernel.Authority, error) {
		v := factory.View(f)
		if _, s := v.Moved(); s != nil {
			return s.Authority, nil
		}
		s, err := v.Current()
		if err != nil {
			return nil, err
		}
		return s.Authority, nil
	}
}

// serveHub is /f/<factory>/v1/...: the named factory's /v1/....
func (s *factorySet) serveHub(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("factory")
	sv, err := s.lookup(name)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		status := http.StatusServiceUnavailable
		if errors.Is(err, errNoFactory) {
			status, err = http.StatusNotFound, fmt.Errorf("factory %q: %w", name, errNoFactory)
		} else {
			s.logger.Printf("factory %q: %v", name, err)
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	inner := r.Clone(r.Context())
	inner.URL.Path = strings.TrimPrefix(r.URL.Path, HubPrefix+name)
	inner.URL.RawPath = ""
	sv.v1.ServeHTTP(w, inner)
}

// pagesOf is the pages of the factory a page path names (/f/<slug>/...).
func (s *factorySet) pagesOf(name string) (*factoryPages, error) {
	sv, err := s.lookup(name)
	if err != nil {
		return nil, err
	}
	return sv.pages, nil
}

// serve is /f/<slug>/...: the named factory's pages.
func (s *factorySet) serve(w http.ResponseWriter, r *http.Request) {
	name, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, HubPrefix), "/")
	p, err := s.pagesOf(name)
	switch {
	case errors.Is(err, errNoFactory):
		http.NotFound(w, r)
	case err != nil:
		s.logger.Printf("factory pages %q: %v", name, err)
		http.Error(w, "factory unavailable: "+err.Error(), http.StatusServiceUnavailable)
	default:
		p.serve(w, r)
	}
}

// factoryRow is a factory's principals as its head row holds them.
type factoryRow struct {
	id, slug  string
	authority kernel.Authority
}

// headAuthority is a factory's authority read from its head row at seq.
type headAuthority struct {
	seq       uint64
	authority kernel.Authority
}

// rowAuthorities is every factory's principals and roles, the default
// first, read from the head rows: Postgres extracts the authority from the
// sealed state, a factory's is read again only once its head has moved, and
// no factory's chain is loaded. The /f page, the sign-in's factory list and
// device approval decide from these, so they cost a small row per factory,
// not its chain (sto_5a4b199a). Each factory still verifies its own chain
// when a request first addresses it, and decides access from that.
func (s *factorySet) rowAuthorities() ([]factoryRow, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	heads, err := s.db.Heads(ctx)
	if err != nil {
		return nil, err
	}
	ids := s.ids()
	for id := range heads {
		if !slices.Contains(ids, id) {
			if err := s.relist(); err != nil {
				return nil, err
			}
			ids = s.ids()
			break
		}
	}
	out := make([]factoryRow, 0, len(ids))
	for _, id := range ids {
		seq, ok := heads[id]
		if !ok {
			continue
		}
		s.authMu.Lock()
		cached, hit := s.authorities[id]
		s.authMu.Unlock()
		if !hit || cached.seq != seq {
			at, a, err := s.db.Authority(ctx, id)
			if errors.Is(err, ledgerpg.ErrNoLedger) {
				continue
			}
			if err != nil {
				return nil, err
			}
			cached = headAuthority{seq: at, authority: a}
			s.authMu.Lock()
			s.authorities[id] = cached
			s.authMu.Unlock()
		}
		out = append(out, factoryRow{id: id, slug: s.slugOf(id), authority: cached.authority})
	}
	return out, nil
}

// slugOf is the slug a factory's pages are named by.
func (s *factorySet) slugOf(id string) string {
	if id == s.defaultID() {
		if slug := s.defSlug.Load(); slug != nil {
			return *slug
		}
		if s.cfg.Factory != "" {
			return s.cfg.Factory
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.rows {
		if f.ID == id {
			return Slug(f.Name)
		}
	}
	return id
}

// loaded is factory id when this process has loaded it.
func (s *factorySet) loaded(id string) (*served, bool) {
	if id == s.defaultID() {
		return s.def, s.def != nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.built[id]
	return sv, sv != nil && sv.ready.Load()
}

// boundPrincipal is the principal account is bound to ("" for none).
func (s *factorySet) boundPrincipal(account string) (string, error) {
	b, ok, err := s.store.Binding(account)
	if err != nil || !ok {
		return "", err
	}
	return b.Principal, nil
}

// list is /f: every factory the signed-in account is a member of. A loaded
// factory shows its counts; one not loaded is listed from its head row and
// is not loaded to list it.
func (s *factorySet) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !getOnly(w, r) {
		return
	}
	account, signedIn := s.signIn.Account(r)
	if !signedIn {
		http.Redirect(w, r, auth.SignInFor(web.FactoriesPath), http.StatusFound)
		return
	}
	view := web.FactoriesView{SignedIn: true}
	links, err := s.links(account)
	if err != nil {
		s.def.pages.unavailable(w, err)
		return
	}
	for _, link := range links {
		view.Principal = link.Principal
		view.Factories = append(view.Factories, link)
	}
	web.Factories(w, http.StatusOK, view)
}

func (s *factorySet) links(account string) ([]web.FactoryLink, error) {
	rows, err := s.rowAuthorities()
	if err != nil {
		return nil, err
	}
	principal, err := s.boundPrincipal(account)
	if err != nil || principal == "" {
		return nil, err
	}
	var out []web.FactoryLink
	for _, row := range rows {
		if sv, ok := s.loaded(row.id); ok {
			link, member, err := sv.pages.link(account)
			if err != nil {
				return nil, err
			}
			if member {
				out = append(out, link)
			}
			continue
		}
		if p, ok := row.authority[principal]; ok {
			out = append(out, web.FactoryLink{Slug: row.slug, Href: web.FactoryPath(row.slug), Principal: principal, Roles: roles(p)})
		}
	}
	return out, nil
}

// personFactories is every factory where account is bound to a person,
// from the head rows: no factory is loaded to answer it.
func (s *factorySet) personFactories(account string) ([]string, error) {
	rows, err := s.rowAuthorities()
	if err != nil {
		return nil, err
	}
	principal, err := s.boundPrincipal(account)
	if err != nil || principal == "" {
		return nil, err
	}
	var out []string
	for _, row := range rows {
		if row.id == s.defaultID() {
			got, err := s.def.pages.personFactories(account)
			if err != nil {
				return nil, err
			}
			out = append(out, got...)
			continue
		}
		if p, ok := row.authority[principal]; ok && p.Person {
			out = append(out, row.slug)
		}
	}
	return out, nil
}

// reach is the MCP's place in the factory named slug.
func (s *factorySet) reach(slug, principal string) (mcp.Place, error) {
	p, err := s.pagesOf(slug)
	if err != nil {
		return mcp.Place{}, fmt.Errorf("factory %q is not served here", slug)
	}
	return p.reach(slug, principal)
}

// resource is the factory a sign-in resource <base>/f/<factory>/v1 names.
func (s *factorySet) resource(resource string) (auth.Served, bool) {
	rest, ok := strings.CutPrefix(resource, s.base+HubPrefix)
	if !ok {
		return auth.Served{}, false
	}
	name, tail, _ := strings.Cut(rest, "/")
	if tail != strings.TrimPrefix(auth.ResourcePath, "/") {
		return auth.Served{}, false
	}
	sv, err := s.lookup(name)
	if err != nil {
		return auth.Served{}, false
	}
	return auth.Served{Ledger: authorityOf(sv.f), Lease: leaseOf(sv.pages.hub)}, true
}

// approveAgent allows an owner's approval of a device for the agent
// principal target when some factory holds target as an agent and approver
// as a person with role owner, read from the head rows: no factory is
// loaded to decide it. Each factory checks the approver again, against its
// verified ledger, whenever the grant is presented to it (factoryAuth).
func (s *factorySet) approveAgent(approver, target string) error {
	rows, err := s.rowAuthorities()
	if err != nil {
		return errors.New("the factories' ledgers are not available")
	}
	found := false
	for _, row := range rows {
		a := row.authority
		p, ok := a[target]
		found = found || ok
		if ok && !p.Person && a[approver].Person && kernel.Require(a, approver, "owner") == nil {
			return nil
		}
	}
	if !found {
		return fmt.Errorf("principal %s is not on the ledger of any factory served here", target)
	}
	return fmt.Errorf("only a person with role owner of a factory approves a device for its agent principal %s", target)
}

func leaseOf(reads hub.Server) auth.LeaseLookup {
	return func(item string) (*factory.Lease, time.Time, error) {
		s, err := reads.Current()
		if err != nil {
			return nil, time.Time{}, err
		}
		now := reads.Factory.Now()
		if it := s.Items[item]; it != nil && it.Lease != nil {
			l := *it.Lease
			return &l, now, nil
		}
		return nil, now, nil
	}
}

// factoryAuth authenticates a bearer for one factory of a hub of several:
// a sign-in token through the shared store, then the factory's token files.
// A device grant for an agent principal acts on this factory only while the
// person who approved it holds role owner here, so an owner of one factory
// never approves a device into another (sto_5a4b199a). The hub then refuses
// any principal not on this factory's ledger.
type factoryAuth struct {
	store     *auth.Store
	files     hub.Authenticator
	authority func() (kernel.Authority, error)
}

func (a factoryAuth) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	principal, kind, scope, approver, err := a.store.AuthenticateApprover(bearer)
	if errors.Is(err, hub.ErrUnauthenticated) && a.files != nil {
		return hub.Chain{a.files}.AuthenticateKind(bearer)
	}
	if err != nil || kind != auth.KindDevice || approver == principal {
		return principal, kind, scope, err
	}
	au, err := a.authority()
	if err != nil {
		return "", "", nil, err
	}
	if !au[approver].Person || kernel.Require(au, approver, "owner") != nil {
		return "", "", nil, hub.ErrNotMember
	}
	return principal, kind, scope, nil
}

func (a factoryAuth) AuthenticateScoped(bearer string) (string, *hub.Scope, error) {
	principal, _, scope, err := a.AuthenticateKind(bearer)
	return principal, scope, err
}

func (a factoryAuth) Authenticate(bearer string) (string, error) {
	principal, _, scope, err := a.AuthenticateKind(bearer)
	if err == nil && scope != nil {
		return "", hub.ErrScoped
	}
	return principal, err
}

func (a factoryAuth) AuthenticateGrant(bearer string) (hub.SeedGrant, error) {
	if _, _, _, err := a.AuthenticateKind(bearer); err != nil {
		return hub.SeedGrant{}, err
	}
	return a.store.AuthenticateGrant(bearer)
}

var (
	_ hub.KindAuthenticator   = factoryAuth{}
	_ hub.ScopedAuthenticator = factoryAuth{}
	_ hub.GrantAuthenticator  = factoryAuth{}
)

// factoryGrants is /v1/grants of one factory of several: the sign-in grants
// of principals on its ledger only, so an owner of one factory neither
// lists nor revokes another factory's grants.
type factoryGrants struct {
	auth.FactoryGrants
	authority func() (kernel.Authority, error)
}

func (g factoryGrants) ListGrants() ([]hub.GrantInfo, error) {
	all, err := g.FactoryGrants.ListGrants()
	if err != nil {
		return nil, err
	}
	a, err := g.authority()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(x hub.GrantInfo) bool { _, ok := a[x.Principal]; return !ok }), nil
}

// errSharedBinding refuses hub members rm on a hub of several factories: a
// sign-in binding serves every factory of the hub, so removing it from one
// would remove the person from all of them.
var errSharedBinding = errors.New("a sign-in binding serves every factory of this hub: remove the principal from this factory's ledger instead")

// factoryMembers is /v1/members of one factory of several: the bindings of
// principals on its ledger only; a binding is never removed through one.
type factoryMembers struct {
	auth.Members
	authority func() (kernel.Authority, error)
}

func (m factoryMembers) ListMembers() ([]hub.Member, error) {
	all, err := m.Members.ListMembers()
	if err != nil {
		return nil, err
	}
	a, err := m.authority()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(x hub.Member) bool { _, ok := a[x.Principal]; return !ok }), nil
}

func (m factoryMembers) RemoveMember(string) (hub.Member, error) {
	return hub.Member{}, errSharedBinding
}

func runIntake(ctx context.Context, f *factory.Factory, id string) error {
	return intake.Run(ctx, f, id)
}

// loggedIntake is run, logging its failure against the factory, so that an
// intake failure in a factory besides the default is never lost: the
// default's hub logs its own (sto_5a4b199a, after d590ab1f's hub.Server
// Logf; until then this is the only log of either).
func loggedIntake(logf func(string, ...any), slug string, run func(context.Context, *factory.Factory, string) error) func(context.Context, *factory.Factory, string) error {
	return func(ctx context.Context, f *factory.Factory, id string) error {
		err := run(ctx, f, id)
		if err != nil {
			logf("factory %s: intake checks of %s: %v", slug, id, err)
		}
		return err
	}
}
