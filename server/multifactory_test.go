package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

// manyFactories is one database holding three factory ledgers: press (the
// default, the oldest, owned by bob, with the agent worker), mill (owned by
// bob) and kiln (owned by zed, with the agent worker, and a person named
// bob who is carol's account: the same principal name, another person).
// Every sign-in token is issued for one factory: tokens maps a factory's hub
// ID to bob's token there, and names zed's and carol's kiln tokens.
type manyFactories struct {
	e                 *env
	u                 string
	token             string
	press, mill, kiln string
	tokens            map[string]string
}

var zed = oidctest.Identity{Subject: "sub-zed", Email: "zed@example.com", EmailVerified: true}

func newManyFactories(t *testing.T) *manyFactories {
	t.Helper()
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, namedPress))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatalf("init press: %v\n%s", err, e.logs.String())
	}
	m := &manyFactories{e: e, u: u, token: token, press: e.srv.Ledger.ID()}
	if _, err := e.client(token).Command(t.Context(), addPrincipal("worker")); err != nil {
		t.Fatalf("press worker: %v", err)
	}
	db, err := ledgerpg.Open(t.Context(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m.mill = initIn(t, db, "mill", "bob")
	m.kiln = initIn(t, db, "kiln", "zed", func(f *factory.Factory) {
		if err := f.AddPrincipal("zed", "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
			t.Fatal(err)
		}
	})
	e.restart(withDatabase(u, namedPress))
	// The owners of mill and kiln are bound by the operator; kiln's owner
	// invites kiln's bob, and carol's account redeems it with a sign-in
	// token issued for kiln.
	m.bindOwner(bob, m.mill, "bob")
	m.bindOwner(zed, m.kiln, "zed")
	m.tokens = map[string]string{m.press: token, m.mill: m.tokenAt(bob, "mill"), "zed": m.tokenAt(zed, "kiln")}
	inv, err := m.client("kiln", m.tokens["zed"]).Invite(t.Context(), hub.InviteRequest{Principal: "bob", Kind: "person", Roles: []string{"reviewer"}})
	if err != nil {
		t.Fatalf("zed invites kiln's bob: %v\n%s", err, e.logs.String())
	}
	m.tokens["carol"] = m.tokenAt(carol, "kiln")
	redeemed, rep := e.redeemCode(m.tokens["carol"], inv.Code)
	if redeemed != http.StatusOK || rep["principal"] != "bob" {
		t.Fatalf("carol redeems kiln's invitation: %d %v", redeemed, rep)
	}
	// The token carol signed in with names no principal: the redeem answers
	// a fresh one naming kiln's bob.
	if m.tokens["carol"], _ = rep["access_token"].(string); m.tokens["carol"] == "" {
		t.Fatalf("carol's redeem answered no access token: %v", rep)
	}
	// Nothing but the default is loaded when a test begins.
	e.restart(withDatabase(u, namedPress))
	return m
}

func initIn(t *testing.T, db *ledgerpg.DB, name, owner string, more ...func(*factory.Factory)) string {
	t.Helper()
	store := db.Store("")
	f, err := factory.InitOwnedIn(store, name, factory.Owner{Name: owner})
	if err != nil {
		t.Fatalf("init %s: %v", name, err)
	}
	for _, fn := range more {
		fn(f)
	}
	return store.ID()
}

// resource is the sign-in resource of the factory at /f/<name>.
func (m *manyFactories) resource(name string) string {
	return m.e.ts.URL + server.HubPrefix + name + "/v1"
}

// tokenAt signs id in through the CLI for the factory at /f/<name> and
// returns the access token, issued for that factory.
func (m *manyFactories) tokenAt(id oidctest.Identity, name string) string {
	e := m.e
	e.t.Helper()
	q := e.authorizeQuery()
	q.Set("resource", m.resource(name))
	u, resp := e.cliSignIn(id, q)
	if u == nil || u.Query().Get("code") == "" {
		e.t.Fatalf("sign-in of %s for %s: no code: %s\n%s", id.Subject, name, resp.Status, e.logs.String())
	}
	form := e.tokenForm(u.Query().Get("code"))
	form.Set("resource", m.resource(name))
	status, out := e.redeem(form)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		e.t.Fatalf("token of %s for %s: %d %v", id.Subject, name, status, out)
	}
	return token
}

