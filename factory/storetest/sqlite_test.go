package storetest

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

// SQLite is the harness of the SQLite store: ledger.db in a runtime.
var SQLite = Harness{
	Name: "sqlite",
	New: func(t *testing.T) factory.LedgerStore {
		s, err := factory.OpenSQLite(filepath.Join(t.TempDir(), "runtime"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	},
	TamperEvent: func(t *testing.T, store factory.LedgerStore, seq uint64) {
		rawSQL(t, store, func(db *sql.DB) {
			var canonical []byte
			if err := db.QueryRow("SELECT canonical FROM events WHERE seq = ?", seq).Scan(&canonical); err != nil {
				t.Fatal(err)
			}
			var env ledger.Envelope
			if err := json.Unmarshal(canonical, &env); err != nil {
				t.Fatal(err)
			}
			env.Evidence += " (changed)"
			e := env.Event("")
			if _, err := db.Exec("UPDATE events SET canonical = ? WHERE seq = ?", e.Canonical(), seq); err != nil {
				t.Fatal(err)
			}
		})
	},
	TamperState: func(t *testing.T, store factory.LedgerStore) {
		rawSQL(t, store, func(db *sql.DB) {
			var b []byte
			if err := db.QueryRow("SELECT state FROM head").Scan(&b); err != nil {
				t.Fatal(err)
			}
			var s map[string]any
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatal(err)
			}
			auth := s["Authority"].(map[string]any)
			auth["mallory"] = auth["bob"]
			if b, err := json.Marshal(s); err != nil {
				t.Fatal(err)
			} else if _, err := db.Exec("UPDATE head SET state = ?", b); err != nil {
				t.Fatal(err)
			}
		})
	},
}

// rawSQL edits a store's ledger.db behind its back, as a person with the
// sqlite3 shell would: the append-only triggers dropped first.
func rawSQL(t *testing.T, store factory.LedgerStore, edit func(*sql.DB)) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(store.(*factory.SQLiteStore).Dir, factory.LedgerDB))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"events_no_update", "head_move"} {
		if _, err := db.Exec("DROP TRIGGER " + name); err != nil {
			t.Fatal(err)
		}
	}
	edit(db)
}

// AC2: the SQLite store passes self-17's store contract (and its retry on
// a stale head).
func TestSQLiteStoreContract(t *testing.T) { Contract(t, SQLite) }

// AC2: one command sequence against the file store and the SQLite store
// commits byte-identical sealed states after every command, with the same
// head and chain.
func TestParityFileAndSQLite(t *testing.T) { Parity(t, File, SQLite) }

// The SQLite store behind a cache, dropped before every command, against
// the reference store: a cache hides no missing read.
func TestParitySQLiteCachedAndMem(t *testing.T) {
	cached := SQLite
	cached.Name, cached.Cached = "sqlite-cached", true
	Parity(t, cached, Mem)
}
