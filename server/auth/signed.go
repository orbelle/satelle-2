package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// Tokens is a server's signed-token configuration, shared by every view of
// its Store (sto_3491dfaf): the signer (web's private key; nil verifies
// only), the verifier of the configured public keys, the in-memory deny
// list of revoked grants, and until when an opaque access token of the
// previous release is still accepted on a hub request.
type Tokens struct {
	Signer   *hubtoken.Signer
	Verifier *hubtoken.Verifier
	Deny     *hubtoken.DenyList
	// OpaqueUntil is the opaque-token setting: an opaque access token is
	// accepted on a hub request, by lookup, until then; zero has no
	// cut-off, as before signed tokens.
	OpaqueUntil time.Time
	// Opaque counts an opaque token accepted (a metric); nil counts nothing.
	Opaque func()

	mcpMu sync.Mutex
	mcp   map[string]mcpEntry // MCP token id -> its grant, read once
}

// ErrOpaqueRetired refuses an opaque access token once the opaque-token
// setting is off or past its date.
var ErrOpaqueRetired = fmt.Errorf("%w: this hub accepts only signed tokens; run satelle update, then satelle login again", hub.ErrUnauthenticated)

// UseTokens gives the store (and every view made from it after) its
// signed-token configuration. A store with none issues and accepts opaque
// tokens only, as before.
func (s *Store) UseTokens(t *Tokens) { s.tokens = t }

// TokenConfig is the store's signed-token configuration, nil for none.
func (s *Store) TokenConfig() *Tokens { return s.tokens }

// signs reports whether access tokens are signed; an error when the store
// verifies signed tokens but holds no key to sign them.
func (s *Store) signs() (bool, error) {
	switch {
	case !s.signed():
		return false, nil // no keys: opaque tokens, as before signed tokens
	case s.tokens.Signer == nil:
		return false, hubtoken.ErrNoSigner
	}
	return true, nil
}

// signed reports whether the store works with signed tokens: it holds
// public keys to verify them (and maybe a key to sign them). Without, it
// issues and accepts opaque tokens only, as before sto_3491dfaf.
func (s *Store) signed() bool { return s.tokens != nil && s.tokens.Verifier != nil }

// SignsTokens reports whether the store works with signed tokens (keys are
// configured); false, the server serves as the release before them.
func (s *Store) SignsTokens() bool { return s.signed() }

// factoryID is the hub ID of the factory a record names ("" the legacy
// factory's, pinned at adoption; "" still while none is).
// A store whose default factory was unnamed at start signs its tokens for
// the unnamed default, which its default factory accepts whatever init or
// a replace-blank seed names it since.
func (s *Store) factoryID(f string) string { return s.legacyOr(f) }

// signGrant mints a signed access token of grant g: its principal, factory,
// kind, grant id and host, and for a device grant its approver. It lives
// hubtoken.TTL, or less when the grant ends sooner.
func (s *Store) signGrant(g GrantRecord) (string, time.Time, error) {
	c := hubtoken.Claims{Kind: g.Kind, Grant: g.ID, Host: g.Host, Account: g.Account}
	c.Subject = g.Principal
	audience := hubtoken.Audience(s.factoryID(g.Factory))
	switch g.Kind {
	case KindMCP:
		// An MCP grant reaches the factories it names, as the account's
		// binding in each: its subject is the account.
		c.Subject, c.Factories, c.Scope, audience = g.Account, g.Factories, g.Scope, hubtoken.AudienceMCP
	case KindDevice:
		c.Factory = s.factoryID(g.Factory)
		if b, ok, err := s.at(g.Factory).Binding(g.Account); err != nil {
			return "", time.Time{}, fmt.Errorf("read binding: %w", err)
		} else if ok {
			c.Approver = b.Principal
		}
		if !g.SignedIn.IsZero() {
			c.SignedIn = g.SignedIn.Unix()
		}
		if !g.Approved.IsZero() {
			c.Approved = g.Approved.Unix()
		}
	default:
		c.Factory = s.factoryID(g.Factory)
	}
	if !g.Expires.IsZero() {
		c.ExpiresAt = jwt.NewNumericDate(g.Expires)
	}
	return s.tokens.Signer.SignAt(c, audience, s.now())
}

