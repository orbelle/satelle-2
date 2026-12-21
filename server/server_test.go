package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const (
	clientID     = "satelle-server-test"
	clientSecret = "fixture-client-secret"
	namespace    = "fixture"
)

// syncBuffer collects log lines from handler goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// volume makes a hub volume whose ledger holds bob as a person with role
// owner, carol as a person without it, and the agent principal worker.
func volume(t *testing.T) string {
	t.Helper()
	data := t.TempDir()
	f, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	return data
}

type env struct {
	t       *testing.T
	data    string
	iss     *oidctest.Issuer
	ts      *httptest.Server
	srv     *server.Server
	logs    *syncBuffer
	offset  atomic.Int64 // added to the sign-in clock
	clock   atomic.Int64 // added to the token store's clock (e.at)
	handler atomic.Pointer[http.Handler]
}

// newEnv serves satelle-server on data against a fixture issuer. cfg edits
// the configuration before it starts.
func newEnv(t *testing.T, data string, cfg func(*server.Config)) *env {
	t.Helper()
	return newEnvWith(t, data, oidctest.New(t, clientID, clientSecret), cfg)
}

// newEnvWith is newEnv against the fixture issuer iss.
func newEnvWith(t *testing.T, data string, iss *oidctest.Issuer, cfg func(*server.Config)) *env {
	t.Helper()
	e := &env{t: t, data: data, logs: &syncBuffer{}}
	e.iss = iss
	e.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*e.handler.Load()).ServeHTTP(w, r)
	}))
	t.Cleanup(e.ts.Close)
	srv, err := e.start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.use(srv)
	return e
}

func (e *env) config() server.Config {
	return server.Config{
		Data: e.data, BaseURL: e.ts.URL, Issuer: e.iss.URL, ClientID: clientID, ClientSecret: clientSecret,
		Namespace: namespace, OwnerEmail: "bob@example.com", OwnerPrincipal: "bob",
		Log: log.New(e.logs, "", 0), TokenSigningKey: testSigningKey,
	}
}

func (e *env) start(edit func(*server.Config)) (*server.Server, error) {
	c := e.config()
	if edit != nil {
		edit(&c)
	}
	return server.New(c)
}

func (e *env) use(srv *server.Server) {
	srv.SignIn.Now = func() time.Time { return time.Now().Add(time.Duration(e.offset.Load())) }
	srv.Store.Now = func() time.Time { return time.Now().Add(time.Duration(e.clock.Load())) }
	e.srv = srv
	var h http.Handler = srv
	e.handler.Store(&h)
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (e *env) do(req *http.Request) *http.Response {
	e.t.Helper()
	resp, err := noRedirect.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *env) get(path string, header map[string]string, cookies ...*http.Cookie) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.ts.URL+path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp := e.do(req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func flowCookieOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if auth.IsFlowCookie(c.Name) && c.Value != "" {
			return c
		}
	}
	return nil
}

func cookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// begin starts a sign-in as id: it returns the provider's redirect back to
// the callback (a path and query on satelle-server) and the flow cookie.
func (e *env) begin(id oidctest.Identity) (string, *http.Cookie) {
	e.t.Helper()
	e.iss.SignIn(id)
	resp, _ := e.get(auth.LoginPath, nil)
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("login: %s", resp.Status)
	}
	flow := flowCookieOf(resp)
	if flow == nil {
		e.t.Fatal("login set no flow cookie")
	}
	req, _ := http.NewRequest("GET", resp.Header.Get("Location"), nil)
	back := e.do(req)
	back.Body.Close()
	if back.StatusCode != http.StatusFound {
		e.t.Fatalf("authorize: %s", back.Status)
	}
	u, err := url.Parse(back.Header.Get("Location"))
	if err != nil || u.Path != auth.CallbackPath {
		e.t.Fatalf("authorize redirected to %q", back.Header.Get("Location"))
	}
	return u.RequestURI(), flow
}

// signIn completes a sign-in as id and returns the callback's response.
func (e *env) signIn(id oidctest.Identity) *http.Response {
	e.t.Helper()
	callback, flow := e.begin(id)
	resp, _ := e.get(callback, nil, flow)
	return resp
}

func (e *env) count(dir string) int {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.data, "auth", dir))
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, x := range entries {
		if strings.HasSuffix(x.Name(), ".json") {
			n++
		}
	}
	return n
}

func (e *env) bearer(path, token string) (int, hub.Reply) {
	e.t.Helper()
	resp, body := e.get(path, map[string]string{"Authorization": "Bearer " + token})
	var rep hub.Reply
	_ = json.Unmarshal([]byte(body), &rep)
	return resp.StatusCode, rep
}

