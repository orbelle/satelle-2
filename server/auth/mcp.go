package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/server/web"
)

const (
	MCPResourcePath          = "/mcp"
	MCPProtectedResourcePath = "/.well-known/oauth-protected-resource" + MCPResourcePath
	RegisterPath             = "/oauth/register"
	ConsentPath              = "/oauth/consent"

	ScopeRead  = "satelle.read"
	ScopeWrite = "satelle.write"

	ConsentTTL             = 10 * time.Minute
	RegistrationsPerSource = 10
	RegistrationWindow     = time.Hour
	maxRedirectURIs        = 10
)

var Scopes = []string{ScopeRead, ScopeWrite}

type mcpRequest struct {
	ClientID, ClientName, RedirectURI, Resource, State, Challenge, Scope string
}

type pendingConsent struct {
	Req     mcpRequest `json:"req"`
	Account string     `json:"account"`
	Session string     `json:"session"`
	Expires time.Time  `json:"expires"`
}

var errScopeWidened = errors.New("a refresh may not widen the scope")

func (s *SignIn) MCPResource() string { return s.Base + MCPResourcePath }

func (s *SignIn) MCPProtectedResource(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.MCPResource(),
		"authorization_servers":    []string{s.Base},
		"scopes_supported":         Scopes,
		"bearer_methods_supported": []string{"header"},
	})
}

func RedirectAllowed(raw string) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "#\\ \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || !plainHost(u) {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "::1", "localhost":
			return true
		}
	}
	return false
}

func plainHost(u *url.URL) bool {
	h, p := u.Hostname(), u.Port()
	if h == "" {
		return false
	}
	if p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return false
		}
	}
	want := h
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" {
			return false
		}
		if a.Is6() {
			want = "[" + h + "]"
		}
	} else if !dnsName(h) {
		return false
	}
	if p != "" {
		want += ":" + p
	}
	return u.Host == want
}

