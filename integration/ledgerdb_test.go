package integration

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// ledgerBytes is the ledger in a runtime as one document, the chain and the
// sealed state, whichever store holds it: a reader that changes nothing
// leaves it byte for byte the same.
func ledgerBytes(t *testing.T, runtime string) []byte {
	t.Helper()
	s, err := factory.ReadSnapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// tamperLedgerDB changes a runtime's ledger.db outside Satelle with edit,
// its append-only triggers dropped first, and returns a function restoring
// the database as it was. No satelle process may run in between.
func tamperLedgerDB(t *testing.T, runtime string, edit func(db *sql.DB) error) (restore func()) {
	t.Helper()
	path := filepath.Join(runtime, factory.LedgerDB)
	backup := t.TempDir()
	suffixes := []string{"", "-wal", "-shm"}
	for _, suffix := range suffixes {
		if err := copyFile(path+suffix, filepath.Join(backup, factory.LedgerDB+suffix)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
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
	for _, name := range triggers {
		if _, err := db.Exec("DROP TRIGGER " + name); err != nil {
			t.Fatal(err)
		}
	}
	if err := edit(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		for _, suffix := range suffixes {
			if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := copyFile(filepath.Join(backup, factory.LedgerDB+suffix), path+suffix); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// AC1, AC6 and AC8 through the CLI: satelle init keeps the ledger in
// runtime/ledger.db, satelle doctor reports it, and a runtime holding only
// state.json is imported by the first command, which prints one line.
func TestRuntimeLedgerInSQLite(t *testing.T) {
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	runtime := filepath.Join(repo, ".satelle", "runtime")
	if _, err := os.Stat(filepath.Join(runtime, factory.LedgerDB)); err != nil {
		t.Fatalf("AC1: init made no ledger.db: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("AC1: init wrote state.json: %v", err)
	}
	c.run(repo, true, "+++\ntitle = \"First\"\n+++\n", "story", "new", "-")
	s, err := factory.ReadSnapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	doctor := c.expect(0, repo, "doctor")
	want := fmt.Sprintf("ledger: sqlite store %s, ", filepath.Join(runtime, factory.LedgerDB))
	head := fmt.Sprintf(", head %d %s, verified to %d", s.Sequence, s.Events[len(s.Events)-1].Hash, s.Sequence)
	if !strings.Contains(doctor, want) || !strings.Contains(doctor, head) || !strings.Contains(doctor, " KB") {
		t.Fatalf("AC8: doctor lacks %q ... %q:\n%s", want, head, doctor)
	}
	if code, out, errOut := c.exec(repo, "", nil, "init"); code == 0 || !strings.Contains(out+errOut, "already initialised") {
		t.Fatalf("a second init: %d %s%s", code, out, errOut)
	}

	// A runtime written by a satelle that kept state.json.
	old := testutil.TempDir(t)
	git(t, old, "init", "-q", "-b", "main")
	project := filepath.Join(old, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"old\"\nmode = \"observe\"\n\n[members.self]\n")
	f, err := factory.InitOwned(filepath.Join(project, "runtime"), "old", factory.Owner{Name: os.Getenv("USER"), OSUser: os.Getenv("USER")})
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "runtime", "state.json")
	data := mustRead(t, file)
	code, out, errOut := c.exec(old, "", nil, "status", "--json")
	if code != 0 {
		t.Fatalf("status: %d %s%s", code, out, errOut)
	}
	lines := strings.Split(strings.TrimSpace(errOut), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], fmt.Sprintf("moved the ledger at head %d %s", before.Sequence, before.Events[len(before.Events)-1].Hash)) {
		t.Fatalf("AC6: import notice: %q", errOut)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("AC6: state.json still in place: %v", err)
	}
	if mustRead(t, file+".migrated") != data {
		t.Fatal("AC6: state.json.migrated is not the file")
	}
	if _, errOut := c.run2(old, "status", "--json"); errOut != "" {
		t.Fatalf("AC6: a second command printed %q", errOut)
	}
	if doctor := c.expect(0, old, "doctor"); !strings.Contains(doctor, "ledger: sqlite store") {
		t.Fatalf("doctor after the import:\n%s", doctor)
	}
}

// run2 runs a command that must succeed and returns its stdout and stderr.
func (c *cli) run2(dir string, args ...string) (string, string) {
	c.t.Helper()
	code, out, errOut := c.exec(dir, "", nil, args...)
	if code != 0 {
		c.t.Fatalf("%v: %d %s%s", args, code, out, errOut)
	}
	return out, errOut
}
