package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/metrics"
)

// The signed-token settings (sto_3491dfaf).
const (
	TokenPublicKeysSetting   = "SATELLE_SERVER_TOKEN_PUBLIC_KEYS"
	TokenSigningKeySetting   = "SATELLE_SERVER_TOKEN_SIGNING_KEY"
	OpaqueTokensUntilSetting = "SATELLE_SERVER_OPAQUE_TOKENS_UNTIL"
)

// KeySetPath is where web publishes the public keys as a JSON Web Key Set,
// for clients.
const KeySetPath = "/.well-known/jwks.json"

// signedTokens builds the server's signed-token configuration from cfg:
// the verifier holds every configured public key and the signing key's
// own; the deny list is shared by every factory the process serves.
func signedTokens(cfg Config, logger *log.Logger, m *metrics.Metrics) (*auth.Tokens, error) {
	keys, err := hubtoken.ParsePublicKeys(cfg.TokenPublicKeys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", TokenPublicKeysSetting, err)
	}
	var signer *hubtoken.Signer
	if cfg.TokenSigningKey != "" {
		if signer, err = hubtoken.ParseSigningKey(cfg.TokenSigningKey); err != nil {
			return nil, fmt.Errorf("%s: %w", TokenSigningKeySetting, err)
		}
		if have, ok := keys[signer.KID]; ok && !have.Equal(signer.Public()[signer.KID]) {
			return nil, fmt.Errorf("%s: key %q is not the public key %s lists under that id", TokenSigningKeySetting, signer.KID, TokenPublicKeysSetting)
		}
	} else if len(keys) == 0 {
		// No keys: the server issues and accepts opaque tokens, exactly as
		// the release before signed tokens did, until infra sets them.
		logger.Printf("signed tokens: off (neither %s nor %s is set): issuing and accepting opaque tokens", TokenPublicKeysSetting, TokenSigningKeySetting)
	} else {
		logger.Printf("signed tokens: verifying with %d public keys; no signing key, so this app issues no tokens", len(keys))
	}
	if signer != nil {
		logger.Printf("signed tokens: signing with key %q, verifying with %d public keys", signer.KID, len(keys)+1)
	}
	if signer != nil {
		signer.Issuer = cfg.BaseURL
		for kid, k := range signer.Public() {
			keys[kid] = k
		}
	}
	var until time.Time
	if cfg.OpaqueTokensUntil != "" && len(keys) == 0 && signer == nil {
		return nil, fmt.Errorf("%s is set but neither %s nor %s is: with no keys every token is opaque, and the date would refuse them all", OpaqueTokensUntilSetting, TokenPublicKeysSetting, TokenSigningKeySetting)
	}
	if cfg.OpaqueTokensUntil != "" {
		if until, err = parseUntil(cfg.OpaqueTokensUntil); err != nil {
			return nil, fmt.Errorf("%s: %w", OpaqueTokensUntilSetting, err)
		}
		logger.Printf("opaque tokens: accepted on /v1 until %s (%s), then refused naming satelle update", until.UTC().Format(time.RFC3339), OpaqueTokensUntilSetting)
	} else {
		logger.Printf("opaque tokens: accepted on /v1 with no cut-off (%s is not set)", OpaqueTokensUntilSetting)
	}
	t := &auth.Tokens{Signer: signer, OpaqueUntil: until, Opaque: m.CountOpaqueToken}
	if len(keys) > 0 || signer != nil {
		t.Deny = &hubtoken.DenyList{}
		t.Verifier = &hubtoken.Verifier{Keys: keys, Issuer: cfg.BaseURL, Deny: t.Deny}
	}
	return t, nil
}

func parseUntil(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.Add(24 * time.Hour), nil // to the end of that day, UTC
	}
	return time.Time{}, errors.New("want a date (2006-01-02) or an RFC 3339 time")
}

// registerAdmins records each super admin's principal as a person with
// role owner on factory f's ledger, once (sto_59ef3821 AC3), where the
// principal is the admin's: new to the ledger, registered so before, or
// bound in view (the factory's sign-in records) to the admin's own
// account. A principal of that name that is another's is left as it is,
// and logged: trust never passes by name. A failure is logged and the
// server serves on.
func registerAdmins(f *factory.Factory, view *auth.Store, slug, namespace string, admins []auth.Admin, logger *log.Logger) {
	if len(admins) == 0 {
		return
	}
	name := cmp.Or(slug, "default")
	bindings, err := view.Bindings()
	if err != nil {
		logger.Printf("super admins not registered on factory %s: read bindings: %v", name, err)
		return
	}
	for _, p := range auth.AdminPrincipals(admins) {
		claimed := false
		for _, b := range bindings {
			if b.Principal == p {
				claimed = auth.AdminAccount(admins, p, namespace, b.Account)
			}
		}
		added, err := f.EnsureOwner(p, claimed)
		switch {
		case errors.Is(err, factory.ErrAnotherPrincipal):
			logger.Printf("super admin %q not registered on factory %s: a principal of that name exists there and is not known to be the admin's (name the admin as principal=identity, or by subject)", p, name)
		case err != nil:
			logger.Printf("super admin %q not registered on factory %s: %v", p, name, err)
		case added:
			logger.Printf("super admin %q registered with role owner on factory %s", p, name)
		}
	}
}

// adminsOn lists the super admins factory f's ledger records (registered
// by registerAdmins), for satelle hub members.
func adminsOn(f *factory.Factory, admins []auth.Admin) func() []string {
	return func() []string {
		var out []string
		for _, p := range auth.AdminPrincipals(admins) {
			if ok, _ := f.SuperAdmin(p); ok {
				out = append(out, p)
			}
		}
		return out
	}
}

// watchRevocations keeps the store's deny list current until the server
// closes.
func (s *Server) watchRevocations(logger *log.Logger) {
	if t := s.Store.TokenConfig(); t == nil || t.Verifier == nil {
		return // opaque tokens only: a revoked grant's records are refused by lookup
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Store.WatchRevocations(ctx, logger.Printf)
	}()
	s.closers = append(s.closers, func() { cancel(); <-done })
}

// serveKeySet publishes the verifying public keys (RFC 7517, OKP keys of
// RFC 8037), so a client may verify a token it holds.
func serveKeySet(t *auth.Tokens) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		type jwk struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Alg string `json:"alg"`
			Use string `json:"use"`
			Kid string `json:"kid"`
			X   string `json:"x"`
		}
		var set struct {
			Keys []jwk `json:"keys"`
		}
		set.Keys = []jwk{}
		var keys hubtoken.KeySet
		if t != nil && t.Verifier != nil {
			keys = t.Verifier.Keys
		}
		for _, kv := range hubtoken.KeyEntries(keys) {
			set.Keys = append(set.Keys, jwk{Kty: "OKP", Crv: "Ed25519", Alg: "EdDSA", Use: "sig", Kid: kv[0], X: kv[1]})
		}
		w.Header().Set("Cache-Control", "max-age=300")
		writeJSON(w, http.StatusOK, set)
	}
}
