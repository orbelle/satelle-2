package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

// Tests of story sto_3491dfaf at the Store: signed, factory-bound access
// tokens verified from the configured public keys alone. Every key here is
// a throwaway generated for the test.

const testIssuer = "https://web.example.test"

// countingBackend is a backend that counts every call made to it: a
// request authenticated from a signed token makes none.
type countingBackend struct {
	b backend
	n atomic.Int64
}

// counted is a copy of view s whose backend counts its calls.
func counted(s *Store) (*Store, *atomic.Int64) {
	c := *s
	cb := &countingBackend{b: s.b}
	c.b = cb
	return &c, &cb.n
}

func (w *countingBackend) saveAccount(a Account) (Account, error) {
	w.n.Add(1)
	return w.b.saveAccount(a)
}

func (w *countingBackend) binding(keys []string, account string) (Binding, bool, error) {
	w.n.Add(1)
	return w.b.binding(keys, account)
}

func (w *countingBackend) bindings(keys []string) ([]Binding, error) {
	w.n.Add(1)
	return w.b.bindings(keys)
}

func (w *countingBackend) bindingsOf(account string) ([]Binding, error) {
	w.n.Add(1)
	return w.b.bindingsOf(account)
}

func (w *countingBackend) bindOwner(b Binding) (bool, error) {
	w.n.Add(1)
	return w.b.bindOwner(b)
}

func (w *countingBackend) bindAdmin(b Binding) (bool, error) {
	w.n.Add(1)
	return w.b.bindAdmin(b)
}

func (w *countingBackend) putGrant(bucket, id string, g Grant) error {
	w.n.Add(1)
	return w.b.putGrant(bucket, id, g)
}

func (w *countingBackend) grant(bucket, id string) (Grant, bool, error) {
	w.n.Add(1)
	return w.b.grant(bucket, id)
}

func (w *countingBackend) grants(bucket string) ([]TokenRecord, error) {
	w.n.Add(1)
	return w.b.grants(bucket)
}

func (w *countingBackend) deleteGrant(bucket, id string) (bool, error) {
	w.n.Add(1)
	return w.b.deleteGrant(bucket, id)
}

func (w *countingBackend) putSignIn(g GrantRecord) error {
	w.n.Add(1)
	return w.b.putSignIn(g)
}

func (w *countingBackend) signIn(id string) (GrantRecord, bool, error) {
	w.n.Add(1)
	return w.b.signIn(id)
}

func (w *countingBackend) signIns() ([]GrantRecord, error) {
	w.n.Add(1)
	return w.b.signIns()
}

func (w *countingBackend) touchSignIn(id string, at time.Time) error {
	w.n.Add(1)
	return w.b.touchSignIn(id, at)
}

func (w *countingBackend) putRefresh(id string, r Refresh) error {
	w.n.Add(1)
	return w.b.putRefresh(id, r)
}

func (w *countingBackend) refresh(id string) (Refresh, bool, error) {
	w.n.Add(1)
	return w.b.refresh(id)
}

func (w *countingBackend) rotateRefresh(id string, at time.Time) (Refresh, bool, error) {
	w.n.Add(1)
	return w.b.rotateRefresh(id, at)
}

func (w *countingBackend) revokeSignIn(id string) (bool, error) {
	w.n.Add(1)
	return w.b.revokeSignIn(id)
}

func (w *countingBackend) pruneSignIns(now time.Time) error {
	w.n.Add(1)
	return w.b.pruneSignIns(now)
}

func (w *countingBackend) grantOf(bucket, id string) (string, bool, error) {
	w.n.Add(1)
	return w.b.grantOf(bucket, id)
}

func (w *countingBackend) putCode(id string, c Code) error {
	w.n.Add(1)
	return w.b.putCode(id, c)
}

func (w *countingBackend) takeCode(id string) (Code, bool, error) {
	w.n.Add(1)
	return w.b.takeCode(id)
}

func (w *countingBackend) devices(fn func(deviceTx) error) error {
	w.n.Add(1)
	return w.b.devices(fn)
}

func (w *countingBackend) registerClient(c MCPClient, max int, idle time.Time) (bool, error) {
	w.n.Add(1)
	return w.b.registerClient(c, max, idle)
}

