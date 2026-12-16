package factory

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// sqliteRuntimes turns on SQLite runtimes for one test, as satelle does,
// and captures the store's notices.
func sqliteRuntimes(t *testing.T) *bytes.Buffer {
	t.Helper()
	was, notices := SQLiteRuntimes, LedgerNotices
	var buf bytes.Buffer
	SQLiteRuntimes, LedgerNotices = true, &buf
	t.Cleanup(func() { SQLiteRuntimes, LedgerNotices = was, notices })
	return &buf
}

// newRuntime is an empty factory runtime: .satelle/runtime beside satelle.toml.
func newRuntime(t *testing.T) string {
	t.Helper()
	project := filepath.Join(t.TempDir(), ".satelle")
	if err := os.MkdirAll(filepath.Join(project, "runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"app\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(project, "runtime")
}

var testOwner = Owner{Name: "owner", OSUser: "owner", Origin: Origin{Host: "test", Session: "init"}}

func rawDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, LedgerDB))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func dropTriggers(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := db.Exec("DROP TRIGGER " + name); err != nil {
			t.Fatal(err)
		}
	}
}

func grantDeveloper(f *Factory, name string) error {
	return f.AddPrincipal("owner", name, kernel.Principal{Roles: []string{"developer"}})
}

// AC1: satelle init creates the runtime's ledger in ledger.db (WAL,
// synchronous FULL, a busy timeout) with the events, head and meta tables.
func TestInitCreatesSQLiteLedger(t *testing.T) {
	sqliteRuntimes(t)
	dir := newRuntime(t)
	f, err := InitOwned(dir, "app", testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("init wrote state.json: %v", err)
	}
	store, ok := f.ledger().(*SQLiteStore)
	if !ok {
		t.Fatalf("the runtime's store is %T", f.ledger())
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "2", "busy_timeout": "10000"} {
		var got string
		if err := store.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Fatalf("PRAGMA %s = %q (%v), want %q", pragma, got, err, want)
		}
	}
	columns := func(table string) []string {
		rows, err := store.db.Query("SELECT name FROM pragma_table_info(?)", table)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			out = append(out, name)
		}
		return out
	}
	for table, want := range map[string][]string{
		"events": {"seq", "hash", "prev", "at", "actor", "actor_kind", "session", "host", "op", "item", "station", "epoch", "canonical"},
		"head":   {"id", "seq", "hash", "state"},
		"meta":   {"id", "hub", "schema", "verified"},
	} {
		if got := columns(table); !slices.Equal(got, want) {
			t.Fatalf("%s columns %v, want %v", table, got, want)
		}
	}
	unique := map[string]bool{}
	rows, err := store.db.Query("SELECT il.name, ii.name FROM pragma_index_list('events') il, pragma_index_info(il.name) ii WHERE il.[unique] = 1")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var index, column string
		if err := rows.Scan(&index, &column); err != nil {
			t.Fatal(err)
		}
		unique[column] = true
	}
	rows.Close()
	if !unique["hash"] || !unique["prev"] {
		t.Fatalf("hash and prev must be UNIQUE: %v", unique)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var hub string
	var schema int
	var verified uint64
	if err := store.db.QueryRow("SELECT hub, schema, verified FROM meta").Scan(&hub, &schema, &verified); err != nil {
		t.Fatal(err)
	}
	if hub != s.HubID || schema != Schema || verified != s.Sequence {
		t.Fatalf("meta %s %d %d, ledger %s %d %d", hub, schema, verified, s.HubID, Schema, s.Sequence)
	}
	// A directory that is not a runtime keeps state.json (satelle-dev's volume).
	plain := filepath.Join(t.TempDir(), "authority")
	if _, err := InitOwned(plain, "app", testOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plain, "state.json")); err != nil || hasSQLite(plain) {
		t.Fatalf("a volume ledger: state.json %v, ledger.db %v", err, hasSQLite(plain))
	}
}

