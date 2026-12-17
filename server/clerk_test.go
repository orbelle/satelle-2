package server_test

// Story 01c: browser sign-in against a Clerk OAuth application, through the
// fixture issuer's Clerk mode (never a real provider).

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const freshnessLog = "freshness for this issuer rests on prompt=login and iat"

func newClerkEnv(t *testing.T, cfg func(*server.Config)) *env {
	t.Helper()
	return newEnvWith(t, volume(t), oidctest.NewClerk(t, clientID, clientSecret), cfg)
}

var clerkBob = oidctest.Identity{Subject: "user_2bobFixtureClerkUser", Email: "bob@example.com", EmailVerified: true, Name: "Bob"}

func (e *env) account(subject string) auth.Account {
	e.t.Helper()
	var a auth.Account
	raw, err := os.ReadFile(filepath.Join(e.data, "auth", "accounts", auth.AccountKey(namespace, subject)+".json"))
	if err != nil {
		e.t.Fatalf("account %s not recorded: %v", subject, err)
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		e.t.Fatal(err)
	}
	return a
}

// refused checks a callback was refused for reason with no session or
// binding.
func (e *env) refused(t *testing.T, r *http.Response, logsBefore int, reason string) {
	t.Helper()
	if logs := e.logs.String()[logsBefore:]; !strings.Contains(logs, "sign-in refused: ") || !strings.Contains(logs, reason) {
		t.Errorf("refused for another reason than %q:\n%s", reason, logs)
	}
	if r.StatusCode != http.StatusBadRequest {
		t.Errorf("callback answered %s, want 400", r.Status)
	}
	if c := cookie(r, auth.SessionCookie); c != nil && c.Value != "" {
		t.Error("a refused callback set a session cookie")
	}
	if n := e.count("sessions"); n != 0 {
		t.Errorf("%d browser sessions after a refused callback", n)
	}
	if n := e.count("bindings"); n != 0 {
		t.Errorf("%d bindings after a refused callback", n)
	}
}

// AC1: /auth/login redirects to Clerk's authorization_endpoint asking for a
// fresh authentication with both max_age=0 and prompt=login.
func TestClerkLoginRedirect(t *testing.T) {
	e := newClerkEnv(t, nil)
	resp, _ := e.get(auth.LoginPath, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("AC1: login: %s", resp.Status)
	}
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != e.iss.URL+"/oauth/authorize" {
		t.Errorf("AC1: redirected to %q, want the authorization_endpoint", got)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"response_type": "code", "client_id": clientID, "redirect_uri": e.ts.URL + "/auth/callback",
		"scope": "openid email profile", "code_challenge_method": "S256", "max_age": "0", "prompt": "login",
	} {
		if q.Get(k) != want || len(q[k]) != 1 {
			t.Errorf("AC1: authorize %s = %q, want %q", k, q[k], want)
		}
	}
	if q.Get("state") == "" || q.Get("nonce") == "" || len(q.Get("code_challenge")) != 43 {
		t.Errorf("AC1: authorize request lacks state, nonce or an S256 challenge: %v", q)
	}
	// The fixture records the request it received.
	req, _ := http.NewRequest("GET", u.String(), nil)
	e.do(req).Body.Close()
	if got := e.iss.LastAuthorize(); got.Get("prompt") != "login" || got.Get("max_age") != "0" {
		t.Errorf("AC1: the issuer received %v", got)
	}
}

