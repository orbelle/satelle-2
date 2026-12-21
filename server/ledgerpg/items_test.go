package ledgerpg

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	restarted.SetAudit(1) // tests audit every commit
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

// commandCost is what a run of commands cost: CPU of this process, as the
// span given measures it (zero outside the perf build), and WAL bytes and
// bytes of state rows written, per command.
type commandCost struct {
	items       int
	cpu         time.Duration
	wal, stored float64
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
// stories, and ten stories raised. cpu measures the CPU of a span (nil:
// none). It returns their cost per command.
func measureCommands(t *testing.T, n int, cpu func(func()) time.Duration) commandCost {
	t.Helper()
	db, _ := newDB(t)
	db.SetAudit(0) // the cost of a commit, not of the sampled whole-state audit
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
	from := walLSN(t, db)
	var written int64
	const commands = 100
	run := func() {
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
	}
	var spent time.Duration
	if cpu == nil {
		run()
	} else {
		spent = cpu(run)
	}
	var wal float64
	if err := db.pool.QueryRow(c, `SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(), $1::pg_lsn)`, from).Scan(&wal); err != nil {
		t.Fatal(err)
	}
	cost := commandCost{items: n, cpu: spent / commands, wal: wal / commands, stored: float64(written) / commands}
	t.Logf("%d items (state %d bytes): %.0f bytes of WAL and %.0f bytes of rows written per command", n, store.StateBytes(), cost.wal, cost.stored)
	return cost
}

// The cost gate's scale invariance in bytes (story sto_01d454b7, AC1 and
// AC3): the same 100 commands on a factory of 500 items and of 20,000
// write the same bytes per command, within 1.5 times: a commit writes the
// items it changed, not the state. Its CPU is gated in the perf build
// (items_perf_test.go).
// The row bytes a command writes are its own tables' bytes, so the ratio
// holds on a Postgres other tests share. The WAL bytes are Postgres-wide, so
// other packages' tests inflate them: that ratio is a measurement, under the
// perf build (TestTheSameCommandsWriteTheSameWALAt500And20000Items).
func TestTheSameCommandsWriteTheSameBytesAt500And20000Items(t *testing.T) {
	small := measureCommands(t, 500, nil)
	large := measureCommands(t, 20000, nil)
	if large.stored > 1.5*small.stored {
		t.Errorf("AC1, AC3: row bytes written per command is %.0f at %d items, %.2f times the %.0f at %d items (at most 1.5)", large.stored, large.items, large.stored/small.stored, small.stored, small.items)
	}
}

// sealOne is f's chain and state as a ledger written before seal 2 holds
// them: its store.seal records no version, and the state carries seal 1
// (no manifest, the digest of the whole state).
func sealOne(t *testing.T, store *Store) ([]factory.Event, *factory.State) {
	t.Helper()
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	var events []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpSeal {
			var ev map[string]any
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			if _, first := ev["covers"]; !first {
				continue
			}
			delete(ev, "seal")
			b, err := json.Marshal(ev)
			if err != nil {
				t.Fatal(err)
			}
			e.Evidence = string(b)
		}
		e.Sequence, e.Prev = uint64(len(events)+1), ""
		if n := len(events); n > 0 {
			e.Prev = events[n-1].Hash
		}
		e.Hash = ledger.HashOf(e)
		events = append(events, e)
	}
	s.Events, s.Sequence = events, uint64(len(events))
	one := factory.Resealed(s, 1)
	if one.Seal != 0 || one.Manifest != nil {
		t.Fatalf("the state is not at seal 1: seal %d, %d manifest entries", one.Seal, len(one.Manifest))
	}
	one.Events = nil
	return events, one
}