func (w *countingBackend) client(id string) (MCPClient, bool, error) {
	w.n.Add(1)
	return w.b.client(id)
}

func (w *countingBackend) touchClient(id string, at time.Time) error {
	w.n.Add(1)
	return w.b.touchClient(id, at)
}

func (w *countingBackend) putRevoked(r RevokedGrant) error {
	w.n.Add(1)
	return w.b.putRevoked(r)
}

func (w *countingBackend) revokedGrants() ([]RevokedGrant, error) {
	w.n.Add(1)
	return w.b.revokedGrants()
}

func (w *countingBackend) denyGrant(id string, at time.Time) error {
	w.n.Add(1)
	return w.b.denyGrant(id, at)
}

func (w *countingBackend) deniedSince(t time.Time) ([]Denied, error) {
	w.n.Add(1)
	return w.b.deniedSince(t)
}

func (w *countingBackend) putInvitation(id string, inv Invitation) error {
	w.n.Add(1)
	return w.b.putInvitation(id, inv)
}

func (w *countingBackend) redeemInvitation(id, account string, now time.Time, ok func(factory string) bool) (Binding, error) {
	w.n.Add(1)
	return w.b.redeemInvitation(id, account, now, ok)
}

func (w *countingBackend) unbind(keys []string, principal string) (Binding, bool, error) {
	w.n.Add(1)
	return w.b.unbind(keys, principal)
}

func (w *countingBackend) adopt(id string) (string, error) {
	w.n.Add(1)
	return w.b.adopt(id)
}

func (w *countingBackend) putNote(kind, key string, body []byte, expires, now time.Time) error {
	w.n.Add(1)
	return w.b.putNote(kind, key, body, expires, now)
}

func (w *countingBackend) note(kind, key string, now time.Time, take bool) ([]byte, bool, error) {
	w.n.Add(1)
	return w.b.note(kind, key, now, take)
}

func (w *countingBackend) attempt(kind, source string, now time.Time, window time.Duration, max int) (bool, error) {
	w.n.Add(1)
	return w.b.attempt(kind, source, now, window, max)
}

func (w *countingBackend) close() error {
	w.n.Add(1)
	return w.b.close()
}

func newSigner(t *testing.T, kid string) *hubtoken.Signer {
	t.Helper()
	s, err := hubtoken.Generate(kid)
	if err != nil {
		t.Fatal(err)
	}
	s.Issuer = testIssuer
	return s
}

// tokensOf is a signed-token configuration with signer (nil verifies
// only) verifying keys, on clock now.
func tokensOf(signer *hubtoken.Signer, keys hubtoken.KeySet, now func() time.Time) *Tokens {
	deny := &hubtoken.DenyList{Now: now}
	return &Tokens{Signer: signer, Verifier: &hubtoken.Verifier{Keys: keys, Issuer: testIssuer, Deny: deny}, Deny: deny}
}

// signedStore is a file store serving the default factory press, signing
// with a fresh key, with bob's account bound as press's owner.
func signedStore(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	s, c := newStore(t)
	s.SetDefault("press")
	sg := newSigner(t, "k1")
	s.UseTokens(tokensOf(sg, sg.Public(), c.now))
	acct := AccountKey("fixture", "sub-bob")
	if ok, err := s.BindOwner(acct, "bob"); err != nil || !ok {
		t.Fatalf("bind owner: %v %v", ok, err)
	}
	return s, c, acct
}

// rawClaims is the token's JSON payload, decoded, and its header.
func rawClaims(t *testing.T, token string) (map[string]any, map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %d parts", len(parts))
	}
	var head, body map[string]any
	for i, out := range []*map[string]any{&head, &body} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	return body, head
}

