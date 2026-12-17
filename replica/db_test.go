package replica

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", factory.SQLiteDSN(path, false))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func execDB(t *testing.T, s *Store, query string) {
	t.Helper()
	_, err := openDB(t, s.remote.dbPath()).Exec(query)
	check(t, err)
}

func seqsOf(t *testing.T, db *sql.DB, query string, args ...any) []uint64 {
	t.Helper()
	rows, err := db.Query(query, args...)
	check(t, err)
	defer rows.Close()
	var out []uint64
	for rows.Next() {
		var n uint64
		check(t, rows.Scan(&n))
		out = append(out, n)
	}
	check(t, rows.Err())
	return out
}

func heldSeqs(s *factory.State) []uint64 {
	var out []uint64
	for _, e := range s.HeldEvents() {
		out = append(out, e.Sequence)
	}
	return out
}

type switchable struct {
	mu sync.Mutex
	h  http.Handler
}

func (s *switchable) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	h := s.h
	s.mu.Unlock()
	h.ServeHTTP(w, r)
}

func (s *switchable) to(h http.Handler) {
	s.mu.Lock()
	s.h = h
	s.mu.Unlock()
}

func storyAndFinished(t *testing.T, f *factory.Factory) (kept, gone string) {
	t.Helper()
	a, err := f.NewStory("bob", factory.StoryFile{Title: "kept", Body: "## Intent\nStays in the active set"})
	check(t, err)
	b, err := f.NewStory("bob", factory.StoryFile{Title: "gone", Body: "## Intent\nLeaves the active set"})
	check(t, err)
	check(t, f.CancelStory("bob", b.ID, "not needed", ""))
	return a.ID, b.ID
}