// Fable's should-fix 7: a ledger at seal 1 carries no manifest, so its item
// rows carry digests computed when it is split. Written at its genesis (the
// split of a commit) and moved from a whole head on first start, it still
// loads and verifies, and its first command seals it with seal 2.
func TestASealOneStateVerifiesAfterItsSplitAndLoad(t *testing.T) {
	db, _ := newDB(t)
	from, f := initFactory(t, db)
	grant(t, f, "ada")
	for _, title := range []string{"one", "two"} {
		if _, err := f.NewStory("bob", factory.StoryFile{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	events, one := sealOne(t, from)

	target, u := newDB(t)
	store := target.Store("")
	if err := store.Commit(factory.Head{}, events, one); err != nil {
		t.Fatalf("a seal 1 ledger is refused at its genesis: %v", err)
	}
	id := store.ID()
	if whole, rows := headLayout(t, target, id); whole != 0 || rows != len(one.Items) {
		t.Fatalf("the seal 1 state was written %d bytes whole and %d rows, want 0 and %d", whole, rows, len(one.Items))
	}
	loaded, err := factory.Load(target.Store(id))
	if err != nil {
		t.Fatalf("the seal 1 state split into rows does not verify: %v", err)
	}
	if loaded.Seal != 0 || loaded.Integrity != one.Integrity {
		t.Fatalf("the loaded state is at seal %d with integrity %s, want seal 1 with %s", loaded.Seal, loaded.Integrity, one.Integrity)
	}

	toWhole(t, u, id, target.Store(id), false)
	restarted := openDB(t, u)
	if whole, rows := headLayout(t, restarted, id); whole != 0 || rows != len(one.Items) {
		t.Fatalf("after the first start the seal 1 head holds %d bytes whole and %d rows", whole, rows)
	}
	moved, err := factory.Load(restarted.Store(id))
	if err != nil {
		t.Fatalf("the seal 1 state moved into rows does not verify: %v", err)
	}
	if moved.Seal != 0 || moved.Integrity != one.Integrity {
		t.Fatal("the moved state is not the seal 1 state at the head")
	}
	if err := restarted.Store(id).verify(); err != nil {
		t.Fatalf("a restart's full check refuses the seal 1 ledger: %v", err)
	}

	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(restarted.Store(id))}
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "three"}); err != nil {
		t.Fatalf("a command on the seal 1 ledger: %v", err)
	}
	upgraded, err := factory.Load(restarted.Store(id))
	if err != nil {
		t.Fatalf("the ledger after its first command does not verify: %v", err)
	}
	if upgraded.Seal != factory.SealVersion || len(upgraded.Manifest) != len(upgraded.Items) {
		t.Fatalf("the first command left the ledger at seal %d", upgraded.Seal)
	}
	if err := restarted.Store(id).verify(); err != nil {
		t.Fatalf("a restart's full check refuses the upgraded ledger: %v", err)
	}
}

// A held state drops a transaction's changes by reading back only the rows
// it named: LoadItemRows reads the head, the header and those rows in one
// snapshot, each row with its manifest digests.
func TestLoadItemRowsReadsTheHeaderAndOnlyTheRowsNamed(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada")
	var ids []string
	for _, title := range []string{"one", "two", "three"} {
		it, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
	}
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	head, header, rows, err := store.LoadItemRows([]string{ids[1], "sto_missing"})
	if err != nil {
		t.Fatal(err)
	}
	if head != factory.HeadOf(s.Events) || len(header) == 0 {
		t.Fatalf("the rows were read at %v with a %d-byte header, the head is %v", head, len(header), factory.HeadOf(s.Events))
	}
	if len(rows) != 1 || rows[0].ID != ids[1] {
		t.Fatalf("read %d rows for one stored item and one missing", len(rows))
	}
	if e := s.Manifest[ids[1]]; rows[0].Item != e.Item || rows[0].Stub != e.Stub {
		t.Fatal("the row does not carry the item's manifest digests")
	}
	if h, _, none, err := store.LoadItemRows(nil); err != nil || h != head || len(none) != 0 {
		t.Fatalf("no ids read %d rows at %v: %v", len(none), h, err)
	}
}

// The no-op audit samples at the commit audit's rate on a counter of its
// own, and counts the mismatches it finds.
func TestTheNoOpAuditSamplesAtTheAuditRateOnItsOwnCounter(t *testing.T) {
	db, _ := newDB(t)
	db.SetAudit(3)
	s := db.Store("hub_noop")
	var noops, commits []bool
	for range 6 {
		noops = append(noops, s.AuditNoop())
	}
	for range 3 {
		commits = append(commits, s.audited())
	}
	if want := []bool{false, false, true, false, false, true}; fmt.Sprint(noops) != fmt.Sprint(want) {
		t.Fatalf("the no-op sample at one in 3 is %v, want %v", noops, want)
	}
	if want := []bool{false, false, true}; fmt.Sprint(commits) != fmt.Sprint(want) {
		t.Fatalf("the commit audit's own count moved with the no-ops: %v, want %v", commits, want)
	}
	s.NoopMismatch()
	if s.NoopMismatches() != 1 || s.AuditMismatches() != 0 {
		t.Fatalf("a no-op mismatch counted %d no-op and %d commit mismatches", s.NoopMismatches(), s.AuditMismatches())
	}
	db.SetAudit(0)
	for range 4 {
		if s.AuditNoop() {
			t.Fatal("audit 0 sampled a no-op")
		}
	}
}