// signedClaims checks token is an Ed25519 JWT naming the store's issuer,
// its kid, audience aud, kind and no role, living at most ten minutes, and
// returns its claims.
func signedClaims(t *testing.T, token, aud, kind string) hubtoken.Claims {
	t.Helper()
	body, head := rawClaims(t, token)
	if head["alg"] != "EdDSA" || head["kid"] != "k1" {
		t.Errorf("AC1: %s token header %v, want alg EdDSA and kid k1", kind, head)
	}
	for _, k := range []string{"roles", "role"} {
		if _, ok := body[k]; ok {
			t.Errorf("AC1: %s token names %q", kind, k)
		}
	}
	c, err := hubtoken.Unverified(token)
	if err != nil {
		t.Fatal(err)
	}
	if c.Issuer != testIssuer || !slices.Contains(c.Audience, aud) || c.Kind != kind || c.ID == "" {
		t.Errorf("AC1: %s token: iss %q aud %v kind %q jti %q", kind, c.Issuer, c.Audience, c.Kind, c.ID)
	}
	if c.IssuedAt == nil || c.ExpiresAt == nil || c.ExpiresAt.Sub(c.IssuedAt.Time) > hubtoken.TTL || !c.ExpiresAt.After(c.IssuedAt.Time) {
		t.Errorf("AC1: %s token lives %v..%v, want at most ten minutes", kind, c.IssuedAt, c.ExpiresAt)
	}
	return c
}

// AC1: sign-in, device approval, lease exchange and MCP authorisation each
// issue an Ed25519 JWT naming issuer, kid, principal, factory, audience,
// kind, grant, an expiry of at most ten minutes, the approver of a device
// grant, the item and epoch of a lease credential, and no role. Refresh
// tokens and the device credential stay opaque.
func TestSignedTokensAC1StoreIssuesSignedTokens(t *testing.T) {
	s, c, acct := signedStore(t)
	aud := hubtoken.Audience("press")

	pair, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	p := signedClaims(t, pair.AccessToken, aud, KindPerson)
	if p.Subject != "bob" || p.Factory != "press" || p.Grant != pair.Grant.ID || p.Host != "laptop" || p.Account != acct {
		t.Errorf("AC1: sign-in claims %+v", p)
	}
	if !validSecret(pair.RefreshToken, RefreshPrefix) {
		t.Error("AC1: the refresh token is not opaque")
	}
	if tok, err := s.IssueToken(acct, KindPerson, time.Hour); err != nil || !hubtoken.Looks(tok) {
		t.Errorf("AC1: IssueToken is not signed: %v", err)
	}

	signedIn, approved := c.t.Add(-time.Minute), c.t
	cred, err := s.IssueApprovedDevice(acct, "worker", "nuc", 30*24*time.Hour, signedIn, approved)
	if err != nil {
		t.Fatal(err)
	}
	if !validSecret(cred, AccessPrefix) {
		t.Error("AC1: the device credential is not the opaque 30-day secret")
	}
	device, exp, g, err := s.ExchangeDevice(cred)
	if err != nil {
		t.Fatal(err)
	}
	d := signedClaims(t, device, aud, KindDevice)
	if d.Subject != "worker" || d.Factory != "press" || d.Grant != g.ID || d.Approver != "bob" || d.Host != "nuc" ||
		d.SignedIn != signedIn.Unix() || d.Approved != approved.Unix() || !d.Expires().Equal(exp) {
		t.Errorf("AC1: device claims %+v", d)
	}

	until := c.t.Add(3 * time.Minute)
	lease, lexp, err := s.IssueLeaseTokenUntil(device, "claude", "sto_1", 7, until)
	if err != nil {
		t.Fatal(err)
	}
	l := signedClaims(t, lease, aud, KindLease)
	if l.Subject != "claude" || l.Item != "sto_1" || l.Epoch != 7 || l.Dispatcher != "worker" || l.Grant != g.ID || l.Factory != "press" || l.Host != "nuc" {
		t.Errorf("AC1: lease claims %+v", l)
	}
	if !lexp.Equal(until) || !l.Expires().Equal(until) {
		t.Errorf("AC6: lease token ends %v, want the lease's end %v", lexp, until)
	}
	if _, lexp, err := s.IssueLeaseTokenUntil(device, "claude", "sto_1", 7, c.t.Add(time.Hour)); err != nil || !lexp.Equal(c.t.Add(hubtoken.TTL)) {
		t.Errorf("AC6: a lease ending later gives a token ending %v (%v), want ten minutes", lexp, err)
	}
	// The lease exchange also takes the device credential as its subject.
	if lease2, _, err := s.IssueLeaseTokenUntil(cred, "claude", "sto_1", 7, until); err != nil || !hubtoken.Looks(lease2) {
		t.Errorf("AC1: lease exchanged for the device credential: %v", err)
	}

	mcp, err := s.IssueMCPGrant(acct, "client-1", "Claude", []string{"press"}, "read")
	if err != nil {
		t.Fatal(err)
	}
	m := signedClaims(t, mcp.AccessToken, hubtoken.AudienceMCP, KindMCP)
	if m.Subject != acct || !slices.Equal(m.Factories, []string{"press"}) || m.Scope != "read" || m.Grant != mcp.Grant.ID {
		t.Errorf("AC1: MCP claims %+v", m)
	}
	if !validSecret(mcp.RefreshToken, RefreshPrefix) {
		t.Error("AC1: the MCP refresh token is not opaque")
	}
	if g, account, err := s.MCPAccess(mcp.AccessToken); err != nil || account != acct || g.ID != mcp.Grant.ID {
		t.Errorf("AC1: MCP access: %v", err)
	}
}