func TestAC1AJoinWritesReplicaDBWithTheIndexTheHeldBodiesAndStubs(t *testing.T) {
	f, srv, _ := newHub(t)
	kept, gone := storyAndFinished(t, f)
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	want := factory.Reduce(full)
	db := openDB(t, filepath.Join(s.remote.dir, "replica", "replica.db"))

	var tables []string
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	check(t, err)
	for rows.Next() {
		var name string
		check(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	rows.Close()
	if !reflect.DeepEqual(tables, []string{"chain", "events", "head", "items", "meta"}) {
		t.Fatalf("AC1: replica.db tables %v", tables)
	}
	var m struct {
		hub, url, principal string
		schema, protocol    int
	}
	check(t, db.QueryRow("SELECT hub, url, principal, schema, protocol FROM meta").Scan(&m.hub, &m.url, &m.principal, &m.schema, &m.protocol))
	if m.hub != full.HubID || m.url != srv.URL || m.principal != "bob" || m.schema != full.Schema || m.protocol != hub.Protocol {
		t.Fatalf("AC1: meta %+v", m)
	}
	var seq uint64
	var hash, seal string
	var header, manifest, pinned []byte
	check(t, db.QueryRow("SELECT seq, hash, header, manifest, pinned, seal FROM head").Scan(&seq, &hash, &header, &manifest, &pinned, &seal))
	var pins []uint64
	check(t, json.Unmarshal(pinned, &pins))
	if seq != full.Sequence || hash != full.Events[seq-1].Hash || seal == "" || !bytes.Contains(manifest, []byte(gone)) ||
		bytes.Contains(header, []byte(`"Items":{`)) || !slices.Equal(pins, factory.Pinned(full)) {
		t.Fatalf("AC1: head row at %d %s, pinned %v", seq, hash, pins)
	}
	rows, err = db.Query("SELECT seq, hash, op, item, actor, at FROM chain ORDER BY seq")
	check(t, err)
	n := 0
	for rows.Next() {
		var r factory.IndexRow
		check(t, rows.Scan(&r.Sequence, &r.Hash, &r.Operation, &r.Item, &r.Actor, &r.At))
		if e := full.Events[n]; r != (factory.IndexRow{Sequence: e.Sequence, Hash: e.Hash, Operation: e.Operation, Item: e.Subject, Actor: e.Actor, At: e.At}) {
			t.Fatalf("AC1: index row %d is %+v for event %+v", n+1, r, e)
		}
		n++
	}
	rows.Close()
	if uint64(n) != full.Sequence {
		t.Fatalf("AC1: %d index rows for %d events", n, full.Sequence)
	}
	held := seqsOf(t, db, "SELECT seq FROM events ORDER BY seq")
	if !slices.Equal(held, heldSeqs(want)) || len(held) >= n {
		t.Fatalf("AC1: bodies held %v, want the active set's and the pinned %v of %d", held, heldSeqs(want), n)
	}
	for _, e := range full.ItemEvents(gone) {
		if slices.Contains(held, e.Sequence) && !slices.Contains(pins, e.Sequence) {
			t.Fatalf("AC1: the finished item's event %d is held", e.Sequence)
		}
	}
	for _, e := range full.ItemEvents(kept) {
		if !slices.Contains(held, e.Sequence) {
			t.Fatalf("AC1: the active item's event %d is not held", e.Sequence)
		}
	}
	var stub, whole sql.NullString
	var finished string
	check(t, db.QueryRow("SELECT fields, finished FROM items WHERE id = ?", gone).Scan(&stub, &finished))
	check(t, db.QueryRow("SELECT fields FROM items WHERE id = ?", kept).Scan(&whole))
	if stub.Valid || finished != "cancelled" || !whole.Valid {
		t.Fatalf("AC1: the finished item holds fields %v (%s), the active one %v", stub.Valid, finished, whole.Valid)
	}
	var journal string
	check(t, db.QueryRow("PRAGMA journal_mode").Scan(&journal))
	if journal != "delete" {
		t.Fatalf("AC1: the replica keeps a %s journal", journal)
	}

	p := &pager{h: hub.NewHandler(f), alter: func(r *hub.Reply) { r.Events[2].Evidence += " " }}
	forged := httptest.NewServer(p)
	t.Cleanup(forged.Close)
	token, err := hub.AddToken(f, "bob", "bob")
	check(t, err)
	if err := Join(t.Context(), filepath.Join(t.TempDir(), "runtime"), forged.URL, token); err == nil {
		t.Fatal("AC1: a join took an event whose body does not hash to its link")
	}

	build := exec.Command("go", "build", "-o", os.DevNull, "../cmd/satelle")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC1: satelle does not build with CGO_ENABLED=0: %v\n%s", err, out)
	}
}

func TestAC2APullAddsRowsBodiesAndItemsAndCompactsWhatLeftTheActiveSet(t *testing.T) {
	f, srv, _ := newHub(t)
	leaving, err := f.NewStory("bob", factory.StoryFile{Title: "leaving", Body: "## Intent\nFinished after the join"})
	check(t, err)
	s := join(t, f, srv.URL, "bob")
	before, err := s.Snapshot()
	check(t, err)
	if before.Items[leaving.ID].Stubbed() || len(before.ItemEvents(leaving.ID)) == 0 {
		t.Fatal("AC2: the active item is not held before the pull")
	}
	check(t, f.CancelStory("bob", leaving.ID, "done with it", ""))
	added, err := f.NewStory("bob", factory.StoryFile{Title: "added", Body: "## Intent\nArrives with the pull"})
	check(t, err)
	full, err := f.Snapshot()
	check(t, err)
	check(t, s.Sync(t.Context(), false))
	after, err := s.Snapshot()
	check(t, err)
	db := openDB(t, s.remote.dbPath())
	if got := seqsOf(t, db, "SELECT seq FROM chain ORDER BY seq"); uint64(len(got)) != full.Sequence {
		t.Fatalf("AC2: %d index rows after the pull, want %d", len(got), full.Sequence)
	}
	pins := factory.Pinned(full)
	for _, e := range full.ItemEvents(leaving.ID) {
		if slices.Contains(pins, e.Sequence) {
			continue
		}
		if got := seqsOf(t, db, "SELECT seq FROM events WHERE seq = ?", e.Sequence); len(got) != 0 {
			t.Fatalf("AC2: compaction kept event %d of the item that left the active set", e.Sequence)
		}
	}
	var fields sql.NullString
	var free int
	check(t, db.QueryRow("SELECT fields FROM items WHERE id = ?", leaving.ID).Scan(&fields))
	check(t, db.QueryRow("PRAGMA freelist_count").Scan(&free))
	if free != 0 {
		t.Fatalf("AC2: compaction left %d free pages in replica.db", free)
	}
	if fields.Valid || !after.Items[leaving.ID].Stubbed() || after.ItemEvents(leaving.ID) != nil {
		t.Fatal("AC2: the item that left the active set was not compacted to its stub")
	}
	if it := after.Items[added.ID]; it == nil || it.Stubbed() || !reflect.DeepEqual(after.ItemEvents(added.ID), full.ItemEvents(added.ID)) {
		t.Fatal("AC2: the new item is not held in full with its events")
	}
	if !slices.Equal(heldSeqs(after), heldSeqs(factory.Reduce(full))) {
		t.Fatalf("AC2: bodies %v, want %v", heldSeqs(after), heldSeqs(factory.Reduce(full)))
	}
}

func TestAC2AReplicaOfAMostlyFinishedFactoryIsSmallerThanAFullCopy(t *testing.T) {
	f, srv, _ := newHub(t)
	why := strings.Repeat("the story waits on its gate; ", 18)
	body := strings.Repeat("A story body as long as this factory's. ", 70)
	var ids []string
	for i := range 20 {
		r, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("story %d", i), Body: "## Intent\n" + body})
		check(t, err)
		for range 3 {
			check(t, f.Park("bob", r.ID, why))
			check(t, f.Unpark("bob", r.ID, why))
		}
		ids = append(ids, r.ID)
	}
	for _, id := range ids[:17] {
		check(t, f.CancelStory("bob", id, "finished", ""))
	}
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	events, err := encodeEvents(full.Events)
	check(t, err)
	fold := *full
	fold.Events = nil
	snapshot, err := json.Marshal(fold)
	check(t, err)
	info, err := os.Stat(s.remote.dbPath())
	check(t, err)
	if copy := int64(len(events) + len(snapshot)); info.Size()*3 > copy*2 {
		t.Fatalf("AC2: replica.db is %d bytes, a full copy %d", info.Size(), copy)
	} else {
		t.Logf("AC2: %d events, 17 of 20 stories finished: replica.db %d bytes, a full copy %d", full.Sequence, info.Size(), copy)
	}
}

