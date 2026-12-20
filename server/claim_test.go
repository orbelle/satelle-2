package server_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

// emptyVolume is a provisioned, empty /data (lost+found only).
func emptyVolume(t *testing.T) string {
	t.Helper()
	data := t.TempDir()
	if err := os.Mkdir(filepath.Join(data, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	return data
}

// accessToken signs in as id through the CLI flow and returns the access
// token and the principal the token response names.
func (e *env) accessToken(id oidctest.Identity) (string, string) {
	e.t.Helper()
	status, out := e.redeem(e.tokenForm(e.code(id)))
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		e.t.Fatalf("token: %d %v", status, out)
	}
	principal, _ := out["principal"].(string)
	return token, principal
}

func (e *env) client(token string) *hub.Client {
	e.t.Helper()
	c, err := hub.NewClient(e.ts.URL, token)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

var alice = oidctest.Identity{Subject: "sub-alice", Email: "alice@example.com", EmailVerified: true}

// AC1: on an empty volume with both owner settings, /healthz is 200,
// SATELLE_SEED_TOKEN plays no part, and every /v1 route but seed and init
// answers 503 awaiting owner; with either owner setting empty satelle-server
// refuses to start on the empty volume.
func TestEmptyVolumeAwaitsOwner(t *testing.T) {
	t.Setenv("SATELLE_SEED_TOKEN", "not a seed token")
	data := emptyVolume(t)
	e := newEnv(t, data, nil)
	if !e.srv.AwaitingOwner() {
		t.Fatal("AC1: the empty volume does not await its owner")
	}
	if resp, body := e.get("/healthz", nil); resp.StatusCode != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("AC1: /healthz = %s %q", resp.Status, body)
	}
	if resp, _ := e.get("/", nil); resp.StatusCode != 200 {
		t.Errorf("AC1: landing page: %s", resp.Status)
	}
	for _, path := range []string{"/v1/snapshot", "/v1/events?after=0", "/v1/blobs/sha256:" + strings.Repeat("0", 64), "/v1/anything"} {
		for _, token := range []string{"", "garbage", strings.Repeat("a", 64)} {
			if code, rep := e.bearer(path, token); code != 503 || rep.Error != "awaiting owner" {
				t.Errorf("AC1: GET %s with %q = %d %q, want 503 awaiting owner", path, token, code, rep.Error)
			}
		}
	}
	for _, empty := range []string{"email", "principal"} {
		_, err := e.start(func(c *server.Config) {
			if empty == "email" {
				c.OwnerEmail = ""
			} else {
				c.OwnerPrincipal = ""
			}
		})
		if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL") {
			t.Errorf("AC1: started on the empty volume with the owner %s empty: %v", empty, err)
		}
	}
	// A volume that is neither empty nor a ledger is refused.
	stray := t.TempDir()
	if err := os.WriteFile(filepath.Join(stray, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.start(func(c *server.Config) { c.Data = stray }); err == nil {
		t.Error("AC1: started on a volume holding a stray file")
	}
}

// AC2: the owner email's verified sign-in binds the pending owner (auth/
// exists and the volume still counts as empty); another account or an
// unverified email binds nothing. Seed and init answer 401 without a valid
// bearer and 403 to any account but the pending owner; the token response
// names the configured principal while /v1 still answers 503.
func TestPendingOwnerClaim(t *testing.T) {
	data := emptyVolume(t)
	e := newEnv(t, data, nil)
	e.signIn(alice)
	e.signIn(oidctest.Identity{Subject: "sub-bob", Email: "bob@example.com", EmailVerified: false})
	if n := e.count("bindings"); n != 0 {
		t.Fatalf("AC2: another account or an unverified email bound: %d bindings", n)
	}
	aliceToken, alicePrincipal := e.accessToken(alice)
	if alicePrincipal != "" {
		t.Errorf("AC2: alice's token response names %q", alicePrincipal)
	}
	bobToken, principal := e.accessToken(bob)
	if principal != "bob" {
		t.Fatalf("AC2/AC3: the pending owner's token response names %q, want bob", principal)
	}
	if owner, ok, err := e.srv.Store.Owner(); err != nil || !ok || owner.Principal != "bob" || e.count("bindings") != 1 {
		t.Fatalf("AC2: pending owner binding: %+v %v %v", owner, ok, err)
	}
	if info, err := os.Stat(filepath.Join(data, "auth")); err != nil || !info.IsDir() {
		t.Fatalf("AC2: /data/auth: %v", err)
	}
	if err := hub.Empty(data); err != nil {
		t.Fatalf("AC2: the volume no longer counts as empty: %v", err)
	}
	if code, rep := e.bearer("/v1/snapshot", bobToken); code != 503 || rep.Error != "awaiting owner" {
		t.Errorf("AC1: the pending owner's snapshot = %d %q", code, rep.Error)
	}
	for token, want := range map[string]int{"": 401, "garbage": 401, aliceToken: 403, bobToken: 200} {
		h := map[string]string{"Satelle-Protocol": strconv.Itoa(hub.Protocol)}
		if token != "" {
			h["Authorization"] = "Bearer " + token
		}
		if resp, body := e.get("/v1/seed", h); resp.StatusCode != want {
			t.Errorf("AC2: GET /v1/seed = %s %s, want %d", resp.Status, body, want)
		}
	}
	for token, want := range map[string]int{"": 401, "garbage": 401, aliceToken: 403} {
		if code := e.postInit(token); code != want {
			t.Errorf("AC2: POST /v1/init = %d, want %d", code, want)
		}
	}
	// The pending binding survives a restart while the volume stays empty,
	// and changed owner settings bind no one new (AC5).
	srv, err := e.start(func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "alice@example.com", "alice" })
	if err != nil {
		t.Fatal(err)
	}
	e.use(srv)
	e.signIn(alice)
	if owner, _, _ := e.srv.Store.Owner(); owner.Principal != "bob" || e.count("bindings") != 1 {
		t.Errorf("AC5: changed owner settings bound someone new: %+v, %d bindings", owner, e.count("bindings"))
	}
	if !strings.Contains(e.logs.String(), `pending owner bound: principal "bob"`) {
		t.Errorf("AC2: no pending owner log line:\n%s", e.logs.String())
	}
	if strings.Contains(e.logs.String(), "bob@example.com") || strings.Contains(e.logs.String(), bobToken) {
		t.Error("the owner email or a bearer appears in the log")
	}
}

// postInit posts an init request with token as bearer ("" for none) and
// returns the status.
func (e *env) postInit(token string) int {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+hub.InitPath, strings.NewReader(`{"name":"press"}`))
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp := e.do(req)
	resp.Body.Close()
	return resp.StatusCode
}

