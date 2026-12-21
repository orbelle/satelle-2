// Package auth is satelle-server's sign-in (SPEC 17.3): an OIDC relying party
// of the upstream identity provider, accounts keyed on (namespace, subject),
// bindings from account to principal, browser sessions, opaque bearer tokens
// and device requests. The records live either under the volume's auth/
// directory (Open) or in one Postgres database (OpenPostgres), beside the
// ledger and never in it, so identities and emails never replicate.
package auth

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// Account is an upstream identity, keyed on (namespace, subject).
type Account struct {
	Namespace     string    `json:"namespace"`
	Subject       string    `json:"subject"`
	Email         string    `json:"email,omitempty"`
	EmailVerified bool      `json:"email_verified,omitempty"`
	Created       time.Time `json:"created"`
	LastSignIn    time.Time `json:"last_sign_in"`
}

// Key is the account's file name: the SHA-256 of namespace NUL subject.
func (a Account) Key() string { return AccountKey(a.Namespace, a.Subject) }

// AccountKey names the account (namespace, subject) on disk.
func AccountKey(namespace, subject string) string {
	sum := sha256.Sum256([]byte(namespace + "\x00" + subject))
	return hex.EncodeToString(sum[:])
}

// Binding maps an account to a principal of the factory.
type Binding struct {
	// Factory is the hub ID of the factory the binding is in ("" for one
	// written before factories were named: the default factory's).
	Factory   string    `json:"factory,omitempty"`
	Account   string    `json:"account"`
	Principal string    `json:"principal"`
	Owner     bool      `json:"owner,omitempty"`
	Created   time.Time `json:"created"`
}

// Grant is what a bearer or session stands for. Only its SHA-256 names it.
// The access token of a sign-in or device grant names that grant (GrantID),
// whose record must be live for the token to authenticate (grants.go).
// A device grant (kind device) names the principal it acts as and the host
// label of the machine holding it; Account is then the person who approved
// it, and the grant acts as Principal whatever that account is bound to.
//
// A lease grant (kind lease) is an agent session's credential: it acts as
// Principal only on Item at Epoch, while that lease is live (SPEC 17.3,
// 22.5 decision 2). Dispatcher is the driver principal whose device grant
// was exchanged for it, and Account and Host are that grant's.
type Grant struct {
	// Factory is the hub ID of the factory the token was issued for ("" for
	// one issued before factories were named: the default factory's; a
	// browser session, which proves an account and names no factory).
	Factory    string `json:"factory,omitempty"`
	Account    string `json:"account"`
	Kind       string `json:"kind"`
	Principal  string `json:"principal,omitempty"`
	Host       string `json:"host,omitempty"`
	Item       string `json:"item,omitempty"`
	Epoch      uint64 `json:"epoch,omitempty"`
	Dispatcher string `json:"dispatcher,omitempty"`
	GrantID    string `json:"grant,omitempty"`
	// Parent is a lease grant's device token (its ID, as Tokens lists it):
	// revoking that grant ends the lease credentials minted from it.
	Parent  string    `json:"parent,omitempty"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
}

// Grant kinds: a person's sign-in, a browser session, a device grant and
// an agent session's lease credential.
const (
	KindPerson  = "person"
	KindBrowser = "browser"
	KindDevice  = "device"
	KindLease   = "lease"
	KindMCP     = "mcp"
)

// LeaseGrantTTL bounds a lease credential's record. The credential is
// refused as soon as its lease is fenced, released or expires, whatever
// this says, and lives on while the lease is renewed; the bound only lets
// the record lapse.
const LeaseGrantTTL = 7 * 24 * time.Hour

// Code is a CLI authorization code's record: its account and the request it
// answers. Only the code's SHA-256 names it.
type Code struct {
	Account     string    `json:"account"`
	ClientID    string    `json:"client_id"`
	RedirectURI string    `json:"redirect_uri"`
	Resource    string    `json:"resource"`
	Challenge   string    `json:"code_challenge"`
	ClientName  string    `json:"client_name,omitempty"`
	Factories   []string  `json:"factories,omitempty"`
	Scope       string    `json:"scope,omitempty"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
}

// Token prefixes: an access token, a refresh token, a browser session and
// a CLI authorization code.
const (
	AccessPrefix  = "sdat_"
	RefreshPrefix = "sdrt_"
	SessionPrefix = "sdss_"
	CodePrefix    = "sdac_"
)