// verify verifies a signed token for this view's factory: signature,
// issuer, audience, expiry and the deny list, all in memory.
func (s *Store) verify(bearer string) (hubtoken.Claims, error) {
	if s.tokens == nil || s.tokens.Verifier == nil {
		return hubtoken.Claims{}, hub.ErrUnauthenticated
	}
	factory := s.factory
	if factory == "" && !s.other {
		factory = s.defaultID() // named by init since this process started
	}
	c, err := s.tokens.Verifier.VerifyAt(bearer, hubtoken.Audience(factory), s.now())
	// A token naming no factory was issued before any was named: it is the
	// legacy factory's (pinned at adoption), as the records of that time
	// are, and no other factory's.
	unnamed := s.owns("")
	if errors.Is(err, hubtoken.ErrAudience) && factory != "" && unnamed {
		c, err = s.tokens.Verifier.VerifyAt(bearer, hubtoken.Audience(""), s.now())
	}
	if err == nil && c.Factory != factory && !(c.Factory == "" && unnamed) {
		err = hubtoken.ErrAudience
	}
	if err != nil {
		return hubtoken.Claims{}, fmt.Errorf("%w: %v", hub.ErrUnauthenticated, err)
	}
	return c, nil
}

// verifyIssued verifies a signed token of any factory this server issued
// (web's own pages, which serve every factory): its audience is the
// factory it names.
func (s *Store) verifyIssued(bearer string) (hubtoken.Claims, error) {
	if s.tokens == nil || s.tokens.Verifier == nil {
		return hubtoken.Claims{}, hub.ErrUnauthenticated
	}
	u, err := hubtoken.Unverified(bearer)
	if err != nil {
		return hubtoken.Claims{}, hub.ErrUnauthenticated
	}
	return s.tokens.Verifier.VerifyAt(bearer, hubtoken.Audience(u.Factory), s.now())
}

// Reissue signs a fresh access token of the grant behind a signed person
// token, naming the principal its account is bound to now: after an
// invitation is redeemed, the token the client signed in with names no
// principal. It returns "" for an opaque token, whose binding is read at
// each use.
func (s *Store) Reissue(bearer string) (string, int64, error) {
	if !hubtoken.Looks(bearer) {
		return "", 0, nil
	}
	c, err := s.verifyIssued(bearer)
	if err != nil {
		return "", 0, err
	}
	g, err := s.readGrant(c.Grant)
	if err != nil {
		return "", 0, err
	}
	view := s.at(g.Factory)
	if b, ok, err := view.Binding(g.Account); err != nil {
		return "", 0, err
	} else if ok && g.actsAsBinding() {
		g.Principal = b.Principal
	}
	token, exp, err := view.signGrant(g)
	return token, max(0, int64(exp.Sub(s.now())/time.Second)), err
}

// verifyMCP verifies a signed MCP token.
func (s *Store) verifyMCP(bearer string) (hubtoken.Claims, error) {
	if s.tokens == nil || s.tokens.Verifier == nil {
		return hubtoken.Claims{}, hub.ErrUnauthenticated
	}
	return s.tokens.Verifier.VerifyAt(bearer, hubtoken.AudienceMCP, s.now())
}

// fromClaims is the principal, credential kind and lease scope of verified
// claims, decided with no lookup.
func fromClaims(c hubtoken.Claims) (string, string, *hub.Scope, error) {
	switch c.Kind {
	case KindLease:
		return c.Subject, KindLease, &hub.Scope{Item: c.Item, Epoch: c.Epoch}, nil
	case KindPerson:
		if c.Subject == "" {
			return "", "", nil, hub.ErrNotMember
		}
		return c.Subject, KindPerson, nil, nil
	case KindDevice, hubtoken.KindTokenFile:
		return c.Subject, c.Kind, nil, nil
	}
	return "", "", nil, hub.ErrUnauthenticated
}