// bindOwner binds id's account to principal as the owner of factory, as
// the operator does for a factory besides the default.
func (m *manyFactories) bindOwner(id oidctest.Identity, factory, principal string) {
	m.e.t.Helper()
	if ok, err := m.e.srv.Store.For(factory).BindOwner(auth.AccountKey(namespace, id.Subject), principal); err != nil || !ok {
		m.e.t.Fatalf("bind %s as the owner of %s: %v %v", principal, factory, ok, err)
	}
}

// deviceAt asks for a device code for principal on the factory at
// /f/<name>.
func (m *manyFactories) deviceAt(name, principal, host string) (string, string) {
	e := m.e
	e.t.Helper()
	status, out := e.postForm(auth.DeviceAuthorizationPath, url.Values{"client_id": {"satelle-cli"}, "resource": {m.resource(name)}, "host": {host}, "principal": {principal}})
	device, _ := out["device_code"].(string)
	code, _ := out["user_code"].(string)
	if status != 200 || device == "" || code == "" {
		e.t.Fatalf("device authorization for %s on %s: %d %v", principal, name, status, out)
	}
	return device, code
}

// deviceTokenAt is the device grant for principal on the factory at
// /f/<name>, approved by the session approver.
func (m *manyFactories) deviceTokenAt(name, principal string, approver *http.Cookie) string {
	e := m.e
	e.t.Helper()
	device, code := m.deviceAt(name, principal, "nuc-"+principal)
	if status, body := e.decide(approver, code, "approve"); status != 200 {
		e.t.Fatalf("approve %s on %s: %d %s", principal, name, status, body)
	}
	status, out := e.poll(device)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		e.t.Fatalf("device grant for %s on %s: %d %v", principal, name, status, out)
	}
	return token
}

// send is method path with bearer token, and its status.
func (m *manyFactories) send(method, path, token, body string) int {
	m.e.t.Helper()
	req, err := http.NewRequest(method, m.e.ts.URL+path, strings.NewReader(body))
	if err != nil {
		m.e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := m.e.do(req)
	resp.Body.Close()
	return resp.StatusCode
}

// client is a hub client of the factory at <base>/f/<name> ("" for the
// bare /v1/).
func (m *manyFactories) client(name, token string) *hub.Client {
	m.e.t.Helper()
	endpoint := m.e.ts.URL
	if name != "" {
		endpoint += server.HubPrefix + name
	}
	c, err := hub.NewClient(endpoint, token)
	if err != nil {
		m.e.t.Fatal(err)
	}
	return c
}

// AC1: with two more factory ledgers in the database, satelle-server starts
// and serves every one: the default at the bare /v1/ and each by hub ID or
// slug at /f/<factory>/v1/. Only the default is loaded at start; each other
// factory is loaded on its first request, and its heap is measured then.
func TestManyFactoriesServedAC1(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	if got := e.srv.LoadedFactories(); !slices.Equal(got, []string{m.press}) {
		t.Fatalf("AC1: loaded at start %v, want only the default %s", got, m.press)
	}
	if !strings.Contains(e.logs.String(), "the database holds 3 factory ledgers") {
		t.Fatalf("AC1: the start does not say it serves every factory:\n%s", e.logs.String())
	}
	for _, c := range []struct{ name, want string }{
		{"", m.press}, {"press", m.press}, {m.press, m.press}, {"mill", m.mill}, {m.mill, m.mill},
	} {
		snap, err := m.client(c.name, m.tokens[c.want]).Snapshot(t.Context())
		if err != nil {
			t.Fatalf("AC1: snapshot of %q: %v\n%s", c.name, err, e.logs.String())
		}
		if snap.State.HubID != c.want {
			t.Fatalf("AC1: %q serves factory %s, want %s", c.name, snap.State.HubID, c.want)
		}
	}
	if got := e.srv.LoadedFactories(); !slices.Equal(got, []string{m.press, m.mill}) {
		t.Fatalf("AC1: loaded %v after addressing mill, want press and mill (kiln not yet addressed)", got)
	}
	if _, ok := e.srv.Metrics.FactoryHeap(m.mill); !ok {
		t.Fatal("AC1: mill's heap is not measured on its first load")
	}
	// The ledger pool is sized to the three factories served.
	if got, want := e.srv.LedgerPoolMax(), server.LedgerPoolSize(3, pgxDefaultConns()); got != want || got < 8 {
		t.Fatalf("AC1: the ledger pool holds %d connections for three factories, want %d (at least 8)", got, want)
	}
	if _, ok := e.srv.Metrics.FactoryHeap(m.kiln); ok {
		t.Fatal("AC1: kiln's heap is measured before it was addressed")
	}
	resp, body := e.get(server.HubPrefix+"nowhere/v1/snapshot", map[string]string{"Authorization": "Bearer " + m.token})
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "no such factory") {
		t.Fatalf("AC1: an unknown factory: %s %s", resp.Status, body)
	}
}