// AccessTTL is how long a sign-in access token lasts; RefreshIdle is how
// long a refresh token may lie unused before it lapses (each use rotates
// it). SessionTTL is a browser session's life.
const (
	AccessTTL   = time.Hour
	RefreshIdle = 30 * 24 * time.Hour
	SessionTTL  = 12 * time.Hour
)

// Store holds accounts, bindings, sessions, tokens, codes and device
// requests, in files under Dir (the volume's auth/ directory, Open) or in
// Postgres (OpenPostgres). Secrets are stored only as SHA-256 digests. The
// checks, expiries and secrets are the Store's, so both kinds of store
// behave alike; a backend only keeps the records.
type Store struct {
	Dir string // the auth/ directory of a file store; "" in Postgres
	Now func() time.Time
	b   backend
	// def is the deployment's default factory and factory the one this
	// view of the store serves; other is set when that is not the default.
	// A record naming no factory ("") is the default factory's. Bindings,
	// grants, tokens, device requests and invitations are each one
	// factory's: a view reads and writes its factory's only, and a token
	// authenticates only on the factory it was issued for (zero trust: the
	// token is the authentication, and nothing crosses factories by a
	// principal's name).
	def, factory string
	other        bool
	// tokens is the signed-token configuration (UseTokens), shared by
	// every view; nil issues and accepts opaque tokens only.
	tokens *Tokens
	// defID names the default factory once init has (NameDefault).
	defID func() string
	// legacy is the factory whose records name none (""): the default
	// factory when the records were adopted, pinned in the database so a
	// later change of the default does not move them.
	legacy string
}

// SetDefault names the deployment's default factory: the store serves it,
// and records written before factories were named are its. Call it before
// For.
func (s *Store) SetDefault(id string) {
	s.def, s.factory, s.other, s.legacy = id, id, false, id
}

// NameDefault gives a store whose default factory is not named yet the
// means to learn its name once init gives it one (the database's ledger,
// read in memory): it then accepts the tokens another replica, started
// after init, signs for that factory.
func (s *Store) NameDefault(id func() string) { s.defID = id }

// defaultID is the default factory's hub ID: as set, or as the ledger
// names it since.
func (s *Store) defaultID() string {
	if s.def == "" && s.defID != nil {
		return s.defID()
	}
	return s.def
}

// For is the view of the store for factory id (a hub ID).
func (s *Store) For(id string) *Store {
	c := *s
	c.factory, c.other = id, id != s.def
	return &c
}

// Factory is the hub ID of the factory this view serves ("" for the
// default factory before it is named).
func (s *Store) Factory() string { return s.factory }

// owns reports whether a record naming factory f is this view's. A store
// whose default factory is not named yet (a file store, or a database
// awaiting its first factory) serves one factory, whose every record is.
func (s *Store) owns(f string) bool {
	return f == s.factory || f == "" && s.factory == s.legacy || !s.other && s.factory == ""
}

// keys are the factory values of this view's records; nil for every value
// (the unnamed default's).
func (s *Store) keys() []string {
	switch {
	case !s.other && s.factory == "":
		return nil
	case s.factory == s.legacy:
		return []string{s.factory, ""}
	}
	return []string{s.factory}
}

// at is the view of the factory a record names ("" the legacy factory's).
func (s *Store) at(f string) *Store {
	return s.For(cmp.Or(f, s.legacy))
}

// legacyOr is the factory a record naming f is: f, or the legacy factory.
func (s *Store) legacyOr(f string) string { return cmp.Or(f, s.legacy) }

// Same reports whether two records' factories are one factory.
func (s *Store) Same(a, b string) bool {
	return s.def == "" || s.legacyOr(a) == s.legacyOr(b)
}

// Adopt gives the records written before factories were named to the
// default factory id, so that they are its and no other's (existing tokens
// bind to the default factory on migration). The first adoption pins that
// factory in the database: a record naming no factory stays the pinned
// factory's when the default later changes, including one an older server
// writes during a rolling deploy. Browser sessions name no factory and stay
// so. Call it after SetDefault and before For.
func (s *Store) Adopt(id string) error {
	if id == "" {
		return nil
	}
	pinned, err := s.b.adopt(id)
	if err != nil {
		return err
	}
	s.legacy = pinned
	return nil
}

