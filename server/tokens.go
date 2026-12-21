package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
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

// grantSuperAdminsOn grants the server's super admins role owner on a
// factory other than the default as it loads (sto_59ef3821 on the setting
// of sto_4226358e), with the one marker GrantSuperAdmins records. A
// principal of an admin's name already on that ledger is raised only when
// the setting granted it before, or when it is bound there to the account
// the default factory binds to that principal (the admin's own, bound at
// its verified sign-in); any other is another's, left as it is and logged:
// trust never passes by name. A failure is logged and the factory is served.
func grantSuperAdminsOn(f *factory.Factory, view, def *auth.Store, slug string, admins []auth.SuperAdmin, logger *log.Logger) {
	if len(admins) == 0 {
		return
	}
	name := cmp.Or(slug, "default")
	bound := func(s *auth.Store) map[string]string {
		out := map[string]string{}
		if bindings, err := s.Bindings(); err == nil {
			for _, b := range bindings {
				out[b.Principal] = b.Account
			}
		}
		return out
	}
	here, home := bound(view), bound(def)
	theirs := func(p string) bool { return here[p] != "" && here[p] == home[p] }
	granted, refused, err := f.GrantSuperAdminsWhere(auth.SuperAdminPrincipals(admins), theirs)
	if err != nil {
		logger.Printf("super admins not granted on factory %s: %v", name, err)
		return
	}
	for _, p := range refused {
		logger.Printf("super admin %q not granted on factory %s: a principal of that name exists there and is not the admin's", p, name)
	}
	if len(granted) > 0 {
		logger.Printf("super admins granted role owner on factory %s: %s", name, strings.Join(granted, ", "))
	}
}

// bindSuperAdminsOn binds, as a factory loads, each super admin whose
// grant its ledger records to the account the default factory binds that
// principal to, only when that account carries the admin's verified email
// (the check the sign-in makes), and unless the account or the principal
// is already bound there: an admin who signed in before the factory was
// loaded is bound without the sign-in loading it (Fable B3-1). Any other
// account is left for the admin's next verified sign-in.
func bindSuperAdminsOn(f *factory.Factory, view, def *auth.Store, slug string, admins []auth.SuperAdmin, logger *log.Logger) {
	if len(admins) == 0 {
		return
	}
	bindings, err := def.Bindings()
	if err != nil {
		logger.Printf("super admins not bound on factory %s: read the default's bindings: %v", cmp.Or(slug, "default"), err)
		return
	}
	for _, admin := range admins {
		p := admin.Principal
		i := slices.IndexFunc(bindings, func(b auth.Binding) bool { return b.Principal == p })
		if i < 0 {
			continue
		}
		if ok, _ := f.SuperAdminGranted(p); !ok {
			continue
		}
		acct, found, err := def.Account(bindings[i].Account)
		if err != nil {
			logger.Printf("super admin %q not bound on factory %s: read its account: %v", p, cmp.Or(slug, "default"), err)
			continue
		}
		if !found || !auth.SuperAdminAccount(admin, acct) {
			continue // not known to be the admin's: its next verified sign-in binds it
		}
		bound, err := view.BindSuperAdmin(bindings[i].Account, p)
		switch {
		case err != nil:
			logger.Printf("super admin %q not bound on factory %s: %v", p, cmp.Or(slug, "default"), err)
		case bound:
			logger.Printf("super admin bound: principal %q on factory %s", p, cmp.Or(slug, "default"))
		}
	}
}

// superAdminsOn lists the super admins factory f's ledger records the
// setting's grant for, for satelle hub members.
func superAdminsOn(f *factory.Factory, admins []auth.SuperAdmin) func() []string {
	return func() []string {
		var out []string
		for _, p := range auth.SuperAdminPrincipals(admins) {
			if ok, _ := f.SuperAdminGranted(p); ok {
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