func copyReplica(t *testing.T, from, to string) {
	t.Helper()
	check(t, os.MkdirAll(to, 0700))
	for _, name := range []string{replicadb.File, replicadb.File + "-journal"} {
		b, err := os.ReadFile(filepath.Join(from, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		check(t, err)
		check(t, os.WriteFile(filepath.Join(to, name), b, 0600))
	}
}

func headOfCopy(t *testing.T, dir string) uint64 {
	t.Helper()
	db, err := replicadb.Open(filepath.Join(dir, replicadb.File))
	check(t, err)
	defer db.Close()
	_, s, err := db.Load()
	if err != nil {
		t.Fatalf("a crash image does not load: %v", err)
	}
	return s.Sequence
}

func TestAC2ACrashAtEachStepOfAPublishLoadsAtTheOldHeadOrTheNew(t *testing.T) {
	halted := errors.New("halted")
	for _, step := range []string{"index", "bodies", "items", "head"} {
		t.Run(step, func(t *testing.T) {
			f, srv, _ := newHub(t)
			first, err := f.NewStory("bob", factory.StoryFile{Title: "first"})
			check(t, err)
			s := join(t, f, srv.URL, "bob")
			before, err := s.Snapshot()
			check(t, err)
			check(t, f.CancelStory("bob", first.ID, "compacted by the pull", ""))
			_, err = f.NewStory("bob", factory.StoryFile{Title: "crash"})
			check(t, err)
			hubState, err := f.Snapshot()
			check(t, err)
			image := filepath.Join(t.TempDir(), step)
			var seen []string
			s.remote.halt = func(name string) error {
				seen = append(seen, name)
				if name != step {
					return nil
				}
				copyReplica(t, filepath.Dir(s.remote.dbPath()), image)
				return halted
			}
			if err := s.Sync(t.Context(), false); !errors.Is(err, halted) {
				t.Fatalf("AC2: the publish was not stopped at %s: %v (steps %v)", step, err, seen)
			}
			if got := headOfCopy(t, image); got != before.Sequence {
				t.Fatalf("AC2: the files as a crash at %s left them load at %d, want the old head %d", step, got, before.Sequence)
			}
			reopened, err := Open(s.remote.dir)
			check(t, err)
			loaded, err := reopened.Snapshot()
			if err != nil || loaded.Sequence != before.Sequence {
				t.Fatalf("AC2: after the publish stopped at %s the replica loads at %v (%v), want %d", step, loaded, err, before.Sequence)
			}
			s.remote.halt = nil
			check(t, reopened.Sync(t.Context(), false))
			caught, err := reopened.Snapshot()
			check(t, err)
			if caught.Sequence != hubState.Sequence || !caught.Items[first.ID].Stubbed() {
				t.Fatalf("AC2: the replica did not catch up after a stop at %s: %d, want %d", step, caught.Sequence, hubState.Sequence)
			}
			committed := filepath.Join(t.TempDir(), "committed")
			copyReplica(t, filepath.Dir(s.remote.dbPath()), committed)
			if got := headOfCopy(t, committed); got != hubState.Sequence {
				t.Fatalf("AC2: the committed files load at %d, want the new head %d", got, hubState.Sequence)
			}
		})
	}
}

func reviveCancelled(t *testing.T, f *factory.Factory, id string) {
	t.Helper()
	path := filepath.Join(f.Dir, "state.json")
	b, err := os.ReadFile(path)
	check(t, err)
	var s factory.State
	check(t, json.Unmarshal(b, &s))
	s.Items[id].Cancelled = false
	reseal(&s)
	out, err := json.Marshal(&s)
	check(t, err)
	check(t, writeAtomic(path, out))
}

func TestAC3AnItemReEnteringTheActiveSetIsFetchedAndVerifiedAgainstTheIndex(t *testing.T) {
	for _, forge := range []bool{false, true} {
		f, _, _ := newHub(t)
		m := newMeter(hub.NewHandler(f))
		var forging atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !forging.Load() || !strings.HasPrefix(r.URL.Path, hub.ItemsPath) {
				m.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			m.ServeHTTP(rec, r)
			var rep hub.Reply
			check(t, json.Unmarshal(rec.Body.Bytes(), &rep))
			rep.Events[0].Evidence += " "
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			check(t, json.NewEncoder(w).Encode(rep))
		}))
		t.Cleanup(srv.Close)
		_, gone := storyAndFinished(t, f)
		s := join(t, f, srv.URL, "bob")
		held, err := s.Snapshot()
		check(t, err)
		if !held.Items[gone].Stubbed() {
			t.Fatal("AC3: the finished item is held in full before it re-enters")
		}
		reviveCancelled(t, f, gone)
		_, err = f.NewStory("bob", factory.StoryFile{Title: "moves the head"})
		check(t, err)
		full, err := f.Snapshot()
		check(t, err)
		forging.Store(forge)
		m.reset()
		err = s.Sync(t.Context(), false)
		requests, _ := m.took()
		fetch := hub.ItemsPath + gone + "?at="
		if !slices.ContainsFunc(requests, func(r string) bool { return strings.Contains(r, fetch) }) {
			t.Fatalf("AC3: the replica did not fetch the re-entering item: %q", requests)
		}
		if forge {
			if !errors.Is(err, ErrQuarantined) {
				t.Fatalf("AC3: an item's events that do not hash to the index were published: %v", err)
			}
			continue
		}
		check(t, err)
		after, err := s.Snapshot()
		check(t, err)
		if it := after.Items[gone]; it == nil || it.Stubbed() || !reflect.DeepEqual(after.ItemEvents(gone), full.ItemEvents(gone)) {
			t.Fatal("AC3: the re-entering item is not held in full with every event")
		}
	}
}

