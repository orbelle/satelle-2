// Package server assembles satelle-dev (SPEC 17.1, 17.3): the landing page,
// /healthz, the upstream OIDC sign-in, the CLI's OAuth authorization server
// (metadata, /oauth/authorize, /oauth/token, the device authorization grant
// and its /device page) and the /v1 hub of one factory,
// whose bearers are sign-in tokens and, with TokenFiles, today's token files.
// It imports no driver, gate, hook, gitx or tui package.
package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/intake"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/web"
	"github.com/orbelle/satelle/v2/web/assets"
)

// Config is satelle-dev's configuration. Every field but Data, TokenFiles,
// ImportAuthFiles, HTTP and Log comes from a SATELLE_DEV_* variable
// (FromEnv).
type Config struct {
	Data       string // the volume: the ledger, and auth/ beside it
	TokenFiles bool   // also accept the volume's hub token files

	// DatabaseURL (SATELLE_DEV_DATABASE_URL, a secret) keeps the sign-in
	// records in that Postgres database instead of the volume's auth/
	// files. Its password never appears in a log line or error.
	DatabaseURL string
	// ImportAuthFiles copies the volume's auth/ files into the database
	// once, at the first start with DatabaseURL.
	ImportAuthFiles bool

	BaseURL        string // SATELLE_DEV_BASE_URL, an origin
	Issuer         string // SATELLE_DEV_OIDC_ISSUER
	ClientID       string // SATELLE_DEV_OIDC_CLIENT_ID
	ClientSecret   string // SATELLE_DEV_OIDC_CLIENT_SECRET, a secret
	Namespace      string // SATELLE_DEV_OIDC_NAMESPACE
	OwnerEmail     string // SATELLE_DEV_OWNER_EMAIL
	OwnerPrincipal string // SATELLE_DEV_OWNER_PRINCIPAL

	HTTP *http.Client // to the provider; nil for a default
	Log  *log.Logger  // never given a bearer, code or secret
}

// FromEnv reads the SATELLE_DEV_* settings.
func FromEnv(getenv func(string) string) Config {
	return Config{
		BaseURL:        strings.TrimSpace(getenv("SATELLE_DEV_BASE_URL")),
		Issuer:         strings.TrimSpace(getenv("SATELLE_DEV_OIDC_ISSUER")),
		ClientID:       strings.TrimSpace(getenv("SATELLE_DEV_OIDC_CLIENT_ID")),
		ClientSecret:   getenv("SATELLE_DEV_OIDC_CLIENT_SECRET"),
		Namespace:      strings.TrimSpace(getenv("SATELLE_DEV_OIDC_NAMESPACE")),
		OwnerEmail:     strings.TrimSpace(getenv("SATELLE_DEV_OWNER_EMAIL")),
		OwnerPrincipal: strings.TrimSpace(getenv("SATELLE_DEV_OWNER_PRINCIPAL")),
		DatabaseURL:    strings.TrimSpace(getenv("SATELLE_DEV_DATABASE_URL")),
	}
}

