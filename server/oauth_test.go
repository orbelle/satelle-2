package server_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const loopback = "http://127.0.0.1:5000/callback"

// pkce is a verifier and its S256 challenge.
func pkce(verifier string) (string, string) {
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

var verifier, challenge = pkce("a-verifier-of-enough-entropy-for-the-fixture-0123456789")

// authorizeQuery is a valid CLI authorization request.
func (e *env) authorizeQuery() url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {"satelle-cli"},
		"redirect_uri":          {loopback},
		"state":                 {"cli-state-1"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {e.ts.URL + "/v1"},
	}
}

// beginCLI sends q to /oauth/authorize and follows the provider back: it
// returns the callback (a path and query on satelle-server) and the flow cookie.
func (e *env) beginCLI(id oidctest.Identity, q url.Values) (string, *http.Cookie) {
	e.t.Helper()
	e.iss.SignIn(id)
	resp, body := e.get(auth.AuthorizePath+"?"+q.Encode(), nil)
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("authorize: %s %s", resp.Status, body)
	}
	flow := flowCookieOf(resp)
	if flow == nil {
		e.t.Fatal("authorize set no flow cookie")
	}
	req, _ := http.NewRequest("GET", resp.Header.Get("Location"), nil)
	back := e.do(req)
	back.Body.Close()
	u, err := url.Parse(back.Header.Get("Location"))
	if back.StatusCode != http.StatusFound || err != nil || u.Path != auth.CallbackPath {
		e.t.Fatalf("provider: %s to %q", back.Status, back.Header.Get("Location"))
	}
	return u.RequestURI(), flow
}

// cliSignIn completes a CLI sign-in as id and returns the loopback redirect
// (empty when there is none) and the callback's response.
func (e *env) cliSignIn(id oidctest.Identity, q url.Values) (*url.URL, *http.Response) {
	e.t.Helper()
	callback, flow := e.beginCLI(id, q)
	resp, _ := e.get(callback, nil, flow)
	if resp.StatusCode != http.StatusFound {
		return nil, resp
	}
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	return u, resp
}

// code signs in as id through the CLI flow and returns the code issued.
func (e *env) code(id oidctest.Identity) string {
	e.t.Helper()
	u, resp := e.cliSignIn(id, e.authorizeQuery())
	if u == nil || u.Query().Get("code") == "" {
		e.t.Fatalf("no code: %s\n%s", resp.Status, e.logs.String())
	}
	return u.Query().Get("code")
}

// redeem posts form to /oauth/token.
func (e *env) redeem(form url.Values) (int, map[string]any) {
	e.t.Helper()
	resp, err := http.PostForm(e.ts.URL+auth.TokenPath, form)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		e.t.Fatalf("token reply %s: %s", resp.Status, body)
	}
	return resp.StatusCode, out
}

func (e *env) tokenForm(code string) url.Values {
	return url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {loopback},
		"client_id":     {"satelle-cli"},
		"resource":      {e.ts.URL + "/v1"},
	}
}

// AC1: RFC 9728 protected-resource metadata at the well-known URI of
// <base>/v1, and RFC 8414 authorization-server metadata.
func TestOAuthMetadata(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	base := e.ts.URL
	resp, body := e.get("/.well-known/oauth-protected-resource/v1", nil)
	var pr struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ClientID             string   `json:"satelle_client_id"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &pr) != nil {
		t.Fatalf("AC1: protected resource metadata: %s %s", resp.Status, body)
	}
	if pr.Resource != base+"/v1" || len(pr.AuthorizationServers) != 1 || pr.AuthorizationServers[0] != base || pr.ClientID != "satelle-cli" {
		t.Errorf("AC1: protected resource metadata %+v", pr)
	}
	resp, body = e.get("/.well-known/oauth-authorization-server", nil)
	var as struct {
		Issuer        string   `json:"issuer"`
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		Methods       []string `json:"code_challenge_methods_supported"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &as) != nil {
		t.Fatalf("AC1: authorization server metadata: %s %s", resp.Status, body)
	}
	if as.Issuer != base || as.Authorization != base+"/oauth/authorize" || as.Token != base+"/oauth/token" || len(as.Methods) != 1 || as.Methods[0] != "S256" {
		t.Errorf("AC1: authorization server metadata %+v", as)
	}
}

