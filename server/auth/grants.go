package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// Sign-in grants (SPEC 17.3, story 02). A grant is one sign-in of one
// account on one host: its record lives under grants/<id>.json with its
// metadata (account, principal, kind, host label, created, last used), and
// every token it holds is stored only as its SHA-256 naming the grant: 1h
// access tokens beside the other access tokens and refresh tokens under
// refresh/ (in Postgres, tables auth_signin_grants and auth_refresh). A refresh
// token rotates on every use and lapses after RefreshIdle unused; presenting
// a rotated one revokes the whole grant. Revoking a grant deletes its record
// and every token of it, so the next request with any of them is refused.

// GrantRecord is a sign-in grant's metadata. Its ID is not a secret: hub
// grants ls shows it and hub grants rm takes it.
type GrantRecord struct {
	ID string `json:"id"`
	// Factory is the hub ID of the factory the grant was issued for ("" for
	// one issued before factories were named: the default factory's).
	Factory   string    `json:"factory,omitempty"`
	Account   string    `json:"account"`
	Principal string    `json:"principal,omitempty"` // bound at issue; listing uses the current binding
	Kind      string    `json:"kind"`
	Host      string    `json:"host,omitempty"`
	Created   time.Time `json:"created"`
	LastUsed  time.Time `json:"last_used"`
	// Expires ends a grant issued without a refresh token (a device grant);
	// a sign-in grant with a refresh token lives while its tokens do.
	Expires    time.Time `json:"expires,omitzero"`
	ClientID   string    `json:"client_id,omitempty"`
	ClientName string    `json:"client_name,omitempty"`
	Factories  []string  `json:"factories,omitempty"`
	Scope      string    `json:"scope,omitempty"`
	SignedIn   time.Time `json:"signed_in,omitzero"`
	Approved   time.Time `json:"approved,omitzero"`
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

const bucketRefresh = "refresh"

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

// newGrant returns a fresh grant record for account, unstored. A
// non-empty principal is the one the grant acts as (a device grant), else
// the account's bound principal; a non-zero ttl ends it that long after its
// creation. Its tokens are stored before it, so a prune never finds it
// without them.
func (s *Store) newGrant(account, kind, host, principal string, ttl time.Duration) (GrantRecord, error) {
	if !validKey(account) {
		return GrantRecord{}, errors.New("grant needs an account")
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return GrantRecord{}, err
	}
	now := s.now().UTC()
	g := GrantRecord{ID: GrantPrefix + hex.EncodeToString(b[:]), Factory: s.factory, Account: account, Principal: principal, Kind: kind, Host: HostLabel(host), Created: now, LastUsed: now}
	if ttl > 0 {
		g.Expires = now.Add(ttl)
	}
	if principal != "" {
		return g, nil
	}
	if bind, ok, err := s.Binding(account); err != nil {
		return g, err
	} else if ok {
		g.Principal = bind.Principal
	}
	return g, nil
}

func (s *Store) readGrant(id string) (GrantRecord, error) {
	if !grantID.MatchString(id) {
		return GrantRecord{}, ErrUnknownGrant
	}
	g, ok, err := s.b.signIn(id)
	if err != nil {
		return g, err
	}
	if !ok {
		return g, ErrUnknownGrant
	}
	return g, nil
}

// issueAccess mints an access token of grant g lasting ttl: with signed
// tokens a signed token (hubtoken.TTL at most, never stored), else an
// opaque one. A store that verifies but holds no signing key issues none.
func (s *Store) issueAccess(g GrantRecord, ttl time.Duration) (string, error) {
	if signed, err := s.signs(); err != nil {
		return "", err
	} else if signed {
		token, _, err := s.signGrant(g)
		return token, err
	}
	return s.issueOpaque(g, ttl)
}

// issueOpaque mints an opaque access token of grant g lasting ttl, stored
// only as its SHA-256: a device credential, or any access token of a store
// with no signed tokens.
func (s *Store) issueOpaque(g GrantRecord, ttl time.Duration) (string, error) {
	t := Grant{Factory: g.Factory, Account: g.Account, Kind: g.Kind, Host: g.Host, GrantID: g.ID}
	if !g.actsAsBinding() {
		t.Principal = g.Principal
	}
	return s.issue(bucketTokens, AccessPrefix, t, ttl)
}

// issuePair mints an access token (AccessTTL) and a refresh token
// (RefreshIdle) of grant g.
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
	if err := s.b.putRefresh(digest(refresh), Refresh{Grant: g.ID, Created: now, Expires: now.Add(RefreshIdle)}); err != nil {
		return TokenPair{}, err
	}
	return TokenPair{AccessToken: access, RefreshToken: refresh, Grant: g}, nil
}

