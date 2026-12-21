package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	FlowCookie      = "satelle_flow"
	FlowIndexCookie = "satelle_flows"
	MaxFlowCookies  = 4
	SessionCookie   = "satelle_session"
	CallbackPath    = "/auth/callback"
	LoginPath       = "/auth/login"
	FlowTTL         = 10 * time.Minute
)

func flowKey(state string) string {
	sum := sha256.Sum256([]byte(state))
	return hex.EncodeToString(sum[:8])
}

func validFlowKey(key string) bool {
	if len(key) != 16 {
		return false
	}
	for _, c := range key {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func FlowCookieName(state string) string { return FlowCookie + "_" + flowKey(state) }

func IsFlowCookie(name string) bool {
	key, ok := strings.CutPrefix(name, FlowCookie+"_")
	return ok && validFlowKey(key)
}

func flowCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: CallbackPath,
		MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}
}

func flowIndex(r *http.Request) ([]string, bool) {
	c, err := r.Cookie(FlowIndexCookie)
	if err != nil {
		return nil, false
	}
	var keys []string
	rest := c.Value
	for read := 0; rest != "" && read < MaxFlowCookies; read++ {
		var k string
		k, rest, _ = strings.Cut(rest, ".")
		if validFlowKey(k) && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys, true
}

func setFlowIndex(w http.ResponseWriter, keys []string) {
	if len(keys) > MaxFlowCookies {
		keys = keys[len(keys)-MaxFlowCookies:]
	}
	c := &http.Cookie{
		Name: FlowIndexCookie, Value: strings.Join(keys, "."), Path: "/",
		MaxAge: int(FlowTTL / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}
	if len(keys) == 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func setFlowCookie(w http.ResponseWriter, r *http.Request, state, verifier string) {
	keys, _ := flowIndex(r)
	keys = append(slices.DeleteFunc(keys, func(k string) bool { return k == flowKey(state) }), flowKey(state))
	for len(keys) > MaxFlowCookies {
		http.SetCookie(w, flowCookie(FlowCookie+"_"+keys[0], "", -1))
		keys = keys[1:]
	}
	http.SetCookie(w, flowCookie(FlowCookieName(state), state+"."+verifier, int(FlowTTL/time.Second)))
	setFlowIndex(w, keys)
}

func spendFlowCookie(w http.ResponseWriter, r *http.Request, state string) {
	http.SetCookie(w, flowCookie(FlowCookieName(state), "", -1))
	if keys, ok := flowIndex(r); ok {
		setFlowIndex(w, slices.DeleteFunc(keys, func(k string) bool { return k == flowKey(state) }))
	}
}

// SignIn is the browser sign-in through the upstream provider: GET
// /auth/login starts it and GET /auth/callback finishes it. It binds the
// configured owner on its first verified sign-in, once.
type SignIn struct {
	RP        *RP
	Store     *Store
	Base      string // origin of satelle-server, no path
	Site      string
	Namespace string // namespace of the provider's subjects
	// OwnerEmail and OwnerPrincipal bind the owner (SPEC 17.3).
	OwnerEmail, OwnerPrincipal string
	// Ledger returns the factory's authority, to check the owner principal.
	Ledger func() (kernel.Authority, error)
	// AwaitingOwner, when set and true, says the volume is empty and awaits
	// its owner: there is no ledger to check, and the owner binds as the
	// pending owner, whom the hub then requires to own the seeded ledger.
	AwaitingOwner func() bool
	// Lease reads an item's lease from the ledger, for the token exchange
	// that mints lease credentials; nil mints none.
	Lease LeaseLookup
	// TokenFiles resolves the default factory's hub token files for the
	// token endpoint's exchange; nil has none (Served.TokenFiles).
	TokenFiles hub.Authenticator
	Log        *log.Logger
	Now        func() time.Time
	// DeviceInterval is the polling interval device requests return;
	// DefaultDeviceInterval when zero.
	DeviceInterval time.Duration
	Clients        *ClientFetcher
	Factories      func(account string) ([]string, error)
	// Resources, when set, serves the resource of each other factory of a
	// hub of several factories (<base>/f/<factory>/v1, sto_5a4b199a): its
	// sign-in, device and lease requests are accepted and checked against
	// that factory's ledger. nil serves Resource() only.
	Resources func(resource string) (Served, bool)
	// SuperAdmins are the super admins of the server's settings
	// (SATELLE_SERVER_SUPER_ADMINS), each bound at its verified sign-in to
	// its principal on the default factory and on each factory
	// SuperAdminFactories names.
	SuperAdmins []SuperAdmin
	// SuperAdminFactories lists the other factories whose ledgers record
	// the super admin principal's grant; nil serves the default only.
	SuperAdminFactories func(principal string) []string
}

type flow struct {
	Verifier string      `json:"verifier"`
	Nonce    string      `json:"nonce"`
	Started  time.Time   `json:"started"`
	Expires  time.Time   `json:"expires"`
	CLI      *cliRequest `json:"cli,omitempty"`
	Next     string      `json:"next,omitempty"`
	MCP      *mcpRequest `json:"mcp,omitempty"`
}

func (s *SignIn) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *SignIn) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log.Printf(format, args...)
	}
}