// AC2: a command reaches only the factory its route names: it commits to
// that ledger and no other, reads only that factory's state, and never
// waits on another factory's lock.
func TestManyFactoriesCommandIsolationAC2(t *testing.T) {
	m := newManyFactories(t)
	ctx := t.Context()
	press, mill := m.client("", m.tokens[m.press]), m.client("mill", m.tokens[m.mill])
	before, err := press.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := mill.Command(ctx, addPrincipal("smith"))
	if err != nil {
		t.Fatalf("AC2: a command on mill: %v\n%s", err, m.e.logs.String())
	}
	if rep.Position.Hub != m.mill {
		t.Fatalf("AC2: the command answered from factory %s, want mill %s", rep.Position.Hub, m.mill)
	}
	after, err := press.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Position != before.Position {
		t.Fatalf("AC2: press moved from %+v to %+v on a command for mill", before.Position, after.Position)
	}
	if _, ok := after.State.Authority["smith"]; ok {
		t.Fatal("AC2: mill's principal appears on press")
	}
	millSnap, err := mill.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := millSnap.State.Authority["smith"]; !ok || millSnap.State.HubID != m.mill {
		t.Fatalf("AC2: mill does not hold its own command: %s %v", millSnap.State.HubID, millSnap.State.Authority)
	}
	var events uint64
	query(t, m.u, "SELECT count(*) FROM hub_events WHERE factory = '"+m.mill+"' AND seq = "+itoa(rep.Position.Head.Seq), &events)
	if events != 1 {
		t.Fatalf("AC2: mill's event at %d is not in mill's ledger", rep.Position.Head.Seq)
	}

	// Hold press's transaction lock on another connection: a command for
	// mill still commits, and a command for press waits on it.
	conn, err := pgx.Connect(context.Background(), m.u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	const lockTransaction = 0x5a7e11e1
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1, hashtext($2))", lockTransaction, m.press); err != nil {
		t.Fatal(err)
	}
	quick, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := mill.Command(quick, addPrincipal("cooper")); err != nil {
		t.Fatalf("AC2: a command for mill waited on press's lock: %v", err)
	}
	held, cancelHeld := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancelHeld()
	press.Retry = 0
	if _, err := press.Command(held, addPrincipal("baker")); err == nil {
		t.Fatal("AC2: a command for press committed while press's lock was held: the lock is not the factory's")
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_unlock($1, hashtext($2))", lockTransaction, m.press); err != nil {
		t.Fatal(err)
	}
}

func itoa(n uint64) string { b, _ := json.Marshal(n); return string(b) }

