package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

// query runs sql on its own connection to u and scans one row.
func query(t *testing.T, u, sql string, dest ...any) {
	t.Helper()
	c := context.Background()
	conn, err := pgx.Connect(c, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(c)
	if err := conn.QueryRow(c, sql).Scan(dest...); err != nil {
		t.Fatal(err)
	}
}

// AC1, AC5, AC7: with SATELLE_SERVER_DATABASE_URL set on an empty volume,
// satelle-server migrates the ledger tables, the owner's init creates the
// factory's ledger in Postgres (nothing under authority/ on the volume),
// commands commit there, and a restart loads and verifies it and serves it
// with no fold. No log line carries the URL's password.
func TestDatabaseKeepsTheLedger(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	if e.srv.Ledger == nil || !e.srv.AwaitingOwner() {
		t.Fatalf("AC1: ledger store %v, awaiting %v", e.srv.Ledger, e.srv.AwaitingOwner())
	}
	var tables int
	query(t, u, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()
		AND table_name IN ('hub_factories', 'hub_heads', 'hub_events', 'hub_blobs')`, &tables)
	if tables != 4 {
		t.Fatalf("AC1: %d of the ledger tables", tables)
	}
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatalf("AC1: init into Postgres: %v\n%s", err, e.logs.String())
	}
	id := e.srv.Ledger.ID()
	if id == "" {
		t.Fatal("AC1: init bound no factory")
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	rep, err := e.client(token).Command(t.Context(), grant)
	if err != nil {
		t.Fatalf("AC1: a command: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(e.data, "authority")); !os.IsNotExist(err) {
		t.Fatalf("AC1: a ledger was written to the volume: %v", err)
	}
	var events, head uint64
	query(t, u, `SELECT (SELECT count(*) FROM hub_events), (SELECT seq FROM hub_heads)`, &events, &head)
	if events != rep.Position.Head.Seq || head != events {
		t.Fatalf("AC1: %d events, head %d, reply at %d", events, head, rep.Position.Head.Seq)
	}

	// AC5: a restarted process loads the head row and every event, verifies
	// them and serves the factory.
	mark := len(e.logs.String())
	e.restart(withDatabase(u))
	if e.srv.AwaitingOwner() || e.srv.Ledger == nil || e.srv.Ledger.ID() != id {
		t.Fatalf("AC5: after a restart: awaiting %v, ledger %v", e.srv.AwaitingOwner(), e.srv.Ledger)
	}
	if !strings.Contains(e.logs.String()[mark:], "ledger in Postgres: factory "+id+" at sequence") {
		t.Fatalf("AC5: no verified load logged:\n%s", e.logs.String()[mark:])
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil || snap.Position != rep.Position {
		t.Fatalf("AC5: snapshot after a restart at %+v, want %+v: %v", snap.Position, rep.Position, err)
	}
	if _, ok := snap.State.Authority["worker"]; !ok {
		t.Fatal("AC5: the committed grant is missing after a restart")
	}
	if p := passwordOf(t, u); p != "" && strings.Contains(e.logs.String(), p) {
		t.Errorf("AC7: the database password appears in the log")
	}

	// A seed is not unpacked onto the volume of a database-backed hub.
	fresh := newEnv(t, emptyVolume(t), withDatabase(pgtest.Schema(t)))
	t.Cleanup(func() { fresh.srv.Close() })
	tok, _ := fresh.accessToken(bob)
	resp, body := fresh.get("/v1/seed", map[string]string{"Authorization": "Bearer " + tok, "Satelle-Protocol": strconv.Itoa(hub.Protocol)})
	if resp.StatusCode != 409 || !strings.Contains(body, "Postgres") {
		t.Fatalf("GET /v1/seed on a database-backed hub: %s %s", resp.Status, body)
	}
}

// AC4: a ledger altered in the database by other means: satelle-server still
// starts (sign-in serves), and the factory refuses reads and writes, saying
// to run satelle doctor --fix.
func TestAlteredLedgerInDatabase(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	c := context.Background()
	conn, err := pgx.Connect(c, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`ALTER TABLE hub_events DISABLE TRIGGER USER`,
		`UPDATE hub_events SET event = convert_to(replace(convert_from(event, 'UTF8'), '"press"', '"forged"'), 'UTF8') WHERE seq = 1`,
		`ALTER TABLE hub_events ENABLE TRIGGER USER`,
	} {
		if _, err := conn.Exec(c, sql); err != nil {
			t.Fatal(err)
		}
	}
	conn.Close(c)
	mark := len(e.logs.String())
	e.restart(withDatabase(u))
	if !strings.Contains(e.logs.String()[mark:], "satelle doctor --fix") {
		t.Fatalf("AC4: the start does not say to run satelle doctor --fix:\n%s", e.logs.String()[mark:])
	}
	if code, rep := e.bearer("/v1/snapshot", token); code == 200 || !strings.Contains(rep.Error, "satelle doctor --fix") {
		t.Fatalf("AC4: an altered ledger served: %d %q", code, rep.Error)
	}
}

// The volume's ledger stays in use while the database holds no factory
// ledger (it is not imported by this release).
func TestVolumeLedgerStaysUntilImported(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, volume(t), withDatabase(u))
	t.Cleanup(func() { e.srv.Close() })
	if e.srv.Ledger != nil || e.srv.Factory.Store != nil || e.srv.Factory.Dir != e.data {
		t.Fatalf("the volume's ledger is not served: %+v", e.srv.Factory)
	}
	if !strings.Contains(e.logs.String(), "stays in use until it is imported") {
		t.Fatalf("no log line says the ledger stays on the volume:\n%s", e.logs.String())
	}
}

// AC6: without SATELLE_SERVER_DATABASE_URL the ledger stays on the volume as
// today: a held ledger is served from its state.json, and an empty volume's
// init writes authority/state.json.
func TestNoDatabaseKeepsLedgerOnVolume(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	if e.srv.Ledger != nil || e.srv.Factory.Store != nil {
		t.Fatal("AC6: a database store without SATELLE_SERVER_DATABASE_URL")
	}
	empty := newEnv(t, emptyVolume(t), func(c *server.Config) {})
	token, _ := empty.accessToken(bob)
	if _, err := empty.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	if empty.srv.Ledger != nil {
		t.Fatal("AC6: a database store without SATELLE_SERVER_DATABASE_URL")
	}
	if _, err := os.Stat(filepath.Join(empty.data, "authority", "state.json")); err != nil {
		t.Fatalf("AC6: init did not write the volume's ledger: %v", err)
	}
}