// Base checks that raw is an origin (scheme, host, optional port; no path,
// query, fragment or userinfo), HTTPS unless the host is loopback, and
// returns it without a trailing slash.
func Base(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("SATELLE_DEV_BASE_URL %q must be an origin (scheme, host, optional port; no path)", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(u.Hostname())
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("SATELLE_DEV_BASE_URL %q must use HTTPS", raw)
		}
	default:
		return "", fmt.Errorf("SATELLE_DEV_BASE_URL %q must use HTTPS", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// Server is a configured satelle-dev.
type Server struct {
	http.Handler
	Factory *factory.Factory
	Store   *auth.Store
	SignIn  *auth.SignIn
	// Claim serves /v1 while an empty volume awaits its owner; nil when the
	// volume held a ledger at start.
	Claim *hub.Claim
}

// Close releases the sign-in store's database connections, if any.
func (s *Server) Close() error { return s.Store.Close() }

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
	f, err := factory.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("hub needs an existing satelle init runtime: %w", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, err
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

// New checks cfg and the volume and assembles satelle-dev. It refuses to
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
	for name, v := range map[string]string{
		"SATELLE_DEV_OIDC_ISSUER":        cfg.Issuer,
		"SATELLE_DEV_OIDC_CLIENT_ID":     cfg.ClientID,
		"SATELLE_DEV_OIDC_CLIENT_SECRET": cfg.ClientSecret,
		"SATELLE_DEV_OIDC_NAMESPACE":     cfg.Namespace,
	} {
		if v == "" {
			return nil, fmt.Errorf("%s is not set", name)
		}
	}
	if cfg.Data == "" {
		return nil, errors.New("no data directory")
	}
	held, err := holdsLedger(cfg.Data)
	if err != nil {
		return nil, err
	}
	var f *factory.Factory
	if held {
		if f, err = OpenFactory(cfg.Data); err != nil {
			return nil, err
		}
	} else {
		if err := hub.Empty(cfg.Data); err != nil {
			return nil, fmt.Errorf("%s holds no ledger and is not an empty volume: %w", cfg.Data, err)
		}
		if cfg.OwnerEmail == "" || cfg.OwnerPrincipal == "" {
			return nil, errors.New("an empty volume awaits its owner: set SATELLE_DEV_OWNER_EMAIL and SATELLE_DEV_OWNER_PRINCIPAL")
		}
	}
	authDir := filepath.Join(cfg.Data, hub.AuthDir)
	var store *auth.Store
	if cfg.DatabaseURL != "" {
		store, err = openDatabase(cfg, authDir, logger)
	} else if cfg.ImportAuthFiles {
		err = errors.New("--import-auth-files imports into the database: set SATELLE_DEV_DATABASE_URL")
	} else {
		store, err = auth.Open(authDir)
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			store.Close()
		}
	}()
	if f == nil {
		// A seed or init publishes the ledger at data/authority.
		f = &factory.Factory{Dir: filepath.Join(cfg.Data, "authority")}
	}
	authn := hub.Chain{store}
	if cfg.TokenFiles {
		authn = append(authn, hub.TokenFiles{Dir: f.Dir})
	}
	h := hub.Server{
		Factory: f,
		Auth:    authn,
		Intake: func(ctx context.Context, f *factory.Factory, id string) error {
			return intake.Run(ctx, f, id)
		},
	}
	var claim *hub.Claim
	if !held {
		owner := func() (string, error) {
			b, ok, err := store.Owner()
			if err != nil || !ok {
				return "", err
			}
			return b.Principal, nil
		}
		if claim, err = hub.NewClaim(cfg.Data, authn, owner, cfg.TokenFiles, h); err != nil {
			return nil, err
		}
		f = claim.Factory()
	}
	ledger := func() (kernel.Authority, error) {
		s, err := f.Snapshot()
		if err != nil {
			return nil, err
		}
		return s.Authority, nil
	}
	lease := func(item string) (*factory.Lease, time.Time, error) {
		s, err := f.Snapshot()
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
		Namespace:      cfg.Namespace,
		OwnerEmail:     cfg.OwnerEmail,
		OwnerPrincipal: cfg.OwnerPrincipal,
		Ledger:         ledger,
		Lease:          lease,
		Log:            logger,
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
	} else if claim != nil {
		logger.Printf("empty volume awaiting its owner: the first verified sign-in with the owner email binds principal %q", cfg.OwnerPrincipal)
	} else if a, err := ledger(); err != nil {
		return nil, err
	} else if p, ok := a[cfg.OwnerPrincipal]; !ok || !p.Person || kernel.Require(a, cfg.OwnerPrincipal, "owner") != nil {
		logger.Printf("owner binding refused: principal %q is not a person with role owner on the ledger", cfg.OwnerPrincipal)
	}
	var v1 http.Handler = h
	if claim != nil {
		v1 = claim
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/{$}", web.Landing(auth.LoginPath, signIn.Principal))
	mux.Handle("GET "+assets.Prefix, web.Static())
	mux.HandleFunc(auth.LoginPath, signIn.Login)
	mux.HandleFunc(auth.CallbackPath, signIn.Callback)
	mux.HandleFunc("GET "+auth.ProtectedResourcePath, signIn.ProtectedResource)
	mux.HandleFunc("GET "+auth.ServerMetadataPath, signIn.ServerMetadata)
	mux.HandleFunc(auth.AuthorizePath, signIn.Authorize)
	mux.HandleFunc(auth.TokenPath, signIn.Token)
	mux.HandleFunc(auth.DeviceAuthorizationPath, signIn.DeviceAuthorization)
	mux.HandleFunc(auth.DevicePath, signIn.Device)
	mux.Handle("/v1/", v1)
	return &Server{Handler: mux, Factory: f, Store: store, SignIn: signIn, Claim: claim}, nil
}

// openDatabase opens the sign-in records in the Postgres database of
// cfg.DatabaseURL, migrating its schema, and settles the volume's auth/
// files: imported once with cfg.ImportAuthFiles, ignored once imported,
// and otherwise a refusal to start, since serving from an empty database
// would silently drop every account, binding and grant they hold.
func openDatabase(cfg Config, authDir string, logger *log.Logger) (*auth.Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := auth.OpenPostgres(ctx, cfg.DatabaseURL, logger.Printf)
	if err != nil {
		return nil, fmt.Errorf("SATELLE_DEV_DATABASE_URL: %w", err)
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
		return fmt.Errorf("%s holds sign-in records as files and SATELLE_DEV_DATABASE_URL is set: pass --import-auth-files to copy them into the database once, or remove the files", dir)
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
