package server_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

func TestMain(m *testing.M) {
	if url := os.Getenv("SATELLE_TEST_REFRESH_CHILD"); url != "" {
		os.Exit(refreshChild(url))
	}
	os.Exit(pgtest.Main(m))
}

// withDatabase is a config edit keeping the sign-in records in the
// database at u.
func withDatabase(u string, more ...func(*server.Config)) func(*server.Config) {
	return func(c *server.Config) {
		c.DatabaseURL = u
		c.LedgerAudit = "1" // tests audit every commit
		for _, f := range more {
			f(c)
		}
	}
}

// restart starts another satelle-server on e's volume and database, as a
// restart or a second machine would, and serves it.
func (e *env) restart(edit func(*server.Config)) {
	e.t.Helper()
	srv, err := e.start(edit)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { srv.Close() })
	e.use(srv)
}

func passwordOf(t *testing.T, u string) string {
	t.Helper()
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := parsed.User.Password()
	return p
}

// AC2: with SATELLE_SERVER_DATABASE_URL set, accounts, bindings, sessions,
// tokens, codes and device requests live in Postgres: sign-in, satelle
// login and a device approval work, nothing is written under auth/, and
// all of it survives a restart (or a second machine). AC6: no log line
// carries the URL's password.
func TestDatabaseKeepsSignInRecords(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, deviceVolume(t), withDatabase(u))
	first := e.srv // e.restart replaces e.srv and closes its own servers
	t.Cleanup(func() { first.Close() })
	if e.srv.Store.Dir != "" {
		t.Fatalf("AC2: a file store: %s", e.srv.Store.Dir)
	}
	session := e.session(bob)
	owner, ok, err := e.srv.Store.Owner()
	if err != nil || !ok || owner.Principal != "bob" {
		t.Fatalf("AC2: owner binding: %+v %v %v", owner, ok, err)
	}
	token, principal := e.accessToken(bob)
	if principal != "bob" {
		t.Fatalf("AC2: token principal %q", principal)
	}
	device, code := e.deviceRequest("worker", "nuc-agents")

	// Restart: the session, the token and the pending device request were
	// kept in the database.
	e.restart(withDatabase(u))
	if status, body := e.decide(session, code, "approve"); status != 200 || !strings.Contains(body, "Approved") {
		t.Fatalf("AC2: approve after a restart: %d %s", status, body)
	}
	e.restart(withDatabase(u))
	status, out := e.poll(device)
	deviceToken, _ := out["access_token"].(string)
	if status != 200 || deviceToken == "" {
		t.Fatalf("AC2: poll after a restart: %d %v", status, out)
	}
	for tok, want := range map[string]string{token: "bob", deviceToken: "worker"} {
		rep, err := e.client(tok).Snapshot(context.Background())
		if err != nil || rep.Principal != want {
			t.Errorf("AC2: /v1 as %s: %v %q", want, err, rep.Principal)
		}
	}
	if _, err := os.Stat(filepath.Join(e.data, "auth")); !os.IsNotExist(err) {
		t.Errorf("AC2: sign-in records written to the volume: %v", err)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "sign-in records in Postgres") {
		t.Errorf("AC2: no log line says where the records are:\n%s", logs)
	}
	if p := passwordOf(t, u); p != "" && strings.Contains(logs, p) {
		t.Errorf("AC6: the database password appears in the log:\n%s", logs)
	}
}

// AC2: on an empty volume the pending owner's binding is kept in Postgres.
func TestDatabasePendingOwner(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv // e.restart replaces e.srv and closes its own servers
	t.Cleanup(func() { first.Close() })
	if !e.srv.AwaitingOwner() {
		t.Fatal("not awaiting its owner")
	}
	e.session(bob)
	mark := len(e.logs.String())
	e.restart(withDatabase(u))
	if !strings.Contains(e.logs.String()[mark:], `pending owner bound: principal "bob"; the volume awaits`) {
		t.Fatalf("AC2: the pending owner is not bound after a restart:\n%s", e.logs.String())
	}
	entries, _ := os.ReadDir(e.data)
	for _, x := range entries {
		if x.Name() != "lost+found" {
			t.Errorf("AC2: %s written to the empty volume", x.Name())
		}
	}
}

// AC2: a connection failure at start is a startup error naming
// SATELLE_SERVER_DATABASE_URL, never a fallback to the files; AC6: neither the
// error nor the log carries the URL's password.
func TestDatabaseUnreachableIsAStartupError(t *testing.T) {
	pgServer, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	const password = "Very-s3cret-db-pa55"
	wrong := *pgServer
	wrong.User = url.UserPassword(pgServer.User.Username(), password)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := wrong
	refused.Host = l.Addr().String()
	l.Close()
	e := newEnv(t, volume(t), nil) // a file store first: the volume holds auth/ files
	for name, u := range map[string]string{"wrong password": wrong.String(), "refused": refused.String(), "not a URL": "postgres://u:" + password + "@[::1"} {
		srv, err := e.start(withDatabase(u))
		if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_DATABASE_URL") {
			t.Errorf("AC2: %s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), password) || strings.Contains(e.logs.String(), password) {
			t.Errorf("AC6: %s: the password leaked: %v\n%s", name, err, e.logs.String())
		}
		if srv != nil {
			t.Errorf("AC2: %s: fell back to the files", name)
		}
	}
}

