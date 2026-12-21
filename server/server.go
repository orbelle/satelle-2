// Package server assembles satelle-server (SPEC 17.1, 17.3, 17.4.2): the
// signed-out page, sign-in and sign-out, the account's connections,
// /healthz, the upstream OIDC sign-in, the CLI's OAuth authorization server
// (metadata, /oauth/authorize, /oauth/token, /oauth/revoke, the device
// authorization grant and its /device page) and the /v1 hub of one factory,
// whose bearers are sign-in tokens and, with TokenFiles, today's token files.
// It imports no driver, gate, hook, gitx or tui package.
package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/mcp"
	"github.com/orbelle/satelle/v2/server/metrics"
	"github.com/orbelle/satelle/v2/server/web"
	"github.com/orbelle/satelle/v2/web/assets"
)

// Config is satelle-server's configuration. Every field but Data, TokenFiles,
// ImportAuthFiles, HTTP and Log comes from a SATELLE_SERVER_* variable
// (FromEnv).
type Config struct {
	Data       string // the volume: the ledger, and auth/ beside it
	TokenFiles bool   // also accept the volume's hub token files

	// DatabaseURL (SATELLE_SERVER_DATABASE_URL, a secret) keeps the sign-in
	// records in that Postgres database instead of the volume's auth/
	// files, and the factory's ledger there too (server/ledgerpg) unless
	// the volume holds a ledger the database does not. Its password never
	// appears in a log line or error.
	DatabaseURL string
	// ImportAuthFiles copies the volume's auth/ files into the database
	// once, at the first start with DatabaseURL.
	ImportAuthFiles bool
	// LedgerAudit (SATELLE_SERVER_LEDGER_AUDIT_EVERY) is how often a commit
	// to the ledger in Postgres also checks the whole state: one commit in
	// that many, 0 for never, 1 for every commit; "" is
	// ledgerpg.DefaultAudit.
	LedgerAudit string

	BlobBucket   string
	BlobEndpoint string
	BlobClient   s3store.Client

	BaseURL        string // SATELLE_SERVER_BASE_URL, an origin
	SiteURL        string // SATELLE_SERVER_SITE_URL, an origin or ""
	Issuer         string // SATELLE_SERVER_OIDC_ISSUER
	ClientID       string // SATELLE_SERVER_OIDC_CLIENT_ID
	ClientSecret   string // SATELLE_SERVER_OIDC_CLIENT_SECRET, a secret
	Namespace      string // SATELLE_SERVER_OIDC_NAMESPACE
	OwnerEmail     string // SATELLE_SERVER_OWNER_EMAIL
	OwnerPrincipal string // SATELLE_SERVER_OWNER_PRINCIPAL
	// SuperAdmins (SATELLE_SERVER_SUPER_ADMINS) lists the super admins,
	// EMAIL or PRINCIPAL=EMAIL: role owner on the default factory, as
	// before, and on every other factory served where the principal is
	// theirs (sto_4226358e, sto_59ef3821).
	SuperAdmins string
	Factory     string
	// DefaultFactory (SATELLE_SERVER_DEFAULT_FACTORY) is the hub ID of the
	// factory the bare /v1/ serves when the database holds several; ""
	// for the oldest.
	DefaultFactory string
	// EnforceOrigin (SATELLE_SERVER_ENFORCE_ORIGIN=1) refuses a command
	// naming a host or session other than its token's; unset, such a
	// command is recorded as sent, counted and logged (one release, to see
	// who would be refused).
	EnforceOrigin bool

	MCPOrigins []string // SATELLE_SERVER_MCP_ORIGINS, origins besides BaseURL allowed at /mcp
	// TokenPublicKeys (SATELLE_SERVER_TOKEN_PUBLIC_KEYS) lists the Ed25519
	// public keys signed hub tokens are verified with, "kid:key,...";
	// TokenSigningKey (SATELLE_SERVER_TOKEN_SIGNING_KEY, a secret, "kid:seed")
	// is the key web signs them with. Public keys and no signing key verify
	// only; neither generates a key for this process alone, logged
	// (sto_3491dfaf).
	TokenPublicKeys string
	TokenSigningKey string
	// OpaqueTokensUntil (SATELLE_SERVER_OPAQUE_TOKENS_UNTIL, a date or an
	// RFC 3339 time) accepts an opaque access token of the previous release
	// on a hub request until then; "" refuses every one.
	OpaqueTokensUntil string
	// AuthPool, when set, configures the sign-in records' Postgres pool
	// too (a test counts its statements with a tracer).
	AuthPool  func(*pgxpool.Config)
	Version   string
	Commit    string
	LongPoll  time.Duration
	HeadProbe time.Duration
	Clients   *auth.ClientFetcher

	HTTP *http.Client // to the provider; nil for a default
	Log  *log.Logger  // never given a bearer, code or secret

	LogLevel    string
	SlowRequest time.Duration
	WarnRequest time.Duration

	Machine       string
	HealthTimeout time.Duration
}

const LogLevelSetting = "SATELLE_SERVER_LOG_LEVEL"