// Legacy is the factory whose records name none (see Adopt).
func (s *Store) Legacy() string { return s.legacy }

// backend keeps the records of a Store. Grants live in one of two buckets,
// tokens (access tokens) and sessions (browser sessions), named by the
// SHA-256 of their secret.
type backend interface {
	// saveAccount stores a, keeping the Created of a stored account, and
	// returns what it stored.
	saveAccount(a Account) (Account, error)
	// account is the account stored under key, if any.
	account(key string) (Account, bool, error)
	// binding is account's binding in a factory of keys.
	binding(keys []string, account string) (Binding, bool, error)
	bindings(keys []string) ([]Binding, error)
	// bindingsOf is account's binding in every factory.
	bindingsOf(account string) ([]Binding, error)
	// bindOwner adds b unless an owner is bound, b's account is bound or
	// b's principal is bound to another account; atomically, so concurrent
	// attempts bind at most one.
	bindOwner(b Binding) (bool, error)
	// bindAdmin adds b unless b's account or principal is bound in its
	// factory.
	bindAdmin(b Binding) (bool, error)
	putGrant(bucket, id string, g Grant) error
	grant(bucket, id string) (Grant, bool, error)
	grants(bucket string) ([]TokenRecord, error)
	deleteGrant(bucket, id string) (bool, error)
	putSignIn(g GrantRecord) error
	signIn(id string) (GrantRecord, bool, error)
	signIns() ([]GrantRecord, error)
	// touchSignIn sets the last use of grant id, only if it is stored.
	touchSignIn(id string, at time.Time) error
	putRefresh(id string, r Refresh) error
	refresh(id string) (Refresh, bool, error)
	// rotateRefresh marks refresh token id rotated at at unless it already
	// is, atomically, and returns its record as it was before.
	rotateRefresh(id string, at time.Time) (Refresh, bool, error)
	// revokeSignIn deletes grant id's record and every access and refresh
	// token naming it, and reports whether the record was stored.
	revokeSignIn(id string) (bool, error)
	// pruneSignIns deletes the access and refresh tokens of grants expired
	// at now, and the record of every grant left with neither.
	pruneSignIns(now time.Time) error
	// grantOf returns the grant an access or refresh token digest names.
	grantOf(bucket, id string) (string, bool, error)
	putCode(id string, c Code) error
	// takeCode removes and returns a code: it is taken at most once.
	takeCode(id string) (Code, bool, error)
	// devices runs fn with the device requests and wrong-code counts held
	// exclusively, and keeps its changes only when fn succeeds.
	devices(fn func(deviceTx) error) error
	registerClient(c MCPClient, max int, idle time.Time) (bool, error)
	client(id string) (MCPClient, bool, error)
	touchClient(id string, at time.Time) error
	putRevoked(r RevokedGrant) error
	revokedGrants() ([]RevokedGrant, error)
	// denyGrant records grant id revoked at at, and announces it to every
	// app; deniedSince lists the grants revoked at or after t.
	denyGrant(id string, at time.Time) error
	deniedSince(t time.Time) ([]Denied, error)
	putInvitation(id string, inv Invitation) error
	// redeemInvitation binds account in the invitation's factory, when ok
	// accepts that factory.
	redeemInvitation(id, account string, now time.Time, ok func(factory string) bool) (Binding, error)
	unbind(keys []string, principal string) (Binding, bool, error)
	// adopt gives every record naming no factory, but browser sessions, to
	// factory id.
	adopt(id string) (pinned string, err error)
	putNote(kind, key string, body []byte, expires, now time.Time) error
	note(kind, key string, now time.Time, take bool) ([]byte, bool, error)
	attempt(kind, source string, now time.Time, window time.Duration, max int) (bool, error)
	close() error
}

const (
	bucketTokens   = "tokens"
	bucketSessions = "sessions"
)

// Open opens a file store under dir, creating its directories (mode 0700).
func Open(dir string) (*Store, error) {
	b, err := openFiles(dir)
	if err != nil {
		return nil, err
	}
	return &Store{Dir: dir, b: b}, nil
}

