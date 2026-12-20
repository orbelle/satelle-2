package ledgerpg

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

// toWhole rewrites id's head row as a build before item rows kept it: the
// whole sealed state in hub_heads.state, no header. With keepRows the item
// rows stay as they were (a head an earlier build wrote after the move),
// otherwise they are removed.
func toWhole(t *testing.T, u, id string, store *Store, keepRows bool) {
	t.Helper()
	s, err := factory.Load(db0(t, u).Store(id))
	if err != nil {
		t.Fatal(err)
	}
	sealed := *s
	sealed.Events = nil
	whole, err := json.Marshal(&sealed)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{fmt.Sprintf(`UPDATE hub_heads SET state = decode('%x', 'hex'), header = NULL WHERE factory = $1`, whole)}
	if !keepRows {
		stmts = append(stmts, `DELETE FROM hub_items WHERE factory = $1`)
	}
	tamper(t, u, id, stmts...)
}

func db0(t *testing.T, u string) *DB { return openDB(t, u) }

func headLayout(t *testing.T, db *DB, id string) (whole, rows int) {
	t.Helper()
	if err := db.pool.QueryRow(context.Background(), `SELECT length(state), (SELECT count(*) FROM hub_items WHERE factory = $1) FROM hub_heads WHERE factory = $1`, id).Scan(&whole, &rows); err != nil {
		t.Fatal(err)
	}
	return whole, rows
}

// A head row that holds the whole state, as builds before item rows wrote
// it, moves into the header and item rows when the server first starts, in
// place at the same head; the ledger verifies and takes commands after it.
func TestAWholeStateMovesIntoItemRowsOnFirstStart(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada")
	for _, title := range []string{"one", "two", "three"} {
		if _, err := f.NewStory("bob", factory.StoryFile{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	id := store.ID()
	before, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	toWhole(t, u, id, store, false)
	if whole, rows := headLayout(t, db, id); whole == 0 || rows != 0 {
		t.Fatalf("the head row was not made whole: %d bytes, %d rows", whole, rows)
	}
	var logs []string
	restarted, err := Open(context.Background(), u, func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	if !strings.Contains(strings.Join(logs, "\n"), "moved into item rows ("+fmt.Sprint(len(before.Items))+" items)") {
		t.Errorf("the move was not logged: %q", logs)
	}
	if whole, rows := headLayout(t, restarted, id); whole != 0 || rows != len(before.Items) {
		t.Fatalf("after the first start the head row holds %d bytes whole and %d item rows, want 0 and %d", whole, rows, len(before.Items))
	}
	got, err := factory.Load(restarted.Store(id))
	if err != nil {
		t.Fatalf("the moved state does not verify: %v", err)
	}
	if got.Integrity != before.Integrity || factory.HeadOf(got.Events) != factory.HeadOf(before.Events) {
		t.Fatal("the moved state is not the state at the head")
	}
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(restarted.Store(id))}
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "four"}); err != nil {
		t.Fatalf("a command after the move: %v", err)
	}
	if err := restarted.Store(id).verify(); err != nil {
		t.Fatalf("a restart's full check refuses the ledger after the move: %v", err)
	}
}

// A head an earlier build wrote whole while item rows of an older head
// remain (two builds side by side) is read whole, and the next commit moves
// it into rows before it writes the items it changed: the stale rows never
// come back.
func TestACommitOntoAWholeStateRewritesTheRowsFromIt(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada")
	one, err := f.NewStory("bob", factory.StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.TagStory("bob", one.ID, []string{"fresh"}, nil); err != nil {
		t.Fatal(err)
	}
	id := store.ID()
	toWhole(t, u, id, store, true)
	tamper(t, u, id, `UPDATE hub_items SET body = convert_to(replace(convert_from(body, 'UTF8'), '"fresh"', '"stale"'), 'UTF8') WHERE factory = $1`)
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(db.Store(id))}
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "two"}); err != nil {
		t.Fatal(err)
	}
	if whole, _ := headLayout(t, db, id); whole != 0 {
		t.Fatalf("the commit left the head whole (%d bytes)", whole)
	}
	got, err := factory.Load(openDB(t, u).Store(id))
	if err != nil {
		t.Fatalf("the state after the commit does not verify: %v", err)
	}
	if tags := got.Items[one.ID].Tags; len(tags) != 1 || tags[0] != "fresh" {
		t.Fatalf("story one carries %v after the commit, not the whole state's tags", tags)
	}
}

// commandCost is what a run of commands cost the hub's process and the
// database: CPU (user and system) of this process and WAL bytes, per
// command.
type commandCost struct {
	items       int
	cpu         time.Duration
	wal, stored float64
}

func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func walLSN(t *testing.T, db *DB) string {
	t.Helper()
	var lsn string
	if err := db.pool.QueryRow(context.Background(), `SELECT pg_current_wal_insert_lsn()::text`).Scan(&lsn); err != nil {
		t.Fatal(err)
	}
	return lsn
}