// AC2: a verified owner signs in through Clerk: Basic client credentials
// and the PKCE verifier at /token, the RS256 ID token verified with the key
// whose kid has a colon, the account recorded under (namespace, sub), the
// owner bound and a session started, with no auth_time in the ID token.
func TestClerkSignInBindsOwner(t *testing.T) {
	e := newClerkEnv(t, nil)
	callback, flow := e.begin(clerkBob)
	if q, _ := url.Parse(callback); q.Query().Get("iss") != e.iss.URL {
		t.Fatalf("AC2: Clerk mode returned no iss: %s", callback)
	}
	r, _ := e.get(callback, nil, flow)
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("AC2: sign-in: %s\n%s", r.Status, e.logs.String())
	}
	tr := e.iss.LastTokenRequest()
	_, verifier, _ := strings.Cut(flow.Value, ".")
	if !tr.Basic || tr.Form.Get("code_verifier") != verifier || tr.Form.Get("grant_type") != "authorization_code" {
		t.Errorf("AC2: token request: basic %v, form %v", tr.Basic, tr.Form)
	}
	if !strings.Contains(oidctest.ClerkColonKid, ":") {
		t.Fatal("the signing kid has no colon")
	}
	a := e.account(clerkBob.Subject)
	if a.Namespace != namespace || a.Subject != clerkBob.Subject || a.Email != clerkBob.Email || !a.EmailVerified {
		t.Errorf("AC2: account %+v", a)
	}
	b, ok, err := e.srv.Store.Binding(auth.AccountKey(namespace, clerkBob.Subject))
	if err != nil || !ok || b.Principal != "bob" || !b.Owner {
		t.Errorf("AC2: binding %+v %v %v", b, ok, err)
	}
	session := cookie(r, auth.SessionCookie)
	if session == nil || session.Value == "" {
		t.Fatal("AC2: no browser session")
	}
	if _, body := e.get("/", nil, session); !strings.Contains(body, "Signed in as <strong>bob</strong>") {
		t.Errorf("AC2: landing page with the session:\n%s", body)
	}

	// The key is chosen by kid: the same signature under the other kid of
	// the JWKS (the 2048-bit key) does not verify.
	t.Run("kid selects the key", func(t *testing.T) {
		e := newClerkEnv(t, nil)
		e.iss.TamperKid(oidctest.ClerkKid)
		before := len(e.logs.String())
		e.refused(t, e.signIn(clerkBob), before, "signature invalid")
	})
}

// AC3: the freshness rule. Strict (auth_time required, not before the
// sign-in) unless claims_supported is present, non-empty and omits
// auth_time; then iat stands in, within started-60s <= iat <= now+60s.
func TestClerkFreshness(t *testing.T) {
	noAuthTime := func(c map[string]any) { delete(c, "auth_time") }
	staleAuthTime := func(c map[string]any) { c["auth_time"] = time.Now().Add(-time.Hour).Unix() }

	strict := []struct {
		name string
		iss  func(t *testing.T) *oidctest.Issuer
	}{
		{"no claims_supported", func(t *testing.T) *oidctest.Issuer { return oidctest.New(t, clientID, clientSecret) }},
		{"empty claims_supported", func(t *testing.T) *oidctest.Issuer {
			iss := oidctest.New(t, clientID, clientSecret)
			iss.EditDiscovery(func(d map[string]any) { d["claims_supported"] = []string{} })
			return iss
		}},
		{"claims_supported lists auth_time", func(t *testing.T) *oidctest.Issuer {
			iss := oidctest.NewClerk(t, clientID, clientSecret)
			iss.EditDiscovery(func(d map[string]any) {
				d["claims_supported"] = append(append([]string{}, oidctest.ClerkClaimsSupported...), "auth_time")
			})
			return iss
		}},
	}
	for _, s := range strict {
		t.Run(s.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, reason string
				claims       func(map[string]any)
			}{
				{"no auth_time", "no auth_time", noAuthTime},
				{"stale auth_time", "auth_time is before the sign-in started", staleAuthTime},
			} {
				t.Run(tc.name, func(t *testing.T) {
					e := newEnvWith(t, volume(t), s.iss(t), nil)
					e.iss.Tamper("", tc.claims, false)
					before := len(e.logs.String())
					e.refused(t, e.signIn(clerkBob), before, tc.reason)
					if strings.Contains(e.logs.String(), freshnessLog) {
						t.Errorf("AC3: a strict issuer logged the iat rule:\n%s", e.logs.String())
					}
				})
			}
		})
	}

	t.Run("Clerk refusals", func(t *testing.T) {
		for _, tc := range []struct {
			name, reason string
			claims       func(map[string]any)
		}{
			{"no iat", "no auth_time and no iat", func(c map[string]any) { delete(c, "iat") }},
			{"zero iat", "no auth_time and no iat", func(c map[string]any) { c["iat"] = 0 }},
			{"iat before started - 60s", "iat is before the sign-in started", func(c map[string]any) { c["iat"] = time.Now().Add(-2 * time.Minute).Unix() }},
			{"iat after now + 60s", "iat is in the future", func(c map[string]any) { c["iat"] = time.Now().Add(2 * time.Minute).Unix() }},
			{"stale auth_time present", "auth_time is before the sign-in started", staleAuthTime},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := newClerkEnv(t, nil)
				e.iss.Tamper("", tc.claims, false)
				before := len(e.logs.String())
				e.refused(t, e.signIn(clerkBob), before, tc.reason)
			})
		}
	})

	t.Run("Clerk accepts and logs once", func(t *testing.T) {
		e := newClerkEnv(t, nil)
		for i, tc := range []struct {
			name   string
			claims func(map[string]any)
		}{
			{"iat now", nil},
			{"iat 30s before the sign-in", func(c map[string]any) { c["iat"] = time.Now().Add(-30 * time.Second).Unix() }},
			{"iat 30s ahead", func(c map[string]any) { c["iat"] = time.Now().Add(30 * time.Second).Unix() }},
			{"fresh auth_time present", func(c map[string]any) { c["auth_time"] = time.Now().Unix() }},
		} {
			e.iss.Tamper("", tc.claims, false)
			id := clerkBob
			id.Subject += string(rune('a' + i))
			if r := e.signIn(id); r.StatusCode != http.StatusSeeOther {
				t.Errorf("AC3: %s refused: %s\n%s", tc.name, r.Status, e.logs.String())
			}
		}
		if n := strings.Count(e.logs.String(), freshnessLog); n != 1 {
			t.Errorf("AC3: the iat rule was logged %d times, want once:\n%s", n, e.logs.String())
		}
	})
}

