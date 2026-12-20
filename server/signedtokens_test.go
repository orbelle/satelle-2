package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

// Tests of story sto_3491dfaf through satelle-server: signed, factory-bound
// Ed25519 access tokens verified from the configured public keys with no
// lookup on the request path. The signing key is testSigningKey (the
// Infisical test key when injected, else a throwaway); other keys are
// generated here and never written anywhere.

// stGet is GET path with bearer token: its status and body.
func stGet(e *env, path, token string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequest("GET", e.ts.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := e.do(req)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// stClaims checks token is an Ed25519 JWT of the test server (its issuer
// and the test key's kid), of kind, living at most ten minutes and naming
// no role, and returns its claims.
func stClaims(t *testing.T, e *env, token, kind string) hubtoken.Claims {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("AC1: %s token is not a JWT", kind)
	}
	var head, body map[string]any
	for i, out := range []*map[string]any{&head, &body} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || json.Unmarshal(raw, out) != nil {
			t.Fatalf("AC1: %s token part %d: %v", kind, i, err)
		}
	}
	key, err := hubtoken.ParseSigningKey(testSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if head["alg"] != "EdDSA" || head["kid"] != key.KID {
		t.Errorf("AC1: %s token header: alg %v kid %v", kind, head["alg"], head["kid"])
	}
	for _, k := range []string{"roles", "role"} {
		if _, ok := body[k]; ok {
			t.Errorf("AC1: %s token names %q", kind, k)
		}
	}
	c, err := hubtoken.Unverified(token)
	if err != nil {
		t.Fatal(err)
	}
	if c.Issuer != e.ts.URL || c.Kind != kind || c.ID == "" || len(c.Audience) != 1 {
		t.Errorf("AC1: %s token: iss %q kind %q jti %q aud %v", kind, c.Issuer, c.Kind, c.ID, c.Audience)
	}
	if c.IssuedAt == nil || c.ExpiresAt == nil || c.ExpiresAt.Sub(c.IssuedAt.Time) > hubtoken.TTL {
		t.Errorf("AC1: %s token lives %v..%v, want at most ten minutes", kind, c.IssuedAt, c.ExpiresAt)
	}
	if kind != hubtoken.KindMCP && (c.Audience[0] != hubtoken.Audience(c.Factory)) {
		t.Errorf("AC1: %s token for factory %q has audience %v", kind, c.Factory, c.Audience)
	}
	return c
}

// stResign signs a copy of token's claims, edited, with signer: a token
// shaped as the server's own, by whatever key signer holds.
func stResign(t *testing.T, signer *hubtoken.Signer, token string, edit func(*hubtoken.Claims)) string {
	t.Helper()
	c, err := hubtoken.Unverified(token)
	if err != nil {
		t.Fatal(err)
	}
	aud := c.Audience[0]
	c.RegisteredClaims = jwt.RegisteredClaims{Subject: c.Subject}
	if edit != nil {
		edit(&c)
	}
	out, _, err := signer.Sign(c, aud)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// stSigner is the test server's own signer (testSigningKey) issuing as e.
func stSigner(t *testing.T, e *env) *hubtoken.Signer {
	t.Helper()
	s, err := hubtoken.ParseSigningKey(testSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	s.Issuer = e.ts.URL
	return s
}

func stDevice(e *env, principal string) (access, credential string) {
	e.t.Helper()
	device, code := e.deviceRequest(principal, "nuc-"+principal)
	if status, body := e.decide(e.session(bob), code, "approve"); status != 200 {
		e.t.Fatalf("approve %s: %d %s", principal, status, body)
	}
	status, out := e.poll(device)
	access, _ = out["access_token"].(string)
	credential, _ = out["refresh_token"].(string)
	if status != 200 || access == "" {
		e.t.Fatalf("device grant for %s: %d %v", principal, status, out)
	}
	return access, credential
}

// AC1: sign-in, device approval and MCP authorisation issue Ed25519 JWTs
// naming issuer, kid, principal, factory, audience, kind, grant, an expiry
// of at most ten minutes (expires_in 600), the approver of a device grant,
// and no role; refresh tokens and the device credential stay opaque. (The
// lease credential's are TestSignedTokensAC6LeaseCredential's.)
func TestSignedTokensAC1IssuedTokensAreSigned(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	status, out := e.redeem(e.tokenForm(e.code(bob)))
	access, _ := out["access_token"].(string)
	refresh, _ := out["refresh_token"].(string)
	if status != 200 || out["expires_in"] != float64(600) {
		t.Fatalf("AC1: sign-in token reply %d, expires_in %v", status, out["expires_in"])
	}
	c := stClaims(t, e, access, auth.KindPerson)
	if c.Subject != "bob" || c.Grant == "" {
		t.Errorf("AC1: sign-in token: sub %q grant %q", c.Subject, c.Grant)
	}
	if !strings.HasPrefix(refresh, auth.RefreshPrefix) {
		t.Error("AC1: the refresh token is not opaque")
	}
	if status, body := stGet(e, "/v1/whoami", access); status != 200 || !strings.Contains(body, `"bob"`) {
		t.Errorf("AC1: /v1/whoami with the signed sign-in token: %d", status)
	}

	device, credential := stDevice(e, "worker")
	d := stClaims(t, e, device, auth.KindDevice)
	if d.Subject != "worker" || d.Approver != "bob" || d.Host != "nuc-worker" || d.Grant == "" || d.Factory != c.Factory || d.Approved == 0 {
		t.Errorf("AC1: device token: sub %q approver %q host %q grant %q factory %q approved %d", d.Subject, d.Approver, d.Host, d.Grant, d.Factory, d.Approved)
	}
	if !strings.HasPrefix(credential, auth.AccessPrefix) || hubtoken.Looks(credential) {
		t.Error("AC1: the device credential is not the opaque secret")
	}

	m := newMCPEnv(t, nil)
	client := m.registered("Claude")
	mcp, mcpRefresh := m.mcpPair(carol, client)
	mc := stClaims(t, m, mcp, auth.KindMCP)
	if mc.Subject != auth.AccountKey(namespace, carol.Subject) || !slices.Equal(mc.Factories, []string{mcpFactory}) || mc.Grant == "" || mc.Audience[0] != hubtoken.AudienceMCP {
		t.Errorf("AC1: MCP token: sub %q factories %v grant %q aud %v", mc.Subject, mc.Factories, mc.Grant, mc.Audience)
	}
	if !strings.HasPrefix(mcpRefresh, auth.RefreshPrefix) {
		t.Error("AC1: the MCP refresh token is not opaque")
	}

	// The keys every app verifies with are published.
	status, body := stGet(e, server.KeySetPath, "")
	key, _ := hubtoken.ParseSigningKey(testSigningKey)
	if status != 200 || !strings.Contains(body, `"kid":"`+key.KID+`"`) || !strings.Contains(body, `"crv":"Ed25519"`) {
		t.Errorf("AC1: %s: %d", server.KeySetPath, status)
	}
}

// stTracer counts the SQL statements of the auth pool while on.
type stTracer struct {
	on  atomic.Bool
	n   atomic.Int64
	all atomic.Int64
	mu  sync.Mutex
	sql []string
}

func (s *stTracer) count(sql string) {
	s.all.Add(1)
	if !s.on.Load() {
		return
	}
	s.n.Add(1)
	s.mu.Lock()
	s.sql = append(s.sql, strings.Join(strings.Fields(sql), " "))
	s.mu.Unlock()
}

func (s *stTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.count(d.SQL)
	return ctx
}
func (s *stTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
func (s *stTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}
func (s *stTracer) TraceBatchQuery(_ context.Context, _ *pgx.Conn, d pgx.TraceBatchQueryData) {
	s.count(d.SQL)
}
func (s *stTracer) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

// window counts the statements fn makes, and lists them.
func (s *stTracer) window(fn func()) (int64, []string) {
	s.mu.Lock()
	s.sql = nil
	s.mu.Unlock()
	s.n.Store(0)
	s.on.Store(true)
	fn()
	s.on.Store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n.Load(), slices.Clone(s.sql)
}

// AC2: a /v1 request with a valid signed token, a person's or a device's,
// makes no SQL statement to authenticate it; an opaque token (while the
// opaque-token setting allows it) is looked up.
func TestSignedTokensAC2NoSQLOnRequest(t *testing.T) {
	u := pgtest.Schema(t)
	tr := &stTracer{}
	e := newEnv(t, volume(t), withDatabase(u, func(c *server.Config) {
		c.AuthPool = func(pc *pgxpool.Config) { pc.ConnConfig.Tracer = tr }
		c.OpaqueTokensUntil = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	}))
	t.Cleanup(func() { e.srv.Close() })
	person, _ := e.accessToken(bob)
	device, _ := stDevice(e, "worker")
	if tr.all.Load() == 0 {
		t.Fatal("AC2: the tracer saw no statement of the auth pool: it is not installed")
	}
	paths := []string{"/v1/whoami", "/v1/snapshot"}
	for _, token := range []string{person, device} { // warm-up
		for _, p := range paths {
			if status, body := stGet(e, p, token); status != 200 {
				t.Fatalf("AC2: warm-up %s: %d %.200s", p, status, body)
			}
		}
	}
	n, sql := tr.window(func() {
		for range 10 {
			for _, token := range []string{person, device} {
				for _, p := range paths {
					if status, _ := stGet(e, p, token); status != 200 {
						t.Errorf("AC2: %s: %d", p, status)
					}
				}
			}
		}
	})
	if n != 0 {
		t.Errorf("AC2: 40 /v1 requests with signed tokens made %d auth SQL statements, want 0: %q", n, sql)
	}

	// An opaque token of the previous release is looked up: the tracer
	// does see request-path statements.
	st, err := auth.OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetDefault(e.srv.Store.Factory())
	opaque, err := st.IssueToken(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	n, _ = tr.window(func() {
		if status, body := stGet(e, "/v1/whoami", opaque); status != 200 {
			t.Errorf("AC2: opaque token on /v1/whoami: %d %.200s", status, body)
		}
	})
	if n == 0 {
		t.Error("AC2: an opaque token was authenticated with no statement: the count proves nothing")
	}
}

// AC3: a token of factory A is refused on factory B (401, before any
// principal is looked up) and accepted on A; so is one of B on A; an
// expired token, and one signed by a key the app does not hold, are
// refused.
func TestSignedTokensAC3FactoryBoundAndExpiry(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	millPath := server.HubPrefix + "mill/v1/whoami"
	pressTok, millTok := m.tokenAt(bob, "press"), m.tokens[m.mill]
	if c, _ := hubtoken.Unverified(pressTok); c.Factory != m.press || c.Audience[0] != hubtoken.Audience(m.press) {
		t.Fatalf("AC3: press token names factory %q, want %q", c.Factory, m.press)
	}
	if c, _ := hubtoken.Unverified(millTok); c.Factory != m.mill {
		t.Fatalf("AC3: mill token names factory %q, want %q", c.Factory, m.mill)
	}
	// The token bob signed in with before press was named (factory "") is
	// the default's only.
	if status, _ := stGet(e, "/v1/whoami", m.token); status != 200 {
		t.Errorf("AC3: the token of before the default was named, on the default: %d", status)
	}
	if status, _ := stGet(e, server.HubPrefix+"mill/v1/whoami", m.token); status != 401 {
		t.Errorf("AC3: the token of before the default was named, on mill: %d, want 401", status)
	}
	for _, tc := range []struct {
		name, path, token string
		want              int
	}{
		{"A's token on A", "/v1/whoami", pressTok, 200},
		{"A's token on B", millPath, pressTok, 401},
		{"B's token on B", millPath, millTok, 200},
		{"B's token on A", "/v1/whoami", millTok, 401},
	} {
		if status, body := stGet(e, tc.path, tc.token); status != tc.want {
			t.Errorf("AC3: %s: %d, want %d: %.200s", tc.name, status, tc.want, body)
		}
	}
	// A token naming factory B but addressed to A's audience, signed by the
	// server's key: refused on both.
	signer := stSigner(t, e)
	mixed := stResign(t, signer, pressTok, func(c *hubtoken.Claims) { c.Factory = m.mill })
	for _, p := range []string{"/v1/whoami", millPath} {
		if status, _ := stGet(e, p, mixed); status != 401 {
			t.Errorf("AC3: a token whose factory is not its audience's on %s: %d, want 401", p, status)
		}
	}
	// Signed by a key the app does not hold (same kid, another key).
	foreign, err := hubtoken.Generate(signer.KID)
	if err != nil {
		t.Fatal(err)
	}
	foreign.Issuer = e.ts.URL
	if status, _ := stGet(e, "/v1/whoami", stResign(t, foreign, pressTok, nil)); status != 401 {
		t.Errorf("AC3: a token signed by a key the app does not hold: %d, want 401", status)
	}
	// Expired: the server's clock eleven minutes on.
	e.at(hubtoken.TTL + time.Minute)
	if status, _ := stGet(e, "/v1/whoami", pressTok); status != 401 {
		t.Errorf("AC3: an expired token: %d, want 401", status)
	}
	e.at(0)
	if status, _ := stGet(e, "/v1/whoami", pressTok); status != 200 {
		t.Errorf("AC3: the token, unexpired again: %d", status)
	}
}

// AC4: with public keys configured and no signing key, the app verifies
// tokens and issues none; with two public keys, a token signed by either
// is accepted, and one by a third key refused.
func TestSignedTokensAC4VerifyOnlyApp(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	template, _ := e.accessToken(bob)
	k1 := stSigner(t, e)
	k2, err := hubtoken.Generate("second")
	if err != nil {
		t.Fatal(err)
	}
	k2.Issuer = e.ts.URL
	e.restart(func(c *server.Config) {
		c.TokenSigningKey = ""
		c.TokenPublicKeys = testPublicKeys + "," + k2.Public().String()
	})
	if !strings.Contains(e.logs.String(), "no signing key") {
		t.Error("AC4: the verify-only app did not say it issues no tokens")
	}
	for _, s := range []*hubtoken.Signer{k1, k2} {
		if status, body := stGet(e, "/v1/whoami", stResign(t, s, template, nil)); status != 200 {
			t.Errorf("AC4: a token signed by %s: %d %.200s", s.KID, status, body)
		}
	}
	k3, _ := hubtoken.Generate("third")
	k3.Issuer = e.ts.URL
	if status, _ := stGet(e, "/v1/whoami", stResign(t, k3, template, nil)); status != 401 {
		t.Errorf("AC4: a token signed by a key not configured: %d, want 401", status)
	}
	if _, err := e.srv.Store.IssueToken(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, time.Hour); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("AC4: IssueToken of the verify-only app: %v, want ErrNoSigner", err)
	}
	status, out := e.redeem(e.tokenForm(e.code(bob)))
	if status == 200 || out["access_token"] != nil {
		t.Errorf("AC4: the verify-only app's token endpoint issued a token: %d", status)
	}
	_, body := stGet(e, server.KeySetPath, "")
	if !strings.Contains(body, `"kid":"`+k1.KID+`"`) || !strings.Contains(body, `"kid":"second"`) {
		t.Errorf("AC4: %s does not list both keys", server.KeySetPath)
	}
}

// stRecorder records, per request, the bearer and, for a token-endpoint
// refresh, the token redeemed.
type stRecorder struct {
	mu       sync.Mutex
	bearers  map[string][]string // path -> bearers
	refreshs []string
}

func (r *stRecorder) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		if b, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer "); ok {
			r.bearers[req.URL.Path] = append(r.bearers[req.URL.Path], b)
		}
		if req.URL.Path == auth.TokenPath && req.Method == "POST" {
			body, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(bytes.NewReader(body))
			if form, err := url.ParseQuery(string(body)); err == nil && form.Get("grant_type") == "refresh_token" {
				r.refreshs = append(r.refreshs, form.Get("refresh_token"))
			}
		}
		r.mu.Unlock()
		next.ServeHTTP(w, req)
	})
}

