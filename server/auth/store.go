// Package auth is satelle-dev's sign-in (SPEC 17.3): an OIDC relying party
// of the upstream identity provider, accounts keyed on (namespace, subject),
// bindings from account to principal, browser sessions and opaque bearer
// tokens. Everything lives under the volume's auth/ directory, beside the
// ledger and never in it, so identities and emails never replicate.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/hub"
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
	Account   string    `json:"account"`
	Principal string    `json:"principal"`
	Owner     bool      `json:"owner,omitempty"`
	Created   time.Time `json:"created"`
}

// Grant is what a bearer or session stands for. Only its SHA-256 names it.
// An access token names its grant (ID), whose record under grants/ must be
// live for the token to authenticate. A device grant's token (kind device)
// also names the principal it acts as, whatever its approving account is
// bound to.
type Grant struct {
	Account   string    `json:"account"`
	Kind      string    `json:"kind"`
	Principal string    `json:"principal,omitempty"`
	ID        string    `json:"grant,omitempty"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
}

// Grant kinds: a person's sign-in, a browser session and a device grant.
const (
	KindPerson  = "person"
	KindBrowser = "browser"
	KindDevice  = "device"
)

// Code is a CLI authorization code's record: its account and the request it
// answers. Only the code's SHA-256 names it.
type Code struct {
	Account     string    `json:"account"`
	ClientID    string    `json:"client_id"`
	RedirectURI string    `json:"redirect_uri"`
	Resource    string    `json:"resource"`
	Challenge   string    `json:"code_challenge"`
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

// Store holds accounts, bindings, sessions and tokens under Dir (the
// volume's auth/ directory). Secrets are stored only as SHA-256 digests.
type Store struct {
	Dir string
	Now func() time.Time
	mu  sync.Mutex
}

// Open creates the store's directories (mode 0700) under dir.
func Open(dir string) (*Store, error) {
	for _, sub := range []string{"accounts", "bindings", "tokens", "sessions", "codes", "grants", "refresh"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{Dir: dir}, nil
}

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

func (s *Store) write(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func read(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// SaveAccount records a sign-in of a, keeping its first creation time.
func (s *Store) SaveAccount(a Account) (Account, error) {
	if a.Namespace == "" || a.Subject == "" {
		return a, errors.New("account needs a namespace and subject")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.Dir, "accounts", a.Key()+".json")
	var old Account
	if err := read(path, &old); err == nil {
		a.Created = old.Created
	} else if !errors.Is(err, os.ErrNotExist) {
		return a, err
	}
	now := s.now().UTC()
	if a.Created.IsZero() {
		a.Created = now
	}
	a.LastSignIn = now
	return a, s.write(path, a)
}

// Binding returns the binding of an account key, if any.
func (s *Store) Binding(account string) (Binding, bool, error) {
	var b Binding
	if !validKey(account) {
		return b, false, nil
	}
	err := read(filepath.Join(s.Dir, "bindings", account+".json"), &b)
	if errors.Is(err, os.ErrNotExist) {
		return b, false, nil
	}
	return b, err == nil, err
}

// Bindings lists every binding.
func (s *Store) Bindings() ([]Binding, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "bindings"))
	if err != nil {
		return nil, err
	}
	var out []Binding
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validKey(name) {
			continue
		}
		var b Binding
		if err := read(filepath.Join(s.Dir, "bindings", e.Name()), &b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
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
// account. It reports whether it bound.
func (s *Store) BindOwner(account, principal string) (bool, error) {
	if !validKey(account) || principal == "" {
		return false, errors.New("binding needs an account and a principal")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.Bindings()
	if err != nil {
		return false, err
	}
	for _, b := range all {
		if b.Owner || b.Account == account || b.Principal == principal {
			return false, nil
		}
	}
	b := Binding{Account: account, Principal: principal, Owner: true, Created: s.now().UTC()}
	return true, s.write(filepath.Join(s.Dir, "bindings", account+".json"), b)
}

// IssueToken starts a grant of kind for an account with one opaque access
// token (ttl) and no refresh token, stored only as its SHA-256. The CLI's
// token endpoint issues through IssueGrant, which adds a refresh token.
func (s *Store) IssueToken(account, kind string, ttl time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.newGrant(account, kind, "")
	if err != nil {
		return "", err
	}
	return s.issueAccess(g, ttl)
}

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
	if err := s.write(filepath.Join(s.Dir, "codes", digest(secret)+".json"), c); err != nil {
		return "", err
	}
	return secret, nil
}

// RedeemCode spends a code: whatever happens next, the code never redeems
// again. It fails for an unknown, already used or expired code.
func (s *Store) RedeemCode(secret string) (Code, error) {
	var c Code
	if !strings.HasPrefix(secret, CodePrefix) || len(secret) != len(CodePrefix)+64 {
		return c, errors.New("unknown authorization code")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.Dir, "codes", digest(secret)+".json")
	if err := read(path, &c); err != nil {
		return c, errors.New("unknown or already used authorization code")
	}
	if err := os.Remove(path); err != nil {
		return c, errors.New("unknown or already used authorization code")
	}
	if !s.now().Before(c.Expires) {
		return c, errors.New("expired authorization code")
	}
	return c, nil
}

// StartSession mints a browser session for an account.
func (s *Store) StartSession(account string) (string, error) {
	return s.issue("sessions", SessionPrefix, Grant{Account: account, Kind: KindBrowser}, SessionTTL)
}

// IssueDeviceToken starts a device grant (SPEC 17.3) and mints its one
// access token, lasting ttl: it acts as principal, on the machine labelled
// host, approved by account. The grant is listed and revoked like any other.
func (s *Store) IssueDeviceToken(account, principal, host string, ttl time.Duration) (string, error) {
	if principal == "" {
		return "", errors.New("a device grant needs a principal")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.newGrantAs(account, KindDevice, host, principal, ttl)
	if err != nil {
		return "", err
	}
	return s.issueAccess(g, ttl)
}

func (s *Store) issue(dir, prefix string, g Grant, ttl time.Duration) (string, error) {
	if !validKey(g.Account) {
		return "", errors.New("grant needs an account")
	}
	return s.issueRecord(dir, prefix, g, ttl)
}

// issueRecord mints a secret of prefix and writes g, stamped now and
// expiring after ttl, under dir by the secret's SHA-256.
func (s *Store) issueRecord(dir, prefix string, g Grant, ttl time.Duration) (string, error) {
	secret, err := newSecret(prefix)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	g.Created, g.Expires = now, now.Add(ttl)
	if err := s.write(filepath.Join(s.Dir, dir, digest(secret)+".json"), g); err != nil {
		return "", err
	}
	return secret, nil
}

func (s *Store) grant(dir, prefix, secret string) (Grant, error) {
	var g Grant
	if !strings.HasPrefix(secret, prefix) || len(secret) != len(prefix)+64 {
		return g, hub.ErrUnauthenticated
	}
	if err := read(filepath.Join(s.Dir, dir, digest(secret)+".json"), &g); err != nil {
		return g, hub.ErrUnauthenticated
	}
	if !s.now().Before(g.Expires) {
		return g, hub.ErrUnauthenticated
	}
	return g, nil
}

// Session returns the account key of a live browser session.
func (s *Store) Session(secret string) (string, error) {
	g, err := s.grant("sessions", SessionPrefix, secret)
	return g.Account, err
}

// Authenticate is the hub.Authenticator of sign-in tokens: a live token of
// a live device grant authenticates as the principal its approval named; a
// live token of a live grant whose account is bound authenticates as its
// principal; a live token of an unbound account is hub.ErrNotMember;
// anything else (unknown, expired, or its grant revoked)
// hub.ErrUnauthenticated.
func (s *Store) Authenticate(bearer string) (string, error) {
	principal, _, err := s.AuthenticateKind(bearer)
	return principal, err
}

// AuthenticateKind is Authenticate that also reports, from the same token
// record, the kind of the grant behind the bearer (person, device or
// lease), so the hub never looks the kind up again after authenticating.
func (s *Store) AuthenticateKind(bearer string) (string, string, error) {
	g, err := s.access(bearer)
	if err != nil {
		return "", "", err
	}
	if g.Kind == "" {
		return "", "", hub.ErrUnauthenticated
	}
	if g.Kind == KindDevice {
		// A device grant acts as the principal its approval named; an agent
		// principal is never bound to an account.
		if g.Principal == "" {
			return "", "", hub.ErrUnauthenticated
		}
		return g.Principal, g.Kind, nil
	}
	b, ok, err := s.Binding(g.Account)
	if err != nil {
		return "", "", fmt.Errorf("read binding: %w", err)
	}
	if !ok {
		return "", "", hub.ErrNotMember
	}
	return b.Principal, g.Kind, nil
}

func validKey(k string) bool {
	if len(k) != 64 {
		return false
	}
	_, err := hex.DecodeString(k)
	return err == nil
}