// AC4: the callback's iss (RFC 9207 section 2.4), checked before the code
// is exchanged.
func TestClerkCallbackIss(t *testing.T) {
	edit := func(f func(q url.Values, issuer string)) func(e *env) *http.Response {
		return func(e *env) *http.Response {
			callback, flow := e.begin(clerkBob)
			u, _ := url.Parse(callback)
			q := u.Query()
			f(q, e.iss.URL)
			r, _ := e.get(u.Path+"?"+q.Encode(), nil, flow)
			return r
		}
	}
	absent := edit(func(q url.Values, _ string) { q.Del("iss") })
	equal := edit(func(q url.Values, iss string) { q.Set("iss", iss) })
	repeated := edit(func(q url.Values, iss string) { q["iss"] = []string{iss, iss} })
	differs := edit(func(q url.Values, iss string) { q.Set("iss", iss+"/") })
	other := edit(func(q url.Values, _ string) { q.Set("iss", "https://evil.example") })

	issuers := map[string]func(t *testing.T) *oidctest.Issuer{
		"Clerk (advertised)": func(t *testing.T) *oidctest.Issuer { return oidctest.NewClerk(t, clientID, clientSecret) },
		"omitted":            func(t *testing.T) *oidctest.Issuer { return oidctest.New(t, clientID, clientSecret) },
		"false": func(t *testing.T) *oidctest.Issuer {
			iss := oidctest.New(t, clientID, clientSecret)
			iss.EditDiscovery(func(d map[string]any) { d["authorization_response_iss_parameter_supported"] = false })
			return iss
		},
	}
	cases := []struct {
		issuer, name string
		run          func(e *env) *http.Response
		reason       string // "" proceeds
	}{
		{"Clerk (advertised)", "absent", absent, "missing iss parameter"},
		{"Clerk (advertised)", "repeated", repeated, "repeated iss parameter"},
		{"Clerk (advertised)", "differs by a trailing slash", differs, "callback iss is not the configured issuer"},
		{"Clerk (advertised)", "another issuer", other, "callback iss is not the configured issuer"},
		{"Clerk (advertised)", "equal", equal, ""},
		{"omitted", "absent", absent, ""},
		{"omitted", "equal", equal, ""},
		{"omitted", "repeated", repeated, "repeated iss parameter"},
		{"omitted", "differs", differs, "callback iss is not the configured issuer"},
		{"false", "absent", absent, ""},
		{"false", "repeated", repeated, "repeated iss parameter"},
		{"false", "another issuer", other, "callback iss is not the configured issuer"},
	}
	for _, tc := range cases {
		t.Run(tc.issuer+"/"+tc.name, func(t *testing.T) {
			e := newEnvWith(t, volume(t), issuers[tc.issuer](t), nil)
			calls, logs := e.iss.TokenCalls(), len(e.logs.String())
			r := tc.run(e)
			if tc.reason == "" {
				if r.StatusCode != http.StatusSeeOther || e.iss.TokenCalls() != calls+1 {
					t.Errorf("AC4: refused: %s\n%s", r.Status, e.logs.String()[logs:])
				}
				return
			}
			if n := e.iss.TokenCalls() - calls; n != 0 {
				t.Errorf("AC4: the code was exchanged (%d token calls) before iss was refused", n)
			}
			e.refused(t, r, logs, tc.reason)
		})
	}
}