// AC2: a bad authorization request answers 400 and never redirects to the
// provider; a valid one returns state unchanged to the loopback callback.
func TestAuthorizeRefusals(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	cases := map[string]func(url.Values){
		"response_type token":     func(q url.Values) { q.Set("response_type", "token") },
		"no response_type":        func(q url.Values) { q.Del("response_type") },
		"no state":                func(q url.Values) { q.Del("state") },
		"empty state":             func(q url.Values) { q.Set("state", "") },
		"no challenge":            func(q url.Values) { q.Del("code_challenge") },
		"no challenge method":     func(q url.Values) { q.Del("code_challenge_method") },
		"plain challenge method":  func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"other client_id":         func(q url.Values) { q.Set("client_id", "someone-else") },
		"no client_id":            func(q url.Values) { q.Del("client_id") },
		"other resource":          func(q url.Values) { q.Set("resource", "https://other.example/v1") },
		"resource without /v1":    func(q url.Values) { q.Set("resource", e.ts.URL) },
		"no resource":             func(q url.Values) { q.Del("resource") },
		"userinfo redirect":       func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1@evil.example/callback") },
		"localhost redirect":      func(q url.Values) { q.Set("redirect_uri", "http://localhost:5000/callback") },
		"query in redirect":       func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:5000/callback?x=1") },
		"fragment in redirect":    func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:5000/callback#f") },
		"other path":              func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:5000/other") },
		"https redirect":          func(q url.Values) { q.Set("redirect_uri", "https://127.0.0.1:5000/callback") },
		"no port":                 func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1/callback") },
		"named port":              func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:http/callback") },
		"other loopback ip":       func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.2:5000/callback") },
		"user and password":       func(q url.Values) { q.Set("redirect_uri", "http://a:b@127.0.0.1:5000/callback") },
		"trailing slash":          func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:5000/callback/") },
		"no redirect":             func(q url.Values) { q.Del("redirect_uri") },
		"repeated redirect":       func(q url.Values) { q.Add("redirect_uri", "http://127.0.0.1:6000/callback") },
		"port out of range":       func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:70000/callback") },
		"empty fragment redirect": func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:5000/callback#") },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			before := e.iss.LastAuthorize()
			q := e.authorizeQuery()
			edit(q)
			resp, _ := e.get(auth.AuthorizePath+"?"+q.Encode(), nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("AC2: %s answered %s, want 400", name, resp.Status)
			}
			if loc := resp.Header.Get("Location"); loc != "" {
				t.Errorf("AC2: %s redirected to %q", name, loc)
			}
			if c := flowCookieOf(resp); c != nil {
				t.Errorf("AC2: %s started a sign-in flow", name)
			}
			if after := e.iss.LastAuthorize(); after.Encode() != before.Encode() {
				t.Errorf("AC2: %s reached the provider", name)
			}
		})
	}

	t.Run("valid request returns state unchanged", func(t *testing.T) {
		q := e.authorizeQuery()
		q.Set("state", "unchanged state/+=?&")
		u, resp := e.cliSignIn(bob, q)
		if u == nil {
			t.Fatalf("AC2: no loopback redirect: %s\n%s", resp.Status, e.logs.String())
		}
		if u.Scheme+"://"+u.Host+u.Path != loopback || u.Query().Get("state") != "unchanged state/+=?&" || u.Query().Get("code") == "" {
			t.Errorf("AC2: loopback redirect %s", u)
		}
		if c := cookie(resp, auth.SessionCookie); c != nil && c.Value != "" {
			t.Error("AC2: a CLI sign-in started a browser session")
		}
	})
}

