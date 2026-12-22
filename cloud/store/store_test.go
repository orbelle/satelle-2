package store_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func connect(t *testing.T, address string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), address)
	must(t, err)
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func count(t *testing.T, conn *pgx.Conn, query string) (n int64) {
	t.Helper()
	must(t, conn.QueryRow(t.Context(), query).Scan(&n))
	return n
}

type stage struct {
	cloudtest.Database
	server *store.Server
	hub    *store.Hub
}

func open(t *testing.T) stage {
	t.Helper()
	d := cloudtest.Migrated(t)
	server, err := store.OpenServer(t.Context(), d.Server, nil)
	must(t, err)
	t.Cleanup(server.Close)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	return stage{d, server, hub}
}

func (s stage) person(t *testing.T, name string) (account int64, session string) {
	t.Helper()
	session, err := s.server.SignIn(t.Context(), "stand-in", "sub-"+name, name+"@example.com", name)
	must(t, err)
	who, err := s.server.Session(t.Context(), session)
	must(t, err)
	return who.ID, session
}

func (s stage) token(t *testing.T, account int64, replaces string) string {
	t.Helper()
	return s.signIn(t, account, replaces, cloud.ByPerson)
}

func (s stage) signIn(t *testing.T, account int64, replaces, as string) string {
	t.Helper()
	code := store.Secret()
	must(t, s.server.Ask(t.Context(), code, code[:8], "nuc", as))
	_, err := s.server.Decide(t.Context(), code[:8], account, true)
	must(t, err)
	token, _, err := s.server.Redeem(t.Context(), code, replaces)
	must(t, err)
	return token
}

func (s stage) host(t *testing.T, account int64) store.Machine {
	t.Helper()
	who, err := s.hub.Who(t.Context(), s.token(t, account, ""))
	must(t, err)
	return who
}

func TestAC2TheDatabaseRefusesEachServiceWhatIsNotIts(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.person(t, "ann")
	token := s.token(t, account, "")
	events := cloudtest.Ledger(2, "{}")
	_, err := s.hub.Join(t.Context(), s.host(t, account), "trial", events[0])
	must(t, err)
	roles := map[string]*pgx.Conn{"server": connect(t, s.Server), "hub": connect(t, s.Hub)}
	for _, c := range []struct{ role, statement string }{
		{"server", "INSERT INTO cloud.events (factory, sequence, hash, event) VALUES (1, 9, '', '')"},
		{"server", "UPDATE cloud.events SET event = ''"},
		{"server", "DELETE FROM cloud.events"},
		{"server", "INSERT INTO cloud.factories (account, name) VALUES (1, 'x')"},
		{"server", "UPDATE cloud.version SET version = 9"},
		{"server", "CREATE TABLE cloud.more (id int)"},
		{"hub", "UPDATE cloud.events SET event = ''"},
		{"hub", "DELETE FROM cloud.events"},
		{"hub", "TRUNCATE cloud.events"},
		{"hub", "UPDATE cloud.factories SET name = 'x'"},
		{"hub", "DELETE FROM cloud.factories"},
		{"hub", "SELECT * FROM cloud.accounts"},
		{"hub", "SELECT * FROM cloud.sessions"},
		{"hub", "SELECT * FROM cloud.devices"},
		{"hub", "SELECT made FROM cloud.credentials"},
		{"hub", "DELETE FROM cloud.primes"},
		{"hub", "DELETE FROM cloud.hosts"},
		{"server", "UPDATE cloud.primes SET term = 9"},
		{"server", "UPDATE cloud.hosts SET handed = true"},
		{"hub", "INSERT INTO cloud.credentials (hash, account, machine) VALUES ('', 1, '')"},
		{"hub", "DELETE FROM cloud.credentials"},
		{"hub", "UPDATE cloud.version SET version = 9"},
		{"hub", "CREATE TABLE cloud.more (id int)"},
	} {
		_, err := roles[c.role].Exec(t.Context(), c.statement)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != "42501" {
			t.Errorf("AC2: as the %s, %s: %v", c.role, c.statement, err)
		}
	}
	if got, err := s.hub.Who(t.Context(), token); err != nil || got.Account != account {
		t.Errorf("AC2: the hub cannot check a credential: %v %v", got, err)
	}
	if got, err := s.server.Events(t.Context(), account, "trial", 0); err != nil || !slices.Equal(got, events[:1]) {
		t.Errorf("AC2: the server cannot read a ledger: %v %v", got, err)
	}
}

