package store_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	aStart  = "7305805931"
	aSignIn = "7305805932"
	change  = `CREATE TABLE cloud.later (account bigint NOT NULL REFERENCES cloud.accounts);
		ALTER TABLE cloud.accounts ADD COLUMN later text;
		ALTER TABLE cloud.credentials ADD COLUMN later text;
		ALTER TABLE cloud.events ADD COLUMN later text;`
	exclusive = `mode IN ('ShareRowExclusiveLock', 'ExclusiveLock', 'AccessExclusiveLock')`
	ofCloud   = `relation IN (SELECT oid FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind IN ('r', 'p'))`
	waiting   = `WITH l AS MATERIALIZED (SELECT * FROM pg_locks WHERE database = (SELECT oid FROM pg_database WHERE datname = current_database())),
		w AS (SELECT DISTINCT pid FROM l WHERE NOT granted AND coalesce(relation::regclass::text, (classid::bigint << 32 | objid::bigint)::text) = $1)
		SELECT EXISTS (SELECT FROM w), ARRAY(SELECT relation::regclass::text FROM l JOIN w USING (pid) WHERE granted AND ` + exclusive + ` AND ` + ofCloud + `)`
)

func later(tables ...string) store.Versions {
	all := slices.Clone(store.Schema)
	for _, t := range tables {
		next := all[len(all)-1]
		next.Tables = t
		all = append(all, next)
	}
	return all
}

type watch func(pid uint32, statement string)

func (w watch) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	w(conn.PgConn().PID(), data.SQL)
	return ctx
}

func (w watch) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func begun(ctx context.Context, v store.Versions, s store.Setup) <-chan error {
	done := make(chan error, 1)
	go func() {
		pool, err := v.SetUp(ctx, s, nil, silent)
		if err == nil {
			pool.Close()
		}
		done <- err
	}()
	return done
}

func session(t *testing.T, address string, statements ...string) (*pgx.Conn, pgx.Tx) {
	t.Helper()
	conn := connect(t, address)
	tx, err := conn.Begin(t.Context())
	must(t, err)
	for _, statement := range statements {
		_, err := tx.Exec(t.Context(), statement)
		must(t, err)
	}
	return conn, tx
}

func TestAC2AChangeHoldsNoTableWhileItWaits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ first, second, lock string }{
		"credentials before accounts": {"SELECT FROM cloud.credentials", "SELECT FROM cloud.accounts", "cloud.credentials"},
		"events before credentials":   {"SELECT FROM cloud.events", "SELECT FROM cloud.credentials", "cloud.events"},
		"a sign-in before accounts":   {"SELECT pg_advisory_xact_lock(" + aSignIn + ")", "SELECT FROM cloud.accounts", aSignIn},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := cloudtest.Migrated(t)
			cloudtest.Exec(t, d.Owner, `INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob')`,
				`INSERT INTO cloud.sessions (hash, account, expires) SELECT '', id, now() + interval '1 day' FROM cloud.accounts`)
			_, tx := session(t, d.Server, c.first)
			done := begun(t.Context(), later(change), d.Setup(cloudtest.Ann))
			watcher := connect(t, d.Owner)
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				select {
				case err := <-done:
					t.Fatalf("AC2: the change ended and did not wait for %s: %v", c.lock, err)
				default:
				}
				var waits bool
				var held []string
				must(t, watcher.QueryRow(t.Context(), waiting, c.lock).Scan(&waits, &held))
				if waits {
					if len(held) != 0 {
						t.Errorf("AC2: while the change waits for %s it holds %q", c.lock, held)
					}
					if there := column(t, watcher, "SELECT relname::text FROM pg_class WHERE oid = to_regclass('cloud.later')"); len(there) != 0 {
						t.Errorf("AC2: the change was made before it waited for %s", c.lock)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("AC2: the change never waited for %s", c.lock)
				}
			}
			_, err := tx.Exec(t.Context(), c.second)
			if err == nil {
				err = tx.Commit(t.Context())
			} else {
				tx.Rollback(t.Context())
			}
			if err != nil {
				var refused *pgconn.PgError
				errors.As(err, &refused)
				t.Errorf("AC2: the service failed: %v %+v", err, refused)
			}
			if err := <-done; err != nil {
				t.Errorf("AC2: the change failed: %v", err)
			}
			if n := count(t, watcher, "SELECT count(*) FROM cloud.sessions"); n != 0 {
				t.Errorf("AC2: %d sessions of an earlier owner go on", n)
			}
		})
	}
}

