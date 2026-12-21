package server_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const (
	mcpFactory  = "lab"
	mcpRedirect = "http://127.0.0.1:7777/callback"
)

var dave = oidctest.Identity{Subject: "sub-dave", Email: "dave@example.com", EmailVerified: true}

var consentField = regexp.MustCompile(`name="consent" value="([^"]+)"`)

func newMCPEnv(t *testing.T, cfg func(*server.Config)) *env {
	t.Helper()
	e := newEnv(t, volume(t), func(c *server.Config) {
		c.Factory = mcpFactory
		if cfg != nil {
			cfg(c)
		}
	})
	e.bind(carol, "carol")
	e.bind(dave, "worker")
	return e
}

func (e *env) mcpResource() string { return e.ts.URL + "/mcp" }

func (e *env) register(source string, body any) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.ts.URL+auth.RegisterPath, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if source != "" {
		req.Header.Set("Fly-Client-IP", source)
	}
	resp := e.do(req)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (e *env) registered(name string) string {
	e.t.Helper()
	status, out := e.register("", map[string]any{
		"client_name": name, "redirect_uris": []string{mcpRedirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_method": "none",
	})
	id, _ := out["client_id"].(string)
	if status != http.StatusCreated || id == "" {
		e.t.Fatalf("register: %d %v", status, out)
	}
	return id
}

func (e *env) mcpQuery(client string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {client},
		"redirect_uri":          {mcpRedirect},
		"state":                 {"mcp-state-1"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {e.mcpResource()},
		"scope":                 {"satelle.read satelle.write"},
	}
}

func (e *env) toConsent(id oidctest.Identity, q url.Values) (string, *http.Cookie) {
	e.t.Helper()
	callback, flow := e.beginCLI(id, q)
	resp, body := e.get(callback, nil, flow)
	loc, err := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || err != nil || loc.Path != auth.ConsentPath {
		e.t.Fatalf("callback: %s to %q %s\n%s", resp.Status, resp.Header.Get("Location"), body, e.logs.String())
	}
	session := cookie(resp, auth.SessionCookie)
	if session == nil {
		e.t.Fatal("callback set no browser session")
	}
	return loc.RequestURI(), session
}

func (e *env) consentForm(page string, session *http.Cookie, decision string, factories ...string) (url.Values, string) {
	e.t.Helper()
	resp, body := e.get(page, nil, session)
	csrf, id := csrfField.FindStringSubmatch(body), consentField.FindStringSubmatch(body)
	if resp.StatusCode != 200 || csrf == nil || id == nil {
		e.t.Fatalf("consent page: %s\n%s", resp.Status, body)
	}
	return url.Values{"csrf": {csrf[1]}, "consent": {id[1]}, "decision": {decision}, "factory": factories}, body
}

func (e *env) consentCode(id oidctest.Identity, q url.Values, factories ...string) string {
	e.t.Helper()
	page, session := e.toConsent(id, q)
	form, _ := e.consentForm(page, session, "allow", factories...)
	resp, body := e.submit(session, page, auth.ConsentPath, form)
	back, err := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || err != nil || back.Query().Get("code") == "" {
		e.t.Fatalf("consent: %s %q %s\n%s", resp.Status, resp.Header.Get("Location"), body, e.logs.String())
	}
	if !strings.HasPrefix(back.String(), mcpRedirect+"?") || back.Query().Get("state") != q.Get("state") || back.Query().Get("iss") != e.ts.URL {
		e.t.Fatalf("consent redirected to %s", back)
	}
	return back.Query().Get("code")
}

func (e *env) mcpTokenForm(client, code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"redirect_uri": {mcpRedirect}, "client_id": {client}, "resource": {e.mcpResource()},
	}
}

func (e *env) mcpRefreshForm(client, refresh string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}, "resource": {e.mcpResource()}}
}

