package factory

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sqliteLedgerToEdit(t *testing.T) (string, *sql.DB) {
	t.Helper()
	sqliteRuntimes(t)
	dir := newRuntime(t)
	f, err := InitOwned(dir, "app", testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("owner", StoryFile{Title: "before the newer build"}); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dir)
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'trigger'")
	if err != nil {
		t.Fatal(err)
	}
	var triggers []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		triggers = append(triggers, name)
	}
	rows.Close()
	dropTriggers(t, db, triggers...)
	return dir, db
}

func exec1(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	res, err := db.Exec(query)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("%s changed %d rows", query, n)
	}
}

func TestAC4SQLiteUnknownEventFieldIsANewerLedger(t *testing.T) {
	dir, db := sqliteLedgerToEdit(t)
	exec1(t, db, `UPDATE events SET canonical = replace(canonical, '{"seq":2,', '{"seq":2,"Workflow":"delivery",') WHERE seq = 2`)
	exec1(t, db, "UPDATE meta SET verified = 0")
	_, err := OpenSQLite(dir)
	if !IsNewerLedger(err) {
		t.Fatalf("opening a ledger.db with an event field this build does not know: %v, want a newer-ledger error", err)
	}
	if want := `ledger.db: event 2: json: unknown field "Workflow"`; err.Error() != want {
		t.Fatalf("the decoder error is %q, want %q unchanged", err, want)
	}
	if _, err := ReadSnapshot(dir); !IsNewerLedger(err) {
		t.Fatalf("a snapshot read of the same ledger.db: %v, want a newer-ledger error", err)
	}
}

func TestAC4SQLiteNewerSchemaIsRefusedByItsNumber(t *testing.T) {
	dir, db := sqliteLedgerToEdit(t)
	exec1(t, db, "UPDATE meta SET schema = 4")
	exec1(t, db, `UPDATE head SET state = replace(state, '{"Schema":3,', '{"Schema":4,')`)
	for name, read := range map[string]func() error{
		"open":     func() error { _, err := OpenSQLite(dir); return err },
		"snapshot": func() error { _, err := ReadSnapshot(dir); return err },
	} {
		err := read()
		var newer *NewerSchemaError
		if !errors.As(err, &newer) || newer.Ledger != 4 || newer.Build != Schema || newer.File != LedgerDB {
			t.Fatalf("%s: %v, want a newer-schema error naming ledger.db, schema 4 and %d", name, err, Schema)
		}
		if !strings.HasPrefix(err.Error(), "ledger.db: the ledger is at schema 4, newer than schema 3") || !IsNewerLedger(err) {
			t.Fatalf("%s: %q", name, err)
		}
	}
}

func TestAC4SQLiteNewerTableLayoutIsANewerLedger(t *testing.T) {
	dir, db := sqliteLedgerToEdit(t)
	if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"open":     func() error { _, err := OpenSQLite(dir); return err },
		"snapshot": func() error { _, err := ReadSnapshot(dir); return err },
	} {
		if err := read(); !IsNewerLedger(err) || !strings.Contains(err.Error(), "table layout 3, this satelle knows 2") {
			t.Fatalf("%s: a ledger.db with a newer table layout: %v, want a newer-ledger error", name, err)
		}
	}
}

func TestAC4SQLiteNewerSchemaInMetaAloneIsANewerLedger(t *testing.T) {
	dir, db := sqliteLedgerToEdit(t)
	exec1(t, db, "UPDATE meta SET schema = 4")
	for name, read := range map[string]func() error{
		"open":     func() error { _, err := OpenSQLite(dir); return err },
		"snapshot": func() error { _, err := ReadSnapshot(dir); return err },
	} {
		var newer *NewerSchemaError
		if err := read(); !errors.As(err, &newer) || newer.Ledger != 4 || newer.File != LedgerDB {
			t.Fatalf("%s: a ledger.db whose meta is at schema 4: %v, want a newer-schema error", name, err)
		}
	}
}

func TestAC4FileNewerSchemaIsANewerLedger(t *testing.T) {
	f, _ := appliedLedger(t)
	path := filepath.Join(f.Dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), `{"Schema":3,`, `{"Schema":4,`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Snapshot(); !IsNewerLedger(err) || !strings.HasPrefix(err.Error(), "state.json: the ledger is at schema 4") {
		t.Fatalf("a file store at schema 4: %v, want a newer-ledger error naming state.json", err)
	}
}

func TestAC3TamperingIsNotTakenForANewerLedger(t *testing.T) {
	dir, db := sqliteLedgerToEdit(t)
	exec1(t, db, `UPDATE events SET canonical = replace(canonical, '"actor":"owner"', '"actor":"mallory"') WHERE seq = 2`)
	exec1(t, db, "UPDATE meta SET verified = 0")
	if _, err := OpenSQLite(dir); err == nil || IsNewerLedger(err) {
		t.Fatalf("a changed event: %v, want a refusal that is not a newer ledger", err)
	}
	dir, db = sqliteLedgerToEdit(t)
	exec1(t, db, "UPDATE meta SET schema = 2")
	if _, err := OpenSQLite(dir); err == nil || IsNewerLedger(err) {
		t.Fatalf("an older schema in meta: %v, want a refusal that is not a newer ledger", err)
	}
}
