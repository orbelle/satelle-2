package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/web/assets"
)

type hubEnv struct {
	t    *testing.T
	ts   *httptest.Server
	srv  *server.Server
	logs *syncBuffer
}

func (e *env) startHub(edit func(*server.Config)) *hubEnv {
	e.t.Helper()
	h := &hubEnv{t: e.t, logs: &syncBuffer{}}
	cfg := server.Config{Data: e.data, BaseURL: e.ts.URL, Version: "2.2.7", Commit: "abc1234def", Log: log.New(h.logs, "", 0)}
	if edit != nil {
		edit(&cfg)
	}
	srv, err := server.NewHub(cfg)
	if err != nil {
		e.t.Fatalf("satelle-hub: %v", err)
	}
	h.srv = srv
	h.ts = httptest.NewServer(srv)
	e.t.Cleanup(func() {
		h.ts.Close()
		srv.Close()
	})
	return h
}

func (h *hubEnv) client(token string) *hub.Client {
	h.t.Helper()
	c, err := hub.NewClient(h.ts.URL, token)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *hubEnv) get(path, token string) (int, string) {
	h.t.Helper()
	req, _ := http.NewRequest("GET", h.ts.URL+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func (e *env) deviceToken(principal string) string {
	e.t.Helper()
	device, code := e.deviceRequest(principal, "nuc-"+principal)
	if status, body := e.decide(e.session(bob), code, "approve"); status != 200 {
		e.t.Fatalf("approve %s: %d %s", principal, status, body)
	}
	status, out := e.poll(device)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		e.t.Fatalf("device grant for %s: %d %v", principal, status, out)
	}
	return token
}

func TestAC1HubServesV1HealthzAndBuildInfoOnly(t *testing.T) {
	e := newDeviceEnv(t)
	token := e.deviceToken("worker")
	h := e.startHub(nil)

	if status, body := h.get("/healthz", ""); status != 200 || body != "" {
		t.Errorf("AC1: GET /healthz at satelle-hub: %d %q", status, body)
	}
	status, body := h.get(server.InfoPath, "")
	var info server.Info
	if err := json.Unmarshal([]byte(body), &info); status != 200 || err != nil {
		t.Fatalf("AC1: GET %s at satelle-hub: %d %s", server.InfoPath, status, body)
	}
	if info != (server.Info{Name: "satelle-hub", Version: "2.2.7", Commit: "abc1234def"}) {
		t.Errorf("AC1: satelle-hub's build info %+v", info)
	}
	if rep, err := h.client(token).Snapshot(context.Background()); err != nil || rep.Principal != "worker" {
		t.Errorf("AC1: /v1 at satelle-hub: %v %q", err, rep.Principal)
	}
	for _, path := range []string{
		"/", "/f", "/f/test", assets.Prefix, auth.SignInPath, auth.SignOutPath, auth.ConnectionsPath,
		auth.LoginPath, auth.CallbackPath, auth.ProtectedResourcePath, auth.ServerMetadataPath, auth.AuthorizePath,
		auth.TokenPath, auth.RevokePath, auth.MCPProtectedResourcePath, auth.RegisterPath, auth.ConsentPath,
		auth.DeviceAuthorizationPath, auth.DevicePath, auth.InvitePath, auth.InviteRedeemPath, auth.MCPResourcePath,
	} {
		if status, _ := h.get(path, ""); status != http.StatusNotFound {
			t.Errorf("AC1: satelle-hub answers %s with %d, want 404: it serves /v1/, /healthz and the build info only", path, status)
		}
	}
	if status, _ := e.get("/healthz", nil); status.StatusCode != 200 {
		t.Errorf("AC1: satelle-server's /healthz: %d", status.StatusCode)
	}
	if resp, _ := e.get(auth.ServerMetadataPath, nil); resp.StatusCode != 200 {
		t.Errorf("AC1: satelle-server still serves sign-in metadata: %d", resp.StatusCode)
	}
}

func TestAC2HubAcceptsTheTokensTheServerIssuedOnTheSameVolume(t *testing.T) {
	e := newDeviceEnv(t)
	signIn, principal := e.accessToken(bob)
	if principal != "bob" {
		t.Fatalf("sign-in token for %q", principal)
	}
	device := e.deviceToken("worker")
	h := e.startHub(nil)
	for token, want := range map[string]string{signIn: "bob", device: "worker"} {
		rep, err := h.client(token).Snapshot(context.Background())
		if err != nil || rep.Principal != want {
			t.Errorf("AC2: satelle-hub refused the token satelle-server issued to %s: %v %q", want, err, rep.Principal)
		}
	}
	if status, _ := h.get("/v1/snapshot", "not-a-token-the-server-issued"); status != http.StatusUnauthorized {
		t.Errorf("AC2: satelle-hub accepted a bearer nobody issued: %d", status)
	}
	late := e.deviceToken("grok")
	if rep, err := h.client(late).Snapshot(context.Background()); err != nil || rep.Principal != "grok" {
		t.Errorf("AC2: satelle-hub refused a device grant issued after it started: %v %q", err, rep.Principal)
	}
	if strings.Contains(h.logs.String(), signIn) || strings.Contains(h.logs.String(), device) {
		t.Error("AC2: a bearer appears in satelle-hub's log")
	}
}

func TestAC2HubAcceptsTheTokensTheServerIssuedFromTheSameDatabase(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, deviceVolume(t), withDatabase(u))
	t.Cleanup(func() { e.srv.Close() })
	signIn, _ := e.accessToken(bob)
	device := e.deviceToken("worker")
	h := e.startHub(withDatabase(u))
	if h.srv.Store.Dir != "" {
		t.Fatalf("AC2: satelle-hub reads a file store %s, not the server's database", h.srv.Store.Dir)
	}
	for token, want := range map[string]string{signIn: "bob", device: "worker"} {
		rep, err := h.client(token).Snapshot(context.Background())
		if err != nil || rep.Principal != want {
			t.Errorf("AC2: satelle-hub refused the token satelle-server issued to %s from the database: %v %q", want, err, rep.Principal)
		}
	}
	if status, _ := h.get("/v1/snapshot", "not-a-token-the-server-issued"); status != http.StatusUnauthorized {
		t.Errorf("AC2: satelle-hub accepted a bearer nobody issued: %d", status)
	}
}