func TestAC4TheChainIndexRefusesUpdateAndDeleteThroughSQL(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	db := openDB(t, s.remote.dbPath())
	for _, query := range []string{
		"UPDATE chain SET hash = 'sha256:00' WHERE seq = 1",
		"UPDATE chain SET op = 'forged'",
		"DELETE FROM chain WHERE seq = (SELECT MAX(seq) FROM chain)",
		"DELETE FROM chain",
		"INSERT INTO chain (seq, hash, op, item, actor, at) VALUES (1000, 'h', 'o', 'i', 'a', 't')",
	} {
		if _, err := db.Exec(query); err == nil || !strings.Contains(err.Error(), "replica:") {
			t.Fatalf("AC4: %s ran: %v", query, err)
		}
	}
	if _, err := s.Snapshot(); err != nil {
		t.Fatalf("AC4: the refused statements changed the replica: %v", err)
	}
}

func TestAC5ALoadChecksTheCheckpointWithoutHashingAnEvent(t *testing.T) {
	f, srv, _ := newHub(t)
	storyAndFinished(t, f)
	s := join(t, f, srv.URL, "bob")
	hashed := ledger.Hashed()
	state, err := s.Snapshot()
	check(t, err)
	if n := ledger.Hashed() - hashed; n != 0 {
		t.Fatalf("AC5: a read hashed %d events", n)
	}
	if seq, _ := state.Head(); seq == 0 || len(state.HeldEvents()) == 0 {
		t.Fatal("AC5: the read holds no events")
	}
	hashed = ledger.Hashed()
	if _, _, err := Peek(s.remote.dir); err != nil || ledger.Hashed() != hashed {
		t.Fatalf("AC5: a read-only read hashed %d events: %v", ledger.Hashed()-hashed, err)
	}
	for name, tamper := range map[string]string{
		"a held item":    `UPDATE items SET fields = replace(fields, 'Stays in the active set', 'Moved') WHERE fields IS NOT NULL`,
		"a stub":         `UPDATE items SET title = 'renamed' WHERE fields IS NULL`,
		"the header":     `UPDATE head SET header = replace(header, '"bob"', '"eve"')`,
		"the manifest":   `UPDATE head SET manifest = replace(manifest, 'sha256:', 'sha256:0')`,
		"the index tail": `DROP TRIGGER chain_no_update; UPDATE chain SET hash = 'sha256:00' WHERE seq = (SELECT MAX(seq) FROM chain)`,
	} {
		t.Run(name, func(t *testing.T) {
			s := join(t, f, srv.URL, "bob")
			execDB(t, s, tamper)
			if _, err := Snapshot(s.remote.dir); !errors.Is(err, ErrQuarantined) {
				t.Fatalf("AC5: %s changed in the file loaded: %v", name, err)
			}
			if _, err := os.Stat(s.remote.path("replica/QUARANTINED")); err != nil {
				t.Fatalf("AC5: no quarantine marker after %s changed: %v", name, err)
			}
		})
	}
}