// AC2: a valid signed token is authenticated with no backend call: person,
// device, lease and token-file tokens, through every authenticator a hub
// route uses.
func TestSignedTokensAC2NoLookup(t *testing.T) {
	s, c, acct := signedStore(t)
	pair, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := s.IssueApprovedDevice(acct, "worker", "nuc", 24*time.Hour, c.t, c.t)
	if err != nil {
		t.Fatal(err)
	}
	device, _, _, err := s.ExchangeDevice(cred)
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err := s.IssueLeaseTokenUntil(device, "claude", "sto_1", 3, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := s.ExchangeTokenFile("bob")
	if err != nil {
		t.Fatal(err)
	}
	view, calls := counted(s)
	for _, tc := range []struct{ name, token, principal, kind string }{
		{"person", pair.AccessToken, "bob", KindPerson},
		{"device", device, "worker", KindDevice},
		{"lease", lease, "claude", KindLease},
		{"token file", file, "bob", hubtoken.KindTokenFile},
	} {
		principal, kind, scope, err := view.AuthenticateKind(tc.token)
		if err != nil || principal != tc.principal || kind != tc.kind {
			t.Errorf("AC2: %s: %q %q %v", tc.name, principal, kind, err)
		}
		if (tc.kind == KindLease) != (scope != nil) || scope != nil && (scope.Item != "sto_1" || scope.Epoch != 3) {
			t.Errorf("AC2: %s: scope %+v", tc.name, scope)
		}
		if _, err := view.AuthenticateGrant(tc.token); err != nil {
			t.Errorf("AC2: %s: AuthenticateGrant: %v", tc.name, err)
		}
		if tc.kind != hubtoken.KindTokenFile {
			if _, _, _, o, err := view.AuthenticateOrigin(tc.token); err != nil || !o.Known {
				t.Errorf("AC2: %s: AuthenticateOrigin: %+v %v", tc.name, o, err)
			}
		}
	}
	if _, _, _, o, err := view.AuthenticateOrigin(device); err != nil || o.Host != "nuc" || !o.Known {
		t.Errorf("AC2: the device token's origin is %+v (%v), want host nuc", o, err)
	}
	if g, err := view.AuthenticateGrant(device); err != nil || g.Approver != "bob" || g.Host != "nuc" {
		t.Errorf("AC2: the device token's grant %+v (%v)", g, err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC2: authenticating signed tokens made %d backend calls, want 0", n)
	}
}

// AC3: a token of another factory or audience, an expired one, or one
// signed by a key the app does not hold is refused before any lookup; the
// same token is accepted at its own factory.
func TestSignedTokensAC3RefusedBeforeLookup(t *testing.T) {
	s, c, acct := signedStore(t)
	pair, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	token := pair.AccessToken
	// Factory A (press) accepts it; factory B (mill) refuses it.
	press, pressCalls := counted(s)
	if principal, _, _, err := press.AuthenticateKind(token); err != nil || principal != "bob" {
		t.Fatalf("AC3: factory A refused its own token: %v", err)
	}
	mill, millCalls := counted(s.For("mill"))
	refused := func(name string, view *Store, calls *atomic.Int64, token string) {
		t.Helper()
		calls.Store(0)
		if _, _, _, err := view.AuthenticateKind(token); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC3: %s: %v, want unauthenticated", name, err)
		}
		if _, err := view.AuthenticateGrant(token); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC3: %s: AuthenticateGrant: %v", name, err)
		}
		if _, _, _, _, err := view.AuthenticateOrigin(token); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC3: %s: AuthenticateOrigin: %v", name, err)
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("AC3: %s: %d backend calls before refusing, want 0", name, n)
		}
	}
	refused("factory A's token on factory B", mill, millCalls, token)

	// Factory B's token on A.
	millClaims := hubtoken.Claims{Factory: "mill", Kind: KindPerson, Grant: "grt_00000000000000aa"}
	millClaims.Subject = "zed"
	millToken, _, err := s.tokens.Signer.SignAt(millClaims, hubtoken.Audience("mill"), c.t)
	if err != nil {
		t.Fatal(err)
	}
	refused("factory B's token on factory A", press, pressCalls, millToken)
	if p, _, _, err := s.For("mill").AuthenticateKind(millToken); err != nil || p != "zed" {
		t.Errorf("AC3: factory B refused its own token: %v", err)
	}

	// A token naming no factory (issued before the default was named) is
	// the default's only.
	sg := s.tokens.Signer
	unnamed := hubtoken.Claims{Kind: KindPerson, Grant: pair.Grant.ID}
	unnamed.Subject = "bob"
	old, _, err := sg.SignAt(unnamed, hubtoken.Audience(""), c.t)
	if err != nil {
		t.Fatal(err)
	}
	if p, _, _, err := press.AuthenticateKind(old); err != nil || p != "bob" {
		t.Errorf("AC3: the default refused a token of before it was named: %v", err)
	}
	millCalls.Store(0)
	refused("a token naming no factory on factory B", mill, millCalls, old)

	// The MCP audience is not a factory's.
	mcp, err := s.IssueMCPGrant(acct, "client-1", "Claude", []string{"press"}, "read")
	if err != nil {
		t.Fatal(err)
	}
	refused("an MCP token on a hub route", press, pressCalls, mcp.AccessToken)

	// Signed by a key this app does not hold, or by another issuer.
	foreign := newSigner(t, "k1")
	claims, _ := hubtoken.Unverified(token)
	claims.RegisteredClaims.ExpiresAt = nil
	forged, _, err := foreign.SignAt(claims, hubtoken.Audience("press"), c.t)
	if err != nil {
		t.Fatal(err)
	}
	refused("a token signed by another key", press, pressCalls, forged)
	elsewhere := &hubtoken.Signer{KID: sg.KID, Key: sg.Key, Issuer: "https://elsewhere.example.test"}
	otherIss, _, _ := elsewhere.SignAt(claims, hubtoken.Audience("press"), c.t)
	refused("a token of another issuer", press, pressCalls, otherIss)

	// Expired: ten minutes and a little on.
	c.t = c.t.Add(hubtoken.TTL + time.Minute)
	refused("an expired token", press, pressCalls, token)
}

