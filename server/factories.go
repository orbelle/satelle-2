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
	store    *ledgerpg.Store // the factory's own store; nil for the default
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

// loadedOthers is every factory other than the default this process has
// loaded; it builds none.
func (s *factorySet) loadedOthers() []*served {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*served, 0, len(s.built))
	for _, sv := range s.built {
		if sv.ready.Load() && sv.f != nil {
			out = append(out, sv)
		}
	}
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
	// The server's super admins hold role owner here too: its first owner,
	// for a factory that has none bound (sto_59ef3821 AC3).
	grantSuperAdminsOn(f, s.store.For(sv.id), s.store, sv.slug, s.admins(), s.logger)
	bindSuperAdminsOn(f, s.store.For(sv.id), s.store, sv.slug, s.admins(), s.logger)
	// The factory's own view of the sign-in records: its bindings, grants
	// and tokens only, so a token issued for another factory never
	// authenticates here, whatever its principal's name.
	view := s.store.For(sv.id)
	pages := &factoryPages{store: view, slug: sv.slug, signIn: s.signIn, index: newIndex(), poll: s.poll}
	// With signed tokens, the factory's token files are exchanged at the
	// token endpoint and never accepted here (sto_3491dfaf AC10); with
	// signed tokens off (no keys), they are accepted here as before.
	authn := hub.Chain{view}
	if s.cfg.TokenFiles && !view.SignsTokens() {
		authn = append(authn, hub.TokenFiles{Dir: f.Dir})
	}
	h := hub.Server{
		Factory:    f,
		Probe:      s.cfg.HeadProbe,
		Auth:       authn,
		Grants:     auth.FactoryGrants{Store: view, Factory: pages.factory},
		Members:    auth.Members{Store: view, Page: s.base + auth.InvitePath, SuperAdmins: superAdminsOn(f, s.admins())},
		CheckBlobs: f.Blobs != nil,
		Intake:     runIntake,
		Logf:       factoryLogf(s.logger.Printf, sv.slug),
		Origin:     originPolicy(s.cfg.EnforceOrigin, s.metrics, s.logger, func() string { return sv.id }),
		Features:   []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials},
		Storage:    hub.Storage{Ledger: hub.StorePostgres, Blobs: hub.StoreVolume},
		Changes:    func() <-chan struct{} { return s.listener.Changed(sv.id) },
	}
	if f.Blobs != nil {
		h.Storage.Blobs = hub.StoreTigris
	}
	pages.cmd, pages.hub = h, hub.Server{Factory: f, Changes: h.Changes, Probe: h.Probe}
	pages.prime(s.logger)
	sv.f, sv.store, sv.pages, sv.v1 = f, store, pages, s.metrics.Requests(h)
	s.metrics.WatchLedger(sv.id, ledgerCounts(store, f))
	return nil
}

// ledgerCounts reads how a factory's caches in this process came up to date
// (satelle_ledger_catchups_total, Fable N4).
func ledgerCounts(store *ledgerpg.Store, f *factory.Factory) func() metrics.LedgerCounts {
	return func() metrics.LedgerCounts {
		n := metrics.LedgerCounts{Factory: store.ID()}
		if c, ok := f.Store.(*factory.CachedLedger); ok {
			n.CacheCatchUps = c.CatchUps()
		}
		if store.ID() != "" {
			v := factory.View(f)
			n.ViewCatchUps, n.ViewLoads = v.CatchUps(), v.Loads()
		}
		return n
	}
}

// followPoll is how often follow looks without a notice, should one be
// lost.
const followPoll = time.Minute

// follow keeps every factory this process serves on the ledger other
// machines change (sto_c1a132a7, Fable N1). While the process awaits its
// owner it adopts the factory another machine creates. When a seed through
// another machine archives the default factory, its store rebinds to the
// seed's factory and drops what it cached; another loaded factory that is
// archived is dropped, so the next request that names it builds whatever
// the database then holds. It acts on the notice of any factory's first
// append, with a poll once a minute behind it should a notice be lost.
func (s *factorySet) follow(claim *hub.Claim, srv *Server) {
	stop := make(chan struct{})
	srv.closers = append(srv.closers, func() { close(stop) })
	s.metrics.WatchLedger("", ledgerCounts(s.defStore, s.def.f))
	cached, _ := s.def.f.Store.(*factory.CachedLedger)
	go func() {
		for {
			created := s.listener.Created() // taken before the checks: a notice during them is not missed
			if claim == nil || claim.TryAdopt() {
				from := s.defStore.ID()
				moved, err := s.defStore.Rebind()
				switch {
				case err != nil:
					s.logger.Printf("factory %s: cannot check whether a seed replaced it: %v", from, err)
				case moved:
					if cached != nil {
						cached.Drop()
					}
					s.logger.Printf("factory %s was replaced by a seed through another machine: serving %s", from, s.defStore.ID())
					if err := s.relist(); err != nil {
						s.logger.Printf("factories: cannot list them again after a seed: %v", err)
					}
				}
				s.dropArchived()
			}
			select {
			case <-stop:
				return
			case <-created:
			case <-time.After(followPoll):
			}
		}
	}()
}