func (e *env) mcpPair(id oidctest.Identity, client string) (access, refresh string) {
	e.t.Helper()
	status, out := e.redeem(e.mcpTokenForm(client, e.consentCode(id, e.mcpQuery(client), mcpFactory)))
	access, _ = out["access_token"].(string)
	refresh, _ = out["refresh_token"].(string)
	if status != 200 || access == "" || refresh == "" {
		e.t.Fatalf("token: %d %v", status, out)
	}
	return access, refresh
}

func (e *env) mcpGrant(id string) auth.GrantRecord {
	e.t.Helper()
	for _, g := range e.grantRecords() {
		if g.ID == id {
			return g
		}
	}
	e.t.Fatalf("grant %s not stored", id)
	return auth.GrantRecord{}
}

func metadataHost(t *testing.T, docs map[string]func(id string) any) (*auth.ClientFetcher, func(path string) string) {
	t.Helper()
	var base string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		doc, ok := docs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc(base + r.URL.Path))
	}))
	t.Cleanup(ts.Close)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	base = fmt.Sprintf("https://example.com:%d", port)
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	return &auth.ClientFetcher{
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		Permit:  func(a netip.Addr) bool { return a.IsLoopback() },
		RootCAs: pool,
	}, func(path string) string { return base + path }
}

func clientDoc(name string) func(id string) any {
	return func(id string) any {
		return map[string]any{
			"client_id": id, "client_name": name, "redirect_uris": []string{mcpRedirect},
			"grant_types": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_method": "none",
		}
	}
}

