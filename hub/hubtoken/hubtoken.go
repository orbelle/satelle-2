// Package hubtoken is the hub's signed access token (sto_3491dfaf): a JWT
// signed with Ed25519 (RFC 8037, the OAuth access-token profile of RFC
// 9068) that names who is asking and for which factory, and nothing they
// may do. Every app verifies it from the public keys in its own
// configuration, with no database or service lookup on the request path;
// what the principal may do is read from the factory's ledger in memory.
//
// The signing and parsing are github.com/golang-jwt/jwt/v5's; this package
// only fixes the claims, the keys and the checks.
package hubtoken

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// TTL is the longest life of a signed token. A client refreshes at half of
// it; a revoked grant's tokens are refused by the deny list within seconds
// and by expiry within TTL.
const TTL = 10 * time.Minute

// Leeway is the clock skew a verifier allows on expiry and issue time; a
// deny entry is kept TTL plus Leeway, so no token of a revoked grant
// outlives it.
const Leeway = 5 * time.Second

// denyKeep is how long a deny entry is kept.
const denyKeep = TTL + Leeway

// Kinds of signed token: a person's sign-in, a host's device grant, an
// agent session's lease credential, a hub token file exchanged at the token
// endpoint, and an MCP client's access.
const (
	KindPerson    = "person"
	KindDevice    = "device"
	KindLease     = "lease"
	KindTokenFile = "token-file"
	KindMCP       = "mcp"
)

// AudienceMCP is the audience of an MCP access token; a factory's token
// names that factory's audience (Audience).
const AudienceMCP = "satelle:mcp"

// Audience is the audience of factory id's hub (its /v1 routes).
func Audience(factory string) string { return "satelle:factory:" + factory }

// Claims are a signed token's claims. It names no role: roles are the
// factory ledger's.
type Claims struct {
	jwt.RegisteredClaims
	// Factory is the hub ID of the factory the token is for ("" for an MCP
	// token, which names Factories).
	Factory string `json:"factory,omitempty"`
	Kind    string `json:"kind"`
	// Account is the key of the signed-in account the grant was issued
	// to (a digest, never a name or address), for web's own pages.
	Account string `json:"account,omitempty"`
	// Grant is the sign-in grant the token was issued from: the deny list
	// names it when it is revoked.
	Grant string `json:"grant,omitempty"`
	// Host is the host label of the grant (a device grant's machine, or a
	// sign-in's), recorded on every entry the token writes.
	Host string `json:"host,omitempty"`
	// Approver, SignedIn and Approved are a device grant's: the principal
	// bound to the approving account, and when it signed in and approved.
	Approver string `json:"approver,omitempty"`
	SignedIn int64  `json:"signed_in,omitempty"`
	Approved int64  `json:"approved,omitempty"`
	// Item and Epoch are a lease credential's lease; Dispatcher is the
	// driver principal that exchanged for it.
	Item       string `json:"item,omitempty"`
	Epoch      uint64 `json:"epoch,omitempty"`
	Dispatcher string `json:"dispatcher,omitempty"`
	// Factories and Scope are an MCP token's.
	Factories []string `json:"factories,omitempty"`
	Scope     string   `json:"scope,omitempty"`
}

// Principal is the token's subject.
func (c Claims) Principal() string { return c.Subject }

// Expires is the token's expiry.
func (c Claims) Expires() time.Time {
	if c.ExpiresAt == nil {
		return time.Time{}
	}
	return c.ExpiresAt.Time
}

// Errors of verification. Each is a 401 at the hub.
var (
	ErrMalformed = errors.New("signed token: malformed")
	ErrKey       = errors.New("signed token: signed by a key this app does not hold")
	ErrExpired   = errors.New("signed token: expired")
	ErrAudience  = errors.New("signed token: issued for another factory or audience")
	ErrIssuer    = errors.New("signed token: issued by another issuer")
	ErrDenied    = errors.New("signed token: its grant is revoked")
	ErrNoSigner  = errors.New("this app holds no signing key and issues no tokens")
)

// Looks reports whether bearer is shaped as a signed token (three
// base64url parts, a JSON header), so an opaque or token-file bearer is
// never parsed as one.
func Looks(bearer string) bool {
	return strings.HasPrefix(bearer, "eyJ") && strings.Count(bearer, ".") == 2
}