func TestAC2NothingOfTheOldServerIsReadOrChanged(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	old, err := auth.OpenPostgres(t.Context(), d.Owner, func(string, ...any) {})
	must(t, err)
	_, err = old.SaveAccount(auth.Account{Namespace: "old", Subject: "sub-ann", Email: "ann@example.com", EmailVerified: true})
	must(t, err)
	old.Close()
	ledgers, err := ledgerpg.Open(t.Context(), d.Owner, nil)
	must(t, err)
	ledgers.Close()
	const scans = "SELECT coalesce(sum(coalesce(seq_scan, 0) + coalesce(idx_scan, 0) + n_tup_ins + n_tup_upd + n_tup_del), 0)::bigint FROM pg_stat_user_tables WHERE schemaname = 'public'"
	const shape = "SELECT string_agg(table_name || '.' || column_name || ' ' || data_type, ',' ORDER BY table_name, column_name) FROM information_schema.columns WHERE table_schema = 'public'"
	const granted = "SELECT count(*) FROM pg_class c, aclexplode(c.relacl) a WHERE c.relnamespace = 'public'::regnamespace AND a.grantee <> c.relowner"
	flush := "SELECT 0::bigint FROM (SELECT pg_stat_force_next_flush()) f"
	look := func() (n int64, columns string) {
		conn, err := pgx.Connect(t.Context(), d.Owner)
		must(t, err)
		defer conn.Close(t.Context())
		count(t, conn, flush)
		must(t, conn.QueryRow(t.Context(), shape).Scan(&columns))
		return count(t, conn, scans), columns
	}
	before, columns := look()
	if before == 0 || !strings.Contains(columns, "auth_accounts.") || !strings.Contains(columns, "hub_events.") {
		t.Fatalf("the old tables are not there, or are not counted: %d %s", before, columns)
	}

	if at, err := store.Migrate(t.Context(), d.Owner, d.ServerRole, d.HubRole); err != nil || at < 1 {
		t.Fatalf("migrate: %d %v", at, err)
	}
	server, err := store.OpenServer(t.Context(), d.Server, nil)
	must(t, err)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	s := stage{d, server, hub}
	account, _ := s.person(t, "ann")
	who := s.host(t, account)
	events := cloudtest.Ledger(3, "{}")
	_, err = hub.Join(t.Context(), who, "trial", events[0])
	must(t, err)
	_, err = hub.Add(t.Context(), who, "trial", 0, events)
	must(t, err)
	_, err = server.Factories(t.Context(), account)
	must(t, err)
	server.Close()
	hub.Close()

	if after, now := look(); after != before || now != columns {
		t.Errorf("AC2: the old tables were used %d times, and then %d times; their columns are the same: %v", before, after, now == columns)
	}
	conn := connect(t, d.Owner)
	if n := count(t, conn, granted); n != 0 {
		t.Errorf("AC2: %d rights were given on the old tables", n)
	}
	if n := count(t, conn, "SELECT count(*) FROM auth_accounts WHERE email = 'ann@example.com'"); n != 1 {
		t.Errorf("AC2: the old accounts are %d", n)
	}
	if _, err := connect(t, d.Server).Exec(t.Context(), "SELECT * FROM auth_accounts"); err == nil {
		t.Error("AC2: the server's role can read the old accounts")
	}
}

func TestAC2AServiceRefusesASchemaThatItDoesNotKnowAndNamesTheCommand(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	refused := func(when string) {
		t.Helper()
		for name, open := range map[string]func() error{
			"server": func() error { _, err := store.OpenServer(t.Context(), d.Server, nil); return err },
			"hub":    func() error { _, err := store.OpenHub(t.Context(), d.Hub, nil); return err },
		} {
			if err := open(); err == nil || !strings.Contains(err.Error(), "run satelle-hub migrate") {
				t.Errorf("AC2: %s, the %s: %v", when, name, err)
			}
		}
	}
	refused("with no schema")
	if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM pg_namespace WHERE nspname = 'cloud'"); n != 0 {
		t.Error("AC2: a service made the schema when it started")
	}
	var all sync.WaitGroup
	for range 3 {
		all.Go(func() {
			if _, err := store.Migrate(t.Context(), d.Owner, d.ServerRole, d.HubRole); err != nil {
				t.Errorf("AC2: migrate, several times at once: %v", err)
			}
		})
	}
	all.Wait()
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = version + 1")
	refused("with a newer schema")
	if _, err := store.Migrate(t.Context(), d.Owner, d.ServerRole, d.HubRole); err == nil || !strings.Contains(err.Error(), "newer satelle-hub") {
		t.Errorf("AC2: migrate on a newer schema: %v", err)
	}
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = version - 1", "REVOKE ALL ON SCHEMA cloud FROM "+d.ServerRole+", "+d.HubRole)
	refused("with no rights")
	if _, err := store.Migrate(t.Context(), d.Owner, d.ServerRole, d.ServerRole); err == nil {
		t.Error("AC2: one role was given the rights of both services")
	}
	if _, err := store.Migrate(t.Context(), d.Owner, d.ServerRole, "nobody_at_all"); err == nil {
		t.Error("AC2: migrate took a role that does not exist")
	}
}

