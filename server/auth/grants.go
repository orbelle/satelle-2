package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/hub"
)

// Sign-in grants (SPEC 17.3, story 02). A grant is one sign-in of one
// account on one host: its record lives under grants/<id>.json with its
// metadata (account, principal, kind, host label, created, last used), and
// every token it holds is stored only as its SHA-256 naming the grant: 1h
// access tokens under tokens/ and refresh tokens under refresh/. A refresh
// token rotates on every use and lapses after RefreshIdle unused; presenting
// a rotated one revokes the whole grant. Revoking a grant deletes its record
// and every token of it, so the next request with any of them is refused.

// GrantRecord is a sign-in grant's metadata. Its ID is not a secret: hub
// grants ls shows it and hub grants rm takes it.
type GrantRecord struct {
	ID        string    `json:"id"`
	Account   string    `json:"account"`
	Principal string    `json:"principal,omitempty"` // bound at issue; listing uses the current binding
	Kind      string    `json:"kind"`
	Host      string    `json:"host,omitempty"`
	Created   time.Time `json:"created"`
	LastUsed  time.Time `json:"last_used"`
	// Expires ends a grant issued without a refresh token (a device grant);
	// a sign-in grant with a refresh token lives while its tokens do.
	Expires time.Time `json:"expires,omitzero"`
}

// actsAsBinding reports whether g acts as its account's bound principal (a
// sign-in) rather than the principal its approval named (a device grant).
func (g GrantRecord) actsAsBinding() bool { return g.Kind != KindDevice }