// AC5: a configured issuer with a trailing slash against Clerk's, which has
// none: /auth/login answers 502 naming both, and nothing is normalised.
func TestClerkIssuerTrailingSlash(t *testing.T) {
	iss := oidctest.NewClerk(t, clientID, clientSecret)
	e := newEnvWith(t, volume(t), iss, func(c *server.Config) { c.Issuer = iss.URL + "/" })
	resp, _ := e.get(auth.LoginPath, nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("AC5: /auth/login = %s, want 502", resp.Status)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, `"`+iss.URL+`"`) || !strings.Contains(logs, `"`+iss.URL+`/"`) {
		t.Errorf("AC5: the log does not name both issuers:\n%s", logs)
	}
	if e.srv.SignIn.RP.Issuer != iss.URL+"/" {
		t.Errorf("AC5: the configured issuer was normalised to %q", e.srv.SignIn.RP.Issuer)
	}
	// Still refused on retry: discovery is not cached as if it matched.
	if resp, _ := e.get(auth.LoginPath, nil); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("AC5: second /auth/login = %s", resp.Status)
	}
}

// AC6: email_verified false, or no email at all (even with email_verified
// true), records the account without a verified email and binds nobody.
func TestClerkUnverifiedOrNoEmail(t *testing.T) {
	for name, id := range map[string]oidctest.Identity{
		"email_verified false":           {Subject: "user_2unverified", Email: "bob@example.com", EmailVerified: false},
		"no email, email_verified true":  {Subject: "user_2noemail", EmailVerified: true},
		"no email, email_verified false": {Subject: "user_2noemailfalse"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newClerkEnv(t, nil)
			if r := e.signIn(id); r.StatusCode != http.StatusSeeOther {
				t.Fatalf("AC6: sign-in: %s\n%s", r.Status, e.logs.String())
			}
			if a := e.account(id.Subject); a.EmailVerified || a.Email != id.Email {
				t.Errorf("AC6: account %+v recorded with a verified email", a)
			}
			if n := e.count("bindings"); n != 0 {
				t.Errorf("AC6: %d bindings", n)
			}
		})
	}
}

// AC7: neither the provider's access token nor its refresh token is kept
// under /data/auth/ (nor anywhere on the volume) or logged.
func TestClerkProviderTokensNotKept(t *testing.T) {
	e := newClerkEnv(t, nil)
	if r := e.signIn(clerkBob); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in: %s", r.Status)
	}
	access, refresh := e.iss.LastTokens()
	if access == "" || refresh == "" {
		t.Fatal("the fixture answered no access or refresh token")
	}
	secrets := map[string]string{"access token": access, "refresh token": refresh}
	err := filepath.WalkDir(e.data, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		for name, s := range secrets {
			if strings.Contains(path, s) || strings.Contains(string(raw), s) {
				t.Errorf("AC7: %s holds the provider's %s", path, name)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if e.count("accounts") != 1 {
		t.Fatal("AC7: the walk saw no account under /data/auth/")
	}
	for name, s := range secrets {
		if strings.Contains(e.logs.String(), s) {
			t.Errorf("AC7: the provider's %s is logged", name)
		}
	}
}

// AC8: Clerk-mode ID tokens refused as in story 01.
func TestClerkIDTokenRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		alg, kid     string
		claims       func(map[string]any)
	}{
		{name: "kid absent from the JWKS", reason: "unknown signing key", kid: "ins_2fixtureInstance:jwk_2unknown"},
		{name: "alg HS256", reason: `alg "HS256"`, alg: "HS256"},
		{name: "alg RS384", reason: `alg "RS384"`, alg: "RS384"},
		{name: "alg none", reason: `alg "none"`, alg: "none"},
		{name: "another aud", reason: "audience is not this client", claims: func(c map[string]any) { c["aud"] = "another-client" }},
		{name: "another iss", reason: "id token issuer", claims: func(c map[string]any) { c["iss"] = "https://clerk.evil.example" }},
		{name: "exp in the past", reason: "id token expired", claims: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }},
		{name: "another nonce", reason: "nonce mismatch", claims: func(c map[string]any) { c["nonce"] = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newClerkEnv(t, nil)
			e.iss.Tamper(tc.alg, tc.claims, false)
			e.iss.TamperKid(tc.kid)
			before := len(e.logs.String())
			e.refused(t, e.signIn(clerkBob), before, tc.reason)
		})
	}
}