// opaque decides whether an opaque access token may be looked up on a hub
// request (counted): always, unless the opaque-token setting names a date
// that has passed. Unset, there is no cut-off, as before signed tokens.
func (s *Store) opaque() error {
	t := s.tokens
	if t == nil {
		return nil
	}
	if !t.OpaqueUntil.IsZero() && !s.now().Before(t.OpaqueUntil) {
		return ErrOpaqueRetired
	}
	if t.Opaque != nil {
		t.Opaque()
	}
	return nil
}

// mcpGrant is the grant behind verified MCP token c, read once per token
// (by its id) and kept until the token expires.
func (t *Tokens) mcpGrant(c hubtoken.Claims, read func(string) (GrantRecord, error)) (GrantRecord, error) {
	t.mcpMu.Lock()
	defer t.mcpMu.Unlock()
	now := time.Now()
	if e, ok := t.mcp[c.ID]; ok && c.ID != "" {
		return e.g, nil
	}
	g, err := read(c.Grant)
	if err != nil {
		return g, err
	}
	if t.mcp == nil {
		t.mcp = map[string]mcpEntry{}
	}
	for id, e := range t.mcp {
		if now.After(e.exp) {
			delete(t.mcp, id)
		}
	}
	exp := now.Add(hubtoken.TTL)
	if c.ExpiresAt != nil {
		exp = c.ExpiresAt.Time
	}
	if c.ID != "" {
		t.mcp[c.ID] = mcpEntry{g: g, exp: exp}
	}
	return g, nil
}

// forgetMCP drops the grants read for grant id's MCP tokens, so a narrowed
// grant is read again at their next request.
func (t *Tokens) forgetMCP(id string) {
	if t == nil {
		return
	}
	t.mcpMu.Lock()
	defer t.mcpMu.Unlock()
	for k, e := range t.mcp {
		if e.g.ID == id {
			delete(t.mcp, k)
		}
	}
}

type mcpEntry struct {
	g   GrantRecord
	exp time.Time
}

// opaqueHolds reports whether opaque tokens are still accepted: no
// opaque-token date, or one not yet passed.
func (s *Store) opaqueHolds() bool {
	t := s.tokens
	return t == nil || t.OpaqueUntil.IsZero() || s.now().Before(t.OpaqueUntil)
}

// signedGrant is the seed grant of verified claims, judged at now.
func (s *Store) signedGrant(c hubtoken.Claims) (hub.SeedGrant, error) {
	principal, kind, scope, err := fromClaims(c)
	if err != nil {
		return hub.SeedGrant{}, err
	}
	out := hub.SeedGrant{Kind: kind, Principal: principal}
	if scope != nil {
		return out, nil
	}
	out.ID, out.Host, out.Approver = c.Grant, c.Host, c.Approver
	if c.SignedIn != 0 {
		out.SignedIn = time.Unix(c.SignedIn, 0).UTC()
	}
	if c.Approved != 0 {
		out.Approved = time.Unix(c.Approved, 0).UTC()
	}
	if kind == KindPerson {
		// A person's own sign-in: the approver is the principal itself.
		out.Approver = principal
	}
	return out.Judged(s.now()), nil
}

