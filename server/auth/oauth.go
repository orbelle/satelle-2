package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/web"
)

// satelle-server as the CLI's OAuth authorization server (SPEC 17.3): RFC 9728
// protected-resource metadata for the factory's resource, RFC 8414
// authorization-server metadata, /oauth/authorize (which starts the upstream
// sign-in) and /oauth/token. The CLI is the public client satelle-cli,
// using PKCE S256 and a loopback redirect on 127.0.0.1.
const (
	CLIClientID = "satelle-cli"

	ResourcePath          = "/v1"
	ProtectedResourcePath = ProtectedResourceRoot + ResourcePath
	// ProtectedResourceRoot is the well-known path before a resource's
	// path (RFC 9728 section 3.1).
	ProtectedResourceRoot = "/.well-known/oauth-protected-resource"
	ServerMetadataPath    = "/.well-known/oauth-authorization-server"
	AuthorizePath         = "/oauth/authorize"
	TokenPath             = "/oauth/token"
	RevokePath            = "/oauth/revoke"

	// CodeTTL is how long a CLI authorization code may be redeemed.
	CodeTTL = 60 * time.Second
)

// cliRequest is a validated CLI authorization request, carried by the
// upstream flow until the callback issues its code.
type cliRequest struct {
	ClientID, RedirectURI, Resource, State, Challenge string
}

// Resource is the factory's resource: <base>/v1.
func (s *SignIn) Resource() string { return s.Base + ResourcePath }

// Served is a factory the server serves at a resource: the ledger a device
// approval or a lease exchange for that resource checks, and its leases.
type Served struct {
	// Factory is the factory's hub ID: a token issued for this resource is
	// bound to it and authenticates on no other factory.
	Factory string
	Ledger  func() (kernel.Authority, error)
	Lease   LeaseLookup
	// TokenFiles resolves the factory's hub token files, which the token
	// endpoint exchanges for signed tokens (sto_3491dfaf AC10); nil has
	// none.
	TokenFiles hub.Authenticator
}

func (s *SignIn) servesResource(resource string) bool {
	_, ok := s.served(resource)
	return ok
}

// served is the factory at resource: Resource() is the deployment's default
// factory (Ledger and Lease); with Resources set, each other factory the
// server serves at <base>/f/<factory>/v1 (sto_5a4b199a).
func (s *SignIn) served(resource string) (Served, bool) {
	if resource == s.Resource() {
		return Served{Factory: s.Store.Factory(), Ledger: s.Ledger, Lease: s.Lease, TokenFiles: s.TokenFiles}, true
	}
	if s.Resources == nil || !strings.HasPrefix(resource, s.Base+"/") {
		return Served{}, false
	}
	return s.Resources(resource)
}

// servedFactory is the factory of hub ID id as the server serves it.
func (s *SignIn) servedFactory(id string) (Served, bool) {
	if s.Store.Same(id, s.Store.Factory()) {
		return s.served(s.Resource())
	}
	return s.served(s.Base + web.FactoriesPath + "/" + id + ResourcePath)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ProtectedResource serves the RFC 9728 metadata of <base>/v1, at the
// well-known URI formed by inserting the well-known path between the origin
// and the resource's path. satelle_client_id is the CLI's public client.
func (s *SignIn) ProtectedResource(w http.ResponseWriter, r *http.Request) {
	resource := s.Resource()
	if rest, ok := strings.CutPrefix(r.URL.Path, ProtectedResourceRoot); ok && rest != ResourcePath {
		if _, ok := s.served(s.Base + rest); !ok {
			http.NotFound(w, r)
			return
		}
		resource = s.Base + rest
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 resource,
		"authorization_servers":    []string{s.Base},
		"bearer_methods_supported": []string{"header"},
		"satelle_client_id":        CLIClientID,
	})
}

// ServerMetadata serves the RFC 8414 authorization-server metadata.
func (s *SignIn) ServerMetadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                     s.Base,
		"authorization_endpoint":                     s.Base + AuthorizePath,
		"token_endpoint":                             s.Base + TokenPath,
		"revocation_endpoint":                        s.Base + RevokePath,
		"response_types_supported":                   []string{"code"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token", DeviceGrantType, TokenExchangeGrantType},
		"device_authorization_endpoint":              s.Base + DeviceAuthorizationPath,
		"code_challenge_methods_supported":           []string{"S256"},
		"token_endpoint_auth_methods_supported":      []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"},
		"satelle_invitation_endpoint":                s.Base + InviteRedeemPath,
		"registration_endpoint":                      s.Base + RegisterPath,
		"client_id_metadata_document_supported":      true,
		"scopes_supported":                           Scopes,
	})
}

// loopbackRedirect is the only redirect_uri accepted: scheme http, the
// literal IP 127.0.0.1, a numeric port and path exactly /callback, with no
// userinfo, query or fragment.
var loopbackRedirect = regexp.MustCompile(`^http://127\.0\.0\.1:([1-9][0-9]{0,4})/callback$`)