// Every token is bound to the factory it was issued for: a sign-in token, a
// device grant and a token of another factory's owner are each refused on
// every other factory, on every route (reads, commands, grants, members,
// events and blobs), whatever the principal's name, and the refused
// command writes nothing.
func TestManyFactoriesTokenRefusedOnAnotherFactory(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	worker := e.deviceToken("worker") // press's, approved by press's owner
	if who, err := m.client("", worker).Whoami(t.Context()); err != nil || who.Principal != "worker" {
		t.Fatalf("worker's device grant on press: %+v %v", who, err)
	}
	command, err := json.Marshal(addPrincipal("intruder"))
	if err != nil {
		t.Fatal(err)
	}
	routes := []struct{ method, path, body string }{
		{"GET", "/v1/whoami", ""}, {"GET", "/v1/snapshot", ""}, {"GET", "/v1/events?after=0", ""},
		{"GET", "/v1/grants", ""}, {"GET", "/v1/members", ""}, {"GET", "/v1/blobs/" + strings.Repeat("0", 64), ""},
		{"POST", "/v1/command", string(command)},
	}
	for _, c := range []struct {
		token, of string
		refused   []string
	}{
		{m.tokens[m.press], "bob's sign-in for press", []string{"mill", "kiln"}},
		{worker, "press's device grant for worker", []string{"mill", "kiln"}},
		{m.tokens[m.mill], "bob's sign-in for mill", []string{"", "kiln"}},
		{m.tokens["carol"], "kiln's bob (carol's sign-in)", []string{"", "mill"}},
		{m.tokens["zed"], "kiln's owner", []string{"", "mill"}},
	} {
		for _, name := range c.refused {
			for _, r := range routes {
				path := r.path
				if name != "" {
					path = server.HubPrefix + name + path
				}
				if status := m.send(r.method, path, c.token, r.body); status != http.StatusUnauthorized {
					t.Errorf("%s on %q: %s %s answered %d, want 401", c.of, name, r.method, r.path, status)
				}
			}
		}
	}
	for _, name := range []string{"", "mill", "kiln"} {
		owner := map[string]string{"": m.tokens[m.press], "mill": m.tokens[m.mill], "kiln": m.tokens["zed"]}[name]
		snap, err := m.client(name, owner).Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := snap.State.Authority["intruder"]; ok {
			t.Fatalf("a refused command wrote to %q", name)
		}
	}

	// Pages: a session reads a factory's pages only where its account is
	// bound; bob is bound in press and mill, carol only in kiln.
	bobSession, carolSession := e.session(bob), e.session(carol)
	for _, c := range []struct {
		session *http.Cookie
		page    string
		ok      bool
	}{{bobSession, "/f/mill", true}, {bobSession, "/f/kiln", false}, {carolSession, "/f/kiln", true}, {carolSession, "/f/mill", false}, {carolSession, "/f/press", false}} {
		resp, _ := e.get(c.page, nil, c.session)
		if (resp.StatusCode == http.StatusOK) != c.ok {
			t.Errorf("pages: %s answered %s, want allowed %v", c.page, resp.Status, c.ok)
		}
	}

	// Device approval: a device asking for kiln is decided only by a member
	// of kiln; bob, an owner of press and mill, is not one.
	_, code := m.deviceAt("kiln", "worker", "nuc-kiln")
	if status, body := e.decide(bobSession, code, "approve"); status != http.StatusForbidden || !strings.Contains(body, "not a member of the factory") {
		t.Fatalf("bob decided a device for kiln: %d %s", status, body)
	}
	kilnWorker := m.deviceTokenAt("kiln", "worker", e.session(zed))
	if who, err := m.client("kiln", kilnWorker).Whoami(t.Context()); err != nil || who.Principal != "worker" {
		t.Fatalf("kiln's device grant for worker on kiln: %+v %v", who, err)
	}
	for _, path := range []string{"/v1/whoami", server.HubPrefix + "mill/v1/whoami"} {
		if status := m.send("GET", path, kilnWorker, ""); status != http.StatusUnauthorized {
			t.Errorf("kiln's device grant at %s: %d", path, status)
		}
	}
	// A press device grant is not exchanged for kiln's lease credential.
	status, out := e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"},
		"subject_token": {worker}, "subject_token_type": {auth.AccessTokenType}, "resource": {m.resource("kiln")},
		"principal": {"worker"}, "item": {"sto_1"}, "epoch": {"1"}})
	if status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("press's device grant exchanged on kiln: %d %v", status, out)
	}
}