func dnsName(h string) bool {
	if len(h) > 253 {
		return false
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(h, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func grantTypes(v []string) ([]string, error) {
	if v == nil {
		return []string{"authorization_code", "refresh_token"}, nil
	}
	if !slices.Contains(v, "authorization_code") {
		return nil, errors.New("grant_types must include authorization_code")
	}
	out := []string{"authorization_code"}
	if slices.Contains(v, "refresh_token") {
		out = append(out, "refresh_token")
	}
	return out, nil
}

func responseTypes(v []string) error {
	if v == nil || len(v) == 1 && v[0] == "code" {
		return nil
	}
	return errors.New("response_types may name only code")
}

func redirectURIs(v []string) error {
	if len(v) == 0 || len(v) > maxRedirectURIs {
		return errors.New("redirect_uris must name 1 to 10 URIs")
	}
	for _, u := range v {
		if !RedirectAllowed(u) {
			return errors.New("redirect_uri " + strconv.Quote(u) + " is neither an HTTPS URL nor http loopback")
		}
	}
	return nil
}

func ClientName(raw string) string { return HostLabel(raw) }

func parseScope(raw string) (string, error) {
	asked := strings.Fields(raw)
	if len(asked) == 0 {
		return strings.Join(Scopes, " "), nil
	}
	var out []string
	for _, sc := range Scopes {
		if slices.Contains(asked, sc) {
			out = append(out, sc)
		}
	}
	for _, a := range asked {
		if !slices.Contains(Scopes, a) {
			return "", errors.New("unknown scope " + strconv.Quote(a))
		}
	}
	return strings.Join(out, " "), nil
}

func withinScope(asked, granted string) bool {
	have := strings.Fields(granted)
	for _, a := range strings.Fields(asked) {
		if !slices.Contains(have, a) {
			return false
		}
	}
	return true
}

func clientSource(r *http.Request) string {
	if a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("Fly-Client-IP"))); err == nil {
		return a.Unmap().String()
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *SignIn) allowRegistration(source string) bool {
	ok, err := s.Store.Attempt(AttemptRegistration, source, s.now(), RegistrationWindow, RegistrationsPerSource)
	if err != nil {
		s.logf("client registration: count the attempts of source %s: %v", source, err)
		return false
	}
	return ok
}

func registrationError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func (s *SignIn) Register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		registrationError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	source := clientSource(r)
	if !s.allowRegistration(source) {
		s.logf("client registration refused: rate limit for source %s", source)
		registrationError(w, http.StatusTooManyRequests, "invalid_request", "too many registrations from this source; try again later")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req struct {
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod *string  `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		ClientName              string   `json:"client_name"`
		ClientSecret            *string  `json:"client_secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		registrationError(w, http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON client metadata object")
		return
	}
	if req.ClientSecret != nil || req.TokenEndpointAuthMethod != nil && *req.TokenEndpointAuthMethod != "none" {
		registrationError(w, http.StatusBadRequest, "invalid_client_metadata", "only public clients are registered: token_endpoint_auth_method none, no client secret")
		return
	}
	grants, err := grantTypes(req.GrantTypes)
	if err == nil {
		err = responseTypes(req.ResponseTypes)
	}
	if err != nil {
		registrationError(w, http.StatusBadRequest, "invalid_client_metadata", err.Error())
		return
	}
	if err := redirectURIs(req.RedirectURIs); err != nil {
		registrationError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
		return
	}
	c, err := s.Store.RegisterClient(MCPClient{Name: ClientName(req.ClientName), RedirectURIs: req.RedirectURIs, GrantTypes: grants, Source: source})
	if errors.Is(err, ErrClientCap) {
		s.logf("client registration refused: %d clients registered", MaxClients)
		registrationError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "too many registered clients")
		return
	}
	if err != nil {
		s.logf("client registration failed: %v", err)
		registrationError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	s.logf("client %s registered (%q)", c.ID, c.Name)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.Created.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                c.GrantTypes,
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func (s *SignIn) clients() *ClientFetcher {
	if s.Clients != nil {
		return s.Clients
	}
	return &ClientFetcher{}
}

func (s *SignIn) mcpClient(ctx context.Context, id string) (MCPClient, error) {
	if IsClientURL(id) {
		return s.clients().Fetch(ctx, id)
	}
	return s.Store.Client(id)
}

func (s *SignIn) mcpAuthorizeRequest(ctx context.Context, q url.Values) (*mcpRequest, error) {
	for k, v := range q {
		if len(v) != 1 {
			return nil, errors.New("parameter " + k + " repeated")
		}
	}
	c, err := s.mcpClient(ctx, q.Get("client_id"))
	if err != nil {
		s.logf("authorization request refused: client %q: %v", q.Get("client_id"), err)
		return nil, errors.New("unknown or invalid client_id")
	}
	switch {
	case !slices.Contains(c.RedirectURIs, q.Get("redirect_uri")):
		return nil, errors.New("redirect_uri is not one the client declares")
	case q.Get("response_type") != "code":
		return nil, errors.New("response_type must be code")
	case q.Get("code_challenge_method") != "S256" || !pkceChallenge.MatchString(q.Get("code_challenge")):
		return nil, errors.New("a PKCE S256 code_challenge is required")
	case q.Get("resource") != s.MCPResource():
		return nil, errors.New("resource must be " + s.MCPResource())
	}
	scope, err := parseScope(q.Get("scope"))
	if err != nil {
		return nil, err
	}
	if !IsClientURL(c.ID) {
		if err := s.Store.TouchClient(c.ID); err != nil {
			return nil, err
		}
	}
	return &mcpRequest{
		ClientID: c.ID, ClientName: c.Name, RedirectURI: q.Get("redirect_uri"), Resource: q.Get("resource"),
		State: q.Get("state"), Challenge: q.Get("code_challenge"), Scope: scope,
	}, nil
}

func (s *SignIn) authorizeMCP(w http.ResponseWriter, r *http.Request) {
	req, err := s.mcpAuthorizeRequest(r.Context(), r.URL.Query())
	if err != nil {
		s.logf("authorization request refused: %v", err)
		web.OAuthError(w, http.StatusBadRequest, "This authorization request is refused: "+err.Error()+".")
		return
	}
	s.startFlow(w, r, flow{MCP: req, Next: DefaultReturn})
}

func (s *SignIn) finishMCP(w http.ResponseWriter, r *http.Request, acct Account, req *mcpRequest) {
	session, err := s.Store.StartSession(acct.Key())
	if err != nil {
		s.logf("sign-in failed: start session: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	id, err := random()
	if err != nil {
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	now := s.now()
	p := pendingConsent{Req: *req, Account: acct.Key(), Session: digest(session), Expires: now.Add(ConsentTTL)}
	if err := s.Store.PutNote(NoteConsent, stateKey(id), p, p.Expires, now); err != nil {
		s.logf("sign-in failed: keep the consent: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: session, Path: "/",
		MaxAge: int(SessionTTL / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, ConsentPath+"?"+url.Values{"consent": {id}}.Encode(), http.StatusSeeOther)
}

func (s *SignIn) consent(id string, sess browserSession, take bool) (pendingConsent, bool) {
	if id == "" {
		return pendingConsent{}, false
	}
	k, now := stateKey(id), s.now()
	var p pendingConsent
	ok, err := s.Store.Note(NoteConsent, k, &p, now)
	if err != nil {
		s.logf("consent: read the pending consent: %v", err)
		return pendingConsent{}, false
	}
	if !ok || p.Session != digest(sess.secret) || p.Account != sess.account {
		return pendingConsent{}, false
	}
	if !take {
		return p, true
	}
	if ok, err = s.Store.TakeNote(NoteConsent, k, &p, now); err != nil {
		s.logf("consent: take the pending consent: %v", err)
		return pendingConsent{}, false
	}
	return p, ok
}

func (s *SignIn) boundFactories(account string) ([]string, error) {
	if s.Factories == nil {
		return nil, nil
	}
	return s.Factories(account)
}

func redirectWith(base string, v url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, vs := range v {
		q[k] = vs
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func redirectOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !RedirectAllowed(raw) {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (s *SignIn) Consent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost && !s.sameOrigin(w, r, "consent") {
		return
	}
	sess, ok := s.session(r)
	if !ok {
		web.OAuthError(w, http.StatusForbidden, "This browser is not signed in; start the connection from the AI client again.")
		return
	}
	gone := func() {
		web.OAuthError(w, http.StatusBadRequest, "This consent request is unknown, already used or expired; start the connection from the AI client again.")
	}
	if r.Method != http.MethodPost {
		p, ok := s.consent(r.URL.Query().Get("consent"), sess, false)
		if !ok {
			gone()
			return
		}
		factories, err := s.boundFactories(sess.account)
		if err != nil {
			s.logf("consent: list factories: %v", err)
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		host := p.Req.RedirectURI
		if u, err := url.Parse(p.Req.RedirectURI); err == nil {
			host = u.Host
		}
		web.Consent(w, http.StatusOK, redirectOrigin(p.Req.RedirectURI), web.ConsentView{
			Action: ConsentPath, CSRF: csrfToken(sess.secret), Consent: r.URL.Query().Get("consent"),
			Client: p.Req.ClientName, ClientID: p.Req.ClientID, RedirectHost: host,
			Scopes: strings.Fields(p.Req.Scope), Factories: factories,
		})
		return
	}
	if !s.checkCSRF(w, r, sess, "consent") {
		return
	}
	form := r.PostForm
	if len(form["consent"]) != 1 || len(form["decision"]) != 1 {
		http.Error(w, "malformed form", http.StatusBadRequest)
		return
	}
	p, ok := s.consent(form.Get("consent"), sess, true)
	if !ok {
		gone()
		return
	}
	back := url.Values{"iss": {s.Base}}
	if p.Req.State != "" {
		back.Set("state", p.Req.State)
	}
	switch form.Get("decision") {
	case "deny":
		s.logf("consent: client %s denied", p.Req.ClientID)
		back.Set("error", "access_denied")
		http.Redirect(w, r, redirectWith(p.Req.RedirectURI, back), http.StatusSeeOther)
		return
	case "allow":
	default:
		http.Error(w, "malformed form", http.StatusBadRequest)
		return
	}
	bound, err := s.boundFactories(sess.account)
	if err != nil {
		s.logf("consent: list factories: %v", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	var chosen []string
	for _, f := range form["factory"] {
		if !slices.Contains(bound, f) {
			s.logf("consent refused: factory %q is not one the account is bound in; nothing issued", f)
			web.OAuthError(w, http.StatusBadRequest, "Nothing was issued: a factory ticked is not one this account is bound in.")
			return
		}
		if !slices.Contains(chosen, f) {
			chosen = append(chosen, f)
		}
	}
	if len(chosen) == 0 {
		s.logf("consent refused: no factory ticked; nothing issued")
		web.OAuthError(w, http.StatusBadRequest, "Nothing was issued: no factory was ticked.")
		return
	}
	code, err := s.Store.IssueCode(Code{
		Account: sess.account, ClientID: p.Req.ClientID, RedirectURI: p.Req.RedirectURI, Resource: p.Req.Resource,
		Challenge: p.Req.Challenge, ClientName: p.Req.ClientName, Factories: chosen, Scope: p.Req.Scope,
	})
	if err != nil {
		s.logf("consent failed: issue code: %v", err)
		http.Error(w, "consent failed", http.StatusInternalServerError)
		return
	}
	s.logf("consent: client %s allowed factories %s", p.Req.ClientID, strings.Join(chosen, ", "))
	back.Set("code", code)
	http.Redirect(w, r, redirectWith(p.Req.RedirectURI, back), http.StatusSeeOther)
}

func (s *SignIn) mcpToken(w http.ResponseWriter, c Code) {
	if !IsClientURL(c.ClientID) {
		if _, err := s.Store.Client(c.ClientID); err != nil {
			tokenError(w, http.StatusBadRequest, "invalid_client", "unknown or lapsed client_id")
			return
		}
		if err := s.Store.TouchClient(c.ClientID); err != nil {
			tokenError(w, http.StatusInternalServerError, "server_error", "")
			return
		}
	}
	pair, err := s.Store.IssueMCPGrant(c.Account, c.ClientID, c.ClientName, c.Factories, c.Scope)
	if err != nil {
		s.logf("token request refused: MCP grant: %v", err)
		tokenError(w, http.StatusBadRequest, "invalid_grant", "no grant can be made for this account")
		return
	}
	s.logf("MCP grant %s issued to client %s for factories %s", pair.Grant.ID, c.ClientID, strings.Join(c.Factories, ", "))
	s.writeMCPPair(w, pair)
}

func (s *SignIn) writeMCPPair(w http.ResponseWriter, pair TokenPair) {
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: pair.AccessToken, TokenType: "Bearer", ExpiresIn: int64(AccessTTL / time.Second),
		RefreshToken: pair.RefreshToken, Kind: KindMCP, Scope: pair.Grant.Scope,
	})
}

func (s *SignIn) refreshMCP(w http.ResponseWriter, form url.Values) {
	client := form.Get("client_id")
	if client == "" {
		tokenError(w, http.StatusBadRequest, "invalid_client", "missing client_id")
		return
	}
	if !IsClientURL(client) {
		if _, err := s.Store.Client(client); err != nil {
			tokenError(w, http.StatusBadRequest, "invalid_client", "unknown or lapsed client_id")
			return
		}
	}
	if form.Get("resource") != s.MCPResource() {
		tokenError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.MCPResource())
		return
	}
	asked := form.Get("scope")
	pair, err := s.Store.RefreshFor(form.Get("refresh_token"), func(g GrantRecord) error {
		if g.Kind != KindMCP || g.ClientID != client {
			return ErrUnknownRefresh
		}
		if !withinScope(asked, g.Scope) {
			return errScopeWidened
		}
		return nil
	})
	if errors.Is(err, errScopeWidened) {
		tokenError(w, http.StatusBadRequest, "invalid_scope", "a refresh may not widen the grant's scope")
		return
	}
	if s.refreshFailed(w, err) {
		return
	}
	if !IsClientURL(client) {
		if err := s.Store.TouchClient(client); err != nil {
			s.logf("refresh: touch client: %v", err)
		}
	}
	s.logf("MCP grant %s refreshed", pair.Grant.ID)
	s.writeMCPPair(w, pair)
}