// CheckOwner refuses to start while no owner is bound and either owner
// setting is empty. Once an owner is bound the settings are never read.
func (s *SignIn) CheckOwner() error {
	_, bound, err := s.Store.Owner()
	if err != nil {
		return err
	}
	if bound {
		return nil
	}
	if strings.TrimSpace(s.OwnerEmail) == "" || strings.TrimSpace(s.OwnerPrincipal) == "" {
		return errors.New("no owner is bound: set SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL")
	}
	return nil
}

func random() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func stateKey(state string) string {
	sum := sha256.Sum256([]byte(state))
	return string(sum[:])
}

func (s *SignIn) redirectURI() string { return s.Base + CallbackPath }

const (
	SignInPath      = web.SignInPath
	SignOutPath     = web.SignOutPath
	ConnectionsPath = web.ConnectionsPath
	DefaultReturn   = web.FactoriesPath
)

func ReturnPath(raw string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsRune(raw, '\\') {
		return DefaultReturn
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return DefaultReturn
		}
	}
	rawPath, _, _ := strings.Cut(raw, "?")
	rawPath, _, _ = strings.Cut(rawPath, "#")
	if strings.Contains(rawPath, "//") {
		return DefaultReturn
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return DefaultReturn
	}
	p := u.Path
	if strings.Contains(p, "//") || strings.ContainsRune(p, '\\') || path.Clean(p) != p {
		return DefaultReturn
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return DefaultReturn
		}
	}
	if !returnPage(p) {
		return DefaultReturn
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func returnPage(p string) bool {
	switch {
	case p == "/", p == "/f", p == DevicePath, p == InvitePath:
		return true
	case strings.HasPrefix(p, "/f/"), strings.HasPrefix(p, "/account/"):
		return true
	}
	return false
}

func (s *SignIn) SignInPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	next := ReturnPath(r.URL.Query().Get("next"))
	if _, ok := s.session(r); ok {
		http.Redirect(w, r, next, http.StatusFound)
		return
	}
	http.Redirect(w, r, LoginPath+"?"+url.Values{"next": {next}}.Encode(), http.StatusFound)
}

// Login starts a browser sign-in (GET /auth/login), returning to the page
// its next names when ReturnPath keeps it, and otherwise to DefaultReturn.
func (s *SignIn) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.startNext(w, r, nil, ReturnPath(r.URL.Query().Get("next")))
}

// start begins an upstream sign-in: a fresh single-use state (10 minutes),
// a PKCE verifier and a nonce, the flow cookie, and a redirect to the
// provider asking for a fresh authentication with max_age=0 and prompt=login
// (a provider that ignores max_age, as Clerk does, honours prompt=login).
// cli, when set, is the CLI authorization request
// the callback answers with a code instead of a browser session.
func (s *SignIn) start(w http.ResponseWriter, r *http.Request, cli *cliRequest) {
	s.startNext(w, r, cli, DefaultReturn)
}