// seedItems grows the factory to n items in one commit: copies of a story
// raised by a command, under fresh IDs, sealed by the factory package.
func seedItems(t *testing.T, store *Store, f *factory.Factory, n int) []string {
	t.Helper()
	tmpl, err := f.NewStory("bob", factory.StoryFile{Title: "template", Body: "## Intent\n" + strings.Repeat("the hub records every act as an event ", 20)})
	if err != nil {
		t.Fatal(err)
	}
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(s.Items[tmpl.ID])
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, _ := strings.Cut(tmpl.ID, "_")
	var ids []string
	for i := 0; len(s.Items) < n; i++ {
		var it factory.Item
		if err := json.Unmarshal(raw, &it); err != nil {
			t.Fatal(err)
		}
		it.ID = fmt.Sprintf("%s_%08x", prefix, i)
		it.Fields["title"] = fmt.Sprintf("Story %d", i)
		s.Items[it.ID] = &it
		ids = append(ids, it.ID)
	}
	head := factory.HeadOf(s.Events)
	e := ledger.Event{Sequence: head.Seq + 1, Prev: head.Hash, At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "bob", ActorKind: "person",
		Operation: "test.seed", Subject: s.HubID, Evidence: fmt.Sprintf(`{"items":%d}`, len(ids))}
	e.Hash = ledger.HashOf(e)
	s.Events = append(s.Events, e)
	s.Sequence = e.Sequence
	if err := store.Commit(head, []factory.Event{e}, factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	return ids
}

// measureCommands runs the same 100 commands on a factory of n items held
// by a hub's cached ledger on Postgres: tags added to and removed from ten
// stories, and ten stories raised. It returns their cost per command.
func measureCommands(t *testing.T, n int) commandCost {
	t.Helper()
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	ids := seedItems(t, store, f, n)
	c := context.Background()
	for _, table := range []string{"hub_items", "hub_events", "hub_heads"} {
		if _, err := db.pool.Exec(c, "VACUUM (ANALYZE) "+pgx.Identifier{table}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(store)}
	if _, err := hosted.TagStory("bob", ids[0], []string{"warm"}, nil); err != nil {
		t.Fatal(err)
	}
	_, _ = db.pool.Exec(c, "CHECKPOINT") // the same full-page writes after it in both runs, where the role may
	from, cpu := walLSN(t, db), cpuTime(t)
	stored := store.StateBytes()
	var written int64
	const commands = 100
	for k := range commands {
		var err error
		switch {
		case k%10 == 9:
			_, err = hosted.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("Raised %d", k)})
		case (k/10)%2 == 0:
			_, err = hosted.TagStory("bob", ids[1+k%10], []string{fmt.Sprintf("load-%d", k/20)}, nil)
		default:
			_, err = hosted.TagStory("bob", ids[1+k%10], nil, []string{fmt.Sprintf("load-%d", k/20)})
		}
		if err != nil {
			t.Fatalf("command %d at %d items: %v", k, n, err)
		}
		written += store.lastWrite.Load()
	}
	spent := cpuTime(t) - cpu
	var wal float64
	if err := db.pool.QueryRow(c, `SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(), $1::pg_lsn)`, from).Scan(&wal); err != nil {
		t.Fatal(err)
	}
	cost := commandCost{items: n, cpu: spent / commands, wal: wal / commands, stored: float64(written) / commands}
	t.Logf("%d items (state %d bytes): %v CPU, %.0f bytes of WAL and %.0f bytes of rows written per command", n, stored, cost.cpu, cost.wal, cost.stored)
	return cost
}

// manifestHash is the CPU of hashing a seal 2 manifest of n entries once,
// as every commit does (factory.sealOver): one line of an ID and two
// digests per item, after a header that changes with every head, so no
// part of it can be kept from one commit to the next.
func manifestHash(t *testing.T, n int) time.Duration {
	t.Helper()
	m := make(factory.Manifest, n)
	ids := make([]string, n)
	for i := range n {
		ids[i] = fmt.Sprintf("sto_%08x", i)
		m[ids[i]] = factory.ItemDigests{Item: fmt.Sprintf("sha256:%064x", i), Stub: fmt.Sprintf("sha256:%064x", n+i)}
	}
	best := time.Duration(1 << 62)
	for range 5 {
		start := cpuTime(t)
		h := sha256.New()
		var line []byte
		for _, id := range ids {
			e := m[id]
			line = append(append(append(append(append(append(line[:0], id...), ' '), e.Item...), ' '), e.Stub...), '\n')
			h.Write(line)
		}
		h.Sum(nil)
		best = min(best, cpuTime(t)-start)
	}
	return best
}

// The cost gate's scale invariance (story sto_01d454b7, AC1 and AC3): the
// same 100 commands on a factory of 500 items and of 20,000 write the same
// bytes per command, within 1.5 times (a commit writes the items it
// changed, not the state), and cost the same CPU within 1.5 times apart
// from hashing the seal 2 manifest once per commit, the one per-item term
// left: the seal still covers the whole state, and seal 2 hashes the
// manifest after the header, which changes with every head.
func TestTheSameCommandsCostTheSameAt500And20000Items(t *testing.T) {
	small := measureCommands(t, 500)
	large := measureCommands(t, 20000)
	for _, m := range []struct {
		what         string
		small, large float64
	}{
		{"WAL bytes", small.wal, large.wal},
		{"row bytes written", small.stored, large.stored},
	} {
		if m.large > 1.5*m.small {
			t.Errorf("AC1, AC3: %s per command is %.0f at %d items, %.2f times the %.0f at %d items (at most 1.5)", m.what, m.large, large.items, m.large/m.small, m.small, small.items)
		}
	}
	seal := manifestHash(t, large.items) - manifestHash(t, small.items)
	t.Logf("CPU per command: %.2f times at %d items; hashing the seal 2 manifest once costs %v more at %d items than at %d", float64(large.cpu)/float64(small.cpu), large.items, seal, large.items, small.items)
	if bound := time.Duration(1.5*float64(small.cpu)) + 2*seal; large.cpu > bound {
		t.Errorf("AC3: CPU per command is %v at %d items, over %v: 1.5 times the %v at %d items and twice the %v of hashing the larger manifest once more; something else re-encodes or scans every item", large.cpu, large.items, bound, small.cpu, small.items, seal)
	}
}