// AC1: satelle builds with CGO_ENABLED=0, as make build does.
func TestSatelleBuildsWithoutCgo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds satelle")
	}
	out := filepath.Join(t.TempDir(), "satelle")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", out, "../cmd/satelle")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=0 go build: %v\n%s", err, b)
	}
	b, err := exec.Command("go", "version", "-m", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "CGO_ENABLED=0") || !strings.Contains(string(b), "modernc.org/sqlite") {
		t.Fatalf("build settings:\n%s", b)
	}
}

// AC4: SQL cannot change or remove an event, append one that does not
// continue the chain, or move the head anywhere but to a higher sequence
// whose event exists.
func TestSQLiteTriggersKeepTheRecordAppendOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runtime")
	store, err := OpenSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f, err := InitOwnedIn(store, "app", testOwner)
	if err != nil {
		t.Fatal(err)
	}
	f.Dir = t.TempDir()
	if err := grantDeveloper(f, "ada"); err != nil {
		t.Fatal(err)
	}
	head, err := store.headMark()
	if err != nil {
		t.Fatal(err)
	}
	chain, err := store.ReadEvents(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	next := ledger.Append(slices.Clone(chain), Event{Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "test"})
	e := next[len(next)-1]
	skip := ledger.Append(slices.Clone(next), Event{Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "skip"})
	gap := skip[len(skip)-1]
	db := rawDB(t, dir)
	insert := func(e Event) error {
		_, err := db.Exec(`INSERT INTO events (seq, hash, prev, at, actor, actor_kind, session, host, op, item, station, epoch, canonical)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.Sequence, e.Hash, e.Prev, e.At, e.Actor, e.ActorKind, e.Session, e.Host,
			e.Operation, e.Subject, e.Station, e.Epoch, e.Canonical())
		return err
	}
	for name, attempt := range map[string]func() error{
		"update an event":   func() error { _, err := db.Exec("UPDATE events SET actor = 'mallory' WHERE seq = 1"); return err },
		"delete an event":   func() error { _, err := db.Exec("DELETE FROM events WHERE seq = ?", head.Seq); return err },
		"append past a gap": func() error { return insert(gap) },
		"append off the chain": func() error {
			off := e
			off.Prev = chain[0].Hash
			return insert(off)
		},
		"move the head back": func() error {
			_, err := db.Exec("UPDATE head SET seq = ?, hash = ?", chain[1].Sequence, chain[1].Hash)
			return err
		},
		"move the head to no event": func() error {
			_, err := db.Exec("UPDATE head SET seq = ?, hash = ?", head.Seq+1, "sha256:none")
			return err
		},
		"rewrite the state in place": func() error { _, err := db.Exec("UPDATE head SET state = '{}'"); return err },
		"delete the head":            func() error { _, err := db.Exec("DELETE FROM head"); return err },
		"change the hub":             func() error { _, err := db.Exec("UPDATE meta SET hub = 'hub_0000000000000000'"); return err },
	} {
		if err := attempt(); err == nil || !strings.Contains(err.Error(), "ledger:") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A head move to a higher sequence whose event exists is the one change.
	if err := insert(e); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE head SET seq = ?, hash = ?", e.Sequence, e.Hash); err != nil {
		t.Fatalf("a head move: %v", err)
	}
}

// AC3: two processes that loaded the same head both commit: exactly one
// transaction moves the head, the other gets ErrStaleHead and runs the
// command again on the new head, and the events form one unbroken chain.
func TestSQLiteTwoProcessesCompareAndAppend(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runtime")
	store, err := OpenSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InitOwnedIn(store, "app", testOwner); err != nil {
		t.Fatal(err)
	}
	base, err := store.headMark()
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	gate := filepath.Join(t.TempDir(), "go")
	var procs []*exec.Cmd
	var outs []*bytes.Buffer
	for _, name := range []string{"ada", "cy"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSQLiteCommitHelper$", "-test.count=1")
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		cmd.Env = append(os.Environ(), "SATELLE_SQLITE_CHILD="+strings.Join([]string{dir, name, gate}, "\n"))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		procs, outs = append(procs, cmd), append(outs, &out)
	}
	ready := func(name string) bool { _, err := os.Stat(gate + "." + name); return err == nil }
	deadline := time.Now().Add(30 * time.Second)
	for !ready("ada") || !ready("cy") {
		if time.Now().After(deadline) {
			t.Fatalf("children did not load the head:\n%s\n%s", outs[0], outs[1])
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var results []string
	for i, cmd := range procs {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("child %d: %v\n%s", i, err, outs[i])
		}
		var lines []string
		sc := bufio.NewScanner(bytes.NewReader(outs[i].Bytes()))
		for sc.Scan() {
			if l := sc.Text(); strings.HasPrefix(l, "commit ") {
				lines = append(lines, strings.TrimPrefix(l, "commit "))
			}
		}
		results = append(results, strings.Join(lines, ","))
	}
	slices.Sort(results)
	if fmt.Sprint(results) != fmt.Sprint([]string{fmt.Sprintf("loaded %d: ok", base.Seq), fmt.Sprintf("loaded %d: stale,loaded %d: ok", base.Seq, base.Seq+1)}) {
		t.Fatalf("commit results: %q", results)
	}
	store, err = OpenSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s, err := Load(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.Verify(s.Events); err != nil || s.Sequence != base.Seq+2 {
		t.Fatalf("chain to %d: %v", s.Sequence, err)
	}
	if _, ok := s.Authority["ada"]; !ok {
		t.Fatal("ada missing")
	}
	if _, ok := s.Authority["cy"]; !ok {
		t.Fatal("cy missing")
	}
}

// gatedStore holds its first commit until the gate file exists, after
// telling the parent (gate.NAME) that it has loaded the head. It embeds the
// interface, not the store, so the store's flock is not taken: two
// processes load the same head.
type gatedStore struct {
	LedgerStore
	gate, name string
	held       bool
}

func (g *gatedStore) Commit(expected Head, evs []Event, state *State) error {
	if !g.held {
		g.held = true
		if err := os.WriteFile(g.gate+"."+g.name, nil, 0600); err != nil {
			return err
		}
		for {
			if _, err := os.Stat(g.gate); err == nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	err := g.LedgerStore.Commit(expected, evs, state)
	switch {
	case err == nil:
		fmt.Printf("commit loaded %d: ok\n", expected.Seq)
	case errors.Is(err, ErrStaleHead):
		fmt.Printf("commit loaded %d: stale\n", expected.Seq)
	}
	return err
}

// TestSQLiteCommitHelper is the child process of
// TestSQLiteTwoProcessesCompareAndAppend.
func TestSQLiteCommitHelper(t *testing.T) {
	env := os.Getenv("SATELLE_SQLITE_CHILD")
	if env == "" {
		t.Skip("a child process of TestSQLiteTwoProcessesCompareAndAppend")
	}
	args := strings.Split(env, "\n")
	store, err := OpenSQLite(args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f := &Factory{Store: &gatedStore{LedgerStore: store, name: args[1], gate: args[2]}, Dir: t.TempDir()}
	if err := grantDeveloper(f, args[1]); err != nil {
		t.Fatal(err)
	}
}

// commits grants n principals, one command each.
func commits(t *testing.T, f *Factory, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := grantDeveloper(f, name); err != nil {
			t.Fatal(err)
		}
	}
}

// AC5: a ledger.db changed outside Satelle is refused on open, naming the
// first bad sequence, and refuses writes.
func TestSQLiteRefusesAChangedLedger(t *testing.T) {
	setup := func(t *testing.T) (string, *Factory) {
		sqliteRuntimes(t)
		dir := newRuntime(t)
		f, err := InitOwned(dir, "app", testOwner)
		if err != nil {
			t.Fatal(err)
		}
		commits(t, f, "ada", "cy", "dee")
		return dir, &Factory{Dir: dir}
	}
	refused := func(t *testing.T, dir string, want string) {
		t.Helper()
		if s, err := OpenSQLite(dir); err == nil || !strings.Contains(err.Error(), want) {
			if s != nil {
				s.Close()
			}
			t.Fatalf("open: %v, want %q", err, want)
		}
		// A fresh process (here: a fresh handle) refuses every write.
		shared.Lock()
		delete(shared.stores, dir)
		shared.Unlock()
		if err := grantDeveloper(&Factory{Dir: dir}, "eve"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("write: %v, want %q", err, want)
		}
	}
	t.Run("event bytes after the last verified sequence", func(t *testing.T) {
		dir, _ := setup(t)
		db := rawDB(t, dir)
		dropTriggers(t, db, "events_no_update")
		if _, err := db.Exec("UPDATE meta SET verified = 2"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE events SET canonical = replace(canonical, '\"evidence\":\"', '\"evidence\":\"x') WHERE seq = 4"); err != nil {
			t.Fatal(err)
		}
		refused(t, dir, "event 4")
	})
	t.Run("event bytes before the last verified sequence", func(t *testing.T) {
		dir, _ := setup(t)
		db := rawDB(t, dir)
		dropTriggers(t, db, "events_no_update")
		if _, err := db.Exec("UPDATE events SET canonical = replace(canonical, '\"evidence\":\"', '\"evidence\":\"x') WHERE seq = 2"); err != nil {
			t.Fatal(err)
		}
		// The open checks from the last verified sequence; every load
		// verifies the whole chain, so the change is still refused.
		if err := grantDeveloper(&Factory{Dir: dir}, "eve"); err == nil || !strings.Contains(err.Error(), "event 2") {
			t.Fatalf("write: %v", err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		dir, _ := setup(t)
		db := rawDB(t, dir)
		dropTriggers(t, db, "events_no_update")
		if _, err := db.Exec("UPDATE meta SET verified = 0"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE events SET prev = 'sha256:other' WHERE seq = 3"); err != nil {
			t.Fatal(err)
		}
		refused(t, dir, "event 3")
	})
	// The hash covers the canonical form, so bytes that decode to the same
	// event but are not that form were rewritten.
	for name, edit := range map[string]string{
		"trailing bytes after an event": "UPDATE events SET canonical = CAST(canonical || ' ' AS BLOB) WHERE seq = 3",
		"an event re-encoded":           "UPDATE events SET canonical = CAST(replace(canonical, '\"seq\":', '\"seq\": ') AS BLOB) WHERE seq = 3",
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := setup(t)
			db := rawDB(t, dir)
			dropTriggers(t, db, "events_no_update")
			if _, err := db.Exec("UPDATE meta SET verified = 0"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(edit); err != nil {
				t.Fatal(err)
			}
			refused(t, dir, "event 3")
		})
	}
	t.Run("the head row's state", func(t *testing.T) {
		dir, _ := setup(t)
		db := rawDB(t, dir)
		dropTriggers(t, db, "head_move")
		if _, err := db.Exec("UPDATE head SET state = replace(state, '\"ada\"', '\"mal\"')"); err != nil {
			t.Fatal(err)
		}
		refused(t, dir, "integrity digest")
	})
	t.Run("the head row's binding", func(t *testing.T) {
		dir, _ := setup(t)
		db := rawDB(t, dir)
		dropTriggers(t, db, "head_move")
		var seq uint64
		var hash string
		if err := db.QueryRow("SELECT seq - 1, (SELECT hash FROM events e WHERE e.seq = head.seq - 1) FROM head").Scan(&seq, &hash); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE meta SET verified = 0"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE head SET seq = ?, hash = ?", seq, hash); err != nil {
			t.Fatal(err)
		}
		refused(t, dir, "not the last event")
	})
}

// bigLedger writes a synthetic ledger at the scale of satelle-2-factory's
// own on 2026-12-16 (6,402 events, 103 items, 5.4 MB) as dir/state.json, as
// the file store writes it. It is synthetic so that no person's names,
// hosts or paths enter the repository.
func bigLedger(t *testing.T, dir string) (Head, []byte) {
	t.Helper()
	was := SQLiteRuntimes
	SQLiteRuntimes = false
	f, err := InitOwned(dir, "big", testOwner)
	SQLiteRuntimes = was
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 103 {
		id := fmt.Sprintf("sto_%08x", 0x10000000+i*7919)
		ids = append(ids, id)
		s.Items[id] = &Item{ID: id, Kind: "story", Fields: map[string]string{
			"title":      fmt.Sprintf("synthetic story %d", i),
			"acceptance": strings.Repeat("Given a factory, when a command runs, then the ledger records it. ", 80)}}
	}
	ops := []string{"story.new", "lease.claim", "lease.renew", "push", "present", "check.result", "session.seen", "hook.would_refuse"}
	at := time.Date(2026, 12, 15, 3, 38, 0, 0, time.UTC)
	for i := 0; len(s.Events) < 6402; i++ {
		at = at.Add(13 * time.Second)
		s.append(Event{Actor: "agent", ActorKind: ledger.KindAgent, Session: fmt.Sprintf("session-%d", i/40), Host: "host",
			At: at.Format(time.RFC3339Nano), Operation: ops[i%len(ops)], Subject: ids[i%len(ids)], Station: "code",
			Epoch: uint64(i % 5), Evidence: fmt.Sprintf(`{"revision":"%040x","detail":"%s"}`, i, strings.Repeat("e", 520))})
	}
	s.Integrity = integrityOf(s)
	if err := validateState(s); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return HeadOf(s.Events), b
}

// AC6: a runtime holding only state.json is imported into ledger.db on the
// first open, under the store lock and in one transaction; a crash before
// the commit leaves nothing half-imported and the next open starts over.
func TestImportStateJSONIntoSQLite(t *testing.T) {
	notices := sqliteRuntimes(t)
	dir := newRuntime(t)
	head, file := bigLedger(t, dir)
	if len(file) < 5<<20 {
		t.Fatalf("the fixture is %d bytes, want a 5 MB ledger", len(file))
	}

	// A crash inside the import transaction, in a child process.
	cmd := exec.Command(os.Args[0], "-test.run=^TestImportCrashHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "SATELLE_IMPORT_CRASH="+dir)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("the child did not crash in the import: %v\n%s", err, out)
	}
	if hasSQLite(dir) {
		t.Fatal("a crashed import left ledger.db")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err != nil || !bytes.Equal(b, file) {
		t.Fatalf("a crashed import changed state.json: %v", err)
	}

	// The import waits for the store lock.
	held, release, opened := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_ = lockDir(dir, false, func() error { close(held); <-release; return nil })
	}()
	<-held
	start := time.Now()
	go func() {
		_, err := Open(dir)
		opened <- err
	}()
	select {
	case err := <-opened:
		t.Fatalf("the import ran without the store lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
	t.Logf("imported %d events (%d bytes) in %v", head.Seq, len(file), time.Since(start)-200*time.Millisecond)

	if _, err := os.Stat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state.json still in place: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json.migrated")); err != nil || !bytes.Equal(b, file) {
		t.Fatalf("state.json.migrated: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(notices.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], fmt.Sprintf("head %d %s", head.Seq, head.Hash)) {
		t.Fatalf("notices: %q", notices.String())
	}
	store, err := OpenSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, sealed, err := store.LoadHead()
	if err != nil || got != head {
		t.Fatalf("imported head %+v, file head %+v: %v", got, head, err)
	}
	var want State
	if err := json.Unmarshal(file, &want); err != nil {
		t.Fatal(err)
	}
	want.Events = nil
	if a, b := sealedBytes(sealed), sealedBytes(&want); !bytes.Equal(a, b) || sealed.Integrity != want.Integrity {
		t.Fatal("the imported sealed state differs from the file's")
	}
	all, err := store.ReadEvents(0, 0)
	if err != nil || uint64(len(all)) != head.Seq || ledger.Verify(all) != nil {
		t.Fatalf("imported %d events: %v", len(all), err)
	}

	// From then on only ledger.db is read and written.
	if err := os.WriteFile(filepath.Join(dir, "state.json.migrated"), []byte("{not a ledger"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if err := grantDeveloper(f, "ada"); err != nil {
		t.Fatal(err)
	}
	t.Logf("a command on the imported ledger took %v", time.Since(start))
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a write recreated state.json")
	}
	if now, err := store.headMark(); err != nil || now.Seq != head.Seq+1 {
		t.Fatalf("head after a command: %+v %v", now, err)
	}
	if strings.Count(notices.String(), "\n") != 1 {
		t.Fatalf("a second import notice: %q", notices.String())
	}
}

// TestImportCrashHelper is the child of TestImportStateJSONIntoSQLite: it
// dies inside the import transaction, before the commit.
func TestImportCrashHelper(t *testing.T) {
	dir := os.Getenv("SATELLE_IMPORT_CRASH")
	if dir == "" {
		t.Skip("a child process of TestImportStateJSONIntoSQLite")
	}
	SQLiteRuntimes = true
	importHook = func(*sql.Conn) error { os.Exit(3); return nil }
	_, err := Open(dir)
	t.Fatalf("the import returned: %v", err)
}

// AC7: a runtime holding both ledgers starts only when state.json's chain
// is a prefix of ledger.db's, and then says state.json is stale.
func TestBothLedgersInARuntime(t *testing.T) {
	sqliteRuntimes(t)
	// Two runtimes of one factory: one imported and moved on, one still a file.
	dir, other := newRuntime(t), newRuntime(t)
	head, file := bigLedger(t, other)
	if err := os.WriteFile(filepath.Join(dir, "state.json"), file, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	commits(t, f, "ada")
	diverged := &Factory{Dir: other} // still the file store
	commits(t, diverged, "cy")

	t.Run("a prefix is stale", func(t *testing.T) {
		notices := sqliteRuntimes(t)
		if err := os.WriteFile(filepath.Join(dir, "state.json"), file, 0600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filepath.Join(dir, "state.json"))
		store, err := OpenSQLite(dir)
		if err != nil {
			t.Fatal(err)
		}
		store.Close()
		if !strings.Contains(notices.String(), fmt.Sprintf("state.json (head %d) is stale", head.Seq)) {
			t.Fatalf("notices: %q", notices.String())
		}
	})
	t.Run("a head ahead of ledger.db with no hash is not a prefix", func(t *testing.T) {
		var st State
		if err := json.Unmarshal(file, &st); err != nil {
			t.Fatal(err)
		}
		last := st.Events[len(st.Events)-1]
		last.Sequence, last.Prev, last.Hash = head.Seq+100, last.Hash, ""
		st.Events = append(st.Events, last)
		b, err := json.Marshal(&st)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filepath.Join(dir, "state.json"))
		store, err := OpenSQLite(dir)
		if err == nil {
			store.Close()
			t.Fatal("opened beside a state.json ahead of ledger.db")
		}
		if !strings.Contains(err.Error(), "refuses to start") || !strings.Contains(err.Error(), fmt.Sprintf("head %d", head.Seq+100)) {
			t.Fatalf("%v", err)
		}
	})
	for name, path := range map[string]string{"another hub": "", "a diverged chain": filepath.Join(other, "state.json")} {
		t.Run(name, func(t *testing.T) {
			if path == "" {
				elsewhere := filepath.Join(t.TempDir(), "elsewhere")
				if _, err := InitOwned(elsewhere, "app", testOwner); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(elsewhere, "state.json")
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0600); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(filepath.Join(dir, "state.json"))
			var st State
			if err := json.Unmarshal(b, &st); err != nil {
				t.Fatal(err)
			}
			fileHead := HeadOf(st.Events)
			store, err := OpenSQLite(dir)
			if err == nil {
				store.Close()
				t.Fatal("opened beside a state.json that is not its prefix")
			}
			for _, want := range []string{fileHead.Hash, fmt.Sprintf("head %d", head.Seq+1), "refuses to start"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("%v lacks %q", err, want)
				}
			}
		})
	}
}

// AC1, AC6, AC7: init on a runtime still holding state.json refuses before
// creating ledger.db, so the next open still imports the file.
func TestInitBesideStateJSONLeavesNoLedgerDB(t *testing.T) {
	notices := sqliteRuntimes(t)
	dir := newRuntime(t)
	SQLiteRuntimes = false
	if _, err := InitOwned(dir, "app", testOwner); err != nil {
		t.Fatal(err)
	}
	SQLiteRuntimes = true
	if _, err := InitOwned(dir, "app", testOwner); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("init beside state.json: %v", err)
	}
	if hasSQLite(dir) {
		t.Fatal("init beside state.json created ledger.db")
	}
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	if !hasSQLite(dir) || !strings.Contains(notices.String(), "moved the ledger") {
		t.Fatalf("the next open did not import state.json: %q", notices.String())
	}
}

// AC6, AC7: a process that chose the file store and then waited on the lock
// through an import that stopped after installing ledger.db, but before
// renaming state.json, commits to ledger.db and leaves state.json alone.
func TestWaiterAfterAnInterruptedImportWritesLedgerDB(t *testing.T) {
	sqliteRuntimes(t)
	dir := newRuntime(t)
	SQLiteRuntimes = false
	if _, err := InitOwned(dir, "app", testOwner); err != nil {
		t.Fatal(err)
	}
	SQLiteRuntimes = true
	if _, err := Open(dir); err != nil { // imports state.json
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(dir, "state.json.migrated"))
	if err != nil {
		t.Fatal(err)
	}
	// The interrupted import: ledger.db installed, state.json not renamed.
	if err := os.WriteFile(filepath.Join(dir, "state.json"), file, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := sharedSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.headMark()
	if err != nil {
		t.Fatal(err)
	}
	// The file store stands for the store this process chose before ledger.db
	// appeared.
	waiter := &Factory{Dir: dir, Store: NewFileStore(dir)}
	if err := grantDeveloper(waiter, "ada"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err != nil || !bytes.Equal(b, file) {
		t.Fatalf("the waiter wrote state.json: %v", err)
	}
	if after, err := store.headMark(); err != nil || after.Seq != before.Seq+1 {
		t.Fatalf("ledger.db head %+v after %+v: %v", after, before, err)
	}
}

// AC8: a SQLite-backed factory's state.json is rendered from the store as
// the file store holds it: the file store opens it at the same head.
func TestStateFileRenderedFromSQLite(t *testing.T) {
	sqliteRuntimes(t)
	dir := newRuntime(t)
	f, err := InitOwned(dir, "app", testOwner)
	if err != nil {
		t.Fatal(err)
	}
	commits(t, f, "ada")
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.StateFile(s)
	if err != nil {
		t.Fatal(err)
	}
	volume := filepath.Join(t.TempDir(), "authority")
	if err := os.MkdirAll(volume, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(volume, "state.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	g, err := Open(volume)
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if HeadOf(got.Events) != HeadOf(s.Events) || !bytes.Equal(sealedBytes(got), sealedBytes(s)) {
		t.Fatal("the rendered state.json differs from the ledger")
	}
	info, err := f.Describe()
	if err != nil || info.Kind != "sqlite" || info.Head != HeadOf(s.Events) || info.Verified != s.Sequence || info.Size == 0 {
		t.Fatalf("describe: %+v %v", info, err)
	}
	if runtime.GOOS != "windows" && !strings.HasSuffix(info.Path, filepath.Join("runtime", LedgerDB)) {
		t.Fatalf("path %s", info.Path)
	}
}