func TestAC6AHubThatDivergedIsDetectedByTheIndexAndQuarantinesTheReplica(t *testing.T) {
	t.Run("another hub ID", func(t *testing.T) {
		f, _, _ := newHub(t)
		other, _, _ := newHub(t)
		sw := &switchable{h: hub.NewHandler(f)}
		srv := httptest.NewServer(sw)
		t.Cleanup(srv.Close)
		s := join(t, f, srv.URL, "bob")
		swapHub(t, s, sw, other)
		if err := s.Sync(t.Context(), false); !errors.Is(err, ErrQuarantined) {
			t.Fatalf("AC6: a hub of another ID was followed: %v", err)
		}
	})
	t.Run("another hash at the replica's sequence", func(t *testing.T) {
		f, srv, _ := newHub(t)
		s := join(t, f, srv.URL, "bob")
		path := filepath.Join(f.Dir, "state.json")
		backup, err := os.ReadFile(path)
		check(t, err)
		_, err = f.NewStory("bob", factory.StoryFile{Title: "seen by the replica"})
		check(t, err)
		check(t, s.Sync(t.Context(), false))
		held, err := s.Snapshot()
		check(t, err)
		check(t, writeAtomic(path, backup))
		_, err = f.NewStory("bob", factory.StoryFile{Title: "another history"})
		check(t, err)
		forked, err := f.Snapshot()
		check(t, err)
		if _, hash := held.Head(); forked.Sequence != held.Sequence || forked.Events[forked.Sequence-1].Hash == hash {
			t.Fatalf("AC6: the fork is at %d, the replica at %d", forked.Sequence, held.Sequence)
		}
		if err := s.Sync(t.Context(), false); !errors.Is(err, ErrQuarantined) {
			t.Fatalf("AC6: a hub with another hash at the replica's head was followed: %v", err)
		}
		check(t, s.Sync(t.Context(), true))
		reset, err := Snapshot(s.remote.dir)
		check(t, err)
		if seq, hash := reset.Head(); seq < forked.Sequence || hash == "" {
			t.Fatalf("AC6: pull --reset left the replica at %d", seq)
		}
	})
}

func swapHub(t *testing.T, s *Store, sw *switchable, other *factory.Factory) {
	t.Helper()
	token, err := hub.AddToken(other, "bob", "bob")
	check(t, err)
	check(t, writeAtomic(s.remote.tokenFile, []byte(token+"\n")))
	sw.to(hub.NewHandler(other))
}

func legacyReplica(t *testing.T, s *Store, full *factory.State) {
	t.Helper()
	m, err := s.remote.readMeta()
	check(t, err)
	dir := s.remote.path("replica")
	check(t, os.Remove(filepath.Join(dir, replicadb.File)))
	events, err := encodeEvents(full.Events)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "events.jsonl"), events, 0600))
	fold := *full
	fold.Events = nil
	check(t, put(filepath.Join(dir, "snapshot.json"), fold))
	m.Position = hub.At(full)
	check(t, put(filepath.Join(dir, "hub.json"), m))
	check(t, put(filepath.Join(dir, "head"), m.Head))
}

func sizedHub(t *testing.T) *factory.Factory {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hub")
	check(t, os.MkdirAll(dir, 0700))
	z, err := os.Open(filepath.Join("testdata", "ledger.json.gz"))
	check(t, err)
	r, err := gzip.NewReader(z)
	check(t, err)
	state, err := io.ReadAll(r)
	check(t, err)
	check(t, z.Close())
	check(t, os.WriteFile(filepath.Join(dir, "state.json"), state, 0600))
	check(t, os.WriteFile(filepath.Join(dir, "lock"), nil, 0600))
	return &factory.Factory{Dir: dir, Store: factory.NewCachedLedger(factory.NewFileStore(dir))}
}