// AC3: a CLI flow whose callback carries a bad ID token or a bad state
// fails, and no CLI authorization code is issued.
func TestCLICallbackRefusals(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	refused := func(t *testing.T, r *http.Response) {
		t.Helper()
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("AC3: callback answered %s, want 400", r.Status)
		}
		if loc := r.Header.Get("Location"); loc != "" {
			t.Errorf("AC3: refused callback redirected to %q", loc)
		}
		if n := e.count("codes"); n != 0 {
			t.Errorf("AC3: %d authorization codes issued", n)
		}
		if n := e.count("tokens"); n != 0 {
			t.Errorf("AC3: %d access tokens issued", n)
		}
	}
	for _, tc := range []struct {
		name   string
		alg    string
		claims func(map[string]any)
		forge  bool
	}{
		{name: "wrong issuer", claims: func(c map[string]any) { c["iss"] = "https://evil.example" }},
		{name: "wrong audience", claims: func(c map[string]any) { c["aud"] = "another-client" }},
		{name: "bad signature", forge: true},
		{name: "alg RS384", alg: "RS384"},
		{name: "alg HS256", alg: "HS256"},
		{name: "alg none", alg: "none"},
		{name: "expired", claims: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }},
		{name: "auth_time before sign-in", claims: func(c map[string]any) { c["auth_time"] = time.Now().Add(-time.Hour).Unix() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.iss.Tamper(tc.alg, tc.claims, tc.forge)
			defer e.iss.Tamper("", nil, false)
			_, r := e.cliSignIn(bob, e.authorizeQuery())
			refused(t, r)
		})
	}
	for _, tc := range []struct {
		name string
		run  func() *http.Response
	}{
		{"missing state", func() *http.Response {
			callback, flow := e.beginCLI(bob, e.authorizeQuery())
			u, _ := url.Parse(callback)
			q := u.Query()
			q.Del("state")
			r, _ := e.get(u.Path+"?"+q.Encode(), nil, flow)
			return r
		}},
		{"state differs from the flow cookie", func() *http.Response {
			_, flowA := e.beginCLI(bob, e.authorizeQuery())
			callbackB, _ := e.beginCLI(bob, e.authorizeQuery())
			r, _ := e.get(callbackB, nil, flowA)
			return r
		}},
		{"expired state", func() *http.Response {
			callback, flow := e.beginCLI(bob, e.authorizeQuery())
			e.offset.Store(int64(11 * time.Minute))
			defer e.offset.Store(0)
			r, _ := e.get(callback, nil, flow)
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := e.iss.TokenCalls()
			refused(t, tc.run())
			if e.iss.TokenCalls() != before {
				t.Error("AC3: the provider code was exchanged before the state was refused")
			}
		})
	}
	t.Run("state already used", func(t *testing.T) {
		callback, flow := e.beginCLI(bob, e.authorizeQuery())
		first, _ := e.get(callback, nil, flow)
		if first.StatusCode != http.StatusFound {
			t.Fatalf("first callback: %s", first.Status)
		}
		codes := e.count("codes")
		r, _ := e.get(callback, nil, flow)
		if r.StatusCode != http.StatusBadRequest || r.Header.Get("Location") != "" || e.count("codes") != codes {
			t.Errorf("AC3: replayed state: %s, %d more codes", r.Status, e.count("codes")-codes)
		}
	})
	// The flow cookie of a CLI sign-in is the same cookie as the browser's.
	resp, _ := e.get(auth.AuthorizePath+"?"+e.authorizeQuery().Encode(), nil)
	flow := flowCookieOf(resp)
	if flow == nil || !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/auth/callback" {
		t.Errorf("AC3: flow cookie %+v", flow)
	}
}