func TestMCPMetadataAC1(t *testing.T) {
	e := newMCPEnv(t, nil)
	resp, body := e.get(auth.ServerMetadataPath, nil)
	var as map[string]any
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &as) != nil {
		t.Fatalf("AC1: %s %s", resp.Status, body)
	}
	if as["client_id_metadata_document_supported"] != true || as["registration_endpoint"] != e.ts.URL+"/oauth/register" {
		t.Errorf("AC1: authorization server metadata %v", as)
	}
	resp, body = e.get("/.well-known/oauth-protected-resource/mcp", nil)
	var pr struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		Scopes               []string `json:"scopes_supported"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &pr) != nil {
		t.Fatalf("AC1: %s %s", resp.Status, body)
	}
	if pr.Resource != e.ts.URL+"/mcp" || !slices.Equal(pr.AuthorizationServers, []string{e.ts.URL}) || !slices.Equal(pr.Scopes, []string{"satelle.read", "satelle.write"}) {
		t.Errorf("AC1: protected resource metadata %+v", pr)
	}
}

func TestMCPRegistrationAC2(t *testing.T) {
	e := newMCPEnv(t, nil)
	ok := map[string]any{"client_name": "Claude", "redirect_uris": []string{"https://claude.ai/api/mcp/auth_callback"}, "token_endpoint_auth_method": "none"}
	status, out := e.register("192.0.2.1", ok)
	if status != http.StatusCreated || out["token_endpoint_auth_method"] != "none" || out["client_name"] != "Claude" {
		t.Fatalf("AC2: registration: %d %v", status, out)
	}
	if gt, _ := out["grant_types"].([]any); len(gt) != 2 || gt[0] != "authorization_code" || gt[1] != "refresh_token" {
		t.Errorf("AC2: grant types %v", out["grant_types"])
	}
	for _, uri := range []string{"http://127.0.0.1/cb", "http://127.0.0.1:33418/callback", "http://[::1]:8080/cb", "http://localhost:3000/oauth", "https://client.example/cb?x=1"} {
		if status, out := e.register("192.0.2.2", map[string]any{"redirect_uris": []string{uri}}); status != http.StatusCreated {
			t.Errorf("AC2: redirect %q refused: %d %v", uri, status, out)
		}
	}
	refusals := map[string]map[string]any{
		"client secret":          {"redirect_uris": []string{mcpRedirect}, "client_secret": "s3cret"},
		"secret auth method":     {"redirect_uris": []string{mcpRedirect}, "token_endpoint_auth_method": "client_secret_basic"},
		"private key jwt":        {"redirect_uris": []string{mcpRedirect}, "token_endpoint_auth_method": "private_key_jwt"},
		"implicit grant":         {"redirect_uris": []string{mcpRedirect}, "grant_types": []string{"implicit"}},
		"client credentials":     {"redirect_uris": []string{mcpRedirect}, "grant_types": []string{"client_credentials"}},
		"device grant":           {"redirect_uris": []string{mcpRedirect}, "grant_types": []string{"urn:ietf:params:oauth:grant-type:device_code"}},
		"refresh only":           {"redirect_uris": []string{mcpRedirect}, "grant_types": []string{"refresh_token"}},
		"token response":         {"redirect_uris": []string{mcpRedirect}, "response_types": []string{"token"}},
		"http non-loopback":      {"redirect_uris": []string{"http://client.example/cb"}},
		"http other loopback ip": {"redirect_uris": []string{"http://127.0.0.2:5000/cb"}},
		"custom scheme":          {"redirect_uris": []string{"myapp://callback"}},
		"fragment":               {"redirect_uris": []string{"https://client.example/cb#f"}},
		"userinfo":               {"redirect_uris": []string{"https://user@client.example/cb"}},
		"relative":               {"redirect_uris": []string{"/cb"}},
		"wildcard host":          {"redirect_uris": []string{"https://*/cb"}},
		"wildcard subdomain":     {"redirect_uris": []string{"https://*.client.example/cb"}},
		"sub-delim host":         {"redirect_uris": []string{"https://a.example;sandbox/cb"}},
		"csp separator host":     {"redirect_uris": []string{"https://a.example,evil.example/cb"}},
		"empty port":             {"redirect_uris": []string{"https://client.example:/cb"}},
		"zero-padded port":       {"redirect_uris": []string{"https://client.example:0443/cb"}},
		"underscore host":        {"redirect_uris": []string{"https://a_b.example/cb"}},
		"no redirect":            {"client_name": "x"},
		"one bad of two":         {"redirect_uris": []string{mcpRedirect, "javascript:alert(1)"}},
	}
	n := 0
	for name, body := range refusals {
		n++
		if status, out := e.register(fmt.Sprintf("192.0.2.%d", 100+n), body); status != http.StatusBadRequest {
			t.Errorf("AC2: %s registered: %d %v", name, status, out)
		}
	}
	if status, _ := e.register("198.51.100.1", "not an object"); status != http.StatusBadRequest {
		t.Errorf("AC2: malformed body: %d", status)
	}
	for i := range auth.RegistrationsPerSource {
		if status, out := e.register("203.0.113.9", ok); status != http.StatusCreated {
			t.Fatalf("AC2: registration %d: %d %v", i, status, out)
		}
	}
	if status, _ := e.register("203.0.113.9", ok); status != http.StatusTooManyRequests {
		t.Errorf("AC2: registration past the per-source limit: %d", status)
	}
	if status, _ := e.register("203.0.113.10", ok); status != http.StatusCreated {
		t.Errorf("AC2: another source was limited too: %d", status)
	}
	client := e.registered("Lapsing")
	e.at(auth.ClientIdle + time.Minute)
	resp, _ := e.get(auth.AuthorizePath+"?"+e.mcpQuery(client).Encode(), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("AC2: a registration unused for 30 days still authorizes: %s", resp.Status)
	}
}

func TestMCPAuthorizeRefusalsAC5(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	cases := map[string]func(q url.Values){
		"unknown client":           func(q url.Values) { q.Set("client_id", auth.ClientPrefix+strings.Repeat("0", 32)) },
		"malformed client":         func(q url.Values) { q.Set("client_id", "not-a-client") },
		"http client url":          func(q url.Values) { q.Set("client_id", "http://client.example/meta.json") },
		"client url with query":    func(q url.Values) { q.Set("client_id", "https://client.example/meta.json?x=1") },
		"client url ip literal":    func(q url.Values) { q.Set("client_id", "https://127.0.0.1/meta.json") },
		"undeclared redirect":      func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:7778/callback") },
		"redirect trailing slash":  func(q url.Values) { q.Set("redirect_uri", mcpRedirect+"/") },
		"redirect with query":      func(q url.Values) { q.Set("redirect_uri", mcpRedirect+"?x=1") },
		"no redirect":              func(q url.Values) { q.Del("redirect_uri") },
		"no challenge":             func(q url.Values) { q.Del("code_challenge") },
		"plain challenge":          func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"no resource":              func(q url.Values) { q.Del("resource") },
		"resource /v1":             func(q url.Values) { q.Set("resource", e.ts.URL+"/v1") },
		"other resource":           func(q url.Values) { q.Set("resource", "https://other.example/mcp") },
		"response type token":      func(q url.Values) { q.Set("response_type", "token") },
		"unknown scope":            func(q url.Values) { q.Set("scope", "satelle.read admin") },
		"repeated redirect":        func(q url.Values) { q.Add("redirect_uri", mcpRedirect) },
		"repeated client":          func(q url.Values) { q.Add("client_id", client) },
		"client registered as cli": func(q url.Values) { q.Set("client_id", "satelle-cli") },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			before := e.iss.LastAuthorize()
			q := e.mcpQuery(client)
			edit(q)
			resp, body := e.get(auth.AuthorizePath+"?"+q.Encode(), nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("AC5: %s answered %s, want 400", name, resp.Status)
			}
			if loc := resp.Header.Get("Location"); loc != "" {
				t.Errorf("AC5: %s redirected to %q", name, loc)
			}
			if name != "client registered as cli" && (!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "Authorization refused")) {
				t.Errorf("AC5: %s did not answer an error page: %s", name, body)
			}
			if flowCookieOf(resp) != nil || e.iss.LastAuthorize().Encode() != before.Encode() {
				t.Errorf("AC5: %s started a sign-in", name)
			}
		})
	}
	resp, _ := e.get(auth.AuthorizePath+"?"+e.mcpQuery(client).Encode(), nil)
	if resp.StatusCode != http.StatusFound || flowCookieOf(resp) == nil {
		t.Errorf("AC5: a valid request did not start the sign-in: %s", resp.Status)
	}
}

func TestMCPConsentAC6(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude <Desktop>")
	q := e.mcpQuery(client)
	page, session := e.toConsent(carol, q)
	_, body := e.consentForm(page, session, "allow")
	for _, want := range []string{"Claude &lt;Desktop&gt;", "(unverified)", "127.0.0.1:7777", `name="factory" value="lab"`, "satelle.read", "satelle.write", client} {
		if !strings.Contains(body, want) {
			t.Errorf("AC6: consent page lacks %q:\n%s", want, body)
		}
	}
	if resp, _ := e.get(page, nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC6: consent page without the session: %s", resp.Status)
	}
	if resp, _ := e.get(page, nil, e.session(alice)); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("AC6: consent page in another browser session: %s", resp.Status)
	}
	form, _ := e.consentForm(page, session, "allow", mcpFactory)
	_, opened := e.open(session, page)
	codes := func() int { return e.count("codes") }
	before := codes()
	for name, try := range map[string]func() (*http.Response, string){
		"no origin": func() (*http.Response, string) { return e.post(auth.ConsentPath, session, "", form) },
		"cross origin": func() (*http.Response, string) {
			return e.post(auth.ConsentPath, session, "https://evil.example", form)
		},
		"no session": func() (*http.Response, string) {
			sent := e.browser(nil).Submit(opened, auth.ConsentPath, form)
			return sent.Response(), sent.Body
		},
		"wrong csrf": func() (*http.Response, string) {
			f := cloneForm(form)
			f.Set("csrf", "x")
			return e.submit(session, page, auth.ConsentPath, f)
		},
		"other session": func() (*http.Response, string) {
			sent := e.browser(e.session(alice)).Submit(opened, auth.ConsentPath, form)
			return sent.Response(), sent.Body
		},
	} {
		if resp, _ := try(); resp.StatusCode < 400 || resp.Header.Get("Location") != "" {
			t.Errorf("AC6: %s acted: %s %q", name, resp.Status, resp.Header.Get("Location"))
		}
	}
	none := cloneForm(form)
	none.Del("factory")
	if resp, _ := e.submit(session, page, auth.ConsentPath, none); resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" {
		t.Errorf("AC6: a POST ticking no factory: %s %q", resp.Status, resp.Header.Get("Location"))
	}
	if codes() != before {
		t.Errorf("AC6: a refused consent issued a code")
	}
	if sent := e.browser(session).Submit(opened, auth.ConsentPath, form); sent.Status != http.StatusBadRequest {
		t.Errorf("AC6: a spent consent acted again: %d", sent.Status)
	}

	page, session = e.toConsent(carol, q)
	form, _ = e.consentForm(page, session, "allow", mcpFactory, "elsewhere")
	if resp, _ := e.submit(session, page, auth.ConsentPath, form); resp.StatusCode != http.StatusBadRequest || codes() != before {
		t.Errorf("AC6: a POST ticking a factory the account is not bound in: %s", resp.Status)
	}

	page, session = e.toConsent(carol, q)
	form, _ = e.consentForm(page, session, "deny")
	resp, _ := e.submit(session, page, auth.ConsentPath, form)
	back, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || back.Query().Get("error") != "access_denied" || back.Query().Get("code") != "" || codes() != before {
		t.Errorf("AC6: deny: %s %q", resp.Status, resp.Header.Get("Location"))
	}

	page, session = e.toConsent(carol, q)
	form, _ = e.consentForm(page, session, "allow", mcpFactory)
	b, stale := e.open(session, page)
	e.offset.Store(int64(auth.ConsentTTL + time.Second))
	if sent := b.Submit(stale, auth.ConsentPath, form); sent.Status != http.StatusBadRequest || codes() != before {
		t.Errorf("AC6: a consent older than 10 minutes acted: %d", sent.Status)
	}
	e.offset.Store(0)

	page, session = e.toConsent(carol, q)
	form, _ = e.consentForm(page, session, "allow", mcpFactory)
	if resp, _ := e.get(page, nil, session); !strings.Contains(resp.Header.Get("Content-Security-Policy"), "form-action 'self' http://127.0.0.1:7777") {
		t.Errorf("AC6: the consent form may not lead back to the client: %q", resp.Header.Get("Content-Security-Policy"))
	}
	resp, _ = e.submit(session, page, auth.ConsentPath, form)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "code=") {
		t.Errorf("AC6: consent: %s", resp.Status)
	}
}

func cloneForm(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = slices.Clone(vs)
	}
	return out
}

func TestMCPTokensAC7(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	code := e.consentCode(carol, e.mcpQuery(client), mcpFactory)
	noResource := e.mcpTokenForm(client, code)
	noResource.Del("resource")
	if status, out := e.redeem(noResource); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC7: a code redeemed without resource: %d %v", status, out)
	}
	q := e.mcpQuery(client)
	q.Set("scope", "satelle.read")
	code = e.consentCode(carol, q, mcpFactory)
	other := e.mcpTokenForm(client, code)
	other.Set("resource", e.ts.URL+"/v1")
	if status, out := e.redeem(other); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC7: a code redeemed for /v1: %d %v", status, out)
	}
	code = e.consentCode(carol, q, mcpFactory)
	status, out := e.redeem(e.mcpTokenForm(client, code))
	access, _ := out["access_token"].(string)
	refresh, _ := out["refresh_token"].(string)
	if status != 200 || !hubtoken.Looks(access) || !strings.HasPrefix(refresh, auth.RefreshPrefix) || out["expires_in"] != float64(600) || out["scope"] != "satelle.read" {
		t.Fatalf("AC7: token: %d %v", status, out)
	}
	if c, lives := signedClaims(t, access); c.Kind != auth.KindMCP || lives != hubtoken.TTL || !slices.Equal(c.Factories, []string{mcpFactory}) || c.Scope != "satelle.read" {
		t.Fatalf("AC7: the signed MCP token's claims %+v (lives %s)", c, lives)
	}
	g, account, err := e.srv.Store.MCPAccess(access)
	if err != nil || account != auth.AccountKey(namespace, carol.Subject) || g.Kind != auth.KindMCP || g.Account != auth.AccountKey(namespace, carol.Subject) ||
		g.ClientID != client || g.ClientName != "Claude" || !slices.Equal(g.Factories, []string{mcpFactory}) || g.Scope != "satelle.read" {
		t.Fatalf("AC7: grant %+v as %q: %v", g, account, err)
	}
	if status, _ := e.bearer("/v1/whoami", access); status != http.StatusUnauthorized {
		t.Errorf("AC7: an MCP token was accepted at /v1: %d", status)
	}

	for name, edit := range map[string]func(url.Values){
		"no resource":    func(f url.Values) { f.Del("resource") },
		"resource /v1":   func(f url.Values) { f.Set("resource", e.ts.URL+"/v1") },
		"wider scope":    func(f url.Values) { f.Set("scope", "satelle.read satelle.write") },
		"other client":   func(f url.Values) { f.Set("client_id", e.registered("Other")) },
		"satelle-cli":    func(f url.Values) { f.Set("client_id", "satelle-cli"); f.Set("resource", e.ts.URL+"/v1") },
		"no client":      func(f url.Values) { f.Del("client_id") },
		"unknown client": func(f url.Values) { f.Set("client_id", auth.ClientPrefix+strings.Repeat("1", 32)) },
		"other scope":    func(f url.Values) { f.Set("scope", "satelle.write") },
	} {
		f := e.mcpRefreshForm(client, refresh)
		edit(f)
		if status, out := e.redeem(f); status == 200 {
			t.Errorf("AC7: refresh with %s: %d %v", name, status, out)
		}
	}
	f := e.mcpRefreshForm(client, refresh)
	f.Set("scope", "satelle.read")
	status, out = e.redeem(f)
	next, _ := out["refresh_token"].(string)
	if status != 200 || next == "" || next == refresh || out["scope"] != "satelle.read" {
		t.Fatalf("AC7: refusals spent the refresh token, or it did not rotate: %d %v", status, out)
	}
	if after := e.mcpGrant(g.ID); !slices.Equal(after.Factories, g.Factories) || after.Scope != g.Scope || after.ClientID != client {
		t.Errorf("AC7: a refresh changed the grant: %+v", after)
	}
	if status, out := e.redeem(e.mcpRefreshForm(client, refresh)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC7: a rotated refresh token redeemed again: %d %v", status, out)
	}
	_, refresh = e.mcpPair(carol, client)
	e.at(auth.RefreshIdle + time.Minute)
	if status, out := e.redeem(e.mcpRefreshForm(client, refresh)); status != 400 {
		t.Errorf("AC7: a refresh token unused for 30 days redeemed: %d %v", status, out)
	}
}

func TestMCPLeavesCLIFlowAC7(t *testing.T) {
	e := newMCPEnv(t, nil)
	access, refresh := e.pair(bob)
	if status, rep := e.bearer("/v1/whoami", access); status != 200 || rep.Identity == nil || rep.Identity.Principal != "bob" {
		t.Fatalf("AC7: CLI token at /v1: %d %+v", status, rep)
	}
	client := e.registered("Claude")
	if status, out := e.redeem(e.mcpRefreshForm(client, refresh)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC7: a CLI refresh token refreshed for an MCP client: %d %v", status, out)
	}
	if status, _ := e.redeem(e.refreshForm(refresh)); status != 200 {
		t.Errorf("AC7: the refusal spent the CLI refresh token: %d", status)
	}
	_, mcpRefresh := e.mcpPair(carol, client)
	if status, out := e.redeem(e.refreshForm(mcpRefresh)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC7: an MCP refresh token refreshed as satelle-cli: %d %v", status, out)
	}
}

func TestMCPGrantsAC8(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	e.mcpPair(carol, client)
	carolAcct := auth.AccountKey(namespace, carol.Subject)
	shared, err := e.srv.Store.IssueMCPGrant(carolAcct, client, "Claude", []string{mcpFactory, "other"}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := e.srv.Store.IssueMCPGrant(carolAcct, client, "Claude", []string{"other"}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	bobToken, _ := e.accessToken(bob)
	carolToken, _ := e.accessToken(carol)
	ctx := context.Background()
	mcpOf := func(gs []hub.GrantInfo) []hub.GrantInfo {
		return slices.DeleteFunc(gs, func(g hub.GrantInfo) bool { return g.Kind != hub.KindMCP })
	}
	owner, err := e.client(bobToken).ListGrants(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ownerMCP := mcpOf(owner)
	if len(ownerMCP) != 2 || slices.ContainsFunc(ownerMCP, func(g hub.GrantInfo) bool { return g.ID == elsewhere.Grant.ID }) {
		t.Fatalf("AC8: the owner sees %+v, want carol's two grants naming lab", ownerMCP)
	}
	for _, g := range ownerMCP {
		if g.ClientName != "Claude" || g.ClientID != client || !slices.Contains(g.Factories, mcpFactory) || g.Scope == "" || g.Principal != "carol" {
			t.Errorf("AC8: listed %+v", g)
		}
	}
	if own, err := e.client(carolToken).ListGrants(ctx); err != nil || slices.ContainsFunc(own, func(g hub.GrantInfo) bool { return g.Principal != "carol" }) || len(mcpOf(own)) != 2 {
		t.Errorf("AC8: carol sees %+v %v", own, err)
	}
	if _, err := e.client(bobToken).RevokeGrant(ctx, shared.Grant.ID); err != nil {
		t.Fatal(err)
	}
	if g := e.mcpGrant(shared.Grant.ID); !slices.Equal(g.Factories, []string{"other"}) {
		t.Errorf("AC8: the owner's removal left %v, want [other]", g.Factories)
	}
	if _, _, err := e.srv.Store.MCPAccess(shared.AccessToken); err != nil {
		t.Errorf("AC8: the grant keeping G was ended: %v", err)
	}
	both, err := e.srv.Store.IssueMCPGrant(carolAcct, client, "Claude", []string{mcpFactory, "other"}, "satelle.read satelle.write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.client(carolToken).RevokeGrant(ctx, both.Grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.srv.Store.MCPAccess(both.AccessToken); err == nil {
		t.Error("AC8: a person's rm of their own grant left it live")
	}
	revoked, err := e.srv.Store.RevokedGrants()
	if err != nil || len(revoked) != 1 {
		t.Fatalf("AC8: revoked records %+v %v", revoked, err)
	}
	if r := revoked[0]; r.ID != both.Grant.ID || r.Account != carolAcct || r.ClientID != client || r.ClientName != "Claude" ||
		!slices.Equal(r.Factories, []string{mcpFactory, "other"}) || r.Scope != "satelle.read satelle.write" || r.Created.IsZero() || r.Revoked.IsZero() {
		t.Errorf("AC8: revoked record %+v", r)
	}

	session := e.session(carol)
	resp, body := e.get(auth.ConnectionsPath, nil, session)
	if resp.StatusCode != 200 || !strings.Contains(body, "AI client") || !strings.Contains(body, "<td>Claude</td>") || !strings.Contains(body, "<td>lab</td>") || !strings.Contains(body, "satelle.read satelle.write") {
		t.Fatalf("AC8: connections page: %s\n%s", resp.Status, body)
	}
	target := e.grantRecords()
	i := slices.IndexFunc(target, func(g auth.GrantRecord) bool {
		return g.Kind == auth.KindMCP && slices.Equal(g.Factories, []string{mcpFactory})
	})
	if i < 0 {
		t.Fatal("AC8: carol's consented grant is gone")
	}
	revoke := auth.ConnectionsPath + "?revoke=" + target[i].ID
	csrf := e.pageCSRF(revoke, session)
	form := url.Values{"csrf": {csrf}, "grant": {target[i].ID}}
	if resp, _ := e.post(auth.ConnectionsPath, session, "", form); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC8: revoke without Origin: %s", resp.Status)
	}
	if resp, _ := e.submit(session, revoke, auth.ConnectionsPath, url.Values{"csrf": {"x"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC8: revoke with a wrong CSRF token: %s", resp.Status)
	}
	if resp, _ := e.submit(session, revoke, auth.ConnectionsPath, nil); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("AC8: revoke: %s", resp.Status)
	}
	if slices.ContainsFunc(e.grantRecords(), func(g auth.GrantRecord) bool { return g.ID == target[i].ID }) {
		t.Error("AC8: the revoked connection is still a grant")
	}
	if revoked, _ := e.srv.Store.RevokedGrants(); len(revoked) != 2 {
		t.Errorf("AC8: revoking at /account/connections kept no record: %+v", revoked)
	}
}

func TestMCPAgentAccountAC9(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	page, session := e.toConsent(dave, e.mcpQuery(client))
	form, body := e.consentForm(page, session, "allow", mcpFactory)
	if strings.Contains(body, `name="factory"`) || !strings.Contains(body, "bound in no factory") {
		t.Errorf("AC9: an agent's account was offered a factory:\n%s", body)
	}
	before := e.count("codes")
	if resp, _ := e.submit(session, page, auth.ConsentPath, form); resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" || e.count("codes") != before {
		t.Errorf("AC9: consent for an agent's account: %s %q", resp.Status, resp.Header.Get("Location"))
	}
	if slices.ContainsFunc(e.grantRecords(), func(g auth.GrantRecord) bool { return g.Kind == auth.KindMCP }) {
		t.Error("AC9: an MCP grant was made for an agent's account")
	}
}

func TestMCPScriptedClientAC10(t *testing.T) {
	fetcher, docURL := metadataHost(t, map[string]func(string) any{"/client.json": clientDoc("Scripted by document")})
	e := newMCPEnv(t, func(c *server.Config) { c.Clients = fetcher })
	for _, way := range []struct{ name, client, label string }{
		{"registration", e.registered("Scripted by registration"), "Scripted by registration"},
		{"metadata document", docURL("/client.json"), "Scripted by document"},
	} {
		t.Run(way.name, func(t *testing.T) {
			resp, _ := e.get(auth.AuthorizePath+"?"+e.mcpQuery(way.client).Encode(), nil)
			if resp.StatusCode != http.StatusFound {
				t.Fatalf("AC10: authorize: %s\n%s", resp.Status, e.logs.String())
			}
			page, session := e.toConsent(carol, e.mcpQuery(way.client))
			form, body := e.consentForm(page, session, "allow", mcpFactory)
			if !strings.Contains(body, way.label) {
				t.Errorf("AC10: consent does not name %q", way.label)
			}
			resp, _ = e.submit(session, page, auth.ConsentPath, form)
			back, _ := url.Parse(resp.Header.Get("Location"))
			if resp.StatusCode != http.StatusSeeOther || back.Query().Get("code") == "" {
				t.Fatalf("AC10: consent: %s", resp.Status)
			}
			status, out := e.redeem(e.mcpTokenForm(way.client, back.Query().Get("code")))
			refresh, _ := out["refresh_token"].(string)
			if status != 200 || refresh == "" || out["scope"] != "satelle.read satelle.write" {
				t.Fatalf("AC10: token: %d %v", status, out)
			}
			status, out = e.redeem(e.mcpRefreshForm(way.client, refresh))
			access, _ := out["access_token"].(string)
			if status != 200 || access == "" {
				t.Fatalf("AC10: refresh: %d %v", status, out)
			}
			g, account, err := e.srv.Store.MCPAccess(access)
			if err != nil || account != auth.AccountKey(namespace, carol.Subject) || g.ClientID != way.client || g.ClientName != way.label || !slices.Equal(g.Factories, []string{mcpFactory}) {
				t.Errorf("AC10: grant %+v %q %v", g, account, err)
			}
		})
	}
}