// AC4: an app with public keys and no signing key verifies tokens and
// issues none; with two public keys, a token signed by either is accepted.
func TestSignedTokensAC4VerifyOnlyTwoKeys(t *testing.T) {
	s, c, acct := signedStore(t)
	k1 := s.tokens.Signer
	k2 := newSigner(t, "k2")
	both := hubtoken.KeySet{"k1": k1.Public()["k1"], "k2": k2.Public()["k2"]}
	one, err := s.IssueGrant(acct, KindPerson, "")
	if err != nil {
		t.Fatal(err)
	}
	s.UseTokens(tokensOf(k2, k2.Public(), c.now))
	two, err := s.IssueGrant(acct, KindPerson, "")
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := rawClaims(t, two.AccessToken); h == nil {
		t.Fatal("no claims")
	}
	// The verifying app: both public keys, no signing key.
	s.UseTokens(tokensOf(nil, both, c.now))
	view, calls := counted(s)
	for name, token := range map[string]string{"k1": one.AccessToken, "k2": two.AccessToken} {
		if p, _, _, err := view.AuthenticateKind(token); err != nil || p != "bob" {
			t.Errorf("AC4: a token signed by %s: %q %v", name, p, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC4: verifying made %d backend calls", n)
	}
	k3 := newSigner(t, "k3")
	claims, _ := hubtoken.Unverified(one.AccessToken)
	claims.RegisteredClaims.ExpiresAt = nil
	third, _, _ := k3.SignAt(claims, hubtoken.Audience("press"), c.t)
	if _, _, _, err := view.AuthenticateKind(third); err == nil {
		t.Error("AC4: a token signed by a key not configured was accepted")
	}
	if _, err := s.IssueToken(acct, KindPerson, time.Hour); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("AC4: IssueToken of a verify-only app: %v, want ErrNoSigner", err)
	}
	if _, err := s.IssueGrant(acct, KindPerson, ""); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("AC4: IssueGrant of a verify-only app: %v, want ErrNoSigner", err)
	}
	if _, _, err := s.ExchangeTokenFile("bob"); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("AC4: ExchangeTokenFile of a verify-only app: %v, want ErrNoSigner", err)
	}
	cred, err := s.IssueApprovedDevice(acct, "worker", "nuc", time.Hour, c.t, c.t)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ExchangeDevice(cred); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("AC4: ExchangeDevice of a verify-only app: %v, want ErrNoSigner", err)
	}
}

