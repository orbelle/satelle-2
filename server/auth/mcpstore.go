package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

type MCPClient struct {
	ID           string    `json:"client_id"`
	Name         string    `json:"client_name,omitempty"`
	RedirectURIs []string  `json:"redirect_uris"`
	GrantTypes   []string  `json:"grant_types"`
	Source       string    `json:"source,omitempty"`
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"last_used"`
}

type RevokedGrant struct {
	ID         string    `json:"id"`
	Account    string    `json:"account"`
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name,omitempty"`
	Factories  []string  `json:"factories"`
	Scope      string    `json:"scope"`
	Created    time.Time `json:"created"`
	Revoked    time.Time `json:"revoked"`
}

const (
	ClientPrefix = "sdmc_"
	ClientIdle   = 30 * 24 * time.Hour
	MaxClients   = 1000
)

var (
	ErrUnknownClient = errors.New("unknown or lapsed client_id")
	ErrClientCap     = errors.New("too many registered clients")
	ErrNoFactory     = errors.New("an MCP grant names at least one factory")
)

func clientKey(id string) string { return digest("client\x00" + id) }

func (s *Store) RegisterClient(c MCPClient) (MCPClient, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return MCPClient{}, err
	}
	now := s.now().UTC()
	c.ID, c.Created, c.LastUsed = ClientPrefix+hex.EncodeToString(b[:]), now, now
	ok, err := s.b.registerClient(c, MaxClients, now.Add(-ClientIdle))
	if err != nil {
		return MCPClient{}, err
	}
	if !ok {
		return MCPClient{}, ErrClientCap
	}
	return c, nil
}

func (s *Store) Client(id string) (MCPClient, error) {
	if !strings.HasPrefix(id, ClientPrefix) || len(id) != len(ClientPrefix)+32 {
		return MCPClient{}, ErrUnknownClient
	}
	c, ok, err := s.b.client(id)
	if err != nil {
		return MCPClient{}, err
	}
	if !ok || !s.now().Before(c.LastUsed.Add(ClientIdle)) {
		return MCPClient{}, ErrUnknownClient
	}
	return c, nil
}

func (s *Store) TouchClient(id string) error { return s.b.touchClient(id, s.now().UTC()) }

func (s *Store) IssueMCPGrant(account, clientID, clientName string, factories []string, scope string) (TokenPair, error) {
	if len(factories) == 0 {
		return TokenPair{}, ErrNoFactory
	}
	if bound, err := s.BindingsOf(account); err != nil {
		return TokenPair{}, err
	} else if len(bound) == 0 {
		return TokenPair{}, hub.ErrNotMember
	}
	g, err := s.newGrant(account, KindMCP, "", "", 0)
	if err != nil {
		return TokenPair{}, err
	}
	g.ClientID, g.ClientName, g.Factories, g.Scope = clientID, clientName, slices.Clone(factories), scope
	pair, err := s.issuePair(g)
	if err != nil {
		return TokenPair{}, err
	}
	return pair, s.b.putSignIn(g)
}

// MCPAccess is the grant and account of a live MCP access token. The grant
// names the factories it reaches; in each it acts as the principal the
// account is bound to in that factory, and nowhere by a principal's name.
func (s *Store) MCPAccess(bearer string) (GrantRecord, string, error) {
	if hubtoken.Looks(bearer) {
		// A signed MCP token is verified in memory; the grant's factories
		// and scope are its claims.
		if s.tokens == nil || s.tokens.Verifier == nil {
			return GrantRecord{}, "", hub.ErrUnauthenticated
		}
		c, err := s.tokens.Verifier.VerifyAt(bearer, hubtoken.AudienceMCP, s.now())
		if err != nil || c.Kind != KindMCP || !validKey(c.Subject) {
			return GrantRecord{}, "", hub.ErrUnauthenticated
		}
		// The grant is read once per token, not per request: a revoked
		// grant is refused at once by the deny list (Verify), and a narrowed
		// one is read again (RemoveFactory forgets it).
		g, err := s.tokens.mcpGrant(c, s.readGrant)
		if err != nil || g.Kind != KindMCP || g.Account != c.Subject {
			return GrantRecord{}, "", hub.ErrUnauthenticated
		}
		return g, c.Subject, nil
	}
	if err := s.opaque(); err != nil {
		return GrantRecord{}, "", err
	}
	t, err := s.grant(bucketTokens, AccessPrefix, bearer)
	if err != nil || t.Kind != KindMCP {
		return GrantRecord{}, "", hub.ErrUnauthenticated
	}
	if err := s.at(t.Factory).live(t); err != nil {
		return GrantRecord{}, "", err
	}
	g, err := s.readGrant(t.GrantID)
	if err != nil {
		return GrantRecord{}, "", hub.ErrUnauthenticated
	}
	return g, t.Account, nil
}