func TestAC3AC4SecretsAreStoredOnlyAsHashes(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, session := s.person(t, "ann")
	token := s.token(t, account, "")
	code := store.Secret()
	must(t, s.server.Ask(t.Context(), code, "BCDFGHJK", "nuc", cloud.ByPerson))
	conn := connect(t, s.Owner)
	for _, table := range []string{"accounts", "sessions", "devices", "credentials"} {
		var text *string
		must(t, conn.QueryRow(t.Context(), "SELECT string_agg(row_to_json(t)::text, ' ') FROM cloud."+table+" t").Scan(&text))
		if text == nil {
			t.Fatalf("cloud.%s is empty", table)
		}
		for name, secret := range map[string]string{"session": session, "token": token, "device code": code, "code": "BCDFGHJK"} {
			hex := strings.Builder{}
			for _, b := range []byte(secret) {
				hex.WriteString(string("0123456789abcdef"[b>>4]) + string("0123456789abcdef"[b&15]))
			}
			if strings.Contains(*text, secret) || strings.Contains(*text, hex.String()) {
				t.Errorf("AC3: cloud.%s holds the %s", table, name)
			}
		}
	}
}

func TestAC4ANewSignInRevokesTheOneItReplaces(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.person(t, "ann")
	first := s.token(t, account, "")
	second := s.token(t, account, first)
	if _, err := s.hub.Who(t.Context(), first); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC4: the replaced sign-in is still good: %v", err)
	}
	if _, err := s.hub.Who(t.Context(), second); err != nil {
		t.Errorf("AC4: the new sign-in: %v", err)
	}
	must(t, s.server.Revoke(t.Context(), second))
	if _, err := s.hub.Who(t.Context(), second); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC4: a revoked sign-in is still good: %v", err)
	}
}

func TestAC4ACodeIsGoodOnceAndOnlyForAWhile(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.person(t, "ann")
	ask := func(code, word string) { must(t, s.server.Ask(t.Context(), code, word, "nuc", cloud.ByPerson)) }
	redeem := func(code string) error { _, _, err := s.server.Redeem(t.Context(), code, ""); return err }
	ask("one", "ONE")
	if err := redeem("one"); !errors.Is(err, store.ErrWaiting) {
		t.Errorf("AC4: before it is confirmed: %v", err)
	}
	if machine, err := s.server.Decide(t.Context(), "ONE", account, true); err != nil || machine != "nuc" {
		t.Errorf("AC4: %q %v", machine, err)
	}
	if _, err := s.server.Decide(t.Context(), "ONE", account, false); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC4: a code was decided twice: %v", err)
	}
	if err := redeem("one"); err != nil {
		t.Errorf("AC4: %v", err)
	}
	if err := redeem("one"); !errors.Is(err, store.ErrGone) {
		t.Errorf("AC4: a code was used twice: %v", err)
	}
	ask("two", "TWO")
	_, err := s.server.Decide(t.Context(), "TWO", account, false)
	must(t, err)
	if err := redeem("two"); !errors.Is(err, store.ErrRefused) {
		t.Errorf("AC4: a refused code: %v", err)
	}
	ask("three", "THREE")
	_, err = s.server.Decide(t.Context(), "THREE", account, true)
	must(t, err)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.devices SET expires = now()")
	if err := redeem("three"); !errors.Is(err, store.ErrGone) {
		t.Errorf("AC4: an old code: %v", err)
	}
}