// dropArchived removes each loaded factory, other than the default, that
// the database has archived.
func (s *factorySet) dropArchived() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.built))
	for id, sv := range s.built {
		if sv.ready.Load() {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	archived, err := s.db.Archived(ctx, ids)
	if err != nil {
		s.logger.Printf("factories: cannot check which are archived: %v", err)
		return
	}
	if len(archived) == 0 {
		return
	}
	s.mu.Lock()
	for _, id := range archived {
		delete(s.built, id)
	}
	s.mu.Unlock()
	for _, id := range archived {
		s.metrics.ForgetLedger(id)
		s.logger.Printf("factory %s was archived through another machine: no longer served here", id)
	}
	if err := s.relist(); err != nil {
		s.logger.Printf("factories: cannot list them again after an archive: %v", err)
	}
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

// boundIn is the principal account is bound to in each factory, by hub ID.
func (s *factorySet) boundIn(account string) (map[string]string, error) {
	all, err := s.store.BindingsOf(account)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for _, b := range all {
		out[b.Factory] = b.Principal
	}
	return out, nil
}

func (s *factorySet) links(account string) ([]web.FactoryLink, error) {
	rows, err := s.rowAuthorities()
	if err != nil {
		return nil, err
	}
	bound, err := s.boundIn(account)
	if err != nil || len(bound) == 0 {
		return nil, err
	}
	var out []web.FactoryLink
	for _, row := range rows {
		principal, ok := bound[row.id]
		if !ok {
			continue
		}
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
	bound, err := s.boundIn(account)
	if err != nil || len(bound) == 0 {
		return nil, err
	}
	var out []string
	for _, row := range rows {
		principal, ok := bound[row.id]
		if !ok {
			continue
		}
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

// reach is the MCP's place of account in the factory named slug.
func (s *factorySet) reach(slug, account string) (mcp.Place, error) {
	p, err := s.pagesOf(slug)
	if err != nil {
		return mcp.Place{}, fmt.Errorf("factory %q is not served here", slug)
	}
	return p.reach(slug, account)
}

// resource is the factory a sign-in resource <base>/f/<factory>/v1 names:
// its hub ID, its principals from its head row (so a device approval loads
// no chain) and its leases, which load the factory when a lease credential
// is asked for.
func (s *factorySet) resource(resource string) (auth.Served, bool) {
	rest, ok := strings.CutPrefix(resource, s.base+HubPrefix)
	if !ok {
		return auth.Served{}, false
	}
	name, tail, _ := strings.Cut(rest, "/")
	if tail != strings.TrimPrefix(auth.ResourcePath, "/") {
		return auth.Served{}, false
	}
	id, _, err := s.idOf(name)
	if err != nil {
		return auth.Served{}, false
	}
	if id == s.defaultID() {
		return auth.Served{Factory: id, Ledger: authorityOf(s.def.f), Lease: leaseOf(s.def.pages.hub), TokenFiles: s.tokenFiles(id)}, true
	}
	return auth.Served{Factory: id, TokenFiles: s.tokenFiles(id),
		Ledger: func() (kernel.Authority, error) { return s.rowAuthority(id) },
		Lease: func(item string) (*factory.Lease, time.Time, error) {
			sv, err := s.lookup(id)
			if err != nil {
				return nil, time.Time{}, err
			}
			return leaseOf(sv.pages.hub)(item)
		}}, true
}

// rowAuthority is factory id's principals from its head row.
func (s *factorySet) rowAuthority(id string) (kernel.Authority, error) {
	rows, err := s.rowAuthorities()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.id == id {
			return row.authority, nil
		}
	}
	return nil, errNoFactory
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

func runIntake(ctx context.Context, f *factory.Factory, id string) error {
	return intake.Run(ctx, f, id)
}

// admins are the super admins of the server's settings (checked at start).
func (s *factorySet) admins() []auth.SuperAdmin {
	a, _ := auth.ParseSuperAdmins(s.cfg.SuperAdmins, s.cfg.OwnerEmail, s.cfg.OwnerPrincipal)
	return a
}

// tokenFiles is factory id's hub token files, read from its directory once
// it is loaded, for the token endpoint's exchange; nil without
// --token-files.
func (s *factorySet) tokenFiles(id string) hub.Authenticator {
	if !s.cfg.TokenFiles {
		return nil
	}
	return factoryTokenFiles{set: s, id: id}
}

type factoryTokenFiles struct {
	set *factorySet
	id  string
}

func (t factoryTokenFiles) Authenticate(bearer string) (string, error) {
	sv, err := t.set.lookup(t.id)
	if err != nil || sv.f == nil {
		return "", hub.ErrUnauthenticated
	}
	return hub.TokenFiles{Dir: sv.f.Dir}.Authenticate(bearer)
}

// factoryLogf is a factory's hub log: every line names the factory, so that
// an intake failure in a factory besides the default is logged once, by
// its hub (hub.Server.Logf), and is never lost or mistaken for the
// default's (sto_5a4b199a).
func factoryLogf(logf func(string, ...any), slug string) func(string, ...any) {
	return func(format string, args ...any) {
		logf("factory %s: "+format, append([]any{slug}, args...)...)
	}
}