func (s *SignIn) startNext(w http.ResponseWriter, r *http.Request, cli *cliRequest, next string) {
	s.startFlow(w, r, flow{CLI: cli, Next: next})
}

func (s *SignIn) startFlow(w http.ResponseWriter, r *http.Request, f flow) {
	p, err := s.RP.Discover(r.Context())
	if err != nil {
		s.logf("sign-in unavailable: %v", err)
		http.Error(w, "sign-in unavailable", http.StatusBadGateway)
		return
	}
	var parts [3]string
	for i := range parts {
		if parts[i], err = random(); err != nil {
			http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
			return
		}
	}
	state, verifier, nonce := parts[0], parts[1], parts[2]
	now := s.now()
	f.Verifier, f.Nonce, f.Started, f.Expires = verifier, nonce, now, now.Add(FlowTTL)
	if err := s.Store.PutNote(NoteFlow, stateKey(state), f, f.Expires, now); err != nil {
		s.logf("sign-in unavailable: keep the flow: %v", err)
		http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
		return
	}
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {s.RP.ClientID},
		"redirect_uri":          {s.redirectURI()},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"max_age":               {"0"},
		"prompt":                {"login"},
	}
	setFlowCookie(w, r, state, verifier)
	sep := "?"
	if strings.Contains(p.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	http.Redirect(w, r, p.AuthorizationEndpoint+sep+q.Encode(), http.StatusFound)
}

// take removes and returns the flow of state: a state is used at most once.
func (s *SignIn) take(state string) (flow, bool) {
	var f flow
	ok, err := s.Store.TakeNote(NoteFlow, stateKey(state), &f, time.Time{})
	if err != nil {
		s.logf("sign-in: read the flow: %v", err)
		return flow{}, false
	}
	return f, ok
}

