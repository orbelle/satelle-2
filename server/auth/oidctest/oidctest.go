// Package oidctest is a fixture OIDC issuer for tests: a discovery
// document, a JWKS (one RSA and one P-256 key), /authorize and /token. It
// signs in whichever identity the test sets, and lets a test tamper with the
// ID token it issues. NewClerk starts it in Clerk mode, behaving as Clerk's
// OAuth applications are documented to (story 01c). It never talks to a
// real provider.
package oidctest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Identity is who the next sign-in at /authorize is. In Clerk mode an
// empty Email leaves the email claim out (a user who signed up without one).
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// The kids of the Clerk-mode JWKS, in Clerk's forms: ID tokens are signed
// with the key whose kid contains a colon.
const (
	ClerkKid      = "ins_2fixtureInstance"
	ClerkColonKid = "ins_2fixtureInstance:jwk_2fixtureSigning"
)

// ClerkClaimsSupported is Clerk's claims_supported: no auth_time.
var ClerkClaimsSupported = []string{"aud", "email", "email_verified", "exp", "family_name", "given_name", "iat", "iss", "name", "picture", "preferred_username", "sub"}

// TokenRequest is what a request to /token carried.
type TokenRequest struct {
	Basic bool       // client credentials in HTTP Basic
	Form  url.Values // the form, without client_secret
}

// The Clerk-mode RSA keys (2048 and 3072 bits), made once per test binary.
var (
	clerkOnce            sync.Once
	clerk2048, clerk3072 *rsa.PrivateKey
	clerkErr             error
)

func clerkKeys() (*rsa.PrivateKey, *rsa.PrivateKey, error) {
	clerkOnce.Do(func() {
		if clerk2048, clerkErr = rsa.GenerateKey(rand.Reader, 2048); clerkErr != nil {
			return
		}
		clerk3072, clerkErr = rsa.GenerateKey(rand.Reader, 3072)
	})
	return clerk2048, clerk3072, clerkErr
}

// Issuer is a running fixture issuer.
type Issuer struct {
	*httptest.Server
	ClientID, ClientSecret string

	mu          sync.Mutex
	identity    Identity
	alg         string
	claims      func(map[string]any)
	forge       bool
	rsaKey      *rsa.PrivateKey
	ecKey       *ecdsa.PrivateKey
	forgeKey    *rsa.PrivateKey
	codes       map[string]grant
	tokenCalls  int
	authorizeQs []url.Values

	clerk               bool
	clerkPlain          *rsa.PrivateKey // kid ClerkKid
	clerkSigning        *rsa.PrivateKey // kid ClerkColonKid
	kid                 string
	editDiscovery       func(map[string]any)
	lastToken           TokenRequest
	lastAccess, lastRef string
}

type grant struct {
	identity                   Identity
	challenge, redirect, nonce string
	authTime                   int64
}

// New starts a fixture issuer for client id and secret.
func New(t testing.TB, clientID, clientSecret string) *Issuer {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	forge, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	iss := &Issuer{ClientID: clientID, ClientSecret: clientSecret, rsaKey: rsaKey, ecKey: ecKey, forgeKey: forge, codes: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", iss.discovery)
	mux.HandleFunc("/jwks", iss.jwks)
	mux.HandleFunc("/authorize", iss.authorize)
	mux.HandleFunc("/token", iss.token)
	// Clerk's paths.
	mux.HandleFunc("/.well-known/jwks.json", iss.jwks)
	mux.HandleFunc("/oauth/authorize", iss.authorize)
	mux.HandleFunc("/oauth/token", iss.token)
	mux.HandleFunc("/oauth/userinfo", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 401, map[string]string{"error": "invalid_token"})
	})
	iss.Server = httptest.NewServer(mux)
	t.Cleanup(iss.Server.Close)
	return iss
}

// NewClerk starts a fixture issuer in Clerk mode: Clerk's discovery
// document (no auth_time in claims_supported, the iss parameter advertised,
// a userinfo endpoint), a JWKS of two RSA keys (2048 and 3072 bits) whose
// kids are ClerkKid and ClerkColonKid, an /authorize that ignores max_age
// and returns iss, and a /token that answers an access, refresh and ID
// token, the ID token without auth_time or azp and expiring in 86400s.
func NewClerk(t testing.TB, clientID, clientSecret string) *Issuer {
	t.Helper()
	plain, signing, err := clerkKeys()
	if err != nil {
		t.Fatal(err)
	}
	iss := New(t, clientID, clientSecret)
	iss.clerk, iss.clerkPlain, iss.clerkSigning = true, plain, signing
	return iss
}