// Close releases the store's database connections; a file store has none.
func (s *Store) Close() error { return s.b.close() }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func newSecret(prefix string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// SaveAccount records a sign-in of a, keeping its first creation time.
func (s *Store) SaveAccount(a Account) (Account, error) {
	if a.Namespace == "" || a.Subject == "" {
		return a, errors.New("account needs a namespace and subject")
	}
	now := s.now().UTC()
	a.Created, a.LastSignIn = now, now
	return s.b.saveAccount(a)
}

// Account returns the account stored under key, if any.
func (s *Store) Account(key string) (Account, bool, error) {
	if !validKey(key) {
		return Account{}, false, nil
	}
	return s.b.account(key)
}

// Binding returns the binding of an account key, if any.
func (s *Store) Binding(account string) (Binding, bool, error) {
	if !validKey(account) {
		return Binding{}, false, nil
	}
	return s.b.binding(s.keys(), account)
}

// Bindings lists every binding of this view's factory.
func (s *Store) Bindings() ([]Binding, error) { return s.b.bindings(s.keys()) }

// BindingsOf lists account's bindings in every factory, each naming its
// factory (the default's as its hub ID once that is named).
func (s *Store) BindingsOf(account string) ([]Binding, error) {
	if !validKey(account) {
		return nil, nil
	}
	all, err := s.b.bindingsOf(account)
	for i := range all {
		all[i].Factory = s.legacyOr(all[i].Factory)
	}
	return all, err
}

// Owner returns the bound owner, if one is bound.
func (s *Store) Owner() (Binding, bool, error) {
	all, err := s.Bindings()
	if err != nil {
		return Binding{}, false, err
	}
	for _, b := range all {
		if b.Owner {
			return b, true, nil
		}
	}
	return Binding{}, false, nil
}

// BindOwner binds account to principal as the owner, unless an owner is
// already bound, the account is bound, or the principal is bound to another
// account. It reports whether it bound. Of concurrent attempts, from one
// machine or several, at most one binds.
func (s *Store) BindOwner(account, principal string) (bool, error) {
	if !validKey(account) || principal == "" {
		return false, errors.New("binding needs an account and a principal")
	}
	return s.b.bindOwner(Binding{Factory: s.factory, Account: account, Principal: principal, Owner: true, Created: s.now().UTC()})
}

// BindSuperAdmin binds account to principal in this view's factory unless
// the account or the principal is already bound there; it reports whether
// it bound (sto_4226358e, per factory as sto_59ef3821).
func (s *Store) BindSuperAdmin(account, principal string) (bool, error) {
	if !validKey(account) || principal == "" {
		return false, errors.New("binding needs an account and a principal")
	}
	return s.b.bindAdmin(Binding{Factory: s.factory, Account: account, Principal: principal, Created: s.now().UTC()})
}

// IssueToken starts a grant of kind for an account with one opaque access
// token (ttl) and no refresh token, stored only as its SHA-256. The CLI's
// token endpoint issues through IssueGrant, which adds a refresh token.
func (s *Store) IssueToken(account, kind string, ttl time.Duration) (string, error) {
	g, err := s.newGrant(account, kind, "", "", 0)
	if err != nil {
		return "", err
	}
	access, err := s.issueAccess(g, ttl)
	if err != nil {
		return "", err
	}
	return access, s.b.putSignIn(g)
}

// TokenRecord is a stored access token as a listing shows it: ID is its
// SHA-256 (the file name), never the token itself.
type TokenRecord struct {
	ID string `json:"id"`
	Grant
}

// Tokens lists the stored access tokens, live or not, by creation time.
func (s *Store) Tokens() ([]TokenRecord, error) { return s.b.grants(bucketTokens) }

// IssueCode mints a single-use CLI authorization code for c (CodeTTL),
// stored only as its SHA-256 under codes/.
func (s *Store) IssueCode(c Code) (string, error) {
	if !validKey(c.Account) {
		return "", errors.New("code needs an account")
	}
	secret, err := newSecret(CodePrefix)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	c.Created, c.Expires = now, now.Add(CodeTTL)
	if err := s.b.putCode(digest(secret), c); err != nil {
		return "", err
	}
	return secret, nil
}

// RedeemCode spends a code: whatever happens next, the code never redeems
// again. It fails for an unknown, already used or expired code.
func (s *Store) RedeemCode(secret string) (Code, error) {
	if !strings.HasPrefix(secret, CodePrefix) || len(secret) != len(CodePrefix)+64 {
		return Code{}, errors.New("unknown authorization code")
	}
	c, ok, err := s.b.takeCode(digest(secret))
	if err != nil || !ok {
		return c, errors.New("unknown or already used authorization code")
	}
	if !s.now().Before(c.Expires) {
		return c, errors.New("expired authorization code")
	}
	return c, nil
}

// StartSession mints a browser session for an account.
func (s *Store) StartSession(account string) (string, error) {
	return s.issue(bucketSessions, SessionPrefix, Grant{Account: account, Kind: KindBrowser}, SessionTTL)
}

// IssueDeviceToken starts a device grant (SPEC 17.3) and mints its one
// access token, lasting ttl: it acts as principal, on the machine labelled
// host, approved by account. The grant is listed and revoked like any other.
func (s *Store) IssueDeviceToken(account, principal, host string, ttl time.Duration) (string, error) {
	return s.IssueApprovedDevice(account, principal, host, ttl, time.Time{}, time.Time{})
}

// The token it returns is the device credential: opaque and stored, and
// with signed tokens presented only to the token endpoint (ExchangeDevice).
func (s *Store) IssueApprovedDevice(account, principal, host string, ttl time.Duration, signedIn, approved time.Time) (string, error) {
	if principal == "" {
		return "", errors.New("a device grant needs a principal")
	}
	g, err := s.newGrant(account, KindDevice, host, principal, ttl)
	if err != nil {
		return "", err
	}
	g.SignedIn, g.Approved = signedIn.UTC(), approved.UTC()
	access, err := s.issueOpaque(g, ttl)
	if err != nil {
		return "", err
	}
	return access, s.b.putSignIn(g)
}

// IssueLeaseToken mints an agent session's lease credential (SPEC 17.3) in
// exchange for device, the bearer of the driver principal's live device
// grant: it acts as principal on item at epoch only, dispatched by that
// driver principal, and ends when that device grant is revoked.
func (s *Store) IssueLeaseToken(device, principal, item string, epoch uint64) (string, error) {
	token, _, err := s.IssueLeaseTokenUntil(device, principal, item, epoch, time.Time{})
	return token, err
}

// IssueLeaseTokenUntil is IssueLeaseToken for a lease that ends at until
// (zero for no bound): with signed tokens the credential is a signed lease
// token naming the item and epoch, living hubtoken.TTL or to until,
// whichever is sooner, under the device grant's id, so revoking the
// driver's grant denies it too. It returns the token and its expiry.
func (s *Store) IssueLeaseTokenUntil(device, principal, item string, epoch uint64, until time.Time) (string, time.Time, error) {
	if principal == "" || item == "" || epoch == 0 {
		return "", time.Time{}, errors.New("a lease credential needs a principal, an item and an epoch")
	}
	if signed, err := s.signs(); err != nil {
		return "", time.Time{}, err
	} else if signed && (hubtoken.Looks(device) || !s.opaqueHolds()) {
		// A driver of this release presents a signed device token and
		// re-mints its sessions' credentials; one of the release before
		// presents its opaque device credential and never re-mints, so while
		// opaque tokens are accepted its sessions get the opaque seven-day
		// credential they always had (below).
		driver, host, grant, err := s.DeviceSubject(device)
		if err != nil {
			return "", time.Time{}, err
		}
		c := hubtoken.Claims{Factory: s.factoryID(s.factory), Kind: KindLease, Grant: grant, Host: host,
			Item: item, Epoch: epoch, Dispatcher: driver}
		c.Subject = principal
		if !until.IsZero() {
			c.ExpiresAt = jwt.NewNumericDate(until)
		}
		return s.tokens.Signer.SignAt(c, hubtoken.Audience(s.factoryID(s.factory)), s.now())
	}
	d, err := s.AccessGrant(device)
	if err != nil {
		return "", time.Time{}, err
	}
	if d.Kind != KindDevice || d.Principal == "" {
		return "", time.Time{}, errNotDevice
	}
	token, err := s.issue(bucketTokens, AccessPrefix, Grant{Factory: d.Factory, Account: d.Account, Kind: KindLease, Principal: principal,
		Host: d.Host, Item: item, Epoch: epoch, Dispatcher: d.Principal, Parent: digest(device)}, LeaseGrantTTL)
	return token, s.now().Add(LeaseGrantTTL), err
}

// AccessGrant returns the live access grant of bearer, issued for this
// view's factory, or hub.ErrUnauthenticated.
func (s *Store) AccessGrant(bearer string) (Grant, error) {
	g, err := s.grant(bucketTokens, AccessPrefix, bearer)
	if err == nil && !s.owns(g.Factory) {
		return Grant{}, hub.ErrUnauthenticated
	}
	return g, err
}

// AuthenticateOrigin is AuthenticateKind that also reports, from the same
// verification, the host label its grant was issued to ("" when it names
// none): a device grant's, its lease credentials', or a sign-in's host
// label. The hub records it on every entry the bearer writes, never a host
// the request names. A signed token answers from its claims alone; one
// exchanged for a hub token file vouches for no host (Known false).
func (s *Store) AuthenticateOrigin(bearer string) (string, string, *hub.Scope, hub.TokenOrigin, error) {
	if hubtoken.Looks(bearer) {
		c, err := s.verify(bearer)
		if err != nil {
			return "", "", nil, hub.TokenOrigin{}, err
		}
		principal, kind, scope, err := fromClaims(c)
		if err != nil || c.Kind == hubtoken.KindTokenFile {
			return principal, kind, scope, hub.TokenOrigin{}, err
		}
		o := hub.TokenOrigin{Host: HostLabel(c.Host), Known: true, Grant: c.Grant}
		if scope != nil {
			o.Grant = fmt.Sprintf("lease credential of %s at epoch %d", c.Item, c.Epoch)
		}
		return principal, kind, scope, o, nil
	}
	if err := s.opaque(); err != nil {
		return "", "", nil, hub.TokenOrigin{}, err
	}
	g, principal, kind, scope, err := s.authenticateKind(bearer)
	if err != nil {
		return "", "", nil, hub.TokenOrigin{}, err
	}
	o := hub.TokenOrigin{Host: HostLabel(g.Host), Known: true, Grant: g.GrantID}
	if scope != nil {
		o.Grant = fmt.Sprintf("lease credential of %s at epoch %d", g.Item, g.Epoch)
	}
	return principal, kind, scope, o, nil
}

func (s *Store) issue(bucket, prefix string, g Grant, ttl time.Duration) (string, error) {
	if !validKey(g.Account) {
		return "", errors.New("grant needs an account")
	}
	secret, err := newSecret(prefix)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	g.Created, g.Expires = now, now.Add(ttl)
	if err := s.b.putGrant(bucket, digest(secret), g); err != nil {
		return "", err
	}
	return secret, nil
}

func (s *Store) grant(bucket, prefix, secret string) (Grant, error) {
	if !strings.HasPrefix(secret, prefix) || len(secret) != len(prefix)+64 {
		return Grant{}, hub.ErrUnauthenticated
	}
	g, ok, err := s.b.grant(bucket, digest(secret))
	if err != nil || !ok {
		return g, hub.ErrUnauthenticated
	}
	if !s.now().Before(g.Expires) {
		return g, hub.ErrUnauthenticated
	}
	return g, nil
}

// Session returns the account key of a live browser session.
func (s *Store) Session(secret string) (string, error) {
	g, err := s.grant(bucketSessions, SessionPrefix, secret)
	return g.Account, err
}

// Authenticate is the hub.Authenticator of sign-in tokens: a live token of
// a live device grant authenticates as the principal its approval named; a
// live token of a live grant whose account is bound authenticates as its
// principal; a live token of an unbound account is hub.ErrNotMember; a
// lease credential is hub.ErrScoped, so a surface that knows no scopes
// never accepts one; anything else (unknown, expired, or its grant revoked)
// hub.ErrUnauthenticated.
func (s *Store) Authenticate(bearer string) (string, error) {
	principal, scope, err := s.AuthenticateScoped(bearer)
	if err == nil && scope != nil {
		return "", hub.ErrScoped
	}
	return principal, err
}

// AuthenticateScoped is Authenticate that also accepts a lease credential,
// returning its principal and the lease it is bound to; the hub checks that
// lease is live at every request (hub.Scope.Live).
func (s *Store) AuthenticateScoped(bearer string) (string, *hub.Scope, error) {
	principal, _, scope, err := s.AuthenticateKind(bearer)
	return principal, scope, err
}

// AuthenticateKind is AuthenticateScoped that also reports, from the same
// token record, the kind of the grant behind the bearer (person, device or
// lease), so the hub never looks the kind up again after authenticating.
//
// A signed token is verified from the configured public keys and the deny
// list alone, with no lookup (sto_3491dfaf); an opaque one is looked up
// only while the opaque-token setting allows it.
func (s *Store) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	if hubtoken.Looks(bearer) {
		c, err := s.verify(bearer)
		if err != nil {
			return "", "", nil, err
		}
		return fromClaims(c)
	}
	if err := s.opaque(); err != nil {
		return "", "", nil, err
	}
	_, principal, kind, scope, err := s.authenticateKind(bearer)
	return principal, kind, scope, err
}

