package auth

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

// AC2: machines starting together apply the versioned migrations once, in
// one transaction under an advisory lock, and a restart applies none.
func TestPostgresMigrationsApplyOnce(t *testing.T) {
	u := pgtest.Schema(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := OpenPostgres(context.Background(), u, nil)
			if err == nil {
				s.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("AC2: concurrent start: %v", err)
		}
	}
	var logs []string
	s, err := OpenPostgres(context.Background(), u, func(f string, a ...any) { logs = append(logs, f) })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	versions := queryInts(t, u, `SELECT version FROM auth_migrations ORDER BY version`)
	if len(versions) != SchemaVersion() || versions[0] != 1 || versions[len(versions)-1] != SchemaVersion() {
		t.Fatalf("AC2: migrations recorded %v, want 1..%d once each", versions, SchemaVersion())
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "schema at version") {
		t.Fatalf("AC2: a restart must apply no migration: %v", logs)
	}
	// Every record the story names has its table.
	for _, table := range []string{"auth_accounts", "auth_bindings", "auth_grants", "auth_codes", "auth_device_requests", "auth_device_failures", "auth_invitations", "auth_imports"} {
		if n := queryInts(t, u, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = '`+table+`'`); n[0] != 1 {
			t.Errorf("AC2: no table %s", table)
		}
	}
}

// AC2: a database newer than this build is refused, not used.
func TestPostgresRefusesNewerSchema(t *testing.T) {
	u := pgtest.Schema(t)
	openPostgres(t, u)
	exec(t, u, `INSERT INTO auth_migrations (version) VALUES (999)`)
	if _, err := OpenPostgres(context.Background(), u, nil); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("AC2: a newer schema: %v", err)
	}
}

// AC2, AC3: the owner claim binds once when two machines race for it.
func TestPostgresOwnerClaimAcrossMachines(t *testing.T) {
	u := pgtest.Schema(t)
	ownerClaimRace(t, []*Store{openPostgres(t, u), openPostgres(t, u)})
}

// AC2: device requests live in Postgres: requested on one machine, polled
// and decided on another; the wrong-code lockout holds across machines.
func TestPostgresDeviceRequestsAcrossMachines(t *testing.T) {
	u := pgtest.Schema(t)
	a, b := openPostgres(t, u), openPostgres(t, u)
	c := &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	a.Now, b.Now = c.now, c.now
	deviceRequestFlow(t, a, b, c)

	keys := []string{"session:s", "account:a"}
	for i := range DeviceMaxFailures {
		stores := []*Store{a, b}
		stores[i%2].tryUserCode(keys, "WRONGCOD", c.t, func(*deviceRequest) bool { return false })
	}
	if locked, _, _, err := a.tryUserCode(keys, "WRONGCOD", c.t, func(*deviceRequest) bool { return false }); locked.IsZero() || err != nil {
		t.Fatalf("AC2: wrong codes on two machines must lock out on both: %v %v", locked, err)
	}
}

// AC2, AC6: a connection failure at start is an error that never carries
// the URL's password.
func TestPostgresConnectFailureHidesPassword(t *testing.T) {
	server, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	const password = "s3cret-Pa55word"
	wrong := *server
	wrong.User = url.UserPassword(server.User.Username(), password)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	refused := wrong
	refused.Host = closed
	for name, u := range map[string]string{
		"wrong password":     wrong.String(),
		"connection refused": refused.String(),
		"malformed":          "postgres://user:" + password + "@host:notaport/db",
		"keyword form":       "host=" + closed + " user=u password=" + password + " connect_timeout=2",
	} {
		_, err := OpenPostgres(context.Background(), u, nil)
		if err == nil {
			t.Fatalf("%s: opened", name)
		}
		if strings.Contains(err.Error(), password) {
			t.Errorf("AC6: %s: the error carries the password: %v", name, err)
		}
	}
}

func TestRedact(t *testing.T) {
	for _, tc := range []struct{ url, msg string }{
		{"postgres://u:p%40ss@h/db", "failed for p@ss and p%40ss"},
		{"postgres://u@h/db?password=p@ss", "failed for p@ss"},
		{"host=h password='p ss'", "failed for p ss"},
		// AC6: a query password is redacted without userinfo too.
		{"postgres://h/db?password=p@ss&sslmode=require", "failed for p@ss"},
		{"postgres://h/db?password=p%40ss&sslmode=require", "failed for p@ss and p%40ss"},
	} {
		if got := redact(tc.msg, tc.url); strings.Contains(got, "ss") {
			t.Errorf("AC6: %q from %q: %q", tc.msg, tc.url, got)
		}
	}
}

// AC4: every file record is copied in one transaction with its counts, the
// files are left in place, a second import is refused, and the copied
// records work.
func TestImportFiles(t *testing.T) {
	files, c := newStore(t)
	acct, err := files.SaveAccount(Account{Namespace: "n", Subject: "s", Email: "bob@x", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := files.BindOwner(acct.Key(), "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	tok, _ := files.IssueToken(acct.Key(), KindPerson, time.Hour)
	dev, _ := files.IssueDeviceToken(acct.Key(), "worker", "build-1", time.Hour)
	lease, err := files.IssueLeaseToken(dev, "claude", "sto_x", 3)
	if err != nil {
		t.Fatal(err)
	}
	signIn, err := files.IssueGrant(acct.Key(), KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	sess := mustSession(t, files, acct.Key())
	code, _ := files.IssueCode(Code{Account: acct.Key(), ClientID: CLIClientID, RedirectURI: "r", Resource: "x", Challenge: "c"})
	client, err := files.RegisterClient(MCPClient{Name: "Claude", RedirectURIs: []string{"https://claude.example/cb"}, GrantTypes: []string{"authorization_code", "refresh_token"}, Source: "203.0.113.9"})
	if err != nil {
		t.Fatal(err)
	}
	mcp, err := files.IssueMCPGrant(acct.Key(), client.ID, client.Name, []string{"F", "G"}, ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	gone, err := files.IssueMCPGrant(acct.Key(), client.ID, client.Name, []string{"F"}, ScopeWrite)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.RevokeGrant(gone.Grant.ID); err != nil {
		t.Fatal(err)
	}
	mcpCode, _ := files.IssueCode(Code{Account: acct.Key(), ClientID: client.ID, ClientName: client.Name, RedirectURI: "https://claude.example/cb", Resource: "https://x/mcp", Challenge: "m", Factories: []string{"F"}, Scope: ScopeRead})
	if ok, err := HasFiles(files.Dir); !ok || err != nil {
		t.Fatal("HasFiles:", ok, err)
	}
	before := tree(t, files.Dir)

	s := openPostgres(t, pgtest.Schema(t))
	s.Now = c.now
	if _, ok, err := s.Imported(); ok || err != nil {
		t.Fatal("imported before the import", ok, err)
	}
	n, err := s.ImportFiles(files.Dir)
	if err != nil || n != (ImportCounts{Accounts: 1, Bindings: 1, Tokens: 5, Sessions: 1, Codes: 2, Grants: 4, Refresh: 2, Clients: 1, Revoked: 1}) {
		t.Fatalf("AC4: import: %+v %v", n, err)
	}
	if n.String() != "1 accounts, 1 bindings, 5 tokens, 1 sessions, 2 codes, 4 grants, 2 refresh tokens, 0 invitations, 1 MCP clients, 1 revoked grants" {
		t.Errorf("AC4: counts %q", n)
	}
	if at, ok, err := s.Imported(); !ok || err != nil || !at.Equal(c.t) {
		t.Fatal("AC4: import not recorded", at, ok, err)
	}
	if after := tree(t, files.Dir); after != before {
		t.Fatalf("AC4: the files changed:\n%s\n%s", before, after)
	}
	if _, err := s.ImportFiles(files.Dir); !errors.Is(err, ErrImported) {
		t.Fatalf("AC4: a second import: %v", err)
	}
	// The records work as they did.
	if p, err := s.Authenticate(tok); err != nil || p != "bob" {
		t.Fatalf("imported token: %q %v", p, err)
	}
	if p, err := s.Authenticate(dev); err != nil || p != "worker" {
		t.Fatalf("imported device grant: %q %v", p, err)
	}
	// login-06 AC1: a lease credential keeps its item, epoch, dispatcher
	// and parent device grant through the import.
	if p, scope, err := s.AuthenticateScoped(lease); err != nil || p != "claude" || scope == nil || *scope != (hub.Scope{Item: "sto_x", Epoch: 3}) {
		t.Fatalf("imported lease credential: %q %+v %v", p, scope, err)
	}
	if p, err := s.Authenticate(signIn.AccessToken); err != nil || p != "bob" {
		t.Fatalf("story 02: imported sign-in grant: %q %v", p, err)
	}
	if next, err := s.Refresh(signIn.RefreshToken); err != nil || next.Grant.ID != signIn.Grant.ID {
		t.Fatalf("story 02: imported refresh token: %+v %v", next.Grant, err)
	}
	fileSignIns, _ := files.Grants()
	if pgSignIns, err := s.Grants(); err != nil || len(pgSignIns) != len(fileSignIns) || len(pgSignIns) != 4 {
		t.Fatalf("story 02: imported grant records: %+v of %+v, %v", pgSignIns, fileSignIns, err)
	}
	fileGrants, _ := files.Tokens()
	pgGrants, err := s.Tokens()
	if err != nil || len(pgGrants) < len(fileGrants) {
		t.Fatalf("imported grants: %d of %d, %v", len(pgGrants), len(fileGrants), err)
	}
	for _, want := range fileGrants {
		if !slices.ContainsFunc(pgGrants, func(g TokenRecord) bool {
			return g.ID == want.ID && g.Kind == want.Kind && g.Item == want.Item && g.Epoch == want.Epoch &&
				g.Dispatcher == want.Dispatcher && g.Parent == want.Parent && g.GrantID == want.GrantID
		}) {
			t.Errorf("imported grant %s lost its fields: %+v", want.ID, want.Grant)
		}
	}
	if a, err := s.Session(sess); err != nil || a != acct.Key() {
		t.Fatalf("imported session: %q %v", a, err)
	}
	if got, err := s.RedeemCode(code); err != nil || got.Challenge != "c" {
		t.Fatalf("imported code: %+v %v", got, err)
	}
	if got, err := s.Client(client.ID); err != nil || got.Name != "Claude" || !slices.Equal(got.RedirectURIs, client.RedirectURIs) || !slices.Equal(got.GrantTypes, client.GrantTypes) || got.Source != client.Source {
		t.Fatalf("AC2: imported MCP client: %+v %v", got, err)
	}
	if g, p, err := s.MCPAccess(mcp.AccessToken); err != nil || p != acct.Key() || g.ClientID != client.ID || g.ClientName != "Claude" || !slices.Equal(g.Factories, []string{"F", "G"}) || g.Scope != ScopeRead {
		t.Fatalf("AC7: imported MCP grant: %+v %q %v", g, p, err)
	}
	if got, err := s.RedeemCode(mcpCode); err != nil || got.ClientName != "Claude" || !slices.Equal(got.Factories, []string{"F"}) || got.Scope != ScopeRead {
		t.Fatalf("AC7: imported MCP code: %+v %v", got, err)
	}
	if rs, err := s.RevokedGrants(); err != nil || len(rs) != 1 || rs[0].ID != gone.Grant.ID || rs[0].ClientName != "Claude" || !slices.Equal(rs[0].Factories, []string{"F"}) || rs[0].Scope != ScopeWrite {
		t.Fatalf("AC8: imported revoked grant record: %+v %v", rs, err)
	}
	if owner, ok, err := s.Owner(); !ok || err != nil || owner.Principal != "bob" {
		t.Fatalf("imported owner: %+v %v %v", owner, ok, err)
	}
	again, err := s.SaveAccount(Account{Namespace: "n", Subject: "s"})
	if err != nil || !again.Created.Equal(acct.Created) {
		t.Fatalf("imported account: %+v %v", again, err)
	}
}

// AC4: an import goes only into an empty database.
func TestImportFilesRefusesNonEmptyDatabase(t *testing.T) {
	files, _ := newStore(t)
	files.SaveAccount(Account{Namespace: "n", Subject: "s"})
	s := openPostgres(t, pgtest.Schema(t))
	if _, err := s.SaveAccount(Account{Namespace: "n", Subject: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportFiles(files.Dir); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("AC4: import into a database with records: %v", err)
	}
	other := openPostgres(t, pgtest.Schema(t))
	if _, err := other.RegisterClient(MCPClient{Name: "c", RedirectURIs: []string{"https://c.example/cb"}, GrantTypes: []string{"authorization_code"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportFiles(files.Dir); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("AC2: import into a database holding an MCP client: %v", err)
	}
	if _, ok, _ := s.Imported(); ok {
		t.Fatal("AC4: a refused import recorded")
	}
}

// AC4: an auth directory with no records holds no files to import.
func TestHasFiles(t *testing.T) {
	dir := t.TempDir()
	if ok, err := HasFiles(filepath.Join(dir, "missing")); ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "tokens", ".tmp-1"), []byte("x"), 0o600)
	if ok, err := HasFiles(dir); ok || err != nil {
		t.Fatal("empty directories hold no records:", ok, err)
	}
}

// tree lists the files under dir with their contents.
func tree(t *testing.T, dir string) string {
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

func exec(t *testing.T, u, sql string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatal(err)
	}
}

func queryInts(t *testing.T, u, sql string) []int {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A database that ran schema 7 before it created auth_legacy_factory gets
// the table at the next start, and adoption pins its factory there.
func TestPostgresLegacyFactoryCreatedIfMissing(t *testing.T) {
	u := pgtest.Schema(t)
	s, err := OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	conn, err := pgx.Connect(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(t.Context(), `DROP TABLE auth_legacy_factory; DELETE FROM auth_migrations WHERE version > 7`); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatalf("a database at the earlier schema 7: %v", err)
	}
	defer s.Close()
	s.SetDefault("press")
	if err := s.Adopt("press"); err != nil || s.Legacy() != "press" {
		t.Fatalf("adopt on the migrated database: %v, legacy %q", err, s.Legacy())
	}
	// A database that already holds the table (schema 7 as it was briefly
	// written) migrates past it too.
	if _, err := conn.Exec(t.Context(), `DELETE FROM auth_migrations WHERE version > 7`); err != nil {
		t.Fatal(err)
	}
	again, err := OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatalf("a database holding the table: %v", err)
	}
	again.Close()
}

// Fable's re-review N2: a database that ran the signed-token branch before
// routing's migration 9 was merged recorded 9 as the denied-grants table
// and never created auth_legacy_factory; it migrates and adopts at start.
func TestPostgresAtSchema9OfTheSignedTokenBranchAdopts(t *testing.T) {
	u := pgtest.Schema(t)
	s, err := OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	conn, err := pgx.Connect(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(t.Context(), `DROP TABLE auth_legacy_factory; DELETE FROM auth_migrations WHERE version > 9`); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPostgres(context.Background(), u, nil)
	if err != nil {
		t.Fatalf("N2: a database at the signed-token branch's schema 9: %v", err)
	}
	defer s.Close()
	s.SetDefault("press")
	if err := s.Adopt("press"); err != nil || s.Legacy() != "press" {
		t.Fatalf("N2: adopt: %v, legacy %q", err, s.Legacy())
	}
}