func TestAC2EveryVersionTakesItsTablesBeforeItChangesThem(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	watcher := connect(t, d.Owner)
	for i, v := range store.Schema {
		var there, before, after []string
		if i > 0 {
			there = column(t, watcher, "SELECT oid::regclass::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind IN ('r', 'p')")
		}
		held := func(pid uint32) []string {
			found := column(t, watcher, "SELECT DISTINCT relation::regclass::text FROM pg_locks WHERE granted AND locktype = 'relation' AND pid = $1 AND "+exclusive, pid)
			return slices.DeleteFunc(found, func(table string) bool { return !slices.Contains(there, table) })
		}
		began, ended := false, false
		pool, err := store.Schema[:i+1].SetUp(t.Context(), d.Setup(cloudtest.Ann), watch(func(pid uint32, statement string) {
			switch {
			case statement == v.Tables:
				before, began = held(pid), true
			case statement == "commit" && began && !ended:
				after, ended = held(pid), true
			}
		}), silent)
		must(t, err)
		pool.Close()
		if !ended {
			t.Fatalf("AC2: version %d was not seen", i+1)
		}
		for _, table := range after {
			if !slices.Contains(before, table) {
				t.Errorf("AC2: version %d locks %s while it holds %q", i+1, table, before)
			}
		}
	}
}

func TestAC2TheLimitOfAWaitEndsWithTheWait(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	s := d.Setup(cloudtest.Ann)
	u, err := url.Parse(s.Address)
	must(t, err)
	q := u.Query()
	q.Set("lock_timeout", "7000")
	u.RawQuery = q.Encode()
	s.Address = u.String()
	must(t, <-begun(t.Context(), later("ALTER TABLE cloud.accounts ADD COLUMN later text; CREATE TABLE cloud.later AS SELECT current_setting('lock_timeout') AS kept"), s))
	if got := column(t, connect(t, d.Owner), "SELECT kept FROM cloud.later"); !slices.Equal(got, []string{"7s"}) {
		t.Errorf("AC2: the limit of the statements of a version is %q", got)
	}
}

func TestAC3AStartWithNothingToChangeWaitsForNoService(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]string{
		"the same owner": "SELECT",
		"an earlier owner whose sign-ins have ended": `INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob');
			INSERT INTO cloud.keys (account, name, fingerprint, public, factory, machine, expires, revoked) SELECT id, 'first', '', '', '', '', now(), now() FROM cloud.accounts WHERE principal = 'bob'`,
		"two accounts of the owner's email": "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('another', 'sub-ann', 'Ann@example.com ', 'x')",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := open(t)
			s.ann(t)
			cloudtest.Exec(t, s.Owner, before)
			watcher := connect(t, s.Owner)
			_, tx := session(t, s.Owner)
			for _, table := range column(t, watcher, "SELECT oid::regclass::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r'") {
				_, err := tx.Exec(t.Context(), "LOCK TABLE "+table+" IN ROW EXCLUSIVE MODE")
				must(t, err)
			}
			_, err := tx.Exec(t.Context(), "SELECT FROM cloud.accounts WHERE principal = 'ann' FOR UPDATE")
			must(t, err)
			_, err = tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock("+aSignIn+")")
			must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			commits := 0
			pool, err := store.Schema.SetUp(ctx, s.Setup(cloudtest.Ann), watch(func(pid uint32, statement string) {
				if statement != "commit" {
					return
				}
				commits++
				if held := column(t, watcher, "SELECT relation::regclass || ' ' || mode FROM pg_locks WHERE pid = $1 AND (mode = 'ShareLock' OR "+exclusive+") AND "+ofCloud, pid); len(held) != 0 {
					t.Errorf("AC3: a start with nothing to change holds %q", held)
				}
			}), silent)
			if err != nil || commits == 0 {
				t.Fatalf("AC3: a start with nothing to change, seen to commit %d times: %v", commits, err)
			}
			pool.Close()
		})
	}
}