// Unverified reads a token's claims without verifying it: for a client
// deciding when to refresh its own token, never for authentication.
func Unverified(token string) (Claims, error) {
	var c Claims
	if !Looks(token) {
		return c, ErrMalformed
	}
	if _, _, err := jwt.NewParser().ParseUnverified(token, &c); err != nil {
		return c, ErrMalformed
	}
	return c, nil
}

// PastHalf reports whether a signed token is past half its life at now,
// when a client refreshes it; false for any other bearer.
func PastHalf(token string, now time.Time) bool {
	c, err := Unverified(token)
	if err != nil || c.ExpiresAt == nil || c.IssuedAt == nil {
		return false
	}
	half := c.IssuedAt.Add(c.ExpiresAt.Sub(c.IssuedAt.Time) / 2)
	return !now.Before(half)
}

// KeySet is the public keys an app verifies with, by key id.
type KeySet map[string]ed25519.PublicKey

// ParsePublicKeys reads a configured key list: comma-separated
// "kid:key", each key the 32-byte Ed25519 public key in base64url (or
// standard base64).
func ParsePublicKeys(s string) (KeySet, error) {
	out := KeySet{}
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kid, raw, err := splitKey(part)
		if err != nil {
			return nil, err
		}
		if len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("public key %q: want %d bytes, got %d", kid, ed25519.PublicKeySize, len(raw))
		}
		if _, dup := out[kid]; dup {
			return nil, fmt.Errorf("public key %q listed twice", kid)
		}
		out[kid] = ed25519.PublicKey(raw)
	}
	return out, nil
}

// KeyEntries is the key set as sorted (kid, base64url key) pairs.
func KeyEntries(k KeySet) [][2]string {
	ids := make([]string, 0, len(k))
	for id := range k {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([][2]string, len(ids))
	for i, id := range ids {
		out[i] = [2]string{id, base64.RawURLEncoding.EncodeToString(k[id])}
	}
	return out
}

// String is the key set as ParsePublicKeys reads it.
func (k KeySet) String() string {
	ids := make([]string, 0, len(k))
	for id := range k {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id + ":" + base64.RawURLEncoding.EncodeToString(k[id])
	}
	return strings.Join(parts, ",")
}

func splitKey(part string) (string, []byte, error) {
	kid, enc, ok := strings.Cut(part, ":")
	if !ok || kid == "" || enc == "" {
		return "", nil, errors.New("a key is written kid:base64url")
	}
	enc = strings.TrimRight(enc, "=")
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(enc)
	}
	if err != nil {
		return "", nil, fmt.Errorf("key %q is not base64", kid)
	}
	return kid, raw, nil
}

// Signer signs tokens with one private key. Only the issuing app (web)
// holds one.
type Signer struct {
	KID    string
	Key    ed25519.PrivateKey
	Issuer string
	Now    func() time.Time
}

// ParseSigningKey reads a configured signing key "kid:seed", the seed the
// 32-byte Ed25519 private key seed in base64url (or standard base64).
func ParseSigningKey(s string) (*Signer, error) {
	kid, raw, err := splitKey(strings.TrimSpace(s))
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.SeedSize {
		return nil, fmt.Errorf("signing key %q: want a %d-byte seed", kid, ed25519.SeedSize)
	}
	return &Signer{KID: kid, Key: ed25519.NewKeyFromSeed(raw)}, nil
}

// Generate makes a new key pair under kid: for tests, and for a server
// started with no keys configured (its tokens die with the process).
func Generate(kid string) (*Signer, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Signer{KID: kid, Key: priv}, nil
}

// Seed is the signer's key as ParseSigningKey reads it.
func (s *Signer) Seed() string {
	return s.KID + ":" + base64.RawURLEncoding.EncodeToString(s.Key.Seed())
}

// Public is the signer's public key as a one-key set.
func (s *Signer) Public() KeySet {
	return KeySet{s.KID: s.Key.Public().(ed25519.PublicKey)}
}