// AC4: a code redeems once, within 60 seconds, with its verifier and the
// redirect_uri, client_id and resource of its request; the access token is
// opaque, lasts 1h, is stored only as its SHA-256, never logged, and comes
// with the bound principal.
func TestTokenEndpoint(t *testing.T) {
	data := volume(t)
	e := newEnv(t, data, nil)
	invalid := map[string]func(url.Values){
		"wrong code_verifier": func(f url.Values) { f.Set("code_verifier", "another-verifier-of-enough-entropy-0123456789abcdef") },
		"no code_verifier":    func(f url.Values) { f.Del("code_verifier") },
		"other redirect_uri":  func(f url.Values) { f.Set("redirect_uri", "http://127.0.0.1:5001/callback") },
		"other client_id":     func(f url.Values) { f.Set("client_id", "someone-else") },
		"other resource":      func(f url.Values) { f.Set("resource", "https://other.example/v1") },
		"unknown code":        func(f url.Values) { f.Set("code", auth.CodePrefix+strings.Repeat("0", 64)) },
	}
	for name, edit := range invalid {
		t.Run(name, func(t *testing.T) {
			f := e.tokenForm(e.code(bob))
			edit(f)
			if status, out := e.redeem(f); status != 400 || out["error"] != "invalid_grant" || out["access_token"] != nil {
				t.Errorf("AC4: %s: %d %v", name, status, out)
			}
		})
	}
	t.Run("after 60 seconds", func(t *testing.T) {
		code := e.code(bob)
		e.at(61 * time.Second)
		defer e.at(0)
		if status, out := e.redeem(e.tokenForm(code)); status != 400 || out["error"] != "invalid_grant" {
			t.Errorf("AC4: a code after 60s: %d %v", status, out)
		}
	})
	t.Run("redeemed twice", func(t *testing.T) {
		f := e.tokenForm(e.code(bob))
		if status, out := e.redeem(f); status != 200 {
			t.Fatalf("first redemption: %d %v", status, out)
		}
		if status, out := e.redeem(f); status != 400 || out["error"] != "invalid_grant" {
			t.Errorf("AC4: second redemption: %d %v", status, out)
		}
	})
	t.Run("a failed redemption spends the code", func(t *testing.T) {
		f := e.tokenForm(e.code(bob))
		wrong := e.tokenForm(f.Get("code"))
		wrong.Set("code_verifier", "x")
		e.redeem(wrong)
		if status, _ := e.redeem(f); status != 400 {
			t.Errorf("AC4: a code redeemed after a failed attempt: %d", status)
		}
	})
	t.Run("valid within 60 seconds", func(t *testing.T) {
		code := e.code(bob)
		e.at(50 * time.Second)
		// The signed token is issued at the redemption's time: the clock
		// stays there while it is used.
		defer e.at(0)
		status, out := e.redeem(e.tokenForm(code))
		if status != 200 {
			t.Fatalf("AC4: valid redemption: %d %v", status, out)
		}
		token, _ := out["access_token"].(string)
		if !hubtoken.Looks(token) || out["token_type"] != "Bearer" {
			t.Errorf("AC4: token reply %v", out)
		}
		// sto_3491dfaf: the access token is signed and lasts 10 minutes.
		if out["expires_in"] != float64(600) {
			t.Errorf("AC4: expires_in %v, want 10m", out["expires_in"])
		}
		if c, lives := signedClaims(t, token); c.Subject != "bob" || c.Kind != auth.KindPerson || c.Grant == "" || lives != hubtoken.TTL {
			t.Errorf("AC4: token claims %+v, lives %s", c, lives)
		}
		if out["principal"] != "bob" {
			t.Errorf("AC4: principal %v, want bob", out["principal"])
		}
		if code, rep := e.bearer("/v1/snapshot", token); code != 200 || rep.Principal != "bob" {
			t.Errorf("AC4: the access token at /v1: %d %q", code, rep.Principal)
		}
		// A signed access token is not stored (sto_3491dfaf).
		sum := sha256.Sum256([]byte(token))
		if _, err := os.Stat(filepath.Join(data, "auth", "tokens", hexDigest(sum[:])+".json")); !os.IsNotExist(err) {
			t.Fatalf("AC4: a signed access token has a record under its digest: %v", err)
		}
		err := filepath.WalkDir(filepath.Join(data, "auth"), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil && (bytes.Contains(b, []byte(token)) || bytes.Contains(b, []byte(code)) || strings.Contains(path, token)) {
				t.Errorf("AC4: %s holds the token or code", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if logs := e.logs.String(); strings.Contains(logs, token) || strings.Contains(logs, code) || strings.Contains(logs, verifier) {
			t.Errorf("AC4: a secret appears in the log:\n%s", logs)
		}
	})
	t.Run("other grant types", func(t *testing.T) {
		f := e.tokenForm(e.code(bob))
		f.Set("grant_type", "password")
		if status, out := e.redeem(f); status != 400 || out["error"] != "unsupported_grant_type" {
			t.Errorf("token with grant_type password: %d %v", status, out)
		}
	})
}

func hexDigest(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// AC6: through the CLI flow, another account or the owner email unverified
// is bound to nothing: its token reply names no principal and its token
// gets 403 not a member of this factory with no ledger data.
func TestCLIUnboundAccounts(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	for _, id := range []oidctest.Identity{
		{Subject: "sub-alice", Email: "alice@example.com", EmailVerified: true},
		{Subject: "sub-unverified", Email: "bob@example.com", EmailVerified: false},
	} {
		status, out := e.redeem(e.tokenForm(e.code(id)))
		if status != 200 {
			t.Fatalf("redeem: %d %v", status, out)
		}
		if p, ok := out["principal"]; ok {
			t.Errorf("AC6: %s's token reply names principal %v", id.Subject, p)
		}
		if n := e.count("bindings"); n != 0 {
			t.Errorf("AC6: %s was bound", id.Subject)
		}
		code, rep := e.bearer("/v1/snapshot", out["access_token"].(string))
		if code != 403 || rep.Error != "not a member of this factory" || rep.State != nil || rep.Events != nil || rep.Principal != "" {
			t.Errorf("AC6: %s at /v1/snapshot: %d %+v", id.Subject, code, rep)
		}
	}
}