// AC4: a volume with auth/ files and an empty database: without
// --import-auth-files satelle-server refuses to start and says what to do;
// with it every record is copied in one transaction, the counts are logged,
// the files stay, the imported sign-ins keep working, and a second start
// does not import again.
func TestDatabaseImportsAuthFiles(t *testing.T) {
	e := newEnv(t, deviceVolume(t), nil)
	session := e.session(bob)
	token, _ := e.accessToken(bob)
	e.bind(carol, "carol")
	authDir := filepath.Join(e.data, "auth")
	before := treeOf(t, authDir)

	u := pgtest.Schema(t)
	_, err := e.start(withDatabase(u))
	if err == nil || !strings.Contains(err.Error(), "--import-auth-files") || !strings.Contains(err.Error(), "remove the files") {
		t.Fatalf("AC4: started with auth files and no flag: %v", err)
	}
	importing := withDatabase(u, func(c *server.Config) { c.ImportAuthFiles = true })
	e.restart(importing)
	logs := e.logs.String()
	if !strings.Contains(logs, "imported the auth files under "+authDir+" into the database in one transaction: 1 accounts, 2 bindings, 1 tokens, 1 sessions, 0 codes") {
		t.Fatalf("AC4: no import counts logged:\n%s", logs)
	}
	if treeOf(t, authDir) != before {
		t.Fatal("AC4: the import changed the auth files")
	}
	if rep, err := e.client(token).Snapshot(context.Background()); err != nil || rep.Principal != "bob" {
		t.Fatalf("AC4: an imported token: %v %q", err, rep.Principal)
	}
	if status, _ := e.get(auth.DevicePath, nil, session); status.StatusCode != 200 {
		t.Fatalf("AC4: an imported session: %s", status.Status)
	}

	// A second start, with or without the flag, imports nothing again.
	for _, edit := range []func(*server.Config){importing, withDatabase(u)} {
		mark := len(e.logs.String())
		e.restart(edit)
		later := e.logs.String()[mark:]
		if strings.Contains(later, "imported the auth files under") || !strings.Contains(later, "not read or imported again") {
			t.Fatalf("AC4: a second start:\n%s", later)
		}
	}
	if !strings.Contains(e.logs.String(), "owner bound") {
		t.Fatal("AC4: the imported owner binding is not bound")
	}
	if p := passwordOf(t, u); p != "" && strings.Contains(e.logs.String(), p) {
		t.Errorf("AC6: the database password appears in the log")
	}
}

// AC1: without SATELLE_SERVER_DATABASE_URL the records stay in the volume's
// auth/ files, and --import-auth-files alone is refused.
func TestNoDatabaseKeepsFiles(t *testing.T) {
	if c := server.FromEnv(func(k string) string {
		if k == "SATELLE_SERVER_DATABASE_URL" {
			return " postgres://x "
		}
		return ""
	}); c.DatabaseURL != "postgres://x" {
		t.Fatalf("FromEnv: %q", c.DatabaseURL)
	}
	e := newEnv(t, volume(t), nil)
	if e.srv.Store.Dir != filepath.Join(e.data, "auth") {
		t.Fatalf("AC1: store at %q", e.srv.Store.Dir)
	}
	e.session(bob)
	if e.count("sessions") != 1 || e.count("bindings") != 1 || e.count("accounts") != 1 {
		t.Fatal("AC1: the sign-in was not kept in files")
	}
	if _, err := e.start(func(c *server.Config) { c.ImportAuthFiles = true }); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_DATABASE_URL") {
		t.Fatalf("AC1: --import-auth-files without a database: %v", err)
	}
}

func treeOf(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		b.WriteString(p + " " + string(data) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// AC5, AC7: docs/HOSTING.md lists SATELLE_SERVER_DATABASE_URL as a secret, the
// migration and the import flag, and no longer says there are no database
// credentials; README's Local checks say how the tests get Postgres.
func TestDocsDescribeTheDatabase(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join("..", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	hosting := read("docs/HOSTING.md")
	for _, want := range []string{"| `SATELLE_SERVER_DATABASE_URL` | **Secret**", "auth_migrations", "advisory lock", "--import-auth-files"} {
		if !strings.Contains(hosting, want) {
			t.Errorf("AC7: docs/HOSTING.md lacks %q", want)
		}
	}
	if strings.Contains(hosting, "No database credentials") {
		t.Error("AC7: docs/HOSTING.md still says there are no database credentials")
	}
	readme := read("README.md")
	local := readme[strings.Index(readme, "## Local checks"):]
	for _, want := range []string{"SATELLE_TEST_POSTGRES_URL", "make test-postgres", "postgres:17-alpine", "own schema", "never skip"} {
		if !strings.Contains(local, want) {
			t.Errorf("AC5: README Local checks lacks %q", want)
		}
	}
}