// The same principal name in two factories is two people with separate
// grants: bob of press and mill (bob's account) and bob of kiln (carol's
// account). Neither's token acts on the other's factory, each factory lists
// and revokes only its own grants, and hub members rm removes kiln's bob
// from kiln alone.
func TestManyFactoriesSamePrincipalNameSeparateGrants(t *testing.T) {
	m := newManyFactories(t)
	ctx := t.Context()
	kilnBob, pressBob := m.tokens["carol"], m.tokens[m.press]
	if who, err := m.client("kiln", kilnBob).Whoami(ctx); err != nil || who.Principal != "bob" {
		t.Fatalf("kiln's bob on kiln: %+v %v", who, err)
	}
	if who, err := m.client("", pressBob).Whoami(ctx); err != nil || who.Principal != "bob" {
		t.Fatalf("press's bob on press: %+v %v", who, err)
	}
	if status := m.send("GET", server.HubPrefix+"kiln/v1/whoami", pressBob, ""); status != http.StatusUnauthorized {
		t.Fatalf("press's bob on kiln: %d", status)
	}
	if status := m.send("GET", "/v1/whoami", kilnBob, ""); status != http.StatusUnauthorized {
		t.Fatalf("kiln's bob on press: %d", status)
	}

	kilnGrants, err := m.client("kiln", m.tokens["zed"]).ListGrants(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pressGrants, err := m.client("", pressBob).ListGrants(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var kilnBobGrant string
	for _, g := range kilnGrants {
		if g.Principal == "bob" {
			kilnBobGrant = g.ID
		}
	}
	if kilnBobGrant == "" {
		t.Fatalf("kiln does not list its bob's grant: %+v", kilnGrants)
	}
	for _, g := range pressGrants {
		if slices.ContainsFunc(kilnGrants, func(k hub.GrantInfo) bool { return k.ID == g.ID }) {
			t.Fatalf("press and kiln both list grant %s", g.ID)
		}
	}
	if _, err := m.client("", pressBob).RevokeGrant(ctx, kilnBobGrant); err == nil {
		t.Fatal("press's owner revoked kiln's grant")
	}
	if _, err := m.client("kiln", kilnBob).Whoami(ctx); err != nil {
		t.Fatalf("kiln's bob after press's owner tried to revoke its grant: %v", err)
	}

	// hub members rm works with several factories: kiln's owner removes
	// kiln's bob, whose kiln token ends; bob of press and mill stays.
	if _, err := m.client("kiln", m.tokens["zed"]).RemoveMember(ctx, "bob"); err != nil {
		t.Fatalf("hub members rm bob on kiln: %v", err)
	}
	if status := m.send("GET", server.HubPrefix+"kiln/v1/whoami", kilnBob, ""); status == http.StatusOK {
		t.Fatal("kiln's bob still reads kiln after members rm")
	}
	for name, token := range map[string]string{"": pressBob, "mill": m.tokens[m.mill]} {
		if who, err := m.client(name, token).Whoami(ctx); err != nil || who.Principal != "bob" {
			t.Fatalf("bob on %q after kiln removed its bob: %+v %v", name, who, err)
		}
	}
	members, err := m.client("", pressBob).ListMembers(ctx)
	if err != nil || !slices.ContainsFunc(members, func(x hub.Member) bool { return x.Principal == "bob" }) {
		t.Fatalf("press's members after kiln removed its bob: %+v %v", members, err)
	}
}

// Existing tokens bind to the default factory on migration: records written
// before factories were named are adopted by the default at start, so they
// act there and on no other factory.
func TestManyFactoriesExistingTokensAdoptedByDefault(t *testing.T) {
	m := newManyFactories(t)
	conn, err := pgx.Connect(context.Background(), m.u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for _, table := range []string{"auth_grants", "auth_signin_grants", "auth_bindings"} {
		if _, err := conn.Exec(t.Context(), "UPDATE "+table+" SET factory = '' WHERE factory = $1", m.press); err != nil {
			t.Fatal(err)
		}
	}
	m.e.restart(withDatabase(m.u, namedPress))
	var left int
	query(t, m.u, "SELECT count(*) FROM auth_grants WHERE factory = '' AND bucket = 'tokens'", &left)
	if left != 0 {
		t.Fatalf("%d tokens name no factory after the start", left)
	}
	if who, err := m.client("", m.tokens[m.press]).Whoami(t.Context()); err != nil || who.Principal != "bob" {
		t.Fatalf("an adopted token on the default factory: %+v %v", who, err)
	}
	if status := m.send("GET", server.HubPrefix+"mill/v1/whoami", m.tokens[m.press], ""); status != http.StatusUnauthorized {
		t.Fatalf("an adopted token on mill: %d", status)
	}
}

// The records written before factories were named stay the factory that was
// default when they were adopted: pinned in the database, they do not follow
// a later change of the default, and a record an older server writes naming
// no factory after the adoption is the pinned factory's too.
func TestManyFactoriesLegacyRecordsPinned(t *testing.T) {
	m := newManyFactories(t)
	conn, err := pgx.Connect(context.Background(), m.u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	legacy := func() {
		t.Helper()
		for _, table := range []string{"auth_grants", "auth_signin_grants", "auth_bindings"} {
			if _, err := conn.Exec(t.Context(), "UPDATE "+table+" SET factory = '' WHERE factory = $1", m.press); err != nil {
				t.Fatal(err)
			}
		}
	}
	legacy()
	m.e.restart(withDatabase(m.u, namedPress))
	var pinned string
	query(t, m.u, "SELECT factory FROM auth_legacy_factory", &pinned)
	if pinned != m.press {
		t.Fatalf("pinned %q, want the default press %s", pinned, m.press)
	}
	// An older server writes press's records naming no factory again, and
	// the default moves to mill.
	legacy()
	m.e.restart(withDatabase(m.u, func(c *server.Config) { c.DefaultFactory = m.mill }))
	if query(t, m.u, "SELECT factory FROM auth_legacy_factory", &pinned); pinned != m.press {
		t.Fatalf("the pin moved to %q with the default", pinned)
	}
	if status := m.send("GET", "/v1/whoami", m.tokens[m.press], ""); status != http.StatusUnauthorized {
		t.Fatalf("press's legacy token on the new default, mill: %d, want 401", status)
	}
	if who, err := m.client(m.press, m.tokens[m.press]).Whoami(t.Context()); err != nil || who.Principal != "bob" {
		t.Fatalf("press's legacy token on press: %+v %v", who, err)
	}
	if who, err := m.client("", m.tokens[m.mill]).Whoami(t.Context()); err != nil || who.Principal != "bob" {
		t.Fatalf("mill's token on mill, now the default: %+v %v", who, err)
	}
	// Written naming no factory while this server runs, read as the pinned
	// factory's, not the default's.
	legacy()
	if status := m.send("GET", "/v1/whoami", m.tokens[m.press], ""); status != http.StatusUnauthorized {
		t.Fatalf("a record naming no factory, on the default mill: %d, want 401", status)
	}
	if who, err := m.client(m.press, m.tokens[m.press]).Whoami(t.Context()); err != nil || who.Principal != "bob" {
		t.Fatalf("a record naming no factory, on the pinned press: %+v %v", who, err)
	}
}

// The pages and the sign-in serve every factory: /f lists each factory the
// account is a member of, /f/<slug> serves its pages, and the CLI signs in
// to <base>/f/<slug> as its own resource.
func TestManyFactoriesPagesAndSignIn(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	session := e.session(bob)
	resp, body := e.get("/f", nil, session)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/f: %s", resp.Status)
	}
	for slug, listed := range map[string]bool{"press": true, "mill": true, "kiln": false} {
		if strings.Contains(body, "/f/"+slug) != listed {
			t.Fatalf("/f lists %s for bob: %v, want %v:\n%s", slug, !listed, listed, body)
		}
	}
	if _, body := e.get("/f", nil, e.session(carol)); !strings.Contains(body, "/f/kiln") || strings.Contains(body, "/f/press") || strings.Contains(body, "/f/mill") {
		t.Fatalf("/f for carol lists other than kiln:\n%s", body)
	}
	if resp, body := e.get("/f/mill", nil, session); resp.StatusCode != http.StatusOK || !strings.Contains(body, "mill") {
		t.Fatalf("/f/mill: %s", resp.Status)
	}
	if resp, _ := e.get("/f/press", nil, session); resp.StatusCode != http.StatusOK {
		t.Fatalf("/f/press: %s", resp.Status)
	}
	resource := e.ts.URL + "/f/mill/v1"
	resp, body = e.get(auth.ProtectedResourceRoot+"/f/mill/v1", nil)
	var pr struct {
		Resource string `json:"resource"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &pr) != nil || pr.Resource != resource {
		t.Fatalf("protected resource of mill: %s %s", resp.Status, body)
	}
	if resp, _ := e.get(auth.ProtectedResourceRoot+"/f/nowhere/v1", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("protected resource of an unknown factory: %s", resp.Status)
	}
	status, out := e.postForm(auth.DeviceAuthorizationPath, url.Values{"client_id": {"satelle-cli"}, "resource": {resource}, "host": {"nuc"}})
	if status != 200 {
		t.Fatalf("device authorization for mill's resource: %d %v", status, out)
	}
	status, out = e.postForm(auth.DeviceAuthorizationPath, url.Values{"client_id": {"satelle-cli"}, "resource": {e.ts.URL + "/f/nowhere/v1"}, "host": {"nuc"}})
	if status != 400 {
		t.Fatalf("device authorization for an unknown factory's resource: %d %v", status, out)
	}
}

// AC4: a single-factory deployment keeps working unchanged: the bare /v1/
// serves it, nothing else is loaded, and /f/<slug>/v1/ is the same factory.
func TestOneFactoryUnchangedAC4(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, namedPress))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	id := e.srv.Ledger.ID()
	e.restart(withDatabase(u, namedPress))
	if strings.Contains(e.logs.String(), "factory ledgers") {
		t.Fatalf("AC4: a one-factory start logs several:\n%s", e.logs.String())
	}
	bare, err := e.client(token).Snapshot(t.Context())
	if err != nil || bare.State.HubID != id {
		t.Fatalf("AC4: the bare /v1/: %v", err)
	}
	c, err := hub.NewClient(e.ts.URL+server.HubPrefix+pressSlug, token)
	if err != nil {
		t.Fatal(err)
	}
	named, err := c.Snapshot(t.Context())
	if err != nil || named.Position != bare.Position {
		t.Fatalf("AC4: /f/press/v1/ serves %+v, the bare /v1/ %+v: %v", named.Position, bare.Position, err)
	}
	if got := e.srv.LoadedFactories(); !slices.Equal(got, []string{id}) {
		t.Fatalf("AC4: loaded %v", got)
	}
	if got := e.srv.LedgerPoolMax(); got != pgxDefaultConns() {
		t.Fatalf("AC4: a one-factory deployment's ledger pool is %d connections, pgx's default is %d", got, pgxDefaultConns())
	}
	if _, ok := e.srv.Metrics.FactoryHeap(id); !ok {
		t.Fatal("AC4: the default factory's heap is not measured")
	}
	var b strings.Builder
	e.srv.Metrics.Write(&b)
	if !strings.Contains(b.String(), "satelle_factory_heap_bytes{factory=\""+id+"\"}") {
		t.Fatalf("AC4: /metrics has no heap for the factory:\n%s", b.String())
	}
}

// pgxDefaultConns is pgxpool's own pool size: the larger of 4 and the CPUs.
func pgxDefaultConns() int32 { return int32(max(4, runtime.NumCPU())) }

// The /f page, the sign-in's factory list and device approval read each
// factory's principals from its head row: answering them loads no factory's
// chain, so ten factories are not pulled into memory by one page view. A
// factory's row is read again once its head moves.
func TestManyFactoriesListedWithoutLoadingChains(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	onlyDefault := func(when string) {
		t.Helper()
		if got := e.srv.LoadedFactories(); !slices.Equal(got, []string{m.press}) {
			t.Fatalf("%s loaded %v; only the default %s should be", when, got, m.press)
		}
	}
	session := e.session(bob)
	resp, body := e.get("/f", nil, session)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/f: %s", resp.Status)
	}
	for _, slug := range []string{"press", "mill"} {
		if !strings.Contains(body, "/f/"+slug) {
			t.Fatalf("/f does not list %s:\n%s", slug, body)
		}
	}
	onlyDefault("the /f page")

	got, err := e.srv.PersonFactories(auth.AccountKey(namespace, bob.Subject))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"mill", "press"}) {
		t.Fatalf("the sign-in's factories of bob: %v", got)
	}
	if got, err := e.srv.PersonFactories(auth.AccountKey(namespace, carol.Subject)); err != nil || !slices.Equal(got, []string{"kiln"}) {
		t.Fatalf("the sign-in's factories of carol: %v %v", got, err)
	}
	onlyDefault("the sign-in's factory list")

	// bob owns press, which holds the agent worker: approved from the rows.
	e.deviceToken("worker")
	// kiln alone holds kilnbot; kiln's bob (carol) is no owner of kiln.
	db, err := ledgerpg.Open(t.Context(), m.u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kiln := &factory.Factory{Store: db.Store(m.kiln)}
	if err := kiln.AddPrincipal("zed", "kilnbot", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	_, code := m.deviceAt("kiln", "kilnbot", "nuc-kilnbot")
	if status, body := e.decide(e.session(carol), code, "approve"); !strings.Contains(body, "only a person with role owner") {
		t.Fatalf("kiln's reviewer approved a device for kiln's agent: %d %s", status, body)
	}
	_, code = m.deviceAt("mill", "ghost", "nuc-ghost")
	if status, body := e.decide(session, code, "approve"); !strings.Contains(body, "principal ghost is not on the factory") {
		t.Fatalf("bob approved a device for a principal mill does not hold: %d %s", status, body)
	}
	m.deviceTokenAt("kiln", "kilnbot", e.session(zed))
	onlyDefault("device approval")

	// mill gains the agent smith: its head moved, so its row is read again
	// and bob, mill's owner, approves a device for smith.
	mill := &factory.Factory{Store: db.Store(m.mill)}
	if err := mill.AddPrincipal("bob", "smith", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	m.deviceTokenAt("mill", "smith", session)
	onlyDefault("device approval after a head moved")
}

// The ledger database reopened with the larger pool keeps the server's log:
// its own lines (a refused commit, the listener listening again) are not
// dropped on a hub of several factories. Each open logs the schema line, so
// the reopened database's is the second.
func TestManyFactoriesReopenedLedgerLogs(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	// pgx's default pool on a shared-cpu-1x machine: four connections, so
	// three factories reopen the ledger with a larger one on any host.
	sep := "?"
	if strings.Contains(m.u, "?") {
		sep = "&"
	}
	mark := len(e.logs.String())
	e.restart(withDatabase(m.u+sep+"pool_max_conns=4", namedPress))
	if got, want := e.srv.LedgerPoolMax(), server.LedgerPoolSize(3, 4); got != want {
		t.Fatalf("the ledger pool holds %d connections over a base of 4, want %d", got, want)
	}
	started := e.logs.String()[mark:]
	if !strings.Contains(started, "ledger pool: ") {
		t.Fatalf("the ledger was not reopened with a larger pool:\n%s", started)
	}
	if n := strings.Count(started, "ledger in Postgres: schema at version"); n != 2 {
		t.Fatalf("%d schema lines at the start of a hub of several factories, want 2 (the reopened ledger logs nothing):\n%s", n, started)
	}
}

func TestLedgerPoolSize(t *testing.T) {
	for _, c := range []struct {
		n          int
		base, want int32
	}{{0, 4, 4}, {1, 4, 4}, {1, 16, 16}, {2, 4, 6}, {3, 4, 8}, {10, 4, 22}, {50, 4, server.MaxLedgerConns}, {3, 16, 16}, {50, 32, 32}} {
		if got := server.LedgerPoolSize(c.n, c.base); got != c.want {
			t.Errorf("%d factories over pgx's %d: %d connections, want %d", c.n, c.base, got, c.want)
		}
	}
}

// A failing intake of a factory besides the default is logged against that
// factory, not lost.
func TestIntakeFailureIsLogged(t *testing.T) {
	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	// The hub logs a failing intake through its Logf, once.
	server.FactoryLogf(logf, "mill")("intake checks of %s pending: %v", "sto_1", errors.New("checks pending"))
	if len(lines) != 1 || !strings.Contains(lines[0], "mill") || !strings.Contains(lines[0], "sto_1") || !strings.Contains(lines[0], "checks pending") {
		t.Fatalf("logged %q", lines)
	}
}