// AC5: a host whose signed token is past half its life refreshes it once,
// under the hubs.toml lock, however many clients start together; all use
// the new token, and the device credential is presented only to the token
// endpoint, never on /v1.
func TestSignedTokensAC5ClientRefreshAtHalfLife(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, credential := stDevice(e, "worker")
	if credential == "" {
		t.Fatal("AC5: the device grant returned no device credential")
	}
	// A device token issued six minutes ago: past half its life.
	e.at(-6 * time.Minute)
	status, out := e.postForm(auth.TokenPath, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {credential},
		"client_id": {"satelle-cli"}, "resource": {e.ts.URL + "/v1"}})
	e.at(0)
	old, _ := out["access_token"].(string)
	if status != 200 || !hubtoken.Looks(old) || out["refresh_token"] != nil {
		t.Fatalf("AC5: the device credential exchanged: %d, refresh_token %v", status, out["refresh_token"])
	}
	if !hubtoken.PastHalf(old, time.Now()) {
		t.Fatal("AC5: the token is not past half its life")
	}
	if status, _ := stGet(e, "/v1/whoami", old); status != 200 {
		t.Fatalf("AC5: the old token is still valid, but /v1 answered %d", status)
	}
	if err := hub.SaveCredential(hub.Credential{Resource: e.ts.URL + "/v1", Principal: "worker", Kind: hub.KindDevice, Host: "nuc-worker",
		AccessToken: old, RefreshToken: credential, Expires: time.Now().Add(4 * time.Minute).UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	rec := &stRecorder{bearers: map[string][]string{}}
	var h http.Handler = rec.wrap(*e.handler.Load())
	e.handler.Store(&h)

	const clients = 6
	var wg sync.WaitGroup
	errs := make(chan error, clients)
	for range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, _, err := hub.SignInClient(e.ts.URL, "worker", "")
			if err != nil {
				errs <- err
				return
			}
			id, err := c.Whoami(context.Background())
			if err == nil && id.Principal != "worker" {
				err = fmt.Errorf("whoami %q", id.Principal)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("AC5: a client: %v", err)
		}
	}
	entry, err := hub.SignedIn(e.ts.URL, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if entry.AccessToken == old || !hubtoken.Looks(entry.AccessToken) || entry.RefreshToken != credential {
		t.Errorf("AC5: hubs.toml after the refresh: new token %v, credential kept %v", entry.AccessToken != old, entry.RefreshToken == credential)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.refreshs) != 1 || rec.refreshs[0] != credential {
		t.Errorf("AC5: %d refreshes at the token endpoint, want exactly 1 presenting the device credential", len(rec.refreshs))
	}
	used := 0
	for path, bearers := range rec.bearers {
		for _, b := range bearers {
			if b == credential {
				t.Errorf("AC5: the device credential was presented on %s", path)
			}
			if strings.HasPrefix(path, "/v1/") {
				used++
				if b != entry.AccessToken {
					t.Errorf("AC5: a client used a token other than the refreshed one on %s (old: %v)", path, b == old)
				}
			}
		}
	}
	if used != clients {
		t.Errorf("AC5: %d /v1 requests, want %d", used, clients)
	}
}

// AC6: the lease credential is a signed lease token ending no later than
// ten minutes or the lease; a request with it for another item or epoch is
// refused (403), and once the lease lapsed it is refused (401) from the
// ledger in memory.
func TestSignedTokensAC6LeaseCredential(t *testing.T) {
	l := newLeaseEnv(t)
	epoch := l.claim(l.driver, l.x, "claude")
	l.claim(l.driver, l.y, "codex")
	s, err := l.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	remaining := time.Duration(s.Items[l.x].Lease.Until-l.clock.Load()) * time.Millisecond
	cred := l.mint("claude", l.x, epoch)
	c := stClaims(t, l.env, cred, auth.KindLease)
	if c.Subject != "claude" || c.Item != l.x || c.Epoch != epoch || c.Dispatcher != "driver" || c.Grant == "" || c.Host != "nuc-driver" {
		t.Errorf("AC6: lease claims: sub %q item %q epoch %d dispatcher %q grant %q host %q", c.Subject, c.Item, c.Epoch, c.Dispatcher, c.Grant, c.Host)
	}
	life := c.ExpiresAt.Sub(c.IssuedAt.Time)
	if life > min(hubtoken.TTL, remaining)+time.Second {
		t.Errorf("AC6: the lease token lives %v, want at most min(10m, the lease's %v)", life, remaining)
	}
	if status, rep := l.command(cred, hub.Command{Op: "lease.check", Item: l.x, Epoch: epoch}); status != 200 || rep.Principal != "claude" {
		t.Fatalf("AC6: its own lease: %d %s", status, rep.Error)
	}
	if status, _ := l.command(cred, hub.Command{Op: "lease.check", Item: l.y, Epoch: 1}); status != 403 {
		t.Errorf("AC6: a request for another item: %d, want 403", status)
	}
	if status, _ := l.command(cred, hub.Command{Op: "lease.check", Item: l.x, Epoch: epoch + 1}); status != 403 {
		t.Errorf("AC6: a request at another epoch: %d, want 403", status)
	}
	// A lease token for another epoch of the item, signed by the server's
	// own key: refused for the lease it names is not live.
	other := stResign(t, l.srv.Store.TokenConfig().Signer, cred, func(c *hubtoken.Claims) { c.Epoch = epoch + 1 })
	if status, _ := l.command(other, hub.Command{Op: "lease.check", Item: l.x, Epoch: epoch + 1}); status != 401 && status != 403 {
		t.Errorf("AC6: a lease token at an epoch not live: %d, want 401 or 403", status)
	} else {
		t.Logf("AC6: a lease token at an epoch not live: %d", status)
	}
	// The lease lapses on the hub's clock; the token has not expired.
	l.advance(remaining + time.Second)
	if _, err := hubtoken.Unverified(cred); err != nil || !time.Now().Before(c.Expires()) {
		t.Fatal("AC6: the token expired before the lease: the lapse would not be the ledger's")
	}
	if _, err := l.client(cred).Snapshot(context.Background()); statusOf(err) != 401 {
		t.Errorf("AC6: after the lease lapsed: %d, want 401", statusOf(err))
	}
}

// AC7: a grant revoked at the server: its refresh token and device
// credential are refused at the token endpoint, and its access tokens on
// /v1 at once, by the deny list.
func TestSignedTokensAC7RevokedAtServer(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	access, refresh := e.pair(bob)
	if status, _ := stGet(e, "/v1/whoami", access); status != 200 {
		t.Fatalf("AC7: before the revocation: %d", status)
	}
	// RFC 7009 with the signed access token: revokes its grant.
	resp, err := http.PostForm(e.ts.URL+auth.RevokePath, url.Values{"token": {access}, "client_id": {"satelle-cli"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("AC7: revoke: %s", resp.Status)
	}
	c, _ := hubtoken.Unverified(access)
	if !e.srv.Store.TokenConfig().Deny.Has(c.Grant) {
		t.Error("AC7: the revoked grant is not on the deny list")
	}
	if status, _ := stGet(e, "/v1/whoami", access); status != 401 {
		t.Errorf("AC7: the revoked grant's access token: %d, want 401", status)
	}
	if status, out := e.redeem(e.refreshForm(refresh)); status == 200 || errorOf(out) != "invalid_grant" {
		t.Errorf("AC7: the revoked grant's refresh token: %d %s", status, errorOf(out))
	}

	device, credential := stDevice(e, "worker")
	d, _ := hubtoken.Unverified(device)
	if err := e.srv.Store.RevokeGrant(d.Grant); err != nil {
		t.Fatal(err)
	}
	if status, _ := stGet(e, "/v1/whoami", device); status != 401 {
		t.Errorf("AC7: the revoked device grant's token: %d, want 401", status)
	}
	if status, out := e.redeem(e.refreshForm(credential)); status == 200 || errorOf(out) != "invalid_grant" {
		t.Errorf("AC7: the revoked device credential at the token endpoint: %d %s", status, errorOf(out))
	}
}

// AC8: a signed token naming a principal not on the factory's ledger, or
// removed from it, is refused at once.
func TestSignedTokensAC8PrincipalNotOnLedger(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	bobTok, _ := e.accessToken(bob)
	ghost := stResign(t, e.srv.Store.TokenConfig().Signer, bobTok, func(c *hubtoken.Claims) { c.Subject = "ghost" })
	if status, body := stGet(e, "/v1/whoami", ghost); status != 403 {
		t.Errorf("AC8: a token naming a principal never on the ledger: %d, want 403: %.200s", status, body)
	}
	if status, _ := stGet(e, "/v1/snapshot", ghost); status != 403 {
		t.Errorf("AC8: /v1/snapshot: %d, want 403", status)
	}
	e.bind(carol, "carol")
	carolTok, _ := e.accessToken(carol)
	if status, _ := stGet(e, "/v1/whoami", carolTok); status != 200 {
		t.Fatalf("AC8: carol before her removal: %d", status)
	}
	if _, err := e.client(bobTok).RemoveMember(context.Background(), "carol"); err != nil {
		t.Fatalf("AC8: remove carol: %v", err)
	}
	status, _ := stGet(e, "/v1/whoami", carolTok)
	if status != 403 && status != 401 {
		t.Errorf("AC8: carol's live token after her removal: %d, want refused", status)
	}
	t.Logf("AC8: a removed principal's token answers %d", status)
}

// AC9: with the opaque-token setting in the future, an opaque access
// token is accepted by lookup and counted; with it empty or past, it is
// refused 401 naming satelle update.
func TestSignedTokensAC9OpaqueTokens(t *testing.T) {
	data := volume(t)
	future := func(c *server.Config) {
		c.OpaqueTokensUntil = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	}
	e := newEnv(t, data, future)
	e.accessToken(bob) // binds bob as the owner
	old, err := auth.Open(filepath.Join(data, "auth"))
	if err != nil {
		t.Fatal(err)
	}
	opaque, err := old.IssueToken(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, time.Hour)
	if err != nil || hubtoken.Looks(opaque) {
		t.Fatalf("an opaque token of the previous release: %v", err)
	}
	before := e.srv.Metrics.OpaqueTokens()
	if status, body := stGet(e, "/v1/whoami", opaque); status != 200 || !strings.Contains(body, `"bob"`) {
		t.Errorf("AC9: an opaque token with the setting in the future: %d %.200s", status, body)
	}
	if n := e.srv.Metrics.OpaqueTokens() - before; n != 1 {
		t.Errorf("AC9: opaque tokens counted %d, want 1", n)
	}
	for name, edit := range map[string]func(*server.Config){
		"empty": nil,
		"past":  func(c *server.Config) { c.OpaqueTokensUntil = "2020-01-01" },
	} {
		e.restart(edit)
		status, body := stGet(e, "/v1/whoami", opaque)
		if status != 401 || !strings.Contains(body, "satelle update") {
			t.Errorf("AC9: an opaque token with the setting %s: %d %.300s", name, status, body)
		}
	}
}

// AC10: a hub token file is refused on /v1 and exchanged at the token
// endpoint for a signed token of kind token-file, which /v1 accepts.
func TestSignedTokensAC10TokenFiles(t *testing.T) {
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, func(c *server.Config) { c.TokenFiles = true })
	if status, _ := stGet(e, "/v1/whoami", secret); status != 401 {
		t.Errorf("AC10: the raw token file on /v1: %d, want 401", status)
	}
	status, out := e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"},
		"resource": {e.ts.URL + "/v1"}, "subject_token": {secret}, "subject_token_type": {hub.TokenFileType}})
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("AC10: exchange: %d %s", status, errorOf(out))
	}
	c := stClaims(t, e, token, hubtoken.KindTokenFile)
	if c.Subject != "bob" || out["issued_token_type"] != auth.AccessTokenType {
		t.Errorf("AC10: exchanged token: sub %q issued_token_type %v", c.Subject, out["issued_token_type"])
	}
	if status, body := stGet(e, "/v1/whoami", token); status != 200 || !strings.Contains(body, `"bob"`) {
		t.Errorf("AC10: the exchanged token on /v1: %d %.200s", status, body)
	}
	// An unknown token file is refused at the endpoint.
	if status, _ := e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"},
		"resource": {e.ts.URL + "/v1"}, "subject_token": {strings.Repeat("0", 64)}, "subject_token_type": {hub.TokenFileType}}); status == 200 {
		t.Error("AC10: an unknown token file was exchanged")
	}
	// The hub client exchanges a token file itself on its first 401.
	if id, err := e.client(secret).Whoami(context.Background()); err != nil || id.Principal != "bob" {
		t.Errorf("AC10: the hub client with a token file: %q %v", id.Principal, err)
	}
	// Without TokenFiles the factory exchanges none.
	e.restart(func(c *server.Config) { c.TokenFiles = false })
	if status, _ := e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"},
		"resource": {e.ts.URL + "/v1"}, "subject_token": {secret}, "subject_token_type": {hub.TokenFileType}}); status == 200 {
		t.Error("AC10: a server without token files exchanged one")
	}
}