func TestAC7AProtocol1ReplicaMigratesOnFirstOpenAndOnlyThenRemovesItsFiles(t *testing.T) {
	f := sizedHub(t)
	_, srv := meteredHub(t, f)
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	legacyReplica(t, s, full)
	legacy := 0
	for _, name := range legacyFiles {
		info, err := os.Stat(s.remote.path("replica/" + name))
		check(t, err)
		legacy += int(info.Size())
	}
	_, err = f.NewStory("bob", factory.StoryFile{Title: "after the old replica", Body: "## Intent\nPulled by the migration"})
	check(t, err)
	moved, err := f.Snapshot()
	check(t, err)
	migrated, err := Open(s.remote.dir)
	check(t, err)
	for _, name := range legacyFiles {
		if _, err := os.Stat(s.remote.path("replica/" + name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("AC7: %s was kept after the migration: %v", name, err)
		}
	}
	got, err := migrated.Snapshot()
	check(t, err)
	if seq, hash := got.Head(); seq != moved.Sequence || hash != moved.Events[seq-1].Hash || !got.Reduced() {
		t.Fatalf("AC7: the migrated replica is at %d, the hub at %d", seq, moved.Sequence)
	}
	want := factory.Reduce(moved)
	if !slices.Equal(heldSeqs(got), heldSeqs(want)) || !reflect.DeepEqual(got.IndexSince(0), want.IndexSince(0)) {
		t.Fatal("AC7: the migrated replica does not hold the active set's bodies and every index row")
	}
	info, err := os.Stat(s.remote.dbPath())
	check(t, err)
	t.Logf("AC7: a protocol 1 replica of %d events, %d bytes, migrated to a replica.db of %d bytes", full.Sequence, legacy, info.Size())
}

func TestAC7ACrashDuringTheMigrationLeavesTheOldReplicaAndStartsOver(t *testing.T) {
	halted := errors.New("halted")
	for _, step := range []string{"replica.db", "pulled"} {
		t.Run(step, func(t *testing.T) {
			f, srv, _ := newHub(t)
			storyAndFinished(t, f)
			s := join(t, f, srv.URL, "bob")
			full, err := f.Snapshot()
			check(t, err)
			legacyReplica(t, s, full)
			r := &remote{dir: s.remote.dir, url: s.remote.url, tokenFile: s.remote.tokenFile}
			r.halt = func(name string) error {
				if name == step {
					return halted
				}
				return nil
			}
			if err := r.migrate(t.Context()); !errors.Is(err, halted) {
				t.Fatalf("AC7: the migration did not stop at %s: %v", step, err)
			}
			for _, name := range legacyFiles {
				if _, err := os.Stat(s.remote.path("replica/" + name)); err != nil {
					t.Fatalf("AC7: a stop at %s removed %s: %v", step, name, err)
				}
			}
			if r.quarantined() {
				t.Fatalf("AC7: a stop at %s quarantined the replica", step)
			}
			again, err := Open(s.remote.dir)
			check(t, err)
			got, err := again.Snapshot()
			check(t, err)
			if !got.Reduced() || got.Sequence != full.Sequence || r.legacy() {
				t.Fatalf("AC7: the migration did not start over after a stop at %s", step)
			}
		})
	}
}

func TestAC7AMigrationThatCouldNotPullKeepsTheReplicaDatabaseItAdvancedSince(t *testing.T) {
	f, _, _ := newHub(t)
	live := hub.NewHandler(f)
	sw := &switchable{h: live}
	srv := httptest.NewServer(sw)
	t.Cleanup(srv.Close)
	storyAndFinished(t, f)
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	legacyReplica(t, s, full)
	_, err = f.NewStory("bob", factory.StoryFile{Title: "after the old replica", Body: "## Intent\nPulled after the hub returns"})
	check(t, err)
	moved, err := f.Snapshot()
	check(t, err)
	down := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", http.StatusBadGateway) })
	sw.to(down)
	offline, err := Open(s.remote.dir)
	check(t, err)
	if !offline.remote.legacy() || !offline.remote.held() {
		t.Fatal("AC7: a migration that could not pull removed the old files or wrote no replica.db")
	}
	sw.to(live)
	check(t, offline.Sync(t.Context(), false))
	sw.to(down)
	again, err := Open(s.remote.dir)
	check(t, err)
	got, err := again.Snapshot()
	check(t, err)
	if seq, hash := got.Head(); seq != moved.Sequence || hash != moved.Events[seq-1].Hash {
		t.Fatalf("AC7: reopening offline put the replica at %d, it had pulled to %d", seq, moved.Sequence)
	}
	sw.to(live)
	done, err := Open(s.remote.dir)
	check(t, err)
	if done.remote.legacy() {
		t.Fatal("AC7: the migration did not finish once the hub answered")
	}
	got, err = done.Snapshot()
	check(t, err)
	if seq, _ := got.Head(); seq != moved.Sequence {
		t.Fatalf("AC7: the finished migration is at %d, the hub at %d", seq, moved.Sequence)
	}
}

func TestAC7AReplicaJoinedBySignInAsAnotherPrincipalMigratesAsThatPrincipal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, fake, srv := newSignInHub(t)
	check(t, f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"reviewer"}}))
	fake.mu.Lock()
	ba, br := fake.issue("bob")
	ca, cr := fake.issue("carol")
	fake.mu.Unlock()
	resource := srv.URL + "/v1"
	check(t, hub.SaveCredential(hub.Credential{Resource: resource, Principal: "bob", Kind: hub.KindPerson, AccessToken: ba, RefreshToken: br, Expires: time.Now().Add(time.Hour)}))
	check(t, hub.SaveCredential(hub.Credential{Resource: resource, Principal: "carol", Kind: hub.KindPerson, AccessToken: ca, RefreshToken: cr, Expires: time.Now().Add(time.Hour)}))
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, JoinLogin(t.Context(), dir, srv.URL, "carol", ""))
	s, err := Open(dir)
	check(t, err)
	full, err := f.Snapshot()
	check(t, err)
	legacyReplica(t, s, full)
	_, err = f.NewStory("bob", factory.StoryFile{Title: "after the old replica", Body: "## Intent\nPulled by carol's migration"})
	check(t, err)
	moved, err := f.Snapshot()
	check(t, err)
	migrated, err := Open(dir)
	check(t, err)
	if migrated.remote.legacy() || migrated.Principal != "carol" {
		t.Fatalf("AC7: a replica joined as carol did not finish its migration (principal %q)", migrated.Principal)
	}
	got, err := migrated.Snapshot()
	check(t, err)
	if seq, _ := got.Head(); seq != moved.Sequence {
		t.Fatalf("AC7: carol's migrated replica is at %d, the hub at %d", seq, moved.Sequence)
	}
}

