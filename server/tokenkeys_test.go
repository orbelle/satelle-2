package server_test

import (
	"net/url"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/server/auth"
)

// testSigningKey is the key every test server of this package signs hub
// tokens with, so that a restarted server, or satelle-hub beside it,
// verifies the tokens another issued. SATELLE_TEST_TOKEN_SIGNING_KEY (the
// test key pair kept in Infisical, injected with infisical run) is used
// when set; otherwise a throwaway key is generated for the run. Never a
// production key.
var testSigningKey = func() string {
	if k := os.Getenv("SATELLE_TEST_TOKEN_SIGNING_KEY"); k != "" {
		return k
	}
	s, err := hubtoken.Generate("test")
	if err != nil {
		panic(err)
	}
	return s.Seed()
}()

// testPublicKeys is testSigningKey's public key, as a verify-only app
// (satelle-hub) is configured with it.
var testPublicKeys = func() string {
	s, err := hubtoken.ParseSigningKey(testSigningKey)
	if err != nil {
		panic(err)
	}
	return s.Public().String()
}()

// signedDevice exchanges a device credential (the opaque 30-day secret a
// host keeps, presented only to the token endpoint) for a signed device
// token, as the token endpoint does (sto_3491dfaf).
func (e *env) signedDevice(credential string) string {
	e.t.Helper()
	token, _, _, err := e.srv.Store.ExchangeDevice(credential)
	if err != nil {
		e.t.Fatalf("exchange the device credential: %v", err)
	}
	return token
}

// exchangeTokenFile exchanges a hub token file's secret at the token
// endpoint for a signed token, as the hub client does on its first 401: a
// token file is never accepted on /v1 (sto_3491dfaf AC10).
func (e *env) exchangeTokenFile(secret string) string {
	e.t.Helper()
	status, out := e.tokenFileExchange(secret)
	token, _ := out["access_token"].(string)
	if status != 200 || !hubtoken.Looks(token) {
		e.t.Fatalf("exchange the hub token file: %d %v", status, out)
	}
	return token
}

// tokenFileExchange posts a hub token file's secret to the token endpoint.
func (e *env) tokenFileExchange(secret string) (int, map[string]any) {
	e.t.Helper()
	return e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"},
		"resource": {e.ts.URL + "/v1"}, "subject_token": {secret}, "subject_token_type": {hub.TokenFileType}})
}

// signedClaims reads a signed access token's claims, failing the test for
// an opaque one; lives is its life (exp - iat).
func signedClaims(t interface {
	Helper()
	Fatalf(string, ...any)
}, token string) (c hubtoken.Claims, lives time.Duration) {
	t.Helper()
	if !hubtoken.Looks(token) {
		t.Fatalf("access token %q is not signed", token)
	}
	c, err := hubtoken.Unverified(token)
	if err != nil || c.ExpiresAt == nil || c.IssuedAt == nil {
		t.Fatalf("access token claims: %+v %v", c, err)
	}
	return c, c.ExpiresAt.Sub(c.IssuedAt.Time)
}