func (s stage) load(t *testing.T, pause time.Duration, signIns bool) (stop func() map[string]int) {
	t.Helper()
	account, _ := s.ann(t)
	who := s.host(t, account)
	token := s.token(t, account, "")
	events := cloudtest.Ledger(3000, "{}")
	_, err := s.hub.Join(t.Context(), who, "trial", events[0], "")
	must(t, err)
	work := map[string]func(int) error{
		"Hosts":  func(int) error { _, err := s.server.Hosts(t.Context(), account, "trial"); return err },
		"Holder": func(int) error { _, err := s.server.Holder(t.Context(), token); return err },
		"Beat":   func(int) error { _, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{}); return err },
		"Add": func(n int) error {
			at := min(n, len(events)-1)
			_, err := s.hub.Add(t.Context(), who, "trial", 0, events[at:at+1])
			return err
		},
	}
	if signIns {
		replaced := ""
		work["SignIn"] = func(int) error {
			_, err := s.server.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
			return err
		}
		work["Redeem"] = func(int) error {
			code := store.Secret()
			err := s.server.Ask(t.Context(), code, code[:8], "nut", cloud.ByPerson)
			if err == nil {
				_, err = s.server.Decide(t.Context(), code[:8], account, true)
			}
			if err == nil {
				replaced, _, err = s.server.Redeem(t.Context(), code, replaced)
			}
			return err
		}
	}
	var all sync.WaitGroup
	var mu sync.Mutex
	done, ended := make(chan struct{}), map[string]int{}
	for name, do := range work {
		all.Go(func() {
			n := 1
			for ; ; n++ {
				select {
				case <-done:
					mu.Lock()
					ended[name] = n - 1
					mu.Unlock()
					return
				case <-time.After(pause):
				}
				if err := do(n); err != nil {
					t.Errorf("AC6: %s, call %d while the schema is changed: %v", name, n, err)
					return
				}
			}
		})
	}
	return sync.OnceValue(func() map[string]int {
		close(done)
		all.Wait()
		return ended
	})
}

func TestAC4AChangeThatCannotGetItsLockGivesUpAndSaysWhatHeldIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		hold, names string
		schema      store.Versions
		hub, owner  bool
	}{
		"a table":       {hold: "SELECT FROM cloud.events", names: "cloud.events", schema: later(change), hub: true},
		"another start": {hold: "SELECT pg_advisory_xact_lock(" + aStart + ")", names: aStart, schema: later(change)},
		"a sign-in":     {hold: "SELECT pg_advisory_xact_lock(" + aSignIn + ")", names: aSignIn, schema: store.Schema, owner: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := open(t)
			stop := func() map[string]int { return nil }
			if c.hub {
				stop = s.load(t, 20*time.Millisecond, false)
				defer func() { stop() }()
			}
			if c.owner {
				s.ann(t)
				cloudtest.Exec(t, s.Owner, "UPDATE cloud.accounts SET email = 'bob@example.com'")
			}
			address, login := s.Database.Server, s.ServerRole
			if c.hub {
				address, login = s.Hub, s.HubRole
			}
			conn, tx := session(t, address, c.hold)
			watcher := connect(t, s.Owner)
			look := func() []string {
				return slices.Sorted(slices.Values(slices.Concat(column(t, watcher, shape), column(t, watcher, written), column(t, watcher, rights, s.HubRole))))
			}
			before := look()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			err := <-begun(ctx, c.schema, s.Setup(cloudtest.Ann))
			if ctx.Err() != nil {
				t.Error("AC4: the change did not give up by itself within 15s")
			}
			if err == nil {
				t.Fatal("AC4: the change did not need the lock")
			}
			for _, want := range []string{"the check that the schema cloud can be changed while the services work failed: ", c.names, "the login " + login + " holds in process " + strconv.Itoa(int(conn.PgConn().PID())),
				"to repair it, end what holds it and start this server again; the release before goes on serving"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("AC4: %q is not in %v", want, err)
				}
			}
			if strings.Contains(err.Error(), "SELECT") || strings.Contains(err.Error(), "\n") {
				t.Errorf("AC4: the start says %v", err)
			}
			if after := look(); !slices.Equal(after, before) {
				t.Errorf("AC4: the change left\n%q\nof\n%q", after, before)
			}
			if c.hub {
				time.Sleep(100 * time.Millisecond)
				for name, n := range stop() {
					if n < 20 {
						t.Errorf("AC4: %s worked %d times while the change waited", name, n)
					}
				}
			}
			must(t, tx.Rollback(t.Context()))
			if err := <-begun(t.Context(), c.schema, s.Setup(cloudtest.Ann)); err != nil {
				t.Errorf("AC4: when nothing holds the lock: %v", err)
			}
		})
	}
}

func TestAC5TheServicesAndChangesOfTheSchemaRunAgainstEachOther(t *testing.T) {
	t.Parallel()
	s := open(t)
	stop := s.load(t, time.Millisecond, true)
	defer func() { stop() }()
	var changes []string
	for i := range 30 {
		text := ""
		for _, table := range []string{"accounts", "credentials", "hosts", "events"} {
			text += fmt.Sprintf("ALTER TABLE cloud.%s ADD COLUMN later%d text;", table, i)
		}
		changes = append(changes, text)
		if err := <-begun(t.Context(), later(changes...), s.Setup(cloudtest.Ann)); err != nil {
			t.Fatalf("AC5: change %d: %v", i+1, err)
		}
	}
	worked := stop()
	t.Logf("the services worked %v", worked)
	for name, n := range worked {
		if n < 30 {
			t.Errorf("AC5: %s worked %d times during 30 changes", name, n)
		}
	}
}