// pkceChallenge is an S256 challenge: base64url of a SHA-256, unpadded.
var pkceChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func validRedirect(raw string) bool {
	m := loopbackRedirect.FindStringSubmatch(raw)
	if m == nil {
		return false
	}
	port, err := strconv.Atoi(m[1])
	if err != nil || port > 65535 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.User == nil && u.Hostname() == "127.0.0.1" &&
		u.Port() == m[1] && u.Path == "/callback" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}

// authorizeRequest validates a CLI authorization request.
func (s *SignIn) authorizeRequest(q url.Values) (*cliRequest, error) {
	for k, v := range q {
		if len(v) != 1 {
			return nil, errors.New("parameter " + k + " repeated")
		}
	}
	switch {
	case q.Get("response_type") != "code":
		return nil, errors.New("response_type must be code")
	case q.Get("client_id") != CLIClientID:
		return nil, errors.New("unknown client_id")
	case q.Get("state") == "":
		return nil, errors.New("missing state")
	case q.Get("code_challenge_method") != "S256" || !pkceChallenge.MatchString(q.Get("code_challenge")):
		return nil, errors.New("a PKCE S256 code_challenge is required")
	case !s.servesResource(q.Get("resource")):
		return nil, errors.New("resource must be " + s.Resource())
	case !validRedirect(q.Get("redirect_uri")):
		return nil, errors.New("redirect_uri must be http://127.0.0.1:PORT/callback")
	}
	return &cliRequest{
		ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), Resource: q.Get("resource"),
		State: q.Get("state"), Challenge: q.Get("code_challenge"),
	}, nil
}

// Authorize is GET /oauth/authorize. An invalid request answers 400 and
// never redirects, to the provider or anywhere else; a valid one starts the
// upstream sign-in, which returns at /auth/callback.
func (s *SignIn) Authorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id := r.URL.Query().Get("client_id"); id != "" && id != CLIClientID {
		s.authorizeMCP(w, r)
		return
	}
	cli, err := s.authorizeRequest(r.URL.Query())
	if err != nil {
		s.logf("authorization request refused: %v", err)
		http.Error(w, "invalid authorization request: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.start(w, r, cli)
}

// finishCLI issues a single-use authorization code (60 seconds, stored as
// its SHA-256) for a CLI flow and returns it, with the request's state
// unchanged, to the loopback redirect.
func (s *SignIn) finishCLI(w http.ResponseWriter, r *http.Request, acct Account, cli *cliRequest) {
	code, err := s.Store.IssueCode(Code{
		Account: acct.Key(), ClientID: cli.ClientID, RedirectURI: cli.RedirectURI,
		Resource: cli.Resource, Challenge: cli.Challenge,
	})
	if err != nil {
		s.logf("sign-in failed: issue code: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	back := url.Values{"code": {code}, "state": {cli.State}}
	http.Redirect(w, r, cli.RedirectURI+"?"+back.Encode(), http.StatusFound)
}

func tokenError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// TokenResponse is /oauth/token's successful answer. Principal is the
// principal the grant acts as, so the CLI keys its entry before /v1 serves;
// it is empty for an account bound to no principal of the factory.
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	// IssuedTokenType is RFC 8693's, set on a token exchange's answer.
	IssuedTokenType string `json:"issued_token_type,omitempty"`
	TokenType       string `json:"token_type"`
	ExpiresIn       int64  `json:"expires_in"`
	RefreshToken    string `json:"refresh_token,omitempty"`
	Principal       string `json:"principal,omitempty"`
	Kind            string `json:"kind,omitempty"` // person, device or lease
	Host            string `json:"host,omitempty"` // a device grant's host label
	// Item and Epoch are a lease credential's lease.
	Item  string `json:"item,omitempty"`
	Epoch uint64 `json:"epoch,omitempty"`
	Scope string `json:"scope,omitempty"`
}

// tokenForm checks the method and parses a single-valued form, answering
// the OAuth error itself when it cannot.
func tokenForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		tokenError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request", "malformed form")
		return nil, false
	}
	for k, v := range r.PostForm {
		if len(v) != 1 {
			tokenError(w, http.StatusBadRequest, "invalid_request", "parameter "+k+" repeated")
			return nil, false
		}
	}
	return r.PostForm, true
}