// AC7: a revoked grant's refresh token and device credential are refused,
// and its access tokens at once from the deny list with no lookup; the
// entry is dropped ten minutes after the revocation.
func TestSignedTokensAC7RevokedGrant(t *testing.T) {
	s, c, acct := signedStore(t)
	pair, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RevokeToken(pair.AccessToken); err != nil || !ok {
		t.Fatalf("AC7: revoke by the signed access token: %v %v", ok, err)
	}
	view, calls := counted(s)
	if _, _, _, err := view.AuthenticateKind(pair.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("AC7: a revoked grant's token: %v", err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC7: refusing a revoked token made %d backend calls", n)
	}
	if _, err := s.Refresh(pair.RefreshToken); err == nil {
		t.Error("AC7: a revoked grant's refresh token was redeemed")
	}

	cred, err := s.IssueApprovedDevice(acct, "worker", "nuc", 24*time.Hour, c.t, c.t)
	if err != nil {
		t.Fatal(err)
	}
	device, _, g, err := s.ExchangeDevice(cred)
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err := s.IssueLeaseTokenUntil(device, "claude", "sto_1", 1, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeGrant(g.ID); err != nil {
		t.Fatal(err)
	}
	calls.Store(0)
	for name, token := range map[string]string{"device": device, "lease": lease} {
		if _, _, _, err := view.AuthenticateKind(token); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC7: the revoked device grant's %s token: %v", name, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC7: refusing revoked tokens made %d backend calls", n)
	}
	if _, _, _, err := s.ExchangeDevice(cred); err == nil {
		t.Error("AC7: a revoked device credential was exchanged")
	}
	if !s.tokens.Deny.Has(g.ID) || !s.tokens.Deny.Has(pair.Grant.ID) {
		t.Fatal("AC7: the revoked grants are not on the deny list")
	}
	c.t = c.t.Add(hubtoken.TTL + time.Second)
	if s.tokens.Deny.Len() != 0 {
		t.Errorf("AC7: %d deny entries ten minutes after the revocation, want 0", s.tokens.Deny.Len())
	}
	// Reconcile reads them back from the store only within TTL.
	if err := s.ReconcileDenied(); err != nil || s.tokens.Deny.Len() != 0 {
		t.Errorf("AC7: reconcile past TTL: %d entries, %v", s.tokens.Deny.Len(), err)
	}
}

// AC7: across two apps on one database, a grant revoked at one is refused
// at the other once the revocation is pushed into its deny list, with no
// lookup on the request.
func TestSignedTokensAC7DenyListAcrossApps(t *testing.T) {
	u := pgtest.Schema(t)
	ctx := context.Background()
	open := func() *Store {
		s, err := OpenPostgres(ctx, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		s.SetDefault("press")
		return s
	}
	a, b := open(), open()
	sg := newSigner(t, "k1")
	a.UseTokens(tokensOf(sg, sg.Public(), nil))
	b.UseTokens(tokensOf(sg, sg.Public(), nil))
	acct := AccountKey("fixture", "sub-bob")
	if ok, err := a.BindOwner(acct, "bob"); err != nil || !ok {
		t.Fatal(err)
	}
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.WatchRevocations(wctx, t.Logf) }()
	t.Cleanup(func() { cancel(); <-done })

	pair, err := a.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if p, _, _, err := b.AuthenticateKind(pair.AccessToken); err != nil || p != "bob" {
		t.Fatalf("AC7: app B refused app A's token before the revocation: %v", err)
	}
	time.Sleep(500 * time.Millisecond) // B's listener is up
	if err := a.RevokeGrant(pair.Grant.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !b.tokens.Deny.Has(pair.Grant.ID) {
		if time.Now().After(deadline) {
			t.Fatal("AC7: the revocation was not pushed into app B's deny list within 5s")
		}
		time.Sleep(20 * time.Millisecond)
	}
	view, calls := counted(b)
	if _, _, _, err := view.AuthenticateKind(pair.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC7: app B accepted a token revoked at app A: %v", err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC7: app B made %d backend calls refusing it", n)
	}
	if _, err := b.Refresh(pair.RefreshToken); err == nil {
		t.Error("AC7: app B redeemed the revoked grant's refresh token")
	}
	// A third app started after the revocation reconciles it at start.
	c := open()
	c.UseTokens(tokensOf(sg, sg.Public(), nil))
	if err := c.ReconcileDenied(); err != nil || !c.tokens.Deny.Has(pair.Grant.ID) {
		t.Errorf("AC7: an app starting after the revocation does not deny it: %v", err)
	}
}

// AC9: an opaque access token is looked up and counted while the
// opaque-token setting is on; off or past its date it is refused naming
// satelle update.
func TestSignedTokensAC9OpaqueSetting(t *testing.T) {
	s, c, acct := signedStore(t)
	cfg := s.tokens
	s.UseTokens(nil) // the previous release issued opaque tokens
	opaque, err := s.IssueToken(acct, KindPerson, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if hubtoken.Looks(opaque) {
		t.Fatal("not an opaque token")
	}
	var counter atomic.Int64
	cfg.Opaque = func() { counter.Add(1) }
	cfg.OpaqueUntil = c.t.Add(24 * time.Hour)
	s.UseTokens(cfg)
	if p, kind, _, err := s.AuthenticateKind(opaque); err != nil || p != "bob" || kind != KindPerson {
		t.Fatalf("AC9: an opaque token while the setting is on: %q %v", p, err)
	}
	if counter.Load() != 1 {
		t.Errorf("AC9: opaque tokens counted %d, want 1", counter.Load())
	}
	for name, until := range map[string]time.Time{"off": {}, "past its date": c.t.Add(-time.Second)} {
		cfg.OpaqueUntil = until
		_, _, _, err := s.AuthenticateKind(opaque)
		if !errors.Is(err, ErrOpaqueRetired) || !errors.Is(err, hub.ErrUnauthenticated) || !strings.Contains(err.Error(), "satelle update") {
			t.Errorf("AC9: an opaque token with the setting %s: %v", name, err)
		}
		if _, err := s.AuthenticateGrant(opaque); !errors.Is(err, ErrOpaqueRetired) {
			t.Errorf("AC9: AuthenticateGrant with the setting %s: %v", name, err)
		}
	}
	if counter.Load() != 1 {
		t.Errorf("AC9: refused opaque tokens were counted: %d", counter.Load())
	}
}

// AC10: a hub token file is exchanged for a signed token of kind
// token-file, accepted with no lookup and naming no host.
func TestSignedTokensAC10TokenFileExchange(t *testing.T) {
	s, _, _ := signedStore(t)
	token, _, err := s.ExchangeTokenFile("bob")
	if err != nil {
		t.Fatal(err)
	}
	cl := signedClaims(t, token, hubtoken.Audience("press"), hubtoken.KindTokenFile)
	if cl.Subject != "bob" || cl.Factory != "press" {
		t.Errorf("AC10: claims %+v", cl)
	}
	view, calls := counted(s)
	if p, kind, _, err := view.AuthenticateKind(token); err != nil || p != "bob" || kind != hubtoken.KindTokenFile {
		t.Errorf("AC10: %q %q %v", p, kind, err)
	}
	if p, _, _, o, err := view.AuthenticateOrigin(token); err != nil || p != "bob" || o.Known {
		t.Errorf("AC10: origin of a token-file token: %+v %v, want none known", o, err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("AC10: %d backend calls", n)
	}
	if _, _, _, err := s.For("mill").AuthenticateKind(token); err == nil {
		t.Error("AC10: a token-file token was accepted on another factory")
	}
}