var bob = oidctest.Identity{Subject: "sub-bob", Email: "Bob@Example.com", EmailVerified: true}

// AC1: GET / and GET /healthz without authentication; no bearer or access
// token ever appears in a log line.
func TestLandingHealthzAndLogs(t *testing.T) {
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	fileToken, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, func(c *server.Config) { c.TokenFiles = true })

	resp, body := e.get("/", nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("AC1: GET / = %s %s", resp.Status, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, `<a href="/sign-in">Sign in</a>`) {
		t.Fatalf("AC1: landing page has no sign-in link:\n%s", body)
	}
	resp, body = e.get("/healthz", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("AC1: GET /healthz = %s %q", resp.Status, body)
	}
	for _, h := range []string{"Satelle-Hub", "Satelle-Protocol"} {
		if v := resp.Header.Get(h); v != "" {
			t.Errorf("AC1: /healthz carries %s: %s", h, v)
		}
	}

	// Exercise every path a secret passes through, failures included.
	if r := e.signIn(bob); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in: %s", r.Status)
	}
	session := ""
	e.iss.SignIn(bob)
	callback, flow := e.begin(bob)
	r, _ := e.get(callback, nil, flow)
	if c := cookie(r, auth.SessionCookie); c != nil {
		session = c.Value
	}
	r, _ = e.get(callback, nil, flow) // replay, refused
	if r.StatusCode != 400 {
		t.Fatalf("replay: %s", r.Status)
	}
	signInToken, err := e.srv.Store.IssueToken(auth.AccountKey(namespace, bob.Subject), "person", auth.AccessTTL)
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := e.srv.Store.IssueToken(auth.AccountKey(namespace, "nobody"), "person", auth.AccessTTL)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{fileToken, signInToken, stranger, auth.AccessPrefix + strings.Repeat("0", 64), "garbage"} {
		e.bearer("/v1/snapshot", tok)
		e.bearer("/v1/events?after=0", tok)
	}
	callbackQuery, _ := url.Parse(callback)
	logs := e.logs.String()
	if logs == "" {
		t.Fatal("expected sign-in log lines")
	}
	for name, secret := range map[string]string{
		"token file bearer":     fileToken,
		"sign-in access token":  signInToken,
		"unbound access token":  stranger,
		"browser session":       session,
		"provider access token": "provider-access",
		"client secret":         clientSecret,
		"authorization code":    callbackQuery.Query().Get("code"),
		"flow cookie":           flow.Value,
	} {
		if secret != "" && strings.Contains(logs, secret) {
			t.Errorf("AC1: the %s appears in the log:\n%s", name, logs)
		}
	}
}