func (s *Store) authenticateKind(bearer string) (Grant, string, string, *hub.Scope, error) {
	g, err := s.AccessGrant(bearer)
	if err != nil {
		return g, "", "", nil, err
	}
	if g.Kind == KindLease {
		if g.Principal == "" || g.Item == "" || g.Epoch == 0 || !validKey(g.Parent) {
			return g, "", "", nil, hub.ErrUnauthenticated
		}
		// The device grant it was minted from must still be live: revoking
		// the driver's grant ends its sessions' credentials at once.
		d, ok, err := s.b.grant(bucketTokens, g.Parent)
		if err != nil {
			return g, "", "", nil, fmt.Errorf("read parent grant: %w", err)
		}
		if !ok || d.Kind != KindDevice || !s.now().Before(d.Expires) || !s.owns(d.Factory) {
			return g, "", "", nil, hub.ErrUnauthenticated
		}
		return g, g.Principal, KindLease, &hub.Scope{Item: g.Item, Epoch: g.Epoch}, nil
	}
	if g.Kind == "" || g.Kind == KindMCP {
		return g, "", "", nil, hub.ErrUnauthenticated
	}
	if err := s.live(g); err != nil {
		return g, "", "", nil, err
	}
	principal, err := s.principal(g)
	return g, principal, g.Kind, nil, err
}