func TestAC8DoctorFindsAHubRestoredFromAnEarlierBackupAndAHubThatForkedAhead(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	path := filepath.Join(f.Dir, "state.json")
	backup, err := os.ReadFile(path)
	check(t, err)
	earlier, err := f.Snapshot()
	check(t, err)
	_, err = f.NewStory("bob", factory.StoryFile{Title: "seen by the replica"})
	check(t, err)
	check(t, s.Sync(t.Context(), false))
	held, err := s.Snapshot()
	check(t, err)
	check(t, writeAtomic(path, backup))
	rep, err := s.Doctor(t.Context())
	check(t, err)
	row, _ := held.IndexAt(earlier.Sequence)
	if rep.Agrees || !rep.HubBehind || rep.Refused != nil || rep.Unreachable != nil || rep.Hub != hub.At(earlier) ||
		rep.Compared != earlier.Sequence || rep.IndexHash != row.Hash || rep.HubHash != earlier.Events[earlier.Sequence-1].Hash {
		t.Fatalf("AC8: doctor agreed with a hub restored behind the replica: %+v", rep)
	}
	for _, title := range []string{"another history", "and beyond"} {
		_, err = f.NewStory("bob", factory.StoryFile{Title: title})
		check(t, err)
	}
	forked, err := f.Snapshot()
	check(t, err)
	rep, err = s.Doctor(t.Context())
	check(t, err)
	seq, hash := held.Head()
	if rep.Agrees || rep.HubBehind || rep.OtherHub || rep.Hub != hub.At(forked) || rep.Compared != seq || rep.IndexHash != hash ||
		rep.HubHash != forked.Events[seq-1].Hash || rep.HubHash == hash {
		t.Fatalf("AC8: doctor on a hub that forked ahead of the replica: %+v", rep)
	}
}