// AC2: the flow cookie and authorization request, and every refused
// callback: a bad ID token, or a bad state (refused before the code is
// exchanged). No browser session or binding results.
func TestCallbackRefusals(t *testing.T) {
	e := newEnv(t, volume(t), nil)

	resp, _ := e.get(auth.LoginPath, nil)
	flow := flowCookieOf(resp)
	if flow == nil || !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/auth/callback" {
		t.Fatalf("AC2: flow cookie %+v", flow)
	}
	if flow.MaxAge <= 0 || flow.MaxAge > 600 {
		t.Errorf("AC2: flow cookie lives %ds, want at most 10 minutes", flow.MaxAge)
	}
	u, _ := url.Parse(resp.Header.Get("Location"))
	q := u.Query()
	for k, want := range map[string]string{"response_type": "code", "client_id": clientID, "max_age": "0", "code_challenge_method": "S256", "redirect_uri": e.ts.URL + "/auth/callback"} {
		if q.Get(k) != want {
			t.Errorf("AC2: authorize %s = %q, want %q", k, q.Get(k), want)
		}
	}
	if len(q.Get("state")) < 40 || q.Get("code_challenge") == "" || q.Get("nonce") == "" {
		t.Errorf("AC2: authorize request lacks a random state, challenge or nonce: %v", q)
	}
	if !strings.HasPrefix(flow.Value, q.Get("state")+".") {
		t.Error("AC2: the flow cookie does not hold the state")
	}

	noSignIn := func(t *testing.T, r *http.Response, logsBefore int, reason string) {
		t.Helper()
		if logs := e.logs.String()[logsBefore:]; !strings.Contains(logs, "sign-in refused: ") || !strings.Contains(logs, reason) {
			t.Errorf("AC2: refused for another reason than %q:\n%s", reason, logs)
		}
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("AC2: callback answered %s, want 400", r.Status)
		}
		if c := cookie(r, auth.SessionCookie); c != nil && c.Value != "" {
			t.Error("AC2: a refused callback set a session cookie")
		}
		if n := e.count("sessions"); n != 0 {
			t.Errorf("AC2: %d browser sessions after a refused callback", n)
		}
		if n := e.count("bindings"); n != 0 {
			t.Errorf("AC2: %d bindings after a refused callback", n)
		}
	}

	tokenCases := []struct {
		name, reason string
		alg          string
		claims       func(map[string]any)
		forge        bool
	}{
		{name: "wrong issuer", reason: "id token issuer", claims: func(c map[string]any) { c["iss"] = "https://evil.example" }},
		{name: "wrong audience", reason: "audience is not this client", claims: func(c map[string]any) { c["aud"] = "another-client" }},
		{name: "extra audience without azp", reason: "azp is not this client", claims: func(c map[string]any) { c["aud"] = []string{clientID, "another-client"} }},
		{name: "bad signature", reason: "signature invalid", forge: true},
		{name: "alg RS384", reason: `alg "RS384"`, alg: "RS384"},
		{name: "alg HS256", reason: `alg "HS256"`, alg: "HS256"},
		{name: "alg none", reason: `alg "none"`, alg: "none"},
		{name: "expired", reason: "id token expired", claims: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }},
		{name: "auth_time before sign-in", reason: "auth_time is before the sign-in started", claims: func(c map[string]any) { c["auth_time"] = time.Now().Add(-time.Hour).Unix() }},
		{name: "no auth_time", reason: "no auth_time", claims: func(c map[string]any) { delete(c, "auth_time") }},
		{name: "wrong nonce", reason: "nonce mismatch", claims: func(c map[string]any) { c["nonce"] = "other" }},
	}
	t.Run("ES256 accepted", func(t *testing.T) {
		e.iss.Tamper("ES256", nil, false)
		defer e.iss.Tamper("", nil, false)
		r := e.signIn(oidctest.Identity{Subject: "sub-es", Email: "es@example.com", EmailVerified: true})
		if r.StatusCode != http.StatusSeeOther {
			t.Fatalf("AC2: an ES256 ID token was refused: %s\n%s", r.Status, e.logs.String())
		}
		// Clear its session so the refusals below count from zero.
		if err := os.RemoveAll(filepath.Join(e.data, "auth", "sessions")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(e.data, "auth", "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	for _, tc := range tokenCases {
		t.Run(tc.name, func(t *testing.T) {
			e.iss.Tamper(tc.alg, tc.claims, tc.forge)
			defer e.iss.Tamper("", nil, false)
			before := len(e.logs.String())
			noSignIn(t, e.signIn(bob), before, tc.reason)
		})
	}

	stateCases := []struct {
		name, reason string
		run          func() *http.Response
	}{
		{"missing state", "missing state", func() *http.Response {
			callback, flow := e.begin(bob)
			u, _ := url.Parse(callback)
			q := u.Query()
			q.Del("state")
			r, _ := e.get(u.Path+"?"+q.Encode(), nil, flow)
			return r
		}},
		{"no flow cookie", "missing flow cookie", func() *http.Response {
			callback, _ := e.begin(bob)
			r, _ := e.get(callback, nil)
			return r
		}},
		{"state differs from the flow cookie", "state differs from the flow cookie", func() *http.Response {
			_, flowA := e.begin(bob)
			callbackB, _ := e.begin(bob)
			u, _ := url.Parse(callbackB)
			r, _ := e.get(callbackB, nil, &http.Cookie{Name: auth.FlowCookieName(u.Query().Get("state")), Value: flowA.Value})
			return r
		}},
		{"expired state", "expired state", func() *http.Response {
			callback, flow := e.begin(bob)
			e.offset.Store(int64(11 * time.Minute))
			defer e.offset.Store(0)
			r, _ := e.get(callback, nil, flow)
			return r
		}},
		{"unknown state", "unknown or already used state", func() *http.Response {
			callback, _ := e.begin(bob)
			forged := &http.Cookie{Name: auth.FlowCookieName("forged"), Value: "forged.verifier"}
			u, _ := url.Parse(callback)
			q := u.Query()
			q.Set("state", "forged")
			r, _ := e.get(u.Path+"?"+q.Encode(), nil, forged)
			return r
		}},
	}
	for _, tc := range stateCases {
		t.Run(tc.name, func(t *testing.T) {
			before, logs := e.iss.TokenCalls(), len(e.logs.String())
			r := tc.run()
			if after := e.iss.TokenCalls(); after != before {
				t.Errorf("AC2: the code was exchanged (%d token calls) before the state was refused", after-before)
			}
			noSignIn(t, r, logs, tc.reason)
		})
	}

	// A state already used: the first callback succeeds, its replay fails
	// before any exchange.
	t.Run("state already used", func(t *testing.T) {
		callback, flow := e.begin(oidctest.Identity{Subject: "sub-x", Email: "x@example.com", EmailVerified: true})
		first, _ := e.get(callback, nil, flow)
		if first.StatusCode != http.StatusSeeOther {
			t.Fatalf("first callback: %s", first.Status)
		}
		sessions, before, logs := e.count("sessions"), e.iss.TokenCalls(), len(e.logs.String())
		r, _ := e.get(callback, nil, flow)
		if !strings.Contains(e.logs.String()[logs:], "unknown or already used state") {
			t.Errorf("AC2: replay refused for another reason:\n%s", e.logs.String()[logs:])
		}
		if r.StatusCode != http.StatusBadRequest || e.iss.TokenCalls() != before || e.count("sessions") != sessions {
			t.Errorf("AC2: replayed state: %s, %d token calls, %d sessions", r.Status, e.iss.TokenCalls()-before, e.count("sessions")-sessions)
		}
	})
}

// AC3: owner binding, fail closed.
func TestOwnerBinding(t *testing.T) {
	t.Run("refuses to start without owner settings", func(t *testing.T) {
		e := newEnv(t, volume(t), nil)
		for _, edit := range []func(*server.Config){
			func(c *server.Config) { c.OwnerEmail = "" },
			func(c *server.Config) { c.OwnerPrincipal = "" },
			func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "", "" },
		} {
			if _, err := e.start(edit); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_OWNER_EMAIL") {
				t.Errorf("AC3: started with an owner setting empty and no owner bound: %v", err)
			}
		}
	})

	for _, principal := range []string{"carol", "worker", "nobody"} {
		t.Run("principal "+principal+" is not a person owner", func(t *testing.T) {
			e := newEnv(t, volume(t), func(c *server.Config) { c.OwnerPrincipal = principal })
			if r := e.signIn(bob); r.StatusCode != http.StatusSeeOther {
				t.Fatalf("sign-in: %s", r.Status)
			}
			if n := e.count("bindings"); n != 0 {
				t.Errorf("AC3: %d bindings for owner principal %s", n, principal)
			}
			if !strings.Contains(e.logs.String(), `owner binding refused: principal "`+principal+`" is not a person with role owner on the ledger`) {
				t.Errorf("AC3: refusal not logged:\n%s", e.logs.String())
			}
		})
	}

	t.Run("binds the verified owner email once", func(t *testing.T) {
		data := volume(t)
		e := newEnv(t, data, nil)
		r := e.signIn(bob)
		if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/f" {
			t.Fatalf("AC3: sign-in: %s to %q", r.Status, r.Header.Get("Location"))
		}
		session := cookie(r, auth.SessionCookie)
		if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteLaxMode || session.Value == "" {
			t.Fatalf("AC3: session cookie %+v", session)
		}
		key := auth.AccountKey(namespace, bob.Subject)
		b, ok, err := e.srv.Store.Binding(key)
		if err != nil || !ok || b.Principal != "bob" || !b.Owner {
			t.Fatalf("AC3: binding %+v %v %v", b, ok, err)
		}
		if _, err := os.Stat(filepath.Join(data, "auth", "bindings", key+".json")); err != nil {
			t.Errorf("AC3: binding not under /data/auth/: %v", err)
		}
		// Never replicated into the ledger.
		state, err := os.ReadFile(filepath.Join(data, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{"sub-bob", "example.com", "Example.com", key} {
			if bytes.Contains(state, []byte(leak)) {
				t.Errorf("AC3: the ledger holds %q", leak)
			}
		}
		if p := e.boundPrincipal(session); p != "bob" {
			t.Errorf("AC3: the session is bound to %q, not bob", p)
		}

		// Restart with other owner settings: once bob is bound nobody else
		// binds, and empty settings no longer refuse.
		f, err := factory.Open(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"owner"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.start(func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "", "" }); err != nil {
			t.Fatalf("AC3: refused to start with an owner bound: %v", err)
		}
		srv, err := e.start(func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "alice@example.com", "alice" })
		if err != nil {
			t.Fatal(err)
		}
		e.use(srv)
		if r := e.signIn(oidctest.Identity{Subject: "sub-alice", Email: "alice@example.com", EmailVerified: true}); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("sign-in: %s", r.Status)
		}
		all, err := e.srv.Store.Bindings()
		if err != nil || len(all) != 1 || all[0].Principal != "bob" {
			t.Errorf("AC3: bindings after changing the owner settings: %+v %v", all, err)
		}
	})
}

