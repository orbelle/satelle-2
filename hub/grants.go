package hub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Hub administration of sign-in grants and the caller's identity (SPEC
// 17.3, story 02): GET /v1/whoami, GET /v1/grants and DELETE
// /v1/grants/ID. The hub decides roles from the ledger; the grant store
// (satelle-server's) only knows which grants exist.

// KindLease is the grant kind of a lease credential (story 06); KindPerson
// and KindDevice are in credentials.go.
const KindLease = "lease"

const KindMCP = "mcp"

// GrantInfo is one sign-in grant as hub grants ls shows it.
type GrantInfo struct {
	ID        string    `json:"id"`
	Principal string    `json:"principal"`
	Kind      string    `json:"kind"`
	Host      string    `json:"host,omitempty"`
	Created   time.Time `json:"created"`
	LastUsed  time.Time `json:"last_used"`

	ClientID   string   `json:"client_id,omitempty"`
	ClientName string   `json:"client_name,omitempty"`
	Factories  []string `json:"factories,omitempty"`
	Scope      string   `json:"scope,omitempty"`
}

// Grants is the sign-in grant store behind /v1/grants (satelle-server). A hub
// without one (satelle hub serve with token files) answers 404 there.
type Grants interface {
	ListGrants() ([]GrantInfo, error)
	// RevokeGrant revokes a grant at once; ErrNoGrant when unknown.
	RevokeGrant(id string) error
	ReleaseGrant(id string) ([]string, error)
}

// ErrNoGrant is a grant id the store does not hold (404).
var ErrNoGrant = errors.New("no such grant")

// ErrGrantsForbidden answers an agent principal or a lease credential at
// /v1/grants (403): grants are administered by persons only.
var ErrGrantsForbidden = errors.New("grants are administered by persons only, not an agent or lease credential")

// Identity is GET /v1/whoami's answer: the principal the bearer acts as,
// its kind on the ledger (person or agent), its roles, and the kind of
// credential presented (person, device or lease; token-file for a hub
// token file; unknown when the authenticator reports no kind).
type Identity struct {
	Principal  string   `json:"principal"`
	Kind       string   `json:"kind"`
	Roles      []string `json:"roles"`
	Credential string   `json:"credential"`
}

func identity(s *factory.State, actor, credential string) *Identity {
	p := s.Authority[actor]
	kind := "agent"
	if p.Person {
		kind = "person"
	}
	roles := slices.Clone(p.Roles)
	slices.Sort(roles)
	if roles == nil {
		roles = []string{}
	}
	if credential == "" {
		credential = "unknown"
	}
	return &Identity{Principal: actor, Kind: kind, Roles: roles, Credential: credential}
}

// serveGrants answers /v1/grants for actor (already authenticated and on
// the ledger) presenting a credential of kind credential, as authentication
// reported it. Only a person's sign-in, device or token file may administer
// grants: a lease or an unknown kind is refused (fail closed). It reports the status and message for respond, filling rep.
func (h Server) serveGrants(r *http.Request, s *factory.State, actor, credential string, rep *Reply) (int, string) {
	if h.Grants == nil {
		return 404, "this hub has no sign-in grants"
	}
	if !s.Authority[actor].Person || !slices.Contains([]string{KindPerson, KindDevice, CredentialTokenFile}, credential) {
		return 403, ErrGrantsForbidden.Error()
	}
	owner := kernel.Require(s.Authority, actor, "owner") == nil
	all, err := h.Grants.ListGrants()
	if err != nil {
		return 503, "cannot read grants"
	}
	if r.URL.Path == "/v1/grants" {
		if r.Method != "GET" {
			return 405, "method not allowed"
		}
		rep.Grants = []GrantInfo{}
		for _, g := range all {
			if owner || g.Principal == actor {
				rep.Grants = append(rep.Grants, g)
			}
		}
		return 200, ""
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/grants/")
	if r.Method != "DELETE" {
		return 405, "method not allowed"
	}
	i := slices.IndexFunc(all, func(g GrantInfo) bool { return g.ID == id })
	if i < 0 {
		return 404, ErrNoGrant.Error()
	}
	if !owner && all[i].Principal != actor {
		return 403, "only a person with role owner may revoke another person's grant"
	}
	g := all[i]
	if all[i].Kind == KindMCP && all[i].Principal != actor {
		g.Factories, err = h.Grants.ReleaseGrant(id)
	} else {
		g.Factories, err = nil, h.Grants.RevokeGrant(id)
	}
	if errors.Is(err, ErrNoGrant) {
		return 404, ErrNoGrant.Error()
	} else if err != nil {
		return 503, "cannot revoke the grant"
	}
	rep.Grants = []GrantInfo{g}
	return 200, ""
}

// Whoami asks the hub which principal this client's bearer acts as.
func (c *Client) Whoami(ctx context.Context) (Identity, error) {
	rep, err := c.call(ctx, "GET", "/v1/whoami", nil, nil)
	if err != nil {
		return Identity{}, err
	}
	if rep.Identity == nil {
		return Identity{}, errors.New("the hub does not answer whoami")
	}
	return *rep.Identity, nil
}

// ListGrants lists the sign-in grants this client's principal may see:
// every grant of the factory for an owner, else its own.
func (c *Client) ListGrants(ctx context.Context) ([]GrantInfo, error) {
	rep, err := c.call(ctx, "GET", "/v1/grants", nil, nil)
	return rep.Grants, err
}

// RevokeGrant revokes grant id and returns it.
func (c *Client) RevokeGrant(ctx context.Context, id string) (GrantInfo, error) {
	rep, err := c.call(ctx, "DELETE", "/v1/grants/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return GrantInfo{}, err
	}
	if len(rep.Grants) != 1 {
		return GrantInfo{}, errors.New("the hub did not confirm the revocation")
	}
	return rep.Grants[0], nil
}