func (s *Store) revoke(id string) (bool, error) {
	g, ok, err := s.b.signIn(id)
	if err != nil {
		return false, err
	}
	if ok && g.Kind == KindMCP {
		if err := s.b.putRevoked(RevokedGrant{ID: g.ID, Account: g.Account, ClientID: g.ClientID, ClientName: g.ClientName,
			Factories: g.Factories, Scope: g.Scope, Created: g.Created, Revoked: s.now().UTC()}); err != nil {
			return false, err
		}
	}
	revoked, err := s.b.revokeSignIn(id)
	if err != nil {
		return revoked, err
	}
	// Its signed tokens live up to hubtoken.TTL: deny the grant in memory
	// here and in every app, at once (sto_3491dfaf AC7).
	if ok || revoked {
		if err := s.deny(id, s.now().UTC()); err != nil {
			return revoked, err
		}
	}
	return revoked, nil
}

func (s *Store) RevokedGrants() ([]RevokedGrant, error) {
	all, err := s.b.revokedGrants()
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Revoked.Equal(all[j].Revoked) {
			return all[i].Revoked.Before(all[j].Revoked)
		}
		return all[i].ID < all[j].ID
	})
	return all, nil
}

func (s *Store) RemoveFactory(id, factory string) ([]string, error) {
	g, err := s.readGrant(id)
	if errors.Is(err, ErrUnknownGrant) {
		return nil, hub.ErrNoGrant
	}
	if err != nil {
		return nil, err
	}
	left := slices.DeleteFunc(slices.Clone(g.Factories), func(f string) bool { return f == factory })
	if g.Kind != KindMCP || len(left) == 0 {
		return nil, s.RevokeGrant(id)
	}
	g.Factories = left
	if err := s.b.putSignIn(g); err != nil {
		return nil, err
	}
	s.tokens.forgetMCP(id) // its tokens reach less from their next request
	return left, nil
}

type FactoryGrants struct {
	Store   *Store
	Factory func() (string, error)
}

func (f FactoryGrants) ListGrants() ([]hub.GrantInfo, error) {
	slug, err := f.Factory()
	if err != nil {
		return nil, err
	}
	all, err := f.Store.ListGrants()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(g hub.GrantInfo) bool {
		return g.Kind == KindMCP && (slug == "" || !slices.Contains(g.Factories, slug))
	}), nil
}

// RevokeGrant revokes a grant this factory lists; any other is unknown here.
func (f FactoryGrants) RevokeGrant(id string) error {
	all, err := f.ListGrants()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(g hub.GrantInfo) bool { return g.ID == id }) {
		return hub.ErrNoGrant
	}
	return f.Store.RevokeGrant(id)
}

func (f FactoryGrants) ReleaseGrant(id string) ([]string, error) {
	slug, err := f.Factory()
	if err != nil {
		return nil, err
	}
	return f.Store.RemoveFactory(id, slug)
}

var _ hub.Grants = FactoryGrants{}

var ErrGrantEnded = errors.New("the MCP grant was revoked, no longer reaches the factory or scope satelle.write, or its account is no longer bound to the principal")

// MCPLive checks that MCP grant grantID still reaches factory (a slug) with
// scope satelle.write; the place the grant acts in checks the account's
// binding there (mcp.Place.Bound).
func (s *Store) MCPLive(grantID, factory string) error {
	g, err := s.readGrant(grantID)
	if errors.Is(err, ErrUnknownGrant) {
		return ErrGrantEnded
	}
	if err != nil {
		return err
	}
	if g.Kind != KindMCP || !g.Expires.IsZero() && !s.now().Before(g.Expires) ||
		!slices.Contains(g.Factories, factory) || !slices.Contains(strings.Fields(g.Scope), ScopeWrite) {
		return ErrGrantEnded
	}
	return nil
}

// BoundLive is ErrGrantEnded unless account is still bound to principal in
// this view's factory.
func (s *Store) BoundLive(account, principal string) error {
	bound, ok, err := s.Binding(account)
	if err != nil {
		return fmt.Errorf("read the account's binding: %w", err)
	}
	if !ok || bound.Principal != principal {
		return ErrGrantEnded
	}
	return nil
}
