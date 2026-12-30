package store_test

import (
	"context"
	"errors"
	"io"
	"log"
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
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

var silent = log.New(io.Discard, "", 0)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func connect(t *testing.T, address string) *pgx.Conn {
	t.Helper()
	conn := cloudtest.Connect(t, address)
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
	d := cloudtest.Empty(t)
	server := d.Open(t, cloudtest.Ann, silent)
	t.Cleanup(server.Close)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	return stage{d, server, hub}
}

func (s stage) ann(t *testing.T) (account int64, session string) {
	t.Helper()
	session, err := s.server.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	must(t, err)
	who, err := s.server.Session(t.Context(), session)
	must(t, err)
	return who.ID, session
}

func (s stage) access(t *testing.T, session string) store.Access {
	t.Helper()
	who, err := s.server.Session(t.Context(), session)
	must(t, err)
	return who.In("trial")
}

func (s stage) token(t *testing.T, account int64, replaces string) string {
	t.Helper()
	return s.signIn(t, account, replaces, cloud.ByPerson)
}

func (s stage) signIn(t *testing.T, account int64, replaces, as string) string {
	t.Helper()
	code := store.Secret()
	must(t, s.server.Ask(t.Context(), code, code[:8], "nut", as))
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

func TestAC2TheHubsLoginHasOnlyTheRightsTheHubNeeds(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	token := s.token(t, account, "")
	events := cloudtest.Ledger(2, "{}")
	_, err := s.hub.Join(t.Context(), s.host(t, account), "trial", events[0], "")
	must(t, err)
	hub := connect(t, s.Hub)
	for _, statement := range []string{
		"UPDATE cloud.events SET event = ''",
		"DELETE FROM cloud.events",
		"TRUNCATE cloud.events",
		"UPDATE cloud.factories SET name = 'x'",
		"DELETE FROM cloud.factories",
		"SELECT * FROM cloud.accounts",
		"SELECT email FROM cloud.accounts",
		"SELECT * FROM cloud.sessions",
		"SELECT * FROM cloud.readings",
		"SELECT * FROM cloud.devices",
		"SELECT made FROM cloud.credentials",
		"SELECT * FROM cloud.passes",
		"SELECT public FROM cloud.keys",
		"UPDATE cloud.keys SET revoked = NULL",
		"SELECT * FROM cloud.invitations",
		"UPDATE cloud.members SET role = 'x'",
		"UPDATE cloud.credentials SET expires = NULL",
		"INSERT INTO cloud.credentials (hash, account, machine) VALUES ('', 1, '')",
		"DELETE FROM cloud.credentials",
		"INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES (1, 'x', 1, 'ann', 'x', '{}')",
		"UPDATE cloud.acts SET principal = 'x'",
		"DELETE FROM cloud.acts",
		"SELECT * FROM cloud.addresses",
		"DELETE FROM cloud.mails",
		"DELETE FROM cloud.primes",
		"DELETE FROM cloud.hosts",
		"DELETE FROM cloud.live_events",
		"UPDATE cloud.version SET version = 9",
		"CREATE TABLE cloud.more (id int)",
	} {
		_, err := hub.Exec(t.Context(), statement)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != "42501" {
			t.Errorf("AC2: as the hub, %s: %v", statement, err)
		}
	}
	if got, err := s.hub.Who(t.Context(), token); err != nil || got.Account != account {
		t.Errorf("AC2: the hub cannot check a credential: %v %v", got, err)
	}
	if got, err := s.server.Events(t.Context(), account, "trial", 0); err != nil || !slices.Equal(got, events[:1]) {
		t.Errorf("AC2: the server cannot read a ledger: %v %v", got, err)
	}
}

func TestAC2NothingOutsideTheSchemaCloudIsReadOrChanged(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	cloudtest.Exec(t, d.Owner, "CREATE TABLE accounts (email text PRIMARY KEY)", "INSERT INTO accounts VALUES ('ann@example.com')",
		"CREATE TABLE events (sequence bigint PRIMARY KEY, event text)")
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
	if before == 0 || !strings.Contains(columns, "accounts.") || !strings.Contains(columns, "events.") {
		t.Fatalf("the other tables are not there, or are not counted: %d %s", before, columns)
	}

	server := d.Open(t, cloudtest.Ann, silent)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	s := stage{d, server, hub}
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := cloudtest.Ledger(3, "{}")
	_, err = hub.Join(t.Context(), who, "trial", events[0], "")
	must(t, err)
	_, err = hub.Add(t.Context(), who, "trial", 0, events)
	must(t, err)
	_, err = server.Factories(t.Context(), account)
	must(t, err)
	server.Close()
	hub.Close()

	if after, now := look(); after != before || now != columns {
		t.Errorf("AC2: the other tables were used %d times, and then %d times; their columns are the same: %v", before, after, now == columns)
	}
	conn := connect(t, d.Owner)
	if n := count(t, conn, granted); n != 0 {
		t.Errorf("AC2: %d rights were given on the other tables", n)
	}
	if n := count(t, conn, "SELECT count(*) FROM public.accounts WHERE email = 'ann@example.com'"); n != 1 {
		t.Errorf("AC2: the other accounts are %d", n)
	}
	if _, err := connect(t, d.Server).Exec(t.Context(), "SELECT * FROM public.accounts"); err == nil {
		t.Error("AC2: the server's role can read the other accounts")
	}
}

func TestAC3AC4SecretsAreStoredOnlyAsHashes(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, session := s.ann(t)
	token := s.token(t, account, "")
	code := store.Secret()
	must(t, s.server.Ask(t.Context(), code, "BCDFGHJK", "nut", cloud.ByPerson))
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
	account, _ := s.ann(t)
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
	account, _ := s.ann(t)
	ask := func(code, word string) { must(t, s.server.Ask(t.Context(), code, word, "nut", cloud.ByPerson)) }
	redeem := func(code string) error { _, _, err := s.server.Redeem(t.Context(), code, ""); return err }
	ask("one", "ONE")
	if err := redeem("one"); !errors.Is(err, store.ErrWaiting) {
		t.Errorf("AC4: before it is confirmed: %v", err)
	}
	if machine, err := s.server.Decide(t.Context(), "ONE", account, true); err != nil || machine != "nut" {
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
	account, _ := s.ann(t)
	events := cloudtest.Ledger(6, `{"Text":"<a> \u0000 é"}`)
	other := cloudtest.Ledger(6, "another")
	who := s.host(t, account)
	join := func(e ledger.Event) error {
		_, err := s.hub.Join(t.Context(), who, "trial", e, "")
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
	ann, _ := s.ann(t)
	var bob int64
	must(t, connect(t, s.Owner).QueryRow(t.Context(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob') RETURNING id").Scan(&bob))
	var reader cloud.Reader = s.server
	events := cloudtest.Ledger(4, "{}")
	anns, bobs := s.host(t, ann), s.host(t, bob)
	for _, name := range []string{"trial", "a second"} {
		_, err := s.hub.Join(t.Context(), anns, name, events[0], "")
		must(t, err)
	}
	_, err := s.hub.Add(t.Context(), anns, "trial", 0, events)
	must(t, err)
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts WHERE principal = 'bob'")
	_, err = s.hub.Join(t.Context(), bobs, "trial", cloudtest.Ledger(1, "of bob")[0], "")
	must(t, err)
	got, err := reader.Factories(t.Context(), ann)
	if err != nil || len(got) != 2 || got[0].Name != "a second" || got[1].Name != "trial" {
		t.Errorf("AC7: %+v %v", got, err)
	}
	if got, err := reader.Events(t.Context(), ann, "trial", 2); err != nil || !slices.Equal(got, events[2:]) {
		t.Errorf("AC7: after 2: %+v %v", got, err)
	}
	if head, err := reader.Head(t.Context(), ann, "trial"); err != nil || head.Sequence != 4 {
		t.Errorf("AC7: the last event of the factory is %+v %v", head, err)
	}
	if _, err := reader.Head(t.Context(), bob, "a second"); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC7: the last event of a factory of another account: %v", err)
	}
	if _, err := reader.Events(t.Context(), bob, "a second", 0); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC7: a factory of another account: %v", err)
	}
	if err := reader.Follow(t.Context(), bob, "a second", 0, func(e ledger.Event) error { return errors.New(e.Evidence) }); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC2: a factory of another account is followed: %v", err)
	}
	if got, err := reader.Events(t.Context(), bob, "trial", 0); err != nil || len(got) != 1 || got[0].Evidence != "of bob" {
		t.Errorf("AC7: bob reads %+v %v", got, err)
	}
}

func TestFactoriesAreInTheOrderOfTheirNamesWithNumbersByValue(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	machine := s.host(t, ann)
	events := cloudtest.Ledger(3, "{}")
	for _, name := range []string{"factory-10", "factory-100000000000000000000", "Bindery", "factory-2b", "factory-2", "FACTORY-10", "factory", "factory-99999999999999999999", "Factory-3", "atelier", "factory-02"} {
		_, err := s.hub.Join(t.Context(), machine, name, events[0], "")
		must(t, err)
	}
	want := []string{"atelier", "Bindery", "factory", "factory-02", "factory-2", "factory-2b", "Factory-3", "FACTORY-10", "factory-10", "factory-99999999999999999999", "factory-100000000000000000000"}
	ordered := func(when string) {
		t.Helper()
		list, err := s.server.Factories(t.Context(), ann)
		must(t, err)
		var got []string
		for _, f := range list {
			got = append(got, f.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s the factories are\n%q, not\n%q", when, got, want)
		}
	}
	ordered("after they joined")
	_, err := s.hub.Add(t.Context(), machine, "factory-2b", 0, events)
	must(t, err)
	ordered("after one went on")
}

func TestALedgerIsReadFromEitherEndWithinItsSpanByItsAccountAlone(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	var bob int64
	must(t, connect(t, s.Owner).QueryRow(t.Context(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob') RETURNING id").Scan(&bob))
	events := cloudtest.Ledger(6, "{}")
	anns := s.host(t, ann)
	_, err := s.hub.Join(t.Context(), anns, "trial", events[0], "")
	must(t, err)
	_, err = s.hub.Add(t.Context(), anns, "trial", 0, events)
	must(t, err)
	for _, c := range []struct {
		span     ledger.Span
		most, to int
		want     []uint64
	}{
		{ledger.Span{To: 1 << 63}, 10, 0, []uint64{1, 2, 3, 4, 5, 6}},
		{ledger.Span{From: 2, To: 5}, 10, 0, []uint64{2, 3, 4, 5}},
		{ledger.Span{From: 2, To: 5, Newest: true}, 3, 0, []uint64{5, 4, 3}},
		{ledger.Span{From: 2, To: 5}, 10, 2, []uint64{2, 3}},
		{ledger.Span{From: 7, To: 9}, 10, 0, nil},
	} {
		var got []uint64
		err := s.server.Ledger(t.Context(), ann, "trial", c.span, c.most, func(e ledger.Event) bool {
			got = append(got, e.Sequence)
			return len(got) != c.to
		})
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%+v, at most %d, gives %v and not %v: %v", c.span, c.most, got, c.want, err)
		}
	}
	if err := s.server.Ledger(t.Context(), bob, "trial", ledger.Span{To: 9}, 9, func(ledger.Event) bool { t.Error("another account reads an event"); return false }); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("another account is answered %v", err)
	}
}

func TestEventsArePickedByNumberByTheirAccountAlone(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	var bob int64
	must(t, connect(t, s.Owner).QueryRow(t.Context(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob') RETURNING id").Scan(&bob))
	events := cloudtest.Ledger(6, "{}")
	anns := s.host(t, ann)
	_, err := s.hub.Join(t.Context(), anns, "trial", events[0], "")
	must(t, err)
	_, err = s.hub.Add(t.Context(), anns, "trial", 0, events)
	must(t, err)
	if got, err := s.server.Picked(t.Context(), ann, "trial", []uint64{5, 2, 3}); err != nil || !slices.Equal(got, []ledger.Event{events[1], events[2], events[4]}) {
		t.Errorf("events 5, 2 and 3 are read as %+v: %v", got, err)
	}
	if got, err := s.server.Picked(t.Context(), ann, "trial", []uint64{2, 7}); err == nil {
		t.Errorf("a number that is not there gives %+v and no error", got)
	}
	if got, err := s.server.Picked(t.Context(), bob, "trial", []uint64{2}); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("another account reads %+v: %v", got, err)
	}
}