func TestAC4WorkersSyncCommandAndClaimThroughTheHubWithTheServerStopped(t *testing.T) {
	l := newLeaseEnv(t)
	h := l.startHub(nil)
	l.ts.Close()
	if err := l.srv.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get(l.ts.URL + "/healthz"); err == nil {
		t.Fatal("AC4: satelle-server still answers after it is stopped")
	}
	ctx := context.Background()
	driver := h.client(l.driver)

	snap, err := driver.Snapshot(ctx)
	if err != nil || snap.Principal != "driver" || snap.State == nil || snap.State.Items[l.x] == nil {
		t.Fatalf("AC4: sync (snapshot) through satelle-hub with satelle-server stopped: %v", err)
	}
	events, err := driver.Events(ctx, 0, 0)
	if err != nil || len(events.Events) == 0 {
		t.Fatalf("AC4: sync (events) through satelle-hub with satelle-server stopped: %v %d", err, len(events.Events))
	}

	claimed, err := driver.Command(ctx, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "nuc-driver"}})
	if err != nil || claimed.Result == nil || claimed.Result.DriverLease == nil {
		t.Fatalf("AC4: driver command through satelle-hub with satelle-server stopped: %v", err)
	}
	rep, err := driver.Command(ctx, hub.Command{Op: factory.OpClaim, Item: l.x, For: "claude"})
	if err != nil || rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Lease == nil || rep.Result.Item.Lease.Owner != "claude" {
		t.Fatalf("AC4: claim through satelle-hub with satelle-server stopped: %v", err)
	}
	after, err := h.client(l.person).Events(ctx, events.Head.Seq, 0)
	if err != nil || len(after.Events) == 0 {
		t.Errorf("AC4: a person's sync through satelle-hub does not see the claim: %v", err)
	}
	if _, err := driver.Command(ctx, hub.Command{Op: factory.OpDriverRelease, Epoch: claimed.Result.DriverLease.Epoch, Driver: &factory.DriverClaim{Host: "nuc-driver"}}); err != nil {
		t.Errorf("AC4: driver release through satelle-hub with satelle-server stopped: %v", err)
	}
}