// ExchangeDevice is the token endpoint's exchange of a device credential
// (the 30-day opaque secret a host keeps, presented only here) for a signed
// device token. It refuses a credential that is unknown, expired, revoked,
// another factory's or not a device grant's.
func (s *Store) ExchangeDevice(credential string) (string, time.Time, GrantRecord, error) {
	t, err := s.AccessGrant(credential)
	if err != nil {
		return "", time.Time{}, GrantRecord{}, err
	}
	if t.Kind != KindDevice || t.Principal == "" || t.GrantID == "" {
		return "", time.Time{}, GrantRecord{}, hub.ErrUnauthenticated
	}
	if err := s.live(t); err != nil {
		return "", time.Time{}, GrantRecord{}, err
	}
	g, err := s.readGrant(t.GrantID)
	if err != nil {
		return "", time.Time{}, GrantRecord{}, hub.ErrUnauthenticated
	}
	if ok, err := s.signs(); err != nil || !ok {
		return "", time.Time{}, g, cmp.Or(err, hubtoken.ErrNoSigner)
	}
	if g.Expires.IsZero() || t.Expires.Before(g.Expires) {
		g.Expires = t.Expires
	}
	token, exp, err := s.signGrant(g)
	if err == nil {
		_ = s.b.touchSignIn(g.ID, s.now().UTC())
	}
	return token, exp, g, err
}

// ExchangeTokenFile is the token endpoint's exchange of a hub token file's
// secret, already resolved to principal by the factory's token files, for a
// signed token of kind token-file. A token file is never accepted on a hub
// request (sto_3491dfaf AC10).
func (s *Store) ExchangeTokenFile(principal string) (string, time.Time, error) {
	if ok, err := s.signs(); err != nil || !ok {
		return "", time.Time{}, cmp.Or(err, hubtoken.ErrNoSigner)
	}
	c := hubtoken.Claims{Factory: s.factoryID(s.factory), Kind: hubtoken.KindTokenFile}
	c.Subject = principal
	return s.tokens.Signer.SignAt(c, hubtoken.Audience(s.factoryID(s.factory)), s.now())
}

// DeviceSubject is the driver principal, host label and grant id of a
// device grant's token presented for a lease exchange: a signed device
// token of this factory, or the opaque device credential.
func (s *Store) DeviceSubject(token string) (principal, host, grant string, err error) {
	if hubtoken.Looks(token) {
		c, err := s.verify(token)
		if err != nil {
			return "", "", "", err
		}
		if c.Kind != KindDevice || c.Subject == "" {
			return "", "", "", errNotDevice
		}
		return c.Subject, c.Host, c.Grant, nil
	}
	d, err := s.AccessGrant(token)
	if err != nil {
		return "", "", "", err
	}
	if d.Kind != KindDevice || d.Principal == "" {
		return "", "", "", errNotDevice
	}
	return d.Principal, d.Host, d.GrantID, nil
}

// accessSeconds is the life of an access token the store issues, as an
// OAuth expires_in.
func (s *Store) accessSeconds() int64 {
	if signed, _ := s.signs(); signed {
		return int64(hubtoken.TTL / time.Second)
	}
	return int64(AccessTTL / time.Second)
}

// deviceRefresh answers the refresh_token grant presented with a device
// credential: a signed device token for the factory the credential is
// for, and no new refresh token (the credential is kept).
func (s *SignIn) deviceRefresh(w http.ResponseWriter, at *Served, credential string) {
	view := s.Store
	if at != nil {
		view = s.Store.at(at.Factory)
	}
	refused := func(err error) {
		s.logf("device credential refused: %v", err)
		tokenError(w, http.StatusBadRequest, "invalid_grant", "device credential invalid, expired or revoked; run satelle login --device again")
	}
	if signed, err := view.signs(); err == nil && !signed {
		// No keys: the credential is the access token, as before signed
		// tokens; answered so, a client of this release stops exchanging it.
		d, err := view.AccessGrant(credential)
		if err == nil && (d.Kind != KindDevice || d.Principal == "") {
			err = errNotDevice
		}
		if err != nil {
			refused(err)
			return
		}
		writeJSON(w, http.StatusOK, TokenResponse{
			AccessToken: credential, TokenType: "Bearer", ExpiresIn: max(0, int64(d.Expires.Sub(view.now())/time.Second)),
			RefreshToken: credential, Principal: d.Principal, Kind: KindDevice, Host: d.Host,
		})
		return
	}
	access, exp, g, err := view.ExchangeDevice(credential)
	switch {
	case errors.Is(err, hubtoken.ErrNoSigner):
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", err.Error())
		return
	case err != nil:
		refused(err)
		return
	}
	// The credential goes back as the refresh token: a client of the
	// release before treats a refresh reply without one as a failure.
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: access, TokenType: "Bearer", ExpiresIn: max(0, int64(exp.Sub(s.now())/time.Second)),
		RefreshToken: credential, Principal: g.Principal, Kind: KindDevice, Host: g.Host,
	})
}