// AC4: no binding for another account or an unverified owner email, and
// an unbound account's bearer reads nothing.
func TestUnboundAccounts(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	others := []oidctest.Identity{
		{Subject: "sub-alice", Email: "alice@example.com", EmailVerified: true},
		{Subject: "sub-unverified", Email: "bob@example.com", EmailVerified: false},
	}
	for _, id := range others {
		if r := e.signIn(id); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("sign-in %s: %s", id.Subject, r.Status)
		}
		if n := e.count("bindings"); n != 0 {
			t.Fatalf("AC4: %s was bound", id.Subject)
		}
		token, err := e.srv.Store.IssueToken(auth.AccountKey(namespace, id.Subject), "person", auth.AccessTTL)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := e.get("/v1/snapshot", map[string]string{"Authorization": "Bearer " + token})
		var rep hub.Reply
		if err := json.Unmarshal([]byte(body), &rep); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 403 || rep.Error != "not a member of this factory" {
			t.Errorf("AC4: %s /v1/snapshot = %s %q", id.Subject, resp.Status, rep.Error)
		}
		if rep.State != nil || rep.Events != nil || rep.Principal != "" || rep.Position != (hub.Position{}) || resp.Header.Get("Satelle-Hub") != "" {
			t.Errorf("AC4: %s read ledger data: %s", id.Subject, body)
		}
	}
}