func (s *Store) AuthenticateGrant(bearer string) (hub.SeedGrant, error) {
	if hubtoken.Looks(bearer) {
		c, err := s.verify(bearer)
		if err != nil {
			return hub.SeedGrant{}, err
		}
		return s.signedGrant(c)
	}
	principal, kind, scope, err := s.AuthenticateKind(bearer)
	if err != nil {
		return hub.SeedGrant{}, err
	}
	out := hub.SeedGrant{Kind: kind, Principal: principal}
	if scope != nil {
		return out, nil
	}
	g, err := s.AccessGrant(bearer)
	if err != nil {
		return hub.SeedGrant{}, err
	}
	out.ID, out.Host = g.GrantID, g.Host
	if g.GrantID != "" {
		rec, err := s.readGrant(g.GrantID)
		if err != nil {
			return hub.SeedGrant{}, hub.ErrUnauthenticated
		}
		out.Host, out.SignedIn, out.Approved = rec.Host, rec.SignedIn, rec.Approved
	}
	b, ok, err := s.Binding(g.Account)
	if err != nil {
		return hub.SeedGrant{}, fmt.Errorf("read binding: %w", err)
	}
	if ok {
		out.Approver = b.Principal
	}
	return out.Judged(s.now()), nil
}

func (s *Store) principal(g Grant) (string, error) {
	if g.Kind == KindDevice {
		// A device grant acts as the principal its approval named; an agent
		// principal is never bound to an account.
		if g.Principal == "" {
			return "", hub.ErrUnauthenticated
		}
		return g.Principal, nil
	}
	b, ok, err := s.Binding(g.Account)
	if err != nil {
		return "", fmt.Errorf("read binding: %w", err)
	}
	if !ok {
		return "", hub.ErrNotMember
	}
	return b.Principal, nil
}

func validKey(k string) bool {
	if len(k) != 64 {
		return false
	}
	_, err := hex.DecodeString(k)
	return err == nil
}

func (s *Store) EndSession(secret string) error {
	if !validSecret(secret, SessionPrefix) {
		return nil
	}
	_, err := s.b.deleteGrant(bucketSessions, digest(secret))
	return err
}
