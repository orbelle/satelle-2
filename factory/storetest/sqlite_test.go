package storetest

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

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
		editHead(t, store, func(s map[string]any) {
			auth := s["Authority"].(map[string]any)
			auth["mallory"] = auth["bob"]
		})
	},
	TamperManifest: func(t *testing.T, store factory.LedgerStore, id string) {
		editHead(t, store, func(s map[string]any) {
			s["Manifest"].(map[string]any)[id].(map[string]any)["Item"] = OtherDigest
		})
	},
}

func editHead(t *testing.T, store factory.LedgerStore, edit func(map[string]any)) {
	t.Helper()
	rawSQL(t, store, func(db *sql.DB) {
		var b []byte
		if err := db.QueryRow("SELECT state FROM head").Scan(&b); err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		edit(s)
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE head SET state = ?", b); err != nil {
			t.Fatal(err)
		}
	})
}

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

func TestAC2SQLiteStoreContract(t *testing.T) { Contract(t, SQLite) }

func TestAC2ParityFileAndSQLite(t *testing.T) { Parity(t, File, SQLite) }

func TestAC2ParitySQLiteCachedAndMem(t *testing.T) {
	cached := SQLite
	cached.Name, cached.Cached = "sqlite-cached", true
	Parity(t, cached, Mem)
}