// Refresh is a refresh token's record, named by the token's SHA-256.
// Rotated is set when it has been redeemed; it is kept so that a second
// presentation is detected as reuse.
type Refresh struct {
	Grant   string    `json:"grant"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Rotated time.Time `json:"rotated,omitzero"`
}

// TokenPair is what /oauth/token hands out for a grant.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
	Grant        GrantRecord
}

// Refresh refusals. Each is answered invalid_grant at /oauth/token.
var (
	ErrUnknownRefresh = errors.New("unknown refresh token")
	ErrRefreshReused  = errors.New("refresh token already rotated; the grant is revoked")
	ErrRefreshLapsed  = errors.New("refresh token unused for 30 days; the grant has lapsed")
	ErrUnknownGrant   = errors.New("unknown grant")
)

// GrantPrefix starts a grant id.
const GrantPrefix = "grt_"

var grantID = regexp.MustCompile(`^grt_[0-9a-f]{16}$`)

// lastUsedEvery bounds how often authentication rewrites a grant's last use.
const lastUsedEvery = time.Minute

// HostLabel cleans a client-supplied host label: printable, at most 64
// characters, surrounding space trimmed.
func HostLabel(raw string) string {
	raw = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, raw)
	raw = strings.TrimSpace(raw)
	if r := []rune(raw); len(r) > 64 {
		raw = string(r[:64])
	}
	return raw
}

func (s *Store) grantPath(id string) string { return filepath.Join(s.Dir, "grants", id+".json") }

// newGrant writes a fresh grant record for account, acting as the
// account's bound principal. Callers hold s.mu.
func (s *Store) newGrant(account, kind, host string) (GrantRecord, error) {
	return s.newGrantAs(account, kind, host, "", 0)
}

// newGrantAs writes a fresh grant record for account; a non-empty principal
// is the one the grant acts as (a device grant), and a non-zero ttl ends it
// that long after its creation. Callers hold s.mu.
func (s *Store) newGrantAs(account, kind, host, principal string, ttl time.Duration) (GrantRecord, error) {
	if !validKey(account) {
		return GrantRecord{}, errors.New("grant needs an account")
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return GrantRecord{}, err
	}
	now := s.now().UTC()
	g := GrantRecord{ID: GrantPrefix + hex.EncodeToString(b[:]), Account: account, Principal: principal, Kind: kind, Host: HostLabel(host), Created: now, LastUsed: now}
	if ttl > 0 {
		g.Expires = now.Add(ttl)
	}
	if principal != "" {
		return g, s.write(s.grantPath(g.ID), g)
	}
	if bind, ok, err := s.Binding(account); err != nil {
		return g, err
	} else if ok {
		g.Principal = bind.Principal
	}
	return g, s.write(s.grantPath(g.ID), g)
}

func (s *Store) readGrant(id string) (GrantRecord, error) {
	var g GrantRecord
	if !grantID.MatchString(id) {
		return g, ErrUnknownGrant
	}
	err := read(s.grantPath(id), &g)
	if errors.Is(err, os.ErrNotExist) {
		return g, ErrUnknownGrant
	}
	return g, err
}

// issueAccess mints an access token of grant g lasting ttl. Callers hold s.mu.
func (s *Store) issueAccess(g GrantRecord, ttl time.Duration) (string, error) {
	t := Grant{Account: g.Account, Kind: g.Kind, ID: g.ID}
	if !g.actsAsBinding() {
		t.Principal = g.Principal
	}
	return s.issueRecord("tokens", AccessPrefix, t, ttl)
}

// issuePair mints an access token (AccessTTL) and a refresh token
// (RefreshIdle) of grant g. Callers hold s.mu.
func (s *Store) issuePair(g GrantRecord) (TokenPair, error) {
	access, err := s.issueAccess(g, AccessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	refresh, err := newSecret(RefreshPrefix)
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now().UTC()
	r := Refresh{Grant: g.ID, Created: now, Expires: now.Add(RefreshIdle)}
	if err := s.write(filepath.Join(s.Dir, "refresh", digest(refresh)+".json"), r); err != nil {
		return TokenPair{}, err
	}
	return TokenPair{AccessToken: access, RefreshToken: refresh, Grant: g}, nil
}

// IssueGrant starts a grant of kind for account on host and returns its
// first access and refresh tokens.
func (s *Store) IssueGrant(account, kind, host string) (TokenPair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.newGrant(account, kind, host)
	if err != nil {
		return TokenPair{}, err
	}
	return s.issuePair(g)
}

func validSecret(secret, prefix string) bool {
	return strings.HasPrefix(secret, prefix) && len(secret) == len(prefix)+64
}

// Refresh redeems a refresh token once: it marks it rotated and returns a
// new access and refresh token of the same grant. A token already rotated
// revokes the whole grant (ErrRefreshReused); one unused for RefreshIdle is
// refused and its grant revoked (ErrRefreshLapsed).
func (s *Store) Refresh(secret string) (TokenPair, error) {
	if !validSecret(secret, RefreshPrefix) {
		return TokenPair{}, ErrUnknownRefresh
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.Dir, "refresh", digest(secret)+".json")
	var r Refresh
	if err := read(path, &r); err != nil {
		return TokenPair{}, ErrUnknownRefresh
	}
	g, err := s.readGrant(r.Grant)
	if err != nil {
		_ = os.Remove(path)
		return TokenPair{}, ErrUnknownRefresh
	}
	if !r.Rotated.IsZero() {
		if err := s.revoke(g.ID); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, ErrRefreshReused
	}
	now := s.now().UTC()
	if !now.Before(r.Expires) {
		if err := s.revoke(g.ID); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, ErrRefreshLapsed
	}
	r.Rotated = now
	if err := s.write(path, r); err != nil {
		return TokenPair{}, err
	}
	if b, ok, err := s.Binding(g.Account); err != nil {
		return TokenPair{}, err
	} else if ok && g.actsAsBinding() {
		g.Principal = b.Principal
	}
	g.LastUsed = now
	if err := s.write(s.grantPath(g.ID), g); err != nil {
		return TokenPair{}, err
	}
	s.prune()
	return s.issuePair(g)
}

// access returns the record of a live access token whose grant is live,
// and notes the grant's last use.
func (s *Store) access(bearer string) (Grant, error) {
	t, err := s.grant("tokens", AccessPrefix, bearer)
	if err != nil {
		return t, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.readGrant(t.ID)
	if errors.Is(err, ErrUnknownGrant) {
		return t, hub.ErrUnauthenticated
	}
	if err != nil {
		return t, err
	}
	if now := s.now().UTC(); now.Sub(g.LastUsed) >= lastUsedEvery {
		g.LastUsed = now
		if err := s.write(s.grantPath(g.ID), g); err != nil {
			return t, err
		}
	}
	return t, nil
}

// grantOf returns the grant id an access or refresh token (rotated or not)
// belongs to, or "".
func (s *Store) grantOf(secret string) string {
	switch {
	case validSecret(secret, AccessPrefix):
		var t Grant
		if read(filepath.Join(s.Dir, "tokens", digest(secret)+".json"), &t) == nil {
			return t.ID
		}
	case validSecret(secret, RefreshPrefix):
		var r Refresh
		if read(filepath.Join(s.Dir, "refresh", digest(secret)+".json"), &r) == nil {
			return r.Grant
		}
	}
	return ""
}

// RevokeToken revokes the grant an access or refresh token belongs to (RFC
// 7009: revoking either ends the whole grant). It reports whether a grant
// was revoked; an unknown token revokes nothing and is not an error.
func (s *Store) RevokeToken(secret string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.grantOf(secret)
	if id == "" {
		return false, nil
	}
	if _, err := s.readGrant(id); errors.Is(err, ErrUnknownGrant) {
		return false, s.revoke(id)
	} else if err != nil {
		return false, err
	}
	return true, s.revoke(id)
}

// revoke deletes grant id's record and every access and refresh token of
// it. Callers hold s.mu.
func (s *Store) revoke(id string) error {
	if err := os.Remove(s.grantPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var errs []error
	for _, dir := range []string{"tokens", "refresh"} {
		s.each(dir, func(path string, grant string, _ time.Time) {
			if grant == id {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		})
	}
	return errors.Join(errs...)
}

// prune deletes expired access tokens and refresh records, and the record
// of every grant left with neither (a lapsed sign-in). Callers hold s.mu.
func (s *Store) prune() {
	now := s.now()
	live := map[string]bool{}
	for _, dir := range []string{"tokens", "refresh"} {
		s.each(dir, func(path string, grant string, expires time.Time) {
			if !now.Before(expires) {
				_ = os.Remove(path)
			} else {
				live[grant] = true
			}
		})
	}
	entries, err := os.ReadDir(filepath.Join(s.Dir, "grants"))
	if err != nil {
		return
	}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && grantID.MatchString(id) && !live[id] {
			_ = os.Remove(s.grantPath(id))
		}
	}
}

// each calls fn with every token record under dir: its path, grant id and
// expiry.
func (s *Store) each(dir string, fn func(path, grant string, expires time.Time)) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, dir))
	if err != nil {
		return
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validKey(name) {
			continue
		}
		path := filepath.Join(s.Dir, dir, e.Name())
		var rec struct {
			Grant   string    `json:"grant"`
			Expires time.Time `json:"expires"`
		}
		if read(path, &rec) == nil {
			fn(path, rec.Grant, rec.Expires)
		}
	}
}

// Grants lists every live grant, oldest first: a sign-in names its
// account's current principal (the one bound at issue when the binding is
// gone), a device grant the principal it acts as. Lapsed grants are pruned
// first.
func (s *Store) Grants() ([]GrantRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	entries, err := os.ReadDir(filepath.Join(s.Dir, "grants"))
	if err != nil {
		return nil, err
	}
	var out []GrantRecord
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !grantID.MatchString(id) {
			continue
		}
		g, err := s.readGrant(id)
		if errors.Is(err, ErrUnknownGrant) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if g.actsAsBinding() {
			if b, ok, err := s.Binding(g.Account); err != nil {
				return nil, err
			} else if ok {
				g.Principal = b.Principal
			}
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// The hub.Grants of satelle-dev: /v1/grants lists and revokes these.

// ListGrants is Grants as the hub serves it.
func (s *Store) ListGrants() ([]hub.GrantInfo, error) {
	all, err := s.Grants()
	if err != nil {
		return nil, err
	}
	out := make([]hub.GrantInfo, len(all))
	for i, g := range all {
		out[i] = hub.GrantInfo{ID: g.ID, Principal: g.Principal, Kind: g.Kind, Host: g.Host, Created: g.Created, LastUsed: g.LastUsed}
	}
	return out, nil
}

// RevokeGrant revokes grant id: the next request with any of its tokens is
// refused. An unknown id is hub.ErrNoGrant.
func (s *Store) RevokeGrant(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.readGrant(id); errors.Is(err, ErrUnknownGrant) {
		return hub.ErrNoGrant
	} else if err != nil {
		return err
	}
	return s.revoke(id)
}