// Callback finishes an upstream sign-in. It refuses a missing, mismatched,
// expired or replayed state, and a callback iss that RFC 9207 section 2.4
// refuses (checkIss), before it exchanges the code, then verifies the
// ID token, records the account, binds the owner when the settings allow,
// and starts a browser session, or for a CLI flow issues an authorization
// code to its loopback redirect. Any failure creates no session, no code and
// no binding.
func (s *SignIn) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	state := q.Get("state")
	if state != "" && len(q["state"]) == 1 {
		spendFlowCookie(w, r, state)
	}
	fail := func(reason string) {
		s.logf("sign-in refused: %s", reason)
		http.Error(w, "sign-in failed", http.StatusBadRequest)
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if state == "" || len(q["state"]) != 1 {
		fail("missing state")
		return
	}
	cookie, err := r.Cookie(FlowCookieName(state))
	if err != nil {
		fail("missing flow cookie")
		return
	}
	cookieState, cookieVerifier, _ := strings.Cut(cookie.Value, ".")
	if subtle.ConstantTimeCompare([]byte(cookieState), []byte(state)) != 1 {
		fail("state differs from the flow cookie")
		return
	}
	f, ok := s.take(state)
	if !ok {
		fail("unknown or already used state")
		return
	}
	if !s.now().Before(f.Expires) {
		fail("expired state")
		return
	}
	if subtle.ConstantTimeCompare([]byte(cookieVerifier), []byte(f.Verifier)) != 1 {
		fail("flow cookie does not match its sign-in")
		return
	}
	if reason := s.checkIss(r, q["iss"]); reason != "" {
		fail(reason)
		return
	}
	if e := q.Get("error"); e != "" {
		if len(e) > 64 {
			e = e[:64]
		}
		fail("provider error " + strings.ToValidUTF8(e, "?"))
		return
	}
	code := q.Get("code")
	if code == "" {
		fail("missing code")
		return
	}
	raw, err := s.RP.Exchange(r.Context(), code, f.Verifier, s.redirectURI())
	if err != nil {
		fail(err.Error())
		return
	}
	claims, err := s.RP.Verify(r.Context(), raw, f.Nonce, f.Started)
	if err != nil {
		fail(err.Error())
		return
	}
	// An email is verified only when there is one: a Clerk user who signed
	// up without an email may still carry email_verified true.
	verified := claims.Verified() && strings.TrimSpace(claims.Email) != ""
	acct, err := s.Store.SaveAccount(Account{Namespace: s.Namespace, Subject: claims.Subject, Email: claims.Email, EmailVerified: verified})
	if err != nil {
		s.logf("sign-in failed: record account: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	if err := s.bindOwner(acct); err != nil {
		s.logf("sign-in failed: owner binding: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	if err := s.bindSuperAdmin(acct); err != nil {
		s.logf("sign-in failed: super admin binding: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	if f.CLI != nil {
		s.finishCLI(w, r, acct, f.CLI)
		return
	}
	if f.MCP != nil {
		s.finishMCP(w, r, acct, f.MCP)
		return
	}
	session, err := s.Store.StartSession(acct.Key())
	if err != nil {
		s.logf("sign-in failed: start session: %v", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: session, Path: "/",
		MaxAge: int(SessionTTL / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, ReturnPath(f.Next), http.StatusSeeOther)
}

// checkIss applies RFC 9207 section 2.4 to the callback's iss parameters
// and returns why it refuses them, or "" to proceed: more than one iss, or
// one other than the configured issuer (character for character), is
// refused; a missing iss is refused only when discovery advertises
// authorization_response_iss_parameter_supported.
func (s *SignIn) checkIss(r *http.Request, iss []string) string {
	switch {
	case len(iss) > 1:
		return "repeated iss parameter"
	case len(iss) == 1 && iss[0] != s.RP.Issuer:
		return "callback iss is not the configured issuer"
	case len(iss) == 1:
		return ""
	}
	p, err := s.RP.Discover(r.Context())
	if err != nil {
		return err.Error()
	}
	if p.IssParameter {
		return "missing iss parameter (the issuer advertises authorization_response_iss_parameter_supported)"
	}
	return ""
}

// bindOwner binds acct to the owner principal when no owner is bound yet,
// the account's verified email equals the owner email (case-insensitively)
// and the principal is a person with role owner on the ledger. On an empty
// volume awaiting its owner there is no ledger yet: the account binds as the
// pending owner, and the seed or init that follows must make the principal
// a person with role owner. Once an owner is bound, pending or not, the
// settings never bind anyone again.
func (s *SignIn) bindOwner(acct Account) error {
	if _, bound, err := s.Store.Owner(); err != nil || bound {
		return err
	}
	email, principal := strings.TrimSpace(s.OwnerEmail), strings.TrimSpace(s.OwnerPrincipal)
	if email == "" || principal == "" || !acct.EmailVerified || !strings.EqualFold(strings.TrimSpace(acct.Email), email) {
		return nil
	}
	if s.AwaitingOwner != nil && s.AwaitingOwner() {
		bound, err := s.Store.BindOwner(acct.Key(), principal)
		if err == nil && bound {
			s.logf("pending owner bound: principal %q; the volume awaits its seed or init", principal)
		}
		return err
	}
	if s.Ledger == nil {
		return errors.New("no ledger to check the owner principal")
	}
	authority, err := s.Ledger()
	if err != nil {
		return err
	}
	if p, ok := authority[principal]; !ok || !p.Person || kernel.Require(authority, principal, "owner") != nil {
		s.logf("owner binding refused: principal %q is not a person with role owner on the ledger", principal)
		return nil
	}
	bound, err := s.Store.BindOwner(acct.Key(), principal)
	if err == nil && bound {
		s.logf("owner bound: principal %q", principal)
	}
	return err
}

// Principal returns the principal a browser session is bound to, if any.
func (s *SignIn) Principal(r *http.Request) string {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return ""
	}
	account, err := s.Store.Session(c.Value)
	if err != nil {
		return ""
	}
	b, ok, err := s.Store.Binding(account)
	if err != nil || !ok {
		return ""
	}
	return b.Principal
}