func (s *Signer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Sign signs c, setting its issuer, issue time and, unless c ends sooner,
// an expiry TTL from now. It returns the token and its expiry.
func (s *Signer) Sign(c Claims, audience string) (string, time.Time, error) {
	if s == nil || s.Key == nil {
		return "", time.Time{}, ErrNoSigner
	}
	return s.SignAt(c, audience, s.now())
}

// SignAt is Sign by the clock reading now.
func (s *Signer) SignAt(c Claims, audience string, now time.Time) (string, time.Time, error) {
	if s == nil || s.Key == nil {
		return "", time.Time{}, ErrNoSigner
	}
	now = now.Truncate(time.Second)
	exp := now.Add(TTL)
	if c.ExpiresAt != nil && c.ExpiresAt.Before(exp) {
		exp = c.ExpiresAt.Time
	}
	if !exp.After(now) {
		return "", time.Time{}, ErrExpired
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", time.Time{}, err
	}
	c.Issuer, c.Audience = s.Issuer, jwt.ClaimStrings{audience}
	c.IssuedAt, c.NotBefore, c.ExpiresAt = jwt.NewNumericDate(now), jwt.NewNumericDate(now), jwt.NewNumericDate(exp)
	c.ID = base64.RawURLEncoding.EncodeToString(id[:])
	t := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	t.Header["kid"] = s.KID
	signed, err := t.SignedString(s.Key)
	return signed, exp, err
}

// Verifier verifies tokens from its key set alone. Deny, when set, refuses
// a token whose grant was revoked.
type Verifier struct {
	Keys   KeySet
	Issuer string
	Deny   *DenyList
	Now    func() time.Time
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Verify checks token's signature, issuer, audience and expiry, and its
// grant against the deny list, with no lookup outside memory.
func (v *Verifier) Verify(token, audience string) (Claims, error) {
	if v == nil {
		return Claims{}, ErrMalformed
	}
	return v.VerifyAt(token, audience, v.now())
}

// VerifyAt is Verify by the clock reading now.
func (v *Verifier) VerifyAt(token, audience string, now time.Time) (Claims, error) {
	var c Claims
	if v == nil || !Looks(token) {
		return c, ErrMalformed
	}
	p := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(),
		jwt.WithTimeFunc(func() time.Time { return now }), jwt.WithLeeway(Leeway),
	)
	_, err := p.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		key, ok := v.Keys[kid]
		if !ok {
			return nil, ErrKey
		}
		return key, nil
	})
	switch {
	case errors.Is(err, ErrKey), errors.Is(err, jwt.ErrTokenSignatureInvalid):
		return Claims{}, ErrKey
	case errors.Is(err, jwt.ErrTokenExpired):
		return Claims{}, ErrExpired
	case err != nil:
		return Claims{}, ErrMalformed
	}
	switch {
	case c.Issuer != v.Issuer:
		return Claims{}, ErrIssuer
	case !slices.Contains(c.Audience, audience):
		return Claims{}, ErrAudience
	case c.IssuedAt != nil && c.ExpiresAt.Sub(c.IssuedAt.Time) > TTL:
		return Claims{}, ErrMalformed
	case c.Kind == "" || c.Subject == "" && c.Kind != KindPerson && c.Kind != KindMCP:
		return Claims{}, ErrMalformed
	case c.Kind == KindLease && (c.Item == "" || c.Epoch == 0):
		return Claims{}, ErrMalformed
	}
	if v.Deny.HasAt(c.Grant, now) {
		return Claims{}, ErrDenied
	}
	return c, nil
}

// DenyList is the revoked grants whose signed tokens may still be live: an
// entry is dropped TTL plus Leeway after it was added, when every token of
// its grant has expired. It is in memory, so a request only looks here; it is filled
// by the revoking app at once, by notification from the database, and by a
// reconcile every minute.
type DenyList struct {
	mu      sync.Mutex
	entries map[string]time.Time
	Now     func() time.Time
}

func (d *DenyList) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Add denies grant from at (its revocation time) for TTL plus Leeway.
func (d *DenyList) Add(grant string, at time.Time) {
	if d == nil || grant == "" || d.now().Sub(at) > denyKeep {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.entries == nil {
		d.entries = map[string]time.Time{}
	}
	if old, ok := d.entries[grant]; !ok || at.After(old) {
		d.entries[grant] = at
	}
}

// Has reports whether grant is denied, dropping expired entries.
func (d *DenyList) Has(grant string) bool {
	if d == nil {
		return false
	}
	return d.HasAt(grant, d.now())
}

// HasAt is Has by the clock reading now.
func (d *DenyList) HasAt(grant string, now time.Time) bool {
	if d == nil || grant == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.entries[grant]
	if ok && now.Sub(at) > denyKeep {
		delete(d.entries, grant)
		return false
	}
	return ok
}

// Len is the number of live entries, after dropping expired ones.
func (d *DenyList) Len() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for g, at := range d.entries {
		if now.Sub(at) > denyKeep {
			delete(d.entries, g)
		}
	}
	return len(d.entries)
}