// Token is POST /oauth/token for the authorization_code and refresh_token
// grants. A code redeems once, within 60 seconds, with the code_verifier of
// its challenge and the client_id, redirect_uri and resource of its
// authorization request; anything else is invalid_grant. It starts a grant
// (kind person, with the optional host_label) and returns an opaque access
// token (1h) and refresh token, both stored only as SHA-256 digests, and the
// bound principal. A refresh token redeems once and rotates; see refresh.
func (s *SignIn) Token(w http.ResponseWriter, r *http.Request) {
	form, ok := tokenForm(w, r)
	if !ok {
		return
	}
	switch form.Get("grant_type") {
	case "authorization_code":
	case "refresh_token":
		s.refresh(w, form)
		return
	case DeviceGrantType:
		s.deviceToken(w, form)
		return
	case TokenExchangeGrantType:
		s.leaseToken(w, form)
		return
	default:
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code, refresh_token, "+DeviceGrantType+" and "+TokenExchangeGrantType)
		return
	}
	invalid := func(reason string) {
		s.logf("token request refused: %s", reason)
		tokenError(w, http.StatusBadRequest, "invalid_grant", "authorization code invalid, expired or already used")
	}
	c, err := s.Store.RedeemCode(form.Get("code"))
	if err != nil {
		invalid(err.Error())
		return
	}
	switch {
	case form.Get("client_id") != c.ClientID:
		invalid("client_id differs from the authorization request")
		return
	case form.Get("redirect_uri") != c.RedirectURI:
		invalid("redirect_uri differs from the authorization request")
		return
	case form.Get("resource") != c.Resource:
		invalid("resource differs from the authorization request")
		return
	}
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.Challenge)) != 1 {
		invalid("code_verifier does not match the challenge")
		return
	}
	if c.ClientID != CLIClientID {
		s.mcpToken(w, c)
		return
	}
	at, ok := s.served(c.Resource)
	if !ok {
		invalid("the factory of the authorization request is not served here")
		return
	}
	pair, err := s.Store.at(at.Factory).IssueGrant(c.Account, KindPerson, form.Get("host_label"))
	if err != nil {
		s.logf("token request failed: issue grant: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if pair.Grant.Principal == "" {
		s.logf("grant %s issued to an account bound to no principal", pair.Grant.ID)
	} else {
		s.logf("grant %s issued for principal %q", pair.Grant.ID, pair.Grant.Principal)
	}
	s.writePair(w, pair)
}

func (s *SignIn) writePair(w http.ResponseWriter, pair TokenPair) {
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: pair.AccessToken, TokenType: "Bearer", ExpiresIn: s.Store.accessSeconds(),
		RefreshToken: pair.RefreshToken, Principal: pair.Grant.Principal, Kind: pair.Grant.Kind,
	})
}

// refresh is the refresh_token grant for the public client satelle-cli: a
// refresh token redeems once for a new access and refresh token of its
// grant. A rotated token presented again is invalid_grant and revokes every
// token of its grant; so is one unused for 30 days.
func (s *SignIn) refresh(w http.ResponseWriter, form url.Values) {
	if form.Get("client_id") != CLIClientID {
		s.refreshMCP(w, form)
		return
	}
	var at *Served
	if res := form.Get("resource"); res != "" {
		served, ok := s.served(res)
		if !ok {
			tokenError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.Resource())
			return
		}
		at = &served
	}
	if cred := form.Get("refresh_token"); strings.HasPrefix(cred, AccessPrefix) {
		// A host's device credential: exchanged for a signed device token,
		// never rotated (the host's processes share it).
		s.deviceRefresh(w, at, cred)
		return
	}
	pair, err := s.Store.RefreshFor(form.Get("refresh_token"), func(g GrantRecord) error {
		// A grant refreshes for the factory it was issued for only.
		if g.Kind == KindMCP || at != nil && !s.Store.Same(g.Factory, at.Factory) {
			return ErrUnknownRefresh
		}
		return nil
	})
	if s.refreshFailed(w, err) {
		return
	}
	s.logf("grant %s refreshed", pair.Grant.ID)
	s.writePair(w, pair)
}

func (s *SignIn) refreshFailed(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, ErrRefreshReused):
		s.logf("refresh token reuse detected: grant revoked")
		tokenError(w, http.StatusBadRequest, "invalid_grant", "refresh token already used; the sign-in is revoked, sign in again")
		return true
	case errors.Is(err, ErrRefreshLapsed):
		s.logf("refresh refused: refresh token unused for 30 days; grant revoked")
		tokenError(w, http.StatusBadRequest, "invalid_grant", "refresh token unused for 30 days; sign in again")
		return true
	case errors.Is(err, ErrUnknownRefresh):
		s.logf("refresh refused: unknown or revoked refresh token")
		tokenError(w, http.StatusBadRequest, "invalid_grant", "refresh token invalid or revoked; sign in again")
		return true
	case err != nil:
		s.logf("refresh failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return true
	}
	return false
}

// Revoke is POST /oauth/revoke (RFC 7009) for the public client
// satelle-cli: an access or refresh token revokes its whole grant, so the
// next request with any of its tokens is refused. An unknown token answers
// 200 as the RFC requires.
func (s *SignIn) Revoke(w http.ResponseWriter, r *http.Request) {
	form, ok := tokenForm(w, r)
	if !ok {
		return
	}
	if id := form.Get("client_id"); id != "" && id != CLIClientID {
		tokenError(w, http.StatusUnauthorized, "invalid_client", "unknown client_id")
		return
	}
	if form.Get("token") == "" {
		tokenError(w, http.StatusBadRequest, "invalid_request", "missing token")
		return
	}
	revoked, err := s.Store.RevokeToken(form.Get("token"))
	if err != nil {
		s.logf("revocation failed: %v", err)
		tokenError(w, http.StatusServiceUnavailable, "server_error", "")
		return
	}
	if revoked {
		s.logf("grant revoked at the client's request")
	}
	w.WriteHeader(http.StatusOK)
}
