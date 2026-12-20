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
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

// manyFactories is one database holding three factory ledgers: press (the
// default, the oldest, owned by bob), mill (owned by bob) and kiln (owned by
// zed, with bob a reviewer and the agent worker, which press holds too).
type manyFactories struct {
	e                 *env
	u                 string
	token             string
	press, mill, kiln string
}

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
		for name, p := range map[string]kernel.Principal{
			"bob":    {Person: true, Roles: []string{"reviewer"}},
			"worker": {Roles: []string{"worker"}},
		} {
			if err := f.AddPrincipal("zed", name, p); err != nil {
				t.Fatal(err)
			}
		}
	})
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
		snap, err := m.client(c.name, m.token).Snapshot(t.Context())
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
	press, mill := m.client("", m.token), m.client("mill", m.token)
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

// AC2: the factory is checked against the token: a bearer acts on a factory
// only as a principal of that factory's ledger, and a device grant that an
// owner of press approved for its agent worker does not act on kiln, which
// holds a worker of its own but whose owner approved nothing.
func TestManyFactoriesTokenBindingAC2(t *testing.T) {
	m := newManyFactories(t)
	e := m.e
	device := e.deviceToken("worker")
	if who, err := m.client("", device).Whoami(t.Context()); err != nil || who.Principal != "worker" {
		t.Fatalf("AC2: worker's device grant on press: %+v %v", who, err)
	}
	status, rep := e.bearer(server.HubPrefix+"kiln/v1/whoami", device)
	if status != http.StatusForbidden {
		t.Fatalf("AC2: press's device grant for worker on kiln: %d %+v", status, rep)
	}
	// bob is a person on kiln, so bob's own sign-in reads it; mill's owner
	// is bob too, and the device grant's approver owns it, but mill has no
	// worker.
	if who, err := m.client("kiln", m.token).Whoami(t.Context()); err != nil || who.Principal != "bob" {
		t.Fatalf("AC2: bob on kiln: %+v %v", who, err)
	}
	if status, _ := e.bearer(server.HubPrefix+"mill/v1/whoami", device); status != http.StatusForbidden {
		t.Fatalf("AC2: worker on mill, whose ledger holds no worker: %d", status)
	}
	// kiln's grants list shows only kiln's principals' grants, and members
	// are never removed through one factory of several.
	status, rep = e.bearer(server.HubPrefix+"mill/v1/grants", m.token)
	if status != http.StatusOK {
		t.Fatalf("AC2: mill's grants: %d %+v", status, rep)
	}
	for _, g := range rep.Grants {
		if g.Principal == "worker" {
			t.Fatalf("AC2: mill lists press's worker grant %+v", g)
		}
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
	for _, slug := range []string{"press", "mill", "kiln"} {
		if !strings.Contains(body, "/f/"+slug) {
			t.Fatalf("/f does not list %s:\n%s", slug, body)
		}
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
	for _, slug := range []string{"press", "mill", "kiln"} {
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
	if !slices.Equal(got, []string{"kiln", "mill", "press"}) {
		t.Fatalf("the sign-in's factories of bob: %v", got)
	}
	onlyDefault("the sign-in's factory list")

	// bob owns press, which holds the agent worker: approved from the rows.
	e.deviceToken("worker")
	// kiln alone holds kilnbot, and bob is no owner of kiln.
	db, err := ledgerpg.Open(t.Context(), m.u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kiln := &factory.Factory{Store: db.Store(m.kiln)}
	if err := kiln.AddPrincipal("zed", "kilnbot", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	_, code := e.deviceRequest("kilnbot", "nuc-kilnbot")
	if status, body := e.decide(e.session(bob), code, "approve"); !strings.Contains(body, "only a person with role owner") {
		t.Fatalf("bob approved a device for kiln's agent: %d %s", status, body)
	}
	_, code = e.deviceRequest("ghost", "nuc-ghost")
	if status, body := e.decide(e.session(bob), code, "approve"); !strings.Contains(body, "not on the ledger of any factory") {
		t.Fatalf("bob approved a device for a principal of no factory: %d %s", status, body)
	}
	onlyDefault("device approval")

	// mill gains the agent smith: its head moved, so its row is read again
	// and bob, mill's owner, approves a device for smith.
	mill := &factory.Factory{Store: db.Store(m.mill)}
	if err := mill.AddPrincipal("bob", "smith", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	e.deviceToken("smith")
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
	fail := server.LoggedIntake(logf, "mill", func(context.Context, *factory.Factory, string) error { return errors.New("checks pending") })
	if err := fail(t.Context(), nil, "sto_1"); err == nil {
		t.Fatal("the failure was swallowed")
	}
	pass := server.LoggedIntake(logf, "mill", func(context.Context, *factory.Factory, string) error { return nil })
	if err := pass(t.Context(), nil, "sto_2"); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "mill") || !strings.Contains(lines[0], "sto_1") || !strings.Contains(lines[0], "checks pending") {
		t.Fatalf("logged %q", lines)
	}
}