// IssueGrant starts a grant of kind for account on host and returns its
// first access and refresh tokens.
func (s *Store) IssueGrant(account, kind, host string) (TokenPair, error) {
	g, err := s.newGrant(account, kind, host, "", 0)
	if err != nil {
		return TokenPair{}, err
	}
	pair, err := s.issuePair(g)
	if err != nil {
		return TokenPair{}, err
	}
	return pair, s.b.putSignIn(g)
}

func validSecret(secret, prefix string) bool {
	return strings.HasPrefix(secret, prefix) && len(secret) == len(prefix)+64
}

// Refresh redeems a refresh token once: it marks it rotated and returns a
// new access and refresh token of the same grant. A token already rotated
// revokes the whole grant (ErrRefreshReused); one unused for RefreshIdle is
// refused and its grant revoked (ErrRefreshLapsed). Of concurrent
// redemptions of one token, at most one rotates it.
func (s *Store) Refresh(secret string) (TokenPair, error) {
	return s.RefreshFor(secret, nil)
}

func (s *Store) RefreshFor(secret string, check func(GrantRecord) error) (TokenPair, error) {
	if !validSecret(secret, RefreshPrefix) {
		return TokenPair{}, ErrUnknownRefresh
	}
	if check != nil {
		r, ok, err := s.b.refresh(digest(secret))
		if err != nil {
			return TokenPair{}, err
		}
		if !ok {
			return TokenPair{}, ErrUnknownRefresh
		}
		g, err := s.readGrant(r.Grant)
		if errors.Is(err, ErrUnknownGrant) {
			return TokenPair{}, ErrUnknownRefresh
		}
		if err != nil {
			return TokenPair{}, err
		}
		if err := check(g); err != nil {
			return TokenPair{}, err
		}
	}
	now := s.now().UTC()
	r, ok, err := s.b.rotateRefresh(digest(secret), now)
	if err != nil {
		return TokenPair{}, err
	}
	if !ok {
		return TokenPair{}, ErrUnknownRefresh
	}
	g, err := s.readGrant(r.Grant)
	if errors.Is(err, ErrUnknownGrant) {
		return TokenPair{}, ErrUnknownRefresh
	}
	if err != nil {
		return TokenPair{}, err
	}
	if !r.Rotated.IsZero() {
		if _, err := s.revoke(g.ID); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, ErrRefreshReused
	}
	if !now.Before(r.Expires) {
		if _, err := s.revoke(g.ID); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, ErrRefreshLapsed
	}
	if b, ok, err := s.at(g.Factory).Binding(g.Account); err != nil {
		return TokenPair{}, err
	} else if ok && g.actsAsBinding() {
		g.Principal = b.Principal
	}
	if err := s.b.touchSignIn(g.ID, now); err != nil {
		return TokenPair{}, err
	}
	g.LastUsed = now
	if err := s.b.pruneSignIns(now); err != nil {
		return TokenPair{}, err
	}
	return s.issuePair(g)
}