func TestAC8DoctorReHashesTheHeldBodiesAndComparesTheIndexWithTheHub(t *testing.T) {
	f, _, _ := newHub(t)
	sw := &switchable{h: hub.NewHandler(f)}
	srv := httptest.NewServer(sw)
	t.Cleanup(srv.Close)
	storyAndFinished(t, f)
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	want := factory.Reduce(full)
	items, stubs := want.HeldItems()
	rep, err := s.Doctor(t.Context())
	check(t, err)
	if rep.Size <= 0 || rep.Held != len(items) || rep.Stubs != len(stubs) || rep.Stubs == 0 || uint64(rep.Index) != full.Sequence ||
		rep.Bodies != len(want.HeldEvents()) || rep.FirstBad != 0 || !rep.Agrees || rep.Unreachable != nil || rep.Hub != hub.At(full) {
		t.Fatalf("AC8: doctor on a sound replica: %+v", rep)
	}
	hashed := ledger.Hashed()
	if _, err := s.Doctor(t.Context()); err != nil || ledger.Hashed()-hashed < uint64(rep.Bodies) {
		t.Fatalf("AC8: doctor hashed %d of %d held bodies", ledger.Hashed()-hashed, rep.Bodies)
	}
	last := heldSeqs(want)[len(heldSeqs(want))-1]
	execDB(t, s, "UPDATE events SET canonical = replace(canonical, '\"actor\":\"', '\"actor\":\"x') WHERE seq = (SELECT MAX(seq) FROM events)")
	if _, err := s.Snapshot(); err != nil {
		t.Fatalf("AC8: a changed body is found by doctor, not by every load: %v", err)
	}
	rep, err = s.Doctor(t.Context())
	check(t, err)
	if rep.FirstBad != last || !strings.Contains(rep.Problem, "does not hash") {
		t.Fatalf("AC8: doctor did not find the changed body %d: %+v", last, rep)
	}
	other, _, _ := newHub(t)
	swapHub(t, s, sw, other)
	elsewhere, err := other.Snapshot()
	check(t, err)
	rep, err = s.Doctor(t.Context())
	check(t, err)
	if rep.Agrees || rep.Unreachable != nil || rep.Hub.Hub != elsewhere.HubID {
		t.Fatalf("AC8: doctor agreed with another hub: %+v", rep)
	}
}

func TestAC9TheHistoryReadersAnswerOnTheSQLiteReplicaAsOnTheActiveSet(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	historytest.Extend(t, &x)
	srv := httptest.NewServer(hub.NewHandler(x.Factory))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(x.Factory, "bob", "bob")
	check(t, err)
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, Join(t.Context(), dir, srv.URL, token))
	held, err := Snapshot(dir)
	check(t, err)
	full, err := x.Factory.Snapshot()
	check(t, err)
	want := factory.Reduce(full)
	if a, b := fmtHistory(held), fmtHistory(want); a != b {
		t.Fatalf("AC9: the SQLite replica's history differs from the active set's:\nreplica %s\nwant    %s", a, b)
	}
	for id, it := range want.Items {
		got := held.Items[id]
		if got == nil || got.Stubbed() != it.Stubbed() || got.HeldDigest() != it.HeldDigest() || got.Stub() != it.Stub() ||
			!reflect.DeepEqual(held.ItemEvents(id), want.ItemEvents(id)) || !reflect.DeepEqual(held.ItemIndex(id), want.ItemIndex(id)) {
			t.Fatalf("AC9: item %s differs on the replica", id)
		}
	}
	set := frame.Settings{Now: x.Now, Host: "nuc"}
	a, b := frame.Build(held, set), frame.Build(want, set)
	if !reflect.DeepEqual(a.Counts, b.Counts) || !reflect.DeepEqual(a.Ledger, b.Ledger) || len(a.Stories) != len(b.Stories) {
		t.Fatalf("AC9: the frame on the replica differs:\n%+v\n%+v", a, b)
	}
	for i := range a.Stories {
		if a.Stories[i].ID != b.Stories[i].ID || a.Stories[i].State != b.Stories[i].State || a.Stories[i].WouldRefuse != b.Stories[i].WouldRefuse ||
			len(a.Stories[i].Events) != len(b.Stories[i].Events) {
			t.Fatalf("AC9: frame row %d differs:\n%+v\n%+v", i, a.Stories[i], b.Stories[i])
		}
	}
}

func fmtHistory(s *factory.State) string {
	var b strings.Builder
	seq, hash := s.Head()
	enc := json.NewEncoder(&b)
	check := func(v any) {
		if err := enc.Encode(v); err != nil {
			panic(err)
		}
	}
	check([]any{seq, hash, s.IndexSince(0), s.PinnedEvents(), s.PinnedSequences()})
	check(s.IndexByOperation("story.new", factory.OpClaim, factory.OpWouldRefuse, factory.OpTrainStep, factory.OpTrainCleaned))
	anchor, ok := s.LatestAnchor()
	check([]any{anchor, ok})
	return b.String()
}