// EditDiscovery sets an edit applied to the discovery document before it is
// served (a nil value deletes nothing: delete the key in the edit).
func (iss *Issuer) EditDiscovery(edit func(map[string]any)) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	iss.editDiscovery = edit
}

// TamperKid sets the kid written into the next ID tokens' header ("" for
// the default), signed with the key they would be signed with anyway.
func (iss *Issuer) TamperKid(kid string) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	iss.kid = kid
}

// LastTokenRequest is what the last request to /token carried.
func (iss *Issuer) LastTokenRequest() TokenRequest {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	return iss.lastToken
}

// LastTokens are the access and refresh tokens /token last answered.
func (iss *Issuer) LastTokens() (access, refresh string) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	return iss.lastAccess, iss.lastRef
}

// SignIn sets who signs in at the next /authorize.
func (iss *Issuer) SignIn(id Identity) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	iss.identity = id
}

// Tamper sets how the next ID tokens are made: alg is the signing algorithm
// (RS256 by default, ES256 with the EC key, any other value written into the
// header and signed with the RSA key); claims, when set, edits the claims
// before signing; forge signs with a key the JWKS does not publish.
func (iss *Issuer) Tamper(alg string, claims func(map[string]any), forge bool) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	iss.alg, iss.claims, iss.forge = alg, claims, forge
}

// TokenCalls is how many requests reached /token.
func (iss *Issuer) TokenCalls() int {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	return iss.tokenCalls
}

// LastAuthorize is the query of the last /authorize request.
func (iss *Issuer) LastAuthorize() url.Values {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	if len(iss.authorizeQs) == 0 {
		return nil
	}
	return iss.authorizeQs[len(iss.authorizeQs)-1]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (iss *Issuer) discovery(w http.ResponseWriter, r *http.Request) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	doc := map[string]any{
		"issuer":                                iss.URL,
		"authorization_endpoint":                iss.URL + "/authorize",
		"token_endpoint":                        iss.URL + "/token",
		"jwks_uri":                              iss.URL + "/jwks",
		"response_types_supported":              []string{"code"},
		"id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	if iss.clerk {
		doc = map[string]any{
			"issuer":                                         iss.URL,
			"authorization_endpoint":                         iss.URL + "/oauth/authorize",
			"token_endpoint":                                 iss.URL + "/oauth/token",
			"userinfo_endpoint":                              iss.URL + "/oauth/userinfo",
			"jwks_uri":                                       iss.URL + "/.well-known/jwks.json",
			"response_types_supported":                       []string{"code"},
			"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
			"subject_types_supported":                        []string{"public"},
			"scopes_supported":                               []string{"openid", "email", "profile"},
			"id_token_signing_alg_values_supported":          []string{"RS256"},
			"claims_supported":                               ClerkClaimsSupported,
			"code_challenge_methods_supported":               []string{"S256"},
			"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "none", "client_secret_post"},
			"authorization_response_iss_parameter_supported": true,
		}
	}
	if iss.editDiscovery != nil {
		iss.editDiscovery(doc)
	}
	writeJSON(w, 200, doc)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func pad32(n *big.Int) []byte {
	b := make([]byte, 32)
	return n.FillBytes(b)
}

func rsaJWK(kid string, k *rsa.PrivateKey) map[string]string {
	return map[string]string{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}
}

func (iss *Issuer) jwks(w http.ResponseWriter, r *http.Request) {
	if iss.clerk {
		writeJSON(w, 200, map[string]any{"keys": []map[string]string{rsaJWK(ClerkKid, iss.clerkPlain), rsaJWK(ClerkColonKid, iss.clerkSigning)}})
		return
	}
	writeJSON(w, 200, map[string]any{"keys": []map[string]string{
		{"kty": "RSA", "kid": "rsa", "use": "sig", "alg": "RS256", "n": b64(iss.rsaKey.N.Bytes()), "e": b64(big.NewInt(int64(iss.rsaKey.E)).Bytes())},
		{"kty": "EC", "kid": "ec", "use": "sig", "alg": "ES256", "crv": "P-256", "x": b64(pad32(iss.ecKey.X)), "y": b64(pad32(iss.ecKey.Y))},
	}})
}

func randomCode() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return b64(b[:])
}