// FromEnv reads the SATELLE_SERVER_* settings.
func FromEnv(getenv func(string) string) Config {
	return Config{
		BaseURL:           strings.TrimSpace(getenv("SATELLE_SERVER_BASE_URL")),
		SiteURL:           strings.TrimSpace(getenv("SATELLE_SERVER_SITE_URL")),
		Issuer:            strings.TrimSpace(getenv("SATELLE_SERVER_OIDC_ISSUER")),
		ClientID:          strings.TrimSpace(getenv("SATELLE_SERVER_OIDC_CLIENT_ID")),
		ClientSecret:      getenv("SATELLE_SERVER_OIDC_CLIENT_SECRET"),
		Namespace:         strings.TrimSpace(getenv("SATELLE_SERVER_OIDC_NAMESPACE")),
		OwnerEmail:        strings.TrimSpace(getenv("SATELLE_SERVER_OWNER_EMAIL")),
		OwnerPrincipal:    strings.TrimSpace(getenv("SATELLE_SERVER_OWNER_PRINCIPAL")),
		SuperAdmins:       getenv(auth.SuperAdminsSetting),
		Factory:           strings.TrimSpace(getenv(FactorySetting)),
		DefaultFactory:    strings.TrimSpace(getenv(DefaultFactorySetting)),
		MCPOrigins:        strings.FieldsFunc(getenv(MCPOriginsSetting), func(r rune) bool { return r == ',' || unicode.IsSpace(r) }),
		TokenPublicKeys:   strings.TrimSpace(getenv(TokenPublicKeysSetting)),
		TokenSigningKey:   strings.TrimSpace(getenv(TokenSigningKeySetting)),
		OpaqueTokensUntil: strings.TrimSpace(getenv(OpaqueTokensUntilSetting)),
		DatabaseURL:       strings.TrimSpace(getenv(DatabaseURLSetting)),
		BlobBucket:        strings.TrimSpace(getenv(BlobBucketSetting)),
		BlobEndpoint:      strings.TrimSpace(getenv("SATELLE_SERVER_BLOB_ENDPOINT")),
		LogLevel:          strings.TrimSpace(getenv(LogLevelSetting)),
		Machine:           strings.TrimSpace(getenv(MachineSetting)),
		EnforceOrigin:     strings.TrimSpace(getenv(EnforceOriginSetting)) == "1",
		LedgerAudit:       strings.TrimSpace(getenv(LedgerAuditSetting)),
	}
}

const MCPOriginsSetting = "SATELLE_SERVER_MCP_ORIGINS"

const DatabaseURLSetting = "SATELLE_SERVER_DATABASE_URL"

const LedgerAuditSetting = "SATELLE_SERVER_LEDGER_AUDIT_EVERY"

func RetiredSettings(environ []string) error {
	var named []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if rest, ok := strings.CutPrefix(name, "SATELLE_DEV_"); ok {
			named = append(named, fmt.Sprintf("%s is retired: set SATELLE_SERVER_%s instead", name, rest))
		}
	}
	if len(named) == 0 {
		return nil
	}
	slices.Sort(named)
	return errors.New(strings.Join(named, "; "))
}

// Base checks that raw is an origin (scheme, host, optional port; no path,
// query, fragment or userinfo), HTTPS unless the host is loopback, and
// returns it without a trailing slash.
func Base(raw string) (string, error) { return origin("SATELLE_SERVER_BASE_URL", raw) }

func Site(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	return origin("SATELLE_SERVER_SITE_URL", raw)
}