func TestAC5TheHubTakesOnlyWhatContinuesTheLedgerItHolds(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.person(t, "ann")
	events := cloudtest.Ledger(6, `{"Text":"<a> \u0000 é"}`)
	other := cloudtest.Ledger(6, "another")
	who := s.host(t, account)
	join := func(e ledger.Event) error {
		_, err := s.hub.Join(t.Context(), who, "trial", e)
		return err
	}
	add := func(events ...ledger.Event) (uint64, error) {
		head, err := s.hub.Add(t.Context(), who, "trial", 0, events)
		return head.Sequence, err
	}
	if _, err := add(events[0]); !errors.Is(err, cloud.ErrNotFound) {
		t.Fatalf("AC5: events of a factory that has not joined: %v", err)
	}
	for range 2 {
		must(t, join(events[0]))
	}
	if err := join(other[0]); err == nil || !strings.Contains(err.Error(), "another factory has joined as trial") {
		t.Errorf("AC5: another factory of the same name: %v", err)
	}
	if err := join(events[1]); err == nil {
		t.Error("AC5: a factory joined with its second event")
	}
	if at, err := add(events[1:4]...); err != nil || at != 4 {
		t.Fatalf("AC5: %d %v", at, err)
	}
	altered := slices.Clone(events[4:])
	altered[1].Evidence = "altered"
	unlinked := slices.Clone(events[4:])
	unlinked[0].Prev = events[2].Hash
	unlinked[0].Hash = ledger.HashOf(unlinked[0])
	for name, wrong := range map[string][]ledger.Event{
		"a gap": events[5:], "none": nil, "content that was altered": altered, "a link to another event": unlinked[:1], "out of order": {events[5], events[4]},
		"another ledger": other[4:], "an overlap with another ledger": other[2:], "the same numbers of another ledger": other[:4], "number 0": {{}},
	} {
		var refused store.Mismatch
		if _, err := add(wrong...); !errors.As(err, &refused) {
			t.Errorf("AC5: %s: %v", name, err)
		}
	}
	for range 2 {
		if at, err := add(events[1:4]...); err != nil || at != 4 {
			t.Errorf("AC5: the same events again: %d %v", at, err)
		}
	}
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if at, err := add(events[2:]...); err != nil || at != 6 {
				t.Errorf("AC5: the same events at once: %d %v", at, err)
			}
		})
	}
	all.Wait()
	if got, err := s.server.Events(t.Context(), account, "trial", 0); err != nil || !slices.Equal(got, events) || ledger.Verify(got) != nil {
		t.Errorf("AC5: the server holds %+v, %v", got, err)
	}
}

func TestAC7AnAccountReadsItsOwnFactoriesAndNoOthers(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.person(t, "ann")
	bob, _ := s.person(t, "bob")
	var reader cloud.Reader = s.server
	events := cloudtest.Ledger(4, "{}")
	anns, bobs := s.host(t, ann), s.host(t, bob)
	for _, name := range []string{"trial", "a second"} {
		_, err := s.hub.Join(t.Context(), anns, name, events[0])
		must(t, err)
	}
	_, err := s.hub.Add(t.Context(), anns, "trial", 0, events)
	must(t, err)
	_, err = s.hub.Join(t.Context(), bobs, "trial", cloudtest.Ledger(1, "of bob")[0])
	must(t, err)
	got, err := reader.Factories(t.Context(), ann)
	if err != nil || len(got) != 2 || got[0].Name != "a second" || got[1].Name != "trial" || got[1].Events != 4 || got[1].Last.Format("15:04:05.0") != "01:02:03.5" {
		t.Errorf("AC7: %+v %v", got, err)
	}
	if got, err := reader.Events(t.Context(), ann, "trial", 2); err != nil || !slices.Equal(got, events[2:]) {
		t.Errorf("AC7: after 2: %+v %v", got, err)
	}
	if _, err := reader.Events(t.Context(), bob, "a second", 0); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC7: a factory of another account: %v", err)
	}
	if got, err := reader.Events(t.Context(), bob, "trial", 0); err != nil || len(got) != 1 || got[0].Evidence != "of bob" {
		t.Errorf("AC7: bob reads %+v %v", got, err)
	}
	if _, err := s.server.SignIn(t.Context(), "stand-in", "sub-other", "ann@example.com", "ann"); !errors.Is(err, store.ErrTaken) {
		t.Errorf("AC3: a second subject took the owner's account: %v", err)
	}
}