// AC5: hashed sign-in tokens authenticate through hub.Authenticator; token
// files only with --token-files.
func TestTokenFilesAndSignInTokens(t *testing.T) {
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	fileToken, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, func(c *server.Config) { c.TokenFiles = true })
	if r := e.signIn(bob); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in: %s", r.Status)
	}
	signInToken, err := e.srv.Store.IssueToken(auth.AccountKey(namespace, bob.Subject), "person", auth.AccessTTL)
	if err != nil {
		t.Fatal(err)
	}
	// Stored only as its SHA-256 digest.
	err = filepath.WalkDir(filepath.Join(data, "auth"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && (bytes.Contains(raw, []byte(signInToken)) || strings.Contains(path, signInToken)) {
			t.Errorf("AC5: %s holds the bearer", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// sto_3491dfaf AC10: a token file is never accepted on /v1; with
	// --token-files it is exchanged at the token endpoint for a signed token.
	if code, _ := e.bearer("/v1/snapshot", fileToken); code != 401 {
		t.Errorf("AC5: --token-files: a token file on /v1 = %d", code)
	}
	if code, rep := e.bearer("/v1/snapshot", e.exchangeTokenFile(fileToken)); code != 200 || rep.Principal != "bob" {
		t.Errorf("AC5: --token-files: the exchanged token file = %d %q", code, rep.Principal)
	}
	if code, rep := e.bearer("/v1/snapshot", signInToken); code != 200 || rep.Principal != "bob" {
		t.Errorf("AC5: --token-files: sign-in token = %d %q", code, rep.Principal)
	}

	srv, err := e.start(nil) // without --token-files
	if err != nil {
		t.Fatal(err)
	}
	e.use(srv)
	if code, rep := e.bearer("/v1/snapshot", fileToken); code != 401 || rep.State != nil {
		t.Errorf("AC5: without --token-files a token file = %d", code)
	}
	if status, out := e.tokenFileExchange(fileToken); status == 200 {
		t.Errorf("AC5: without --token-files a token file was exchanged: %v", out)
	}
	if code, rep := e.bearer("/v1/snapshot", signInToken); code != 200 || rep.Principal != "bob" || rep.State == nil {
		t.Errorf("AC5: without --token-files a sign-in token = %d %q", code, rep.Principal)
	}
	// A write through a sign-in token is attributed to its principal.
	req, _ := http.NewRequest("POST", e.ts.URL+"/v1/command", strings.NewReader(`{"op":"story.new","story":{"title":"from sign-in"}}`))
	req.Header.Set("Authorization", "Bearer "+signInToken)
	resp := e.do(req)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("AC5: command with a sign-in token: %s", resp.Status)
	}
	// An expired sign-in token is refused.
	e.at(auth.AccessTTL + time.Minute)
	if code, _ := e.bearer("/v1/snapshot", signInToken); code != 401 {
		t.Errorf("AC5: an expired sign-in token = %d", code)
	}
}