// tokenFileExchange is the token exchange of a hub token file (subject
// token type hub.TokenFileType) for a signed token of kind token-file: a
// token file is accepted at this endpoint only, never on a hub request.
func (s *SignIn) tokenFileExchange(w http.ResponseWriter, at Served, secret string) {
	if at.TokenFiles == nil {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "this factory accepts no hub token files")
		return
	}
	principal, err := at.TokenFiles.Authenticate(secret)
	if err != nil || principal == "" {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "the token file is unknown")
		return
	}
	access, exp, err := s.Store.at(at.Factory).ExchangeTokenFile(principal)
	if err != nil {
		s.logf("token file exchange failed: %v", err)
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", err.Error())
		return
	}
	s.logf("token file of principal %q exchanged for a signed token", principal)
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: access, IssuedTokenType: AccessTokenType, TokenType: "Bearer",
		ExpiresIn: max(0, int64(exp.Sub(s.now())/time.Second)), Principal: principal, Kind: hubtoken.KindTokenFile,
	})
}

var errNotDevice = errors.New("only the driver's device grant is exchanged for a lease credential")

// Denied is a revoked grant as the deny list's record keeps it.
type Denied struct {
	Grant   string    `json:"grant"`
	Revoked time.Time `json:"revoked"`
}

// deny records grant id revoked at at: into this process's deny list at
// once, and into the store, which announces it to every other app (pg
// notify) and keeps it for their reconcile.
func (s *Store) deny(id string, at time.Time) error {
	if !s.signed() || id == "" {
		return nil
	}
	s.tokens.Deny.Add(id, at)
	return s.b.denyGrant(id, at)
}

// ReconcileDenied loads the grants revoked within the last hubtoken.TTL
// into the deny list: at start and every minute in the background, so an
// app that missed a notification still refuses a revoked grant's tokens.
func (s *Store) ReconcileDenied() error {
	if !s.signed() {
		return nil
	}
	// By the wall clock, not s.now: the reconcile runs in the background,
	// beside requests that may read a store clock set for them.
	list, err := s.b.deniedSince(time.Now().Add(-hubtoken.TTL - hubtoken.Leeway))
	if err != nil {
		return err
	}
	for _, d := range list {
		s.tokens.Deny.Add(d.Grant, d.Revoked)
	}
	return nil
}

// WatchRevocations keeps the deny list current until ctx ends: it
// reconciles at once and every minute, and, on a database, adds each
// revocation announced by any app as it is announced.
func (s *Store) WatchRevocations(ctx context.Context, logf func(string, ...any)) {
	if !s.signed() {
		return
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if err := s.ReconcileDenied(); err != nil {
		logf("deny list: reconcile: %v", err)
	}
	if l, ok := s.b.(deniedListener); ok {
		go l.listenDenied(ctx, func(id string, at time.Time) { s.tokens.Deny.Add(id, at) }, logf)
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.ReconcileDenied(); err != nil {
				logf("deny list: reconcile: %v", err)
			}
		}
	}
}

// deniedListener is a backend that announces revocations as they happen.
type deniedListener interface {
	listenDenied(ctx context.Context, add func(id string, at time.Time), logf func(string, ...any))
}
