package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Provider is the upstream OIDC issuer's discovery document, as used here.
type Provider struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	// ClaimsSupported is claims_supported: nil when absent.
	ClaimsSupported []string `json:"claims_supported"`
	// IssParameter is authorization_response_iss_parameter_supported
	// (RFC 9207): the provider adds iss to every authorization response.
	IssParameter bool `json:"authorization_response_iss_parameter_supported"`
}

// IATFreshness reports whether freshness for an ID token without auth_time
// rests on prompt=login and iat (story 01c): only when claims_supported is
// present, non-empty and omits auth_time, as Clerk's does. A provider that
// lists auth_time, lists nothing, or says nothing must send auth_time.
func (p *Provider) IATFreshness() bool {
	if len(p.ClaimsSupported) == 0 {
		return false
	}
	for _, c := range p.ClaimsSupported {
		if c == "auth_time" {
			return false
		}
	}
	return true
}

// IATSkew is the clock skew allowed around iat when it stands in for
// auth_time: started - IATSkew <= iat <= now + IATSkew.
const IATSkew = 60 * time.Second

// IDClaims are the ID token claims satelle-server reads.
type IDClaims struct {
	Issuer        string          `json:"iss"`
	Subject       string          `json:"sub"`
	Audience      json.RawMessage `json:"aud"`
	AuthorizedBy  string          `json:"azp"`
	Expiry        int64           `json:"exp"`
	IssuedAt      int64           `json:"iat"`
	AuthTime      *int64          `json:"auth_time"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
}

// Verified reports email_verified, which some providers send as a string.
func (c IDClaims) Verified() bool {
	var b bool
	if json.Unmarshal(c.EmailVerified, &b) == nil {
		return b
	}
	var s string
	return json.Unmarshal(c.EmailVerified, &s) == nil && s == "true"
}

func (c IDClaims) audiences() []string {
	var one string
	if json.Unmarshal(c.Audience, &one) == nil {
		return []string{one}
	}
	var many []string
	_ = json.Unmarshal(c.Audience, &many)
	return many
}

// RP is satelle-server as a confidential OIDC relying party of the upstream
// provider: discovery, its signing keys, the code exchange and the ID
// token's checks (issuer, audience = client id, signature in RS256 or
// ES256, expiry, nonce and auth_time).
type RP struct {
	Issuer, ClientID, ClientSecret string
	HTTP                           *http.Client
	Now                            func() time.Time
	Log                            *log.Logger // never given a token or secret

	mu       sync.Mutex
	provider *Provider
	keys     map[string]crypto.PublicKey
	fetched  time.Time
}

func (rp *RP) now() time.Time {
	if rp.Now != nil {
		return rp.Now()
	}
	return time.Now()
}

func (rp *RP) client() *http.Client {
	if rp.HTTP != nil {
		return rp.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (rp *RP) getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := rp.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// Discover returns the provider's discovery document, fetched once.
func (rp *RP) Discover(ctx context.Context) (*Provider, error) {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	if rp.provider != nil {
		return rp.provider, nil
	}
	var p Provider
	if err := rp.getJSON(ctx, strings.TrimSuffix(rp.Issuer, "/")+"/.well-known/openid-configuration", &p); err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	if p.Issuer != rp.Issuer {
		return nil, fmt.Errorf("oidc discovery: issuer %q is not the configured %q", p.Issuer, rp.Issuer)
	}
	if p.AuthorizationEndpoint == "" || p.TokenEndpoint == "" || p.JWKSURI == "" {
		return nil, errors.New("oidc discovery: missing authorization, token or jwks endpoint")
	}
	if p.IATFreshness() && rp.Log != nil {
		rp.Log.Printf("oidc issuer %q lists no auth_time in claims_supported: sign-in freshness for this issuer rests on prompt=login and iat", p.Issuer)
	}
	rp.provider = &p
	return &p, nil
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}

func (k jwk) public() (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		n, err := b64int(k.N)
		if err != nil {
			return nil, err
		}
		e, err := b64int(k.E)
		if err != nil || !e.IsInt64() || e.Int64() < 3 {
			return nil, errors.New("bad RSA exponent")
		}
		if n.BitLen() < 2048 {
			return nil, errors.New("RSA key shorter than 2048 bits")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, errors.New("unsupported curve " + k.Crv)
		}
		x, err := b64int(k.X)
		if err != nil {
			return nil, err
		}
		y, err := b64int(k.Y)
		if err != nil {
			return nil, err
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
		if !pub.Curve.IsOnCurve(x, y) {
			return nil, errors.New("EC point not on curve")
		}
		return pub, nil
	}
	return nil, errors.New("unsupported key type " + k.Kty)
}

// key returns the signing key kid names, refetching the JWKS at most once a
// minute when kid is unknown (the provider rotated).
func (rp *RP) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	p, err := rp.Discover(ctx)
	if err != nil {
		return nil, err
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	if k, ok := rp.keys[kid]; ok {
		return k, nil
	}
	if rp.keys != nil && rp.now().Sub(rp.fetched) < time.Minute {
		return nil, fmt.Errorf("unknown signing key %q", kid)
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := rp.getJSON(ctx, p.JWKSURI, &set); err != nil {
		return nil, fmt.Errorf("oidc jwks: %w", err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if pub, err := k.public(); err == nil {
			keys[k.Kid] = pub
		}
	}
	rp.keys, rp.fetched = keys, rp.now()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("unknown signing key %q", kid)
}

// Exchange redeems an authorization code at the provider's token endpoint
// (client_secret_basic, with the PKCE verifier) and returns its ID token.
func (rp *RP) Exchange(ctx context.Context, code, verifier, redirect string) (string, error) {
	p, err := rp.Discover(ctx)
	if err != nil {
		return "", err
	}
	form := strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirect},
		"client_id":     {rp.ClientID},
	}.Encode())
	req, err := http.NewRequestWithContext(ctx, "POST", p.TokenEndpoint, form)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// RFC 6749 2.3.1: form-encode the client credentials before Basic.
	req.SetBasicAuth(url.QueryEscape(rp.ClientID), url.QueryEscape(rp.ClientSecret))
	resp, err := rp.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("oidc token: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("oidc token: %s", resp.Status)
	}
	if resp.StatusCode != 200 || body.IDToken == "" {
		return "", fmt.Errorf("oidc token: %s %s", resp.Status, body.Error)
	}
	return body.IDToken, nil
}

// Verify checks an ID token: alg RS256 or ES256 signed by a key of the
// provider's JWKS, iss the configured issuer, aud containing the client id
// (azp the client id when there are several), exp in the future, the
// flow's nonce, and freshness: auth_time present and not before the sign-in
// started, or, where the provider issues no auth_time (IATFreshness), iat
// present and within started - IATSkew <= iat <= now + IATSkew.
func (rp *RP) Verify(ctx context.Context, raw, nonce string, started time.Time) (IDClaims, error) {
	var c IDClaims
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return c, errors.New("id token is not a compact JWS")
	}
	var header struct {
		Alg  string   `json:"alg"`
		Kid  string   `json:"kid"`
		Typ  string   `json:"typ"`
		Crit []string `json:"crit"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return c, fmt.Errorf("id token header: %w", err)
	}
	if header.Alg != "RS256" && header.Alg != "ES256" {
		return c, fmt.Errorf("id token alg %q is not RS256 or ES256", header.Alg)
	}
	if len(header.Crit) > 0 {
		return c, errors.New("id token has critical header parameters")
	}
	key, err := rp.key(ctx, header.Kid)
	if err != nil {
		return c, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return c, errors.New("id token signature encoding")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch header.Alg {
	case "RS256":
		pub, ok := key.(*rsa.PublicKey)
		if !ok || rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) != nil {
			return c, errors.New("id token signature invalid")
		}
	case "ES256":
		pub, ok := key.(*ecdsa.PublicKey)
		if !ok || len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			return c, errors.New("id token signature invalid")
		}
	}
	if err := decodeSegment(parts[1], &c); err != nil {
		return c, fmt.Errorf("id token claims: %w", err)
	}
	if c.Issuer != rp.Issuer {
		return c, fmt.Errorf("id token issuer %q is not %q", c.Issuer, rp.Issuer)
	}
	aud := c.audiences()
	found := false
	for _, a := range aud {
		found = found || a == rp.ClientID
	}
	if !found {
		return c, errors.New("id token audience is not this client")
	}
	if len(aud) > 1 && c.AuthorizedBy != rp.ClientID {
		return c, errors.New("id token azp is not this client")
	}
	now := rp.now()
	if c.Expiry == 0 || !now.Before(time.Unix(c.Expiry, 0)) {
		return c, errors.New("id token expired")
	}
	if c.Subject == "" {
		return c, errors.New("id token has no subject")
	}
	if c.Nonce != nonce {
		return c, errors.New("id token nonce mismatch")
	}
	if c.AuthTime != nil {
		if *c.AuthTime < started.Unix() {
			return c, errors.New("id token auth_time is before the sign-in started")
		}
		return c, nil
	}
	p, err := rp.Discover(ctx)
	if err != nil {
		return c, err
	}
	if !p.IATFreshness() {
		return c, errors.New("id token has no auth_time (max_age=0)")
	}
	if c.IssuedAt == 0 {
		return c, errors.New("id token has no auth_time and no iat")
	}
	if c.IssuedAt < started.Add(-IATSkew).Unix() {
		return c, errors.New("id token iat is before the sign-in started")
	}
	if c.IssuedAt > now.Add(IATSkew).Unix() {
		return c, errors.New("id token iat is in the future")
	}
	return c, nil
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
