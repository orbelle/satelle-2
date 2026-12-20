package server_test

import (
	"os"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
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