// AC3 and AC5 (server): the pending owner seeds with the sign-in
// credential, no token file; the hub then serves the ledger to that
// credential; afterwards the owner settings bind no one and seeding cannot
// reopen, across restarts.
func TestSignInSeed(t *testing.T) {
	data := emptyVolume(t)
	e := newEnv(t, data, nil)
	token, _ := e.accessToken(bob)
	local, err := factory.InitOwned(t.TempDir(), "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	pos, err := e.client(token).SeedSignedIn(t.Context(), local, "bob")
	if err != nil {
		t.Fatalf("AC3: seed: %v\n%s", err, e.logs.String())
	}
	if target, _ := local.RetiredTo(); target != e.ts.URL {
		t.Errorf("AC3: the local writer is not retired to the hub: %q", target)
	}
	if e.srv.AwaitingOwner() {
		t.Error("AC3: still awaiting the owner after the seed")
	}
	code, rep := e.bearer("/v1/snapshot", token)
	if code != 200 || rep.Position != pos || rep.Principal != "bob" {
		t.Fatalf("AC3: snapshot after the seed: %d %q %+v", code, rep.Error, rep.Position)
	}
	if entries, _ := os.ReadDir(filepath.Join(data, "authority", "tokens")); len(entries) != 0 {
		t.Errorf("AC3: token files on the seeded volume: %d", len(entries))
	}
	// AC5: seed and init do not reopen; changed or emptied owner settings
	// bind no one.
	if code, _ := e.bearer("/v1/seed", token); code != 404 {
		t.Errorf("AC5: GET /v1/seed after the seed = %d", code)
	}
	if _, err := e.client(token).Init(t.Context(), "again"); err == nil {
		t.Error("AC5: init after the seed succeeded")
	}
	srv, err := e.start(func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "alice@example.com", "bob" })
	if err != nil {
		t.Fatal(err)
	}
	e.use(srv)
	if e.srv.AwaitingOwner() {
		t.Fatal("AC5: the seeded volume awaits an owner again")
	}
	e.signIn(alice)
	if n := e.count("bindings"); n != 1 {
		t.Errorf("AC5: changed owner settings bound someone: %d bindings", n)
	}
	if _, err := e.start(func(c *server.Config) { c.OwnerEmail, c.OwnerPrincipal = "", "" }); err != nil {
		t.Errorf("AC5: a seeded volume with a bound owner needs the owner settings: %v", err)
	}
	if code, rep := e.bearer("/v1/snapshot", token); code != 200 || rep.Position != pos {
		t.Errorf("AC5: snapshot after restart: %d %q", code, rep.Error)
	}
}

// AC4 (server): init starts a blank schema 3 ledger whose owner is the
// configured principal with roles owner, operator and intake.
func TestSignInInit(t *testing.T) {
	e := newEnv(t, emptyVolume(t), func(c *server.Config) { c.OwnerPrincipal = "ada" })
	token, principal := e.accessToken(bob)
	if principal != "ada" {
		t.Fatalf("AC4: token response principal %q, want the configured ada", principal)
	}
	rep, err := e.client(token).Init(t.Context(), "press")
	if err != nil {
		t.Fatalf("AC4: init: %v", err)
	}
	s, err := e.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := s.Authority["ada"]
	if !ok || !p.Person || kernel.Require(s.Authority, "ada", "owner") != nil || strings.Join(p.Roles, ",") != "owner,operator,intake" || len(s.Authority) != 1 {
		t.Fatalf("AC4: authority %+v", s.Authority)
	}
	if !s.Blank || s.Schema != factory.Schema || rep.Position != hub.At(s) {
		t.Fatalf("AC4: not a blank schema 3 ledger at the reply's position")
	}
	if code, r := e.bearer("/v1/snapshot", token); code != 200 || r.Principal != "ada" {
		t.Errorf("AC4: snapshot after init: %d %q", code, r.Error)
	}
}