// live checks that the grant an access token names is stored, and notes
// its last use. A token naming no grant (issued before grants existed) is
// refused.
func (s *Store) live(t Grant) error {
	g, err := s.readGrant(t.GrantID)
	if errors.Is(err, ErrUnknownGrant) {
		return hub.ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if !s.owns(g.Factory) || !g.Expires.IsZero() && !s.now().Before(g.Expires) {
		return hub.ErrUnauthenticated
	}
	if now := s.now().UTC(); now.Sub(g.LastUsed) >= lastUsedEvery {
		return s.b.touchSignIn(g.ID, now)
	}
	return nil
}

// grantOf returns the grant id an access or refresh token (rotated or not)
// belongs to, or "".
func (s *Store) grantOf(secret string) (string, error) {
	bucket := ""
	switch {
	case validSecret(secret, AccessPrefix):
		bucket = bucketTokens
	case validSecret(secret, RefreshPrefix):
		bucket = bucketRefresh
	default:
		return "", nil
	}
	id, ok, err := s.b.grantOf(bucket, digest(secret))
	if err != nil || !ok {
		return "", err
	}
	return id, nil
}

// RevokeToken revokes the grant an access or refresh token belongs to (RFC
// 7009: revoking either ends the whole grant). It reports whether a grant
// was revoked; an unknown token revokes nothing and is not an error.
func (s *Store) RevokeToken(secret string) (bool, error) {
	if hubtoken.Looks(secret) {
		// A signed token names its grant; only a token this server signed
		// revokes it.
		c, err := s.verifyIssued(secret)
		if err != nil {
			c, err = s.verifyMCP(secret)
		}
		if err != nil || c.Grant == "" {
			return false, nil
		}
		if c.Kind == KindLease || c.Kind == hubtoken.KindTokenFile {
			// A lease token names its driver's device grant, and an agent
			// session must not stop its host by revoking it; a token-file
			// token is ended by deleting the file.
			return false, nil
		}
		return s.revoke(c.Grant)
	}
	id, err := s.grantOf(secret)
	if err != nil || id == "" {
		return false, err
	}
	return s.revoke(id)
}

// Grants lists every live grant, oldest first: a sign-in names its
// account's current principal (the one bound at issue when the binding is
// gone), a device grant the principal it acts as. Lapsed grants are pruned
// first.
func (s *Store) Grants() ([]GrantRecord, error) { return s.grants(true) }

// grants lists every live grant, of this view's factory when mine is set
// (and MCP grants, which name their factories by slug).
func (s *Store) grants(mine bool) ([]GrantRecord, error) {
	if err := s.b.pruneSignIns(s.now()); err != nil {
		return nil, err
	}
	all, err := s.b.signIns()
	if err != nil {
		return nil, err
	}
	if mine {
		all = slices.DeleteFunc(all, func(g GrantRecord) bool { return g.Kind != KindMCP && !s.owns(g.Factory) })
	}
	for i, g := range all {
		if !g.actsAsBinding() {
			continue
		}
		if b, ok, err := s.at(g.Factory).Binding(g.Account); err != nil {
			return nil, err
		} else if ok {
			all[i].Principal = b.Principal
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Created.Equal(all[j].Created) {
			return all[i].Created.Before(all[j].Created)
		}
		return all[i].ID < all[j].ID
	})
	return all, nil
}

// The hub.Grants of satelle-server: /v1/grants lists and revokes these.

// ListGrants is Grants as the hub serves it.
func (s *Store) ListGrants() ([]hub.GrantInfo, error) {
	all, err := s.Grants()
	if err != nil {
		return nil, err
	}
	out := make([]hub.GrantInfo, len(all))
	for i, g := range all {
		out[i] = hub.GrantInfo{ID: g.ID, Principal: g.Principal, Kind: g.Kind, Host: g.Host, Created: g.Created, LastUsed: g.LastUsed,
			ClientID: g.ClientID, ClientName: g.ClientName, Factories: g.Factories, Scope: g.Scope}
	}
	return out, nil
}

// RevokeGrant revokes grant id: the next request with any of its tokens is
// refused. An unknown id is hub.ErrNoGrant.
func (s *Store) RevokeGrant(id string) error {
	if !grantID.MatchString(id) {
		return hub.ErrNoGrant
	}
	if g, ok, err := s.b.signIn(id); err != nil {
		return err
	} else if ok && g.Kind != KindMCP && !s.owns(g.Factory) {
		return hub.ErrNoGrant
	}
	ok, err := s.revoke(id)
	if err != nil {
		return err
	}
	if !ok {
		return hub.ErrNoGrant
	}
	return nil
}

var _ hub.KindAuthenticator = (*Store)(nil)

var _ hub.GrantAuthenticator = (*Store)(nil)

func (s *Store) AccountGrants(account string) ([]GrantRecord, error) {
	all, err := s.grants(false)
	if err != nil {
		return nil, err
	}
	var out []GrantRecord
	for _, g := range all {
		if g.Account == account {
			out = append(out, g)
		}
	}
	return out, nil
}

func (s *Store) AccountGrant(account, id string) (GrantRecord, error) {
	g, err := s.readGrant(id)
	if err != nil {
		return GrantRecord{}, err
	}
	if g.Account != account {
		return GrantRecord{}, ErrUnknownGrant
	}
	return g, nil
}

func (s *Store) RevokeAccountGrant(account, id string) error {
	if _, err := s.AccountGrant(account, id); err != nil {
		return err
	}
	if _, err := s.revoke(id); err != nil {
		return err
	}
	return nil
}