func (iss *Issuer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	iss.mu.Lock()
	iss.authorizeQs = append(iss.authorizeQs, q)
	if q.Get("client_id") != iss.ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		iss.mu.Unlock()
		http.Error(w, "bad authorization request", 400)
		return
	}
	code := randomCode()
	iss.codes[code] = grant{identity: iss.identity, challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), nonce: q.Get("nonce"), authTime: time.Now().Unix()}
	iss.mu.Unlock()
	back := url.Values{"code": {code}, "state": {q.Get("state")}}
	if iss.clerk {
		back.Set("iss", iss.URL)
	}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
}

func (iss *Issuer) token(w http.ResponseWriter, r *http.Request) {
	iss.mu.Lock()
	defer iss.mu.Unlock()
	iss.tokenCalls++
	parsed := r.ParseForm()
	id, secret, ok := r.BasicAuth()
	form := url.Values{}
	for k, v := range r.PostForm {
		if k != "client_secret" {
			form[k] = v
		}
	}
	iss.lastToken = TokenRequest{Basic: ok, Form: form}
	if uid, err := url.QueryUnescape(id); err == nil {
		id = uid
	}
	if s, err := url.QueryUnescape(secret); err == nil {
		secret = s
	}
	if !ok && iss.clerk && r.PostForm.Has("client_secret") { // client_secret_post
		id, secret, ok = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), true
	}
	if !ok || id != iss.ClientID || secret != iss.ClientSecret {
		writeJSON(w, 401, map[string]string{"error": "invalid_client"})
		return
	}
	if parsed != nil || r.PostForm.Get("grant_type") != "authorization_code" {
		writeJSON(w, 400, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	code := r.PostForm.Get("code")
	g, ok := iss.codes[code]
	delete(iss.codes, code)
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || b64(sum[:]) != g.challenge || r.PostForm.Get("redirect_uri") != g.redirect {
		writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
		return
	}
	now := time.Now().Unix()
	if iss.clerk {
		claims := map[string]any{
			"iss":            iss.URL,
			"sub":            g.identity.Subject,
			"aud":            iss.ClientID,
			"iat":            now,
			"exp":            now + 86400,
			"jti":            randomCode(),
			"nonce":          g.nonce,
			"email_verified": g.identity.EmailVerified,
			"name":           g.identity.Name,
		}
		if g.identity.Email != "" {
			claims["email"] = g.identity.Email
		}
		if iss.claims != nil {
			iss.claims(claims)
		}
		iss.lastAccess, iss.lastRef = "oat_"+randomCode(), "rt_"+randomCode()
		writeJSON(w, 200, map[string]any{
			"access_token": iss.lastAccess, "refresh_token": iss.lastRef, "id_token": iss.sign(claims),
			"token_type": "bearer", "expires_in": 86400, "scope": "openid email profile",
		})
		return
	}
	claims := map[string]any{
		"iss":            iss.URL,
		"sub":            g.identity.Subject,
		"aud":            iss.ClientID,
		"exp":            now + 300,
		"iat":            now,
		"auth_time":      g.authTime,
		"nonce":          g.nonce,
		"email":          g.identity.Email,
		"email_verified": g.identity.EmailVerified,
	}
	if iss.claims != nil {
		iss.claims(claims)
	}
	writeJSON(w, 200, map[string]any{"id_token": iss.sign(claims), "access_token": "provider-access", "token_type": "Bearer"})
}

func (iss *Issuer) sign(claims map[string]any) string {
	alg := iss.alg
	if alg == "" {
		alg = "RS256"
	}
	kid := "rsa"
	if iss.clerk {
		kid = ClerkColonKid
	}
	if alg == "ES256" {
		kid = "ec"
	}
	if iss.kid != "" {
		kid = iss.kid
	}
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	body, _ := json.Marshal(claims)
	input := b64(header) + "." + b64(body)
	sum := sha256.Sum256([]byte(input))
	var sig []byte
	if alg == "ES256" && !iss.forge {
		r, s, err := ecdsa.Sign(rand.Reader, iss.ecKey, sum[:])
		if err != nil {
			panic(err)
		}
		sig = append(pad32(r), pad32(s)...)
	} else {
		key := iss.rsaKey
		if iss.clerk {
			key = iss.clerkSigning
		}
		if iss.forge {
			key = iss.forgeKey
		}
		var err error
		sig, err = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if err != nil {
			panic(err)
		}
	}
	return input + "." + b64(sig)
}