func origin(setting, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%s %q must be an origin (scheme, host, optional port; no path)", setting, raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(u.Hostname())
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("%s %q must use HTTPS", setting, raw)
		}
	default:
		return "", fmt.Errorf("%s %q must use HTTPS", setting, raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// Server is a configured satelle-server.
type Server struct {
	http.Handler
	Factory *factory.Factory
	Store   *auth.Store
	SignIn  *auth.SignIn
	// Claim serves /v1 while an empty volume awaits its owner; nil when the
	// volume held a ledger at start.
	Claim *hub.Claim
	// Ledger is the factory's ledger in Postgres; nil when it is on the
	// volume.
	Ledger  *ledgerpg.Store
	Metrics *metrics.Metrics

	factories *factorySet
	closers   []func()
}

// Close releases the database connections, if any.
func (s *Server) Close() error {
	for _, c := range slices.Backward(s.closers) {
		c()
	}
	s.closers = nil
	if s.Store == nil {
		return nil
	}
	return s.Store.Close()
}

// HostedDir is where a factory whose ledger is in Postgres keeps its blobs
// and token files on the volume (until blobs move to a bucket).
const HostedDir = "hosted"

// AwaitingOwner reports whether the volume still awaits its owner's seed or
// init.
func (s *Server) AwaitingOwner() bool { return s.Claim != nil && !s.Claim.Ready() }

// holdsLedger reports whether the volume holds a ledger: data/authority (a
// seeded volume) or a flat data/state.json.
func holdsLedger(data string) (bool, error) {
	for _, name := range []string{"authority", "state.json"} {
		if _, err := os.Lstat(filepath.Join(data, name)); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// OpenFactory opens the ledger on a hub volume: data/authority when it is
// mounted there (a seeded volume), else data itself.
func OpenFactory(data string) (*factory.Factory, error) {
	dir := data
	mounted := filepath.Join(data, "authority")
	if _, err := os.Lstat(mounted); err == nil {
		dir = mounted
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, err := os.Lstat(filepath.Join(dir, "state.json")); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s holds no ledger", data)
	}
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("a replica cannot serve")
	}
	f := &factory.Factory{Dir: dir}
	s, err := factory.View(f).Current()
	if err != nil {
		return nil, fmt.Errorf("hub needs an existing satelle init runtime: %w", err)
	}
	if !s.Blank || len(s.Authority) == 0 {
		return nil, errors.New("hub needs a schema 3 ledger with an owner")
	}
	if target, err := f.RetiredTo(); err != nil {
		return nil, err
	} else if target != "" {
		return nil, errors.New("local writer retired; serve the hosted hub")
	}
	return f, nil
}

// New checks cfg and the volume and assembles satelle-server. It refuses to
// start while no owner is bound and either owner setting is empty, and on an
// empty volume whenever either is empty. An empty volume (lost+found and
// auth/ ignored) awaits its owner: the first verified sign-in with the
// owner email binds the pending owner, every /v1 route but seed and init
// answers 503 awaiting owner, and only the pending owner seeds or inits it.
// SATELLE_SEED_TOKEN is never read. With DatabaseURL the sign-in records
// are kept in Postgres (openDatabase); a database that cannot be reached is
// an error, never a fallback to the files.
func New(cfg Config) (_ *Server, err error) {
	logger := cfg.Log
	if logger == nil {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	base, err := Base(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	site, err := Site(cfg.SiteURL)
	if err != nil {
		return nil, err
	}
	for name, v := range map[string]string{
		"SATELLE_SERVER_OIDC_ISSUER":        cfg.Issuer,
		"SATELLE_SERVER_OIDC_CLIENT_ID":     cfg.ClientID,
		"SATELLE_SERVER_OIDC_CLIENT_SECRET": cfg.ClientSecret,
		"SATELLE_SERVER_OIDC_NAMESPACE":     cfg.Namespace,
	} {
		if v == "" {
			return nil, fmt.Errorf("%s is not set", name)
		}
	}
	var mcpOrigins []string
	for _, raw := range cfg.MCPOrigins {
		o, err := origin(MCPOriginsSetting, raw)
		if err != nil {
			return nil, err
		}
		mcpOrigins = append(mcpOrigins, o)
	}
	if cfg.Factory != "" {
		if err := CheckSlug(cfg.Factory); err != nil {
			return nil, err
		}
	}
	a, err := assemble(cfg, logger, base, true)
	if err != nil {
		return nil, err
	}
	srv, f, claim, store, reads, pages := a.srv, a.factory, a.claim, a.srv.Store, a.pages.hub, a.pages
	defer func() {
		if err != nil {
			srv.Close()
		}
	}()
	ledger := func() (kernel.Authority, error) {
		s, err := reads.Current()
		if err != nil {
			return nil, err
		}
		return s.Authority, nil
	}
	lease := func(item string) (*factory.Lease, time.Time, error) {
		s, err := reads.Current()
		if err != nil {
			return nil, time.Time{}, err
		}
		now := f.Now()
		if it := s.Items[item]; it != nil && it.Lease != nil {
			l := *it.Lease
			return &l, now, nil
		}
		return nil, now, nil
	}
	signIn := &auth.SignIn{
		RP:             &auth.RP{Issuer: cfg.Issuer, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, HTTP: cfg.HTTP, Log: logger},
		Store:          store,
		Base:           base,
		Site:           site,
		Namespace:      cfg.Namespace,
		OwnerEmail:     cfg.OwnerEmail,
		OwnerPrincipal: cfg.OwnerPrincipal,
		Ledger:         ledger,
		Lease:          lease,
		Log:            logger,
		Clients:        cfg.Clients,
		SuperAdmins:    a.admins,
	}
	if cfg.TokenFiles {
		signIn.TokenFiles = hub.TokenFiles{Dir: f.Dir}
	}
	signIn.SuperAdminFactories = func(principal string) []string {
		// The other factories this process has loaded whose ledgers record
		// the admin's grant: only there is its account bound to it. A
		// factory not loaded yet is never loaded here (Fable B3-1): it binds
		// the admin when it loads (bindSuperAdminsOn).
		if a.set == nil {
			return nil
		}
		var ids []string
		for _, sv := range a.set.loadedOthers() {
			if ok, _ := sv.f.SuperAdminGranted(principal); ok {
				ids = append(ids, sv.id)
			}
		}
		return ids
	}
	if claim != nil {
		signIn.AwaitingOwner = func() bool { return !claim.Ready() }
	}
	if err := signIn.CheckOwner(); err != nil {
		return nil, err
	}
	if owner, bound, err := store.Owner(); err != nil {
		return nil, err
	} else if bound && claim != nil {
		logger.Printf("pending owner bound: principal %q; the volume awaits its seed or init", owner.Principal)
	} else if bound {
		logger.Printf("owner bound: principal %q; the owner settings are not read", owner.Principal)
	} else if claim != nil && a.stateless {
		logger.Printf("empty database awaiting its owner: the first verified sign-in with the owner email binds principal %q", cfg.OwnerPrincipal)
	} else if claim != nil {
		logger.Printf("empty volume awaiting its owner: the first verified sign-in with the owner email binds principal %q", cfg.OwnerPrincipal)
	} else if a, err := ledger(); err != nil {
		return nil, err
	} else if p, ok := a[cfg.OwnerPrincipal]; !ok || !p.Person || kernel.Require(a, cfg.OwnerPrincipal, "owner") != nil {
		logger.Printf("owner binding refused: principal %q is not a person with role owner on the ledger", cfg.OwnerPrincipal)
	}
	pages.signIn, pages.index, pages.poll = signIn, newIndex(), cmp.Or(cfg.LongPoll, web.LongPoll*time.Second)
	signIn.Factories = pages.personFactories
	if claim == nil {
		heap := heapAround(func() { pages.prime(logger) })
		if a.set != nil && a.set.defaultID() != "" {
			srv.Metrics.SetFactoryHeap(a.set.defaultID(), a.heap+heap)
		}
	}
	set := a.set
	listPage, factoryPage, reach := pages.list, pages.serve, pages.reach
	if set != nil {
		set.signIn, set.poll = signIn, pages.poll
		if slug, err := pages.factory(); err == nil && slug != "" {
			set.defSlug.Store(&slug)
		}
		signIn.Resources = set.resource
		if set.Several() {
			signIn.Factories = set.personFactories
			listPage, factoryPage, reach = set.list, set.serve, set.reach
		}
	}
	build := web.Build{Version: cfg.Version, Commit: cfg.Commit}.Resolved()
	mux := http.NewServeMux()
	health := a.health(web.ServerName, build, cfg, logger)
	health.routes(mux)
	mux.Handle("GET "+InfoPath, srv.Metrics.Requests(serveInfo(web.ServerName, build)))
	mux.HandleFunc("/{$}", signIn.Home)
	mux.HandleFunc(auth.SignInPath, signIn.SignInPage)
	mux.HandleFunc(auth.SignOutPath, signIn.SignOut)
	mux.HandleFunc(auth.ConnectionsPath, signIn.Connections)
	mux.HandleFunc(web.FactoriesPath, listPage)
	mux.HandleFunc(web.FactoriesPath+"/", factoryPage)
	if set != nil {
		mux.HandleFunc(HubPrefix+"{factory}/v1/", set.serveHub)
		mux.HandleFunc("GET "+auth.ProtectedResourceRoot+HubPrefix+"{factory}/v1", signIn.ProtectedResource)
	}
	mux.Handle("GET "+assets.Prefix, web.Static())
	mux.HandleFunc(auth.LoginPath, signIn.Login)
	mux.HandleFunc(auth.CallbackPath, signIn.Callback)
	mux.HandleFunc("GET "+auth.ProtectedResourcePath, signIn.ProtectedResource)
	mux.HandleFunc("GET "+auth.ServerMetadataPath, signIn.ServerMetadata)
	mux.HandleFunc(auth.AuthorizePath, signIn.Authorize)
	mux.HandleFunc(auth.TokenPath, signIn.Token)
	mux.HandleFunc("GET "+KeySetPath, serveKeySet(store.TokenConfig()))
	mux.HandleFunc(auth.RevokePath, signIn.Revoke)
	mux.HandleFunc("GET "+auth.MCPProtectedResourcePath, signIn.MCPProtectedResource)
	mux.HandleFunc(auth.RegisterPath, signIn.Register)
	mux.HandleFunc(auth.ConsentPath, signIn.Consent)
	mux.HandleFunc(auth.DeviceAuthorizationPath, signIn.DeviceAuthorization)
	mux.HandleFunc(auth.DevicePath, signIn.Device)
	mux.HandleFunc(auth.InvitePath, signIn.Invite)
	mux.HandleFunc(auth.InviteRedeemPath, signIn.RedeemInvitation)
	mux.Handle(auth.MCPResourcePath, &mcp.Handler{Base: base, Origins: mcpOrigins, Version: build.Version,
		Store: store, Reach: reach, Tools: append(mcp.Tools(), mcp.Diagnostics(func(ctx context.Context) any { return health.Diagnostics(ctx) })), Log: logger})
	mux.Handle("/v1/", a.v1)
	srv.Handler, srv.SignIn = web.WithBuild(mux, build), signIn
	return srv, nil
}

type assembly struct {
	srv       *Server
	v1        http.Handler
	factory   *factory.Factory
	claim     *hub.Claim
	pages     *factoryPages
	ledger    *ledgerpg.DB
	bucket    blobstore.Store
	authn     hub.Chain
	stateless bool
	// set is every factory of the database (nil for a ledger on the
	// volume); heap is what loading the default factory's chain took.
	set  *factorySet
	heap int64
	// admins are the super admins of the settings (sto_4226358e).
	admins []auth.SuperAdmin
}

func (a *assembly) health(name string, build web.Build, cfg Config, logger *log.Logger) *health {
	srv := a.srv
	blobs, _ := a.bucket.(blobstore.Prober)
	return &health{name: name, build: build, machine: cfg.Machine, timeout: cmp.Or(cfg.HealthTimeout, DefaultHealthTimeout),
		ledger: a.ledger, blobs: blobs, metrics: srv.Metrics, auth: a.authn, log: logger, started: time.Now(),
		head: func() (factory.Head, error) { return srv.Factory.Head() }}
}

func Stateless(cfg Config) error {
	for _, s := range []struct{ name, value string }{
		{DatabaseURLSetting, cfg.DatabaseURL},
		{BlobBucketSetting, cfg.BlobBucket},
	} {
		if s.value == "" {
			return fmt.Errorf("%s is not set: satelle-server keeps no local data, so its ledger, sign-ins and sessions are in Postgres and its blobs in the bucket", s.name)
		}
	}
	if cfg.TokenFiles {
		return errors.New("token files are retired: satelle-server keeps no local data")
	}
	if cfg.ImportAuthFiles {
		return errors.New("auth file imports are retired: satelle-server keeps no local data")
	}
	return nil
}

const BlobBucketSetting = "SATELLE_SERVER_BLOB_BUCKET"

const ScratchPrefix = "satelle-server-"

func assemble(cfg Config, logger *log.Logger, base string, needOwner bool) (_ *assembly, err error) {
	stateless := cfg.Data == ""
	if stateless {
		if err := Stateless(cfg); err != nil {
			return nil, err
		}
	}
	admins, err := auth.ParseSuperAdmins(cfg.SuperAdmins, cfg.OwnerEmail, cfg.OwnerPrincipal)
	if err != nil {
		return nil, err
	}
	var debug bool
	switch strings.ToLower(cfg.LogLevel) {
	case "", "info":
	case "debug":
		debug = true
	default:
		return nil, fmt.Errorf("%s %q must be info or debug", LogLevelSetting, cfg.LogLevel)
	}
	measured := metrics.New(logger, debug, cfg.SlowRequest, cfg.WarnRequest)
	if cfg.BlobBucket != "" && cfg.DatabaseURL == "" {
		return nil, errors.New("SATELLE_SERVER_BLOB_BUCKET needs SATELLE_SERVER_DATABASE_URL: blobs in the bucket are indexed per factory in hub_blobs")
	}
	srv := &Server{Metrics: measured}
	defer func() {
		if err != nil {
			srv.Close()
		}
	}()
	if stateless {
		scratch, err := os.MkdirTemp("", ScratchPrefix)
		if err != nil {
			return nil, fmt.Errorf("a stateless server needs a writable temporary directory: %w", err)
		}
		srv.closers = append(srv.closers, func() { os.RemoveAll(scratch) })
		cfg.Data = scratch
	}
	held, err := holdsLedger(cfg.Data)
	if err != nil {
		return nil, err
	}
	var ledgerDB *ledgerpg.DB
	var factories []ledgerpg.Factory
	if cfg.DatabaseURL != "" {
		if ledgerDB, factories, err = openLedger(cfg, logger); err != nil {
			return nil, err
		}
		srv.closers = append(srv.closers, ledgerDB.Close)
		if held && len(factories) == 0 {
			logger.Printf("ledger on the volume under %s: the database holds no factory ledger, so the volume's stays in use until it is imported", cfg.Data)
			ledgerDB.Close()
			srv.closers, ledgerDB = nil, nil
		}
	}
	var f *factory.Factory
	var defaultHeap int64
	var pgStore *ledgerpg.Store
	var listener *ledgerpg.Listener
	var bucket blobstore.Store
	switch {
	case ledgerDB != nil:
		id := ""
		if len(factories) > 0 {
			id = factories[0].ID
		}
		pgStore = ledgerDB.Store(id)
		if id == "" {
			pgStore.OnlyFactory()
		}
		listener = ledgerDB.Listen()
		srv.closers = append(srv.closers, listener.Close)
		f = &factory.Factory{Store: factory.NewCachedLedger(&timedLedger{Store: pgStore, metrics: measured}), Dir: filepath.Join(cfg.Data, HostedDir)}
		if cfg.BlobBucket != "" {
			if bucket, err = openBucket(cfg, filepath.Join(f.Dir, "spool")); err != nil {
				return nil, err
			}
			f.Blobs = blobstore.Indexed{Store: bucket, Index: ledgerDB.Blobs(), Factory: pgStore.ID}
			logger.Printf("blobs in bucket %s by content address, indexed per factory in hub_blobs", cfg.BlobBucket)
		}
		if id != "" {
			if held {
				logger.Printf("the volume's ledger under %s is not read: factory %s's ledger is in Postgres", cfg.Data, id)
			}
			var err error
			defaultHeap = heapAround(func() { err = checkHosted(f, id, logger) })
			if err != nil {
				return nil, err
			}
		} else if err := hub.Empty(cfg.Data); err != nil {
			return nil, fmt.Errorf("%s holds no ledger and is not an empty volume: %w", cfg.Data, err)
		} else if needOwner && (cfg.OwnerEmail == "" || cfg.OwnerPrincipal == "") && stateless {
			return nil, errors.New("an empty database awaits its owner: set SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL")
		} else if needOwner && (cfg.OwnerEmail == "" || cfg.OwnerPrincipal == "") {
			return nil, errors.New("an empty database and volume await their owner: set SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL")
		}
	case held:
		if f, err = OpenFactory(cfg.Data); err != nil {
			return nil, err
		}
		if cfg.BlobBucket != "" {
			logger.Printf("SATELLE_SERVER_BLOB_BUCKET is set but the ledger is on the volume: blobs stay under %s until the ledger is imported", filepath.Join(f.Dir, "blobs"))
		}
	default:
		if err := hub.Empty(cfg.Data); err != nil {
			return nil, fmt.Errorf("%s holds no ledger and is not an empty volume: %w", cfg.Data, err)
		}
		if needOwner && (cfg.OwnerEmail == "" || cfg.OwnerPrincipal == "") {
			return nil, errors.New("an empty volume awaits its owner: set SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL")
		}
	}
	authDir := filepath.Join(cfg.Data, hub.AuthDir)
	var store *auth.Store
	if cfg.DatabaseURL != "" {
		store, err = openDatabase(cfg, authDir, logger)
	} else if cfg.ImportAuthFiles {
		err = errors.New("--import-auth-files imports into the database: set SATELLE_SERVER_DATABASE_URL")
	} else {
		store, err = auth.Open(authDir)
	}
	if err != nil {
		return nil, err
	}
	if pgStore != nil {
		// Every sign-in record is one factory's: the store serves the default
		// factory, and the records written before factories were named are
		// its (existing tokens bind to the default factory on migration).
		store.SetDefault(pgStore.ID())
		store.NameDefault(pgStore.ID)
		if err := store.Adopt(pgStore.ID()); err != nil {
			store.Close()
			return nil, fmt.Errorf("give the sign-in records to the default factory: %w", err)
		}
	}
	srv.Store = store
	tokens, err := signedTokens(cfg, logger, measured)
	if err != nil {
		store.Close()
		return nil, err
	}
	store.UseTokens(tokens)
	srv.watchRevocations(logger)
	awaiting := f == nil || (pgStore != nil && pgStore.ID() == "")
	if f == nil {
		f = &factory.Factory{Dir: filepath.Join(cfg.Data, "authority")}
	}
	pages := &factoryPages{store: store, slug: cfg.Factory}
	// With signed tokens the hub accepts them (and, by the opaque-token
	// setting, opaque ones): a hub token file is exchanged at the token
	// endpoint and never accepted on /v1 (sto_3491dfaf AC10). With signed
	// tokens off (no keys) token files are accepted on /v1 as before. The
	// claim of an empty volume knows the token files it seeds with.
	authn := hub.Chain{store}
	claimAuthn := authn
	if cfg.TokenFiles {
		claimAuthn = hub.Chain{store, hub.TokenFiles{Dir: f.Dir}}
		if !store.SignsTokens() {
			// Signed tokens off (no keys): token files on /v1 as before.
			authn = claimAuthn
		}
	}
	h := hub.Server{
		Factory:    f,
		Probe:      cfg.HeadProbe,
		Auth:       authn,
		Grants:     auth.FactoryGrants{Store: store, Factory: func() (string, error) { return pages.factory() }},
		Members:    auth.Members{Store: store, Page: base + auth.InvitePath, SuperAdmins: func() []string { return auth.SuperAdminPrincipals(admins) }},
		CheckBlobs: f.Blobs != nil,
		Intake:     runIntake,
		Features:   []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials},
		Storage:    hub.Storage{Ledger: hub.StoreVolume, Blobs: hub.StoreVolume},
		Logf:       logger.Printf,
		Origin:     originPolicy(cfg.EnforceOrigin, measured, logger, func() string { return store.Factory() }),
	}
	boundOwner := func() (string, error) {
		b, ok, err := store.Owner()
		if err != nil || !ok {
			return "", err
		}
		return b.Principal, nil
	}
	switch {
	case pgStore != nil:
		h.Storage.Ledger = hub.StorePostgres
		if f.Blobs != nil {
			h.Storage.Blobs = hub.StoreTigris
		}
		hosted, cached := f, f.Store.(*factory.CachedLedger)
		h.Blank = &hub.BlankSeed{Owner: boundOwner, TokenFiles: cfg.TokenFiles, Volume: cfg.Data,
			Publish: func(blank *factory.State, kept []string, seeded string) error {
				if err := publishHosted(pgStore, cached, hosted.Dir, bucket, blank, kept, seeded); err != nil {
					return err
				}
				logger.Printf("factory %s archived at sequence %d; the seed's factory %s is served from Postgres", blank.HubID, blank.Sequence, pgStore.ID())
				return nil
			}}
	case f.Dir == filepath.Join(cfg.Data, "authority"):
		h.Blank = &hub.BlankSeed{Owner: boundOwner, TokenFiles: cfg.TokenFiles, Volume: cfg.Data, Publish: hub.VolumePublish(cfg.Data)}
	}
	if listener != nil {
		h.Changes = func() <-chan struct{} { return listener.Changed(pgStore.ID()) }
	}
	several := len(factories) > 1
	var claim *hub.Claim
	if awaiting {
		if claim, err = hub.NewClaim(cfg.Data, claimAuthn, boundOwner, cfg.TokenFiles, h); err != nil {
			return nil, err
		}
		if pgStore != nil {
			hosted := f
			claim.InStore(hosted, func(name, owner string) (hub.Position, error) {
				if _, err := factory.InitOwnedIn(hosted.Store, name, factory.Owner{Name: owner}); err != nil {
					if errors.Is(err, ledgerpg.ErrFactoryExists) {
						// Another machine initialised the database first: this
						// one serves its factory from the next request.
						_, _ = pgStore.Adopt()
					}
					return hub.Position{}, fmt.Errorf("init: %w", err)
				}
				s, err := hosted.Snapshot()
				if err != nil {
					return hub.Position{}, err
				}
				logger.Printf("factory %s initialised: its ledger is in Postgres", pgStore.ID())
				return hub.At(s), nil
			})
		}
		f = claim.Factory()
		if pgStore != nil {
			// Another machine on the database may create the factory: this
			// one serves it from then on, without a restart (sto_c1a132a7).
			claim.AdoptFrom(func() (bool, error) {
				ok, err := pgStore.Adopt()
				if ok {
					logger.Printf("factory %s was created by another machine: serving it", pgStore.ID())
				}
				return ok, err
			})
		}
	}
	var v1 http.Handler = h
	if claim != nil {
		v1 = claim
	}
	pages.cmd, pages.hub, pages.claim = h, hub.Server{Factory: f, Changes: h.Changes, Probe: h.Probe}, claim
	pages.cmd.Factory = f
	srv.Factory, srv.Claim, srv.Ledger = f, claim, pgStore
	if err := grantSuperAdmins(f, claim == nil, admins, logger); err != nil {
		return nil, err
	}
	a := &assembly{srv: srv, v1: measured.Requests(v1), factory: f, claim: claim, pages: pages, ledger: ledgerDB, bucket: bucket, authn: authn, heap: defaultHeap, admins: admins, stateless: stateless}
	if pgStore != nil {
		a.set = &factorySet{db: ledgerDB, listener: listener, metrics: measured, logger: logger, cfg: cfg, base: base, store: store,
			bucket: bucket, several: several, defStore: pgStore, rows: factories, listed: time.Now(), built: map[string]*served{},
			authorities: map[string]headAuthority{}}
		a.set.def = &served{f: f, v1: a.v1, pages: pages}
		a.set.def.ready.Store(true)
		srv.factories = a.set
		a.set.follow(claim, srv)
	}
	return a, nil
}

const DefaultBlobEndpoint = "https://fly.storage.tigris.dev"

func openBucket(cfg Config, spool string) (blobstore.Store, error) {
	if cfg.BlobClient != nil {
		return &s3store.Store{Client: cfg.BlobClient, Bucket: cfg.BlobBucket, Spool: spool}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	endpoint := cmp.Or(cfg.BlobEndpoint, DefaultBlobEndpoint)
	store, err := s3store.New(ctx, s3store.Config{Bucket: cfg.BlobBucket, Endpoint: endpoint, Spool: spool})
	if err != nil {
		return nil, fmt.Errorf("SATELLE_SERVER_BLOB_BUCKET: %w", err)
	}
	return store, nil
}

// MaxLedgerConns bounds the ledger pool of a database holding several
// factories, whatever their number, inside the Postgres plan's connection
// limit (each machine also holds the sign-in pool).
const MaxLedgerConns = 24

// ledgerPoolSize is the ledger pool for n factories: pgx's default (base)
// for one, so a single-factory deployment is unchanged; for several, two
// connections a factory and two for reads, never below base and never above
// MaxLedgerConns (or base, if larger).
func ledgerPoolSize(n int, base int32) int32 {
	if n <= 1 {
		return base
	}
	return min(max(base, int32(2*n+2)), max(base, MaxLedgerConns))
}

// openLedger opens the ledger database of cfg.DatabaseURL, migrating its
// schema, and lists its factories, the default first: every one is served,
// the default at the bare /v1/ and each at /f/<factory>/v1/
// (sto_5a4b199a).
func openLedger(cfg Config, logger *log.Logger) (*ledgerpg.DB, []ledgerpg.Factory, error) {
	audit := ledgerpg.DefaultAudit
	if cfg.LedgerAudit != "" {
		n, err := strconv.Atoi(cfg.LedgerAudit)
		if err != nil || n < 0 {
			return nil, nil, fmt.Errorf("%s: %q is not a whole number of commits (0: never, 1: every commit)", LedgerAuditSetting, cfg.LedgerAudit)
		}
		audit = n
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := ledgerpg.Open(ctx, cfg.DatabaseURL, logger.Printf, metrics.TracePostgres)
	if err != nil {
		return nil, nil, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	db.SetAudit(audit)
	factories, err := db.Factories(ctx)
	if err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	if base := db.PoolUse().Max; ledgerPoolSize(len(factories), base) > base {
		// Every factory shares the one pool, and a command holds two of its
		// connections (the factory's session lock and its commit): size it
		// to the factories served, bounded, so one factory's commands do
		// not queue another's on Acquire (sto_5a4b199a).
		size := ledgerPoolSize(len(factories), base)
		db.Close()
		if db, err = ledgerpg.Open(ctx, cfg.DatabaseURL, logger.Printf, metrics.TracePostgres, func(c *pgxpool.Config) { c.MaxConns = size }); err != nil {
			return nil, nil, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
		}
		db.SetAudit(audit)
		logger.Printf("ledger pool: %d connections for %d factories (pgx's default %d, at most %d)", size, len(factories), base, MaxLedgerConns)
	}
	if len(factories) > 1 {
		i := 0
		if cfg.DefaultFactory != "" {
			if i = slices.IndexFunc(factories, func(f ledgerpg.Factory) bool { return f.ID == cfg.DefaultFactory }); i < 0 {
				db.Close()
				return nil, nil, fmt.Errorf("%s %q is not a factory of the database", DefaultFactorySetting, cfg.DefaultFactory)
			}
		}
		factories[0], factories[i] = factories[i], factories[0]
		var ids []string
		for _, f := range factories[1:] {
			ids = append(ids, f.ID)
		}
		logger.Printf("the database holds %d factory ledgers: %s is the default at /v1/; %s are served at %s<factory>/v1/ and loaded on their first request",
			len(factories), factories[0].ID, strings.Join(ids, ", "), HubPrefix)
	}
	return db, factories, nil
}

// checkHosted loads the factory whose ledger is in Postgres, verifying it
// (SPEC 22.4 decision 4). A ledger that fails verification does not stop
// the server: the factory refuses every read and write, saying to run
// satelle doctor --fix, so the sign-in pages still serve.
func checkHosted(f *factory.Factory, id string, logger *log.Logger) error {
	s, err := f.Snapshot()
	switch {
	case errors.Is(err, ledgerpg.ErrAltered):
		logger.Printf("%v", err)
		return nil
	case err != nil:
		return fmt.Errorf("factory %s: %w", id, err)
	case !s.Blank || len(s.Authority) == 0:
		return errors.New("hub needs a schema 3 ledger with an owner")
	}
	logger.Printf("ledger in Postgres: factory %s at sequence %d, verified on load", id, s.Sequence)
	return nil
}

// openDatabase opens the sign-in records in the Postgres database of
// cfg.DatabaseURL, migrating its schema, and settles the volume's auth/
// files: imported once with cfg.ImportAuthFiles, ignored once imported,
// and otherwise a refusal to start, since serving from an empty database
// would silently drop every account, binding and grant they hold.
func openDatabase(cfg Config, authDir string, logger *log.Logger) (*auth.Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	configure := []func(*pgxpool.Config){metrics.TracePostgres}
	if cfg.AuthPool != nil {
		configure = append(configure, cfg.AuthPool)
	}
	store, err := auth.OpenPostgres(ctx, cfg.DatabaseURL, logger.Printf, configure...)
	if err != nil {
		return nil, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	if err := importAuthFiles(store, authDir, cfg.ImportAuthFiles, logger); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func importAuthFiles(store *auth.Store, dir string, flag bool, logger *log.Logger) error {
	present, err := auth.HasFiles(dir)
	if err != nil {
		return err
	}
	at, imported, err := store.Imported()
	if err != nil {
		return err
	}
	switch {
	case imported:
		if present || flag {
			logger.Printf("the auth files under %s were imported into the database at %s; they are not read or imported again", dir, at.Format(time.RFC3339))
		}
		return nil
	case !present:
		if flag {
			logger.Printf("--import-auth-files: %s holds no sign-in records to import", dir)
		}
		return nil
	case !flag:
		return fmt.Errorf("%s holds sign-in records as files and SATELLE_SERVER_DATABASE_URL is set: pass --import-auth-files to copy them into the database once, or remove the files", dir)
	}
	n, err := store.ImportFiles(dir)
	if errors.Is(err, auth.ErrImported) {
		logger.Printf("the auth files under %s were imported by another machine; not importing again", dir)
		return nil
	}
	if err != nil {
		return fmt.Errorf("import the auth files under %s: %w", dir, err)
	}
	logger.Printf("imported the auth files under %s into the database in one transaction: %s; the files are left in place", dir, n)
	return nil
}

func publishHosted(store *ledgerpg.Store, cached *factory.CachedLedger, dir string, bucket blobstore.Store, blank *factory.State, kept []string, seeded string) error {
	state, err := factory.ReadSnapshot(seeded)
	if err != nil {
		return err
	}
	var written []string
	undo := func(err error) error {
		for _, path := range written {
			if rm := os.Remove(path); rm != nil && !errors.Is(rm, os.ErrNotExist) {
				err = errors.Join(err, rm)
			}
		}
		return err
	}
	var blobs []blobstore.Blob
	put := func(_ string, data []byte) error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		b, err := bucket.Put(ctx, bytes.NewReader(data), factory.BlobDigest(data))
		if err != nil {
			return err
		}
		blobs = append(blobs, b)
		return nil
	}
	if bucket == nil {
		target := &factory.Factory{Dir: dir}
		put = func(_ string, data []byte) error {
			path := filepath.Join(dir, "blobs", blobstore.Hex(factory.BlobDigest(data)))
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				written = append(written, path)
			}
			_, err := target.PutBlob(data)
			return err
		}
	}
	if err := eachSeeded(seeded, "blobs", put); err != nil {
		return undo(err)
	}
	if err := store.ReplaceBlank(factory.Head{Seq: blank.Sequence, Hash: blank.Events[len(blank.Events)-1].Hash}, kept, state, blobs); err != nil {
		return undo(err)
	}
	if cached != nil {
		cached.Drop()
	}
	return nil
}

func eachSeeded(seeded, sub string, fn func(name string, data []byte) error) error {
	entries, err := os.ReadDir(filepath.Join(seeded, sub))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(seeded, sub, e.Name()))
		if err != nil {
			return err
		}
		if err := fn(e.Name(), data); err != nil {
			return err
		}
	}
	return nil
}

func grantSuperAdmins(f *factory.Factory, ready bool, admins []auth.SuperAdmin, logger *log.Logger) error {
	if len(admins) == 0 {
		return nil
	}
	names := auth.SuperAdminPrincipals(admins)
	if !ready {
		logger.Printf("super admins %s are granted role owner once the factory's ledger is seeded or initialised and the server restarts", strings.Join(names, ", "))
		return nil
	}
	granted, err := f.GrantSuperAdmins(names)
	if err != nil {
		return fmt.Errorf("%s: %w", auth.SuperAdminsSetting, err)
	}
	if len(granted) > 0 {
		logger.Printf("super admins granted role owner on the ledger: %s", strings.Join(granted, ", "))
	}
	logger.Printf("super admins: %s", strings.Join(names, ", "))
	return nil
}
