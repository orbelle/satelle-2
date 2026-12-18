package integration

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

func toFileStore(t *testing.T, runtime string) []byte {
	t.Helper()
	b := ledgerBytes(t, runtime)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(filepath.Join(runtime, factory.LedgerDB+suffix)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runtime, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

func assertFileStoreUntouched(t *testing.T, runtime string, want []byte, after string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(runtime, "state.json"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("AC13: state.json changed after %s: %v", after, err)
	}
	for _, name := range []string{factory.LedgerDB, factory.LedgerDB + ".import", "state.json.migrated"} {
		if _, err := os.Lstat(filepath.Join(runtime, name)); !os.IsNotExist(err) {
			t.Fatalf("AC12: %s exists after %s: %v", name, after, err)
		}
	}
}

func TestAC12AC13FileStoreLedgerMovesOnlyByLedgerMigrate(t *testing.T) {
	x := driverRepo(t, false)
	id := x.story(t, "placed on a file store", "")
	x.c.expect(0, x.repo, "serve", "--once")
	runtime := filepath.Join(x.project, "runtime")
	file := toFileStore(t, runtime)
	before, err := factory.ReadStateFile(runtime)
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(before.Events)
	notice := factory.MigrateCommand

	reads := [][]string{
		{"status"}, {"status", "--json"}, {"status", "--raw"}, {"status", "--observe"},
		{"tui", "--once"}, {"show", id}, {"story", "list"}, {"flow"}, {"flow", "--json"},
		{"doctor"}, {"validate"}, {"constitution"}, {"factory", "doctor"},
		{"serve", "--self-test"},
	}
	for _, args := range reads {
		_, out, errOut := x.c.exec(x.repo, "", nil, args...)
		assertFileStoreUntouched(t, runtime, file, strings.Join(args, " "))
		if strings.Contains(out+errOut, "moved the ledger") {
			t.Fatalf("AC12: %v moved the ledger:\n%s%s", args, out, errOut)
		}
		if n := strings.Count(errOut, notice); n != 1 {
			t.Fatalf("AC12: %v printed the notice %d times:\n%s", args, n, errOut)
		}
	}
	_, _, errOut := x.c.exec(x.repo, "", nil, "status", "--json")
	if strings.Count(errOut, notice) != 1 {
		t.Fatalf("AC12: status printed no single notice naming %q:\n%s", notice, errOut)
	}

	if out := x.c.expect(0, x.repo, "serve", "--once"); strings.Count(out, notice) != 1 {
		t.Fatalf("AC12: serve printed no single notice:\n%s", out)
	}
	assertFileStoreUntouched(t, runtime, file, "serve --once")

	claim, err := driver.ClaimServe(runtime)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := x.c.exec(x.repo, "", nil, "ledger", "migrate", "--to", "sqlite")
	claim.Release()
	if code != 2 || !strings.Contains(errOut, driver.ServeLockFile) {
		t.Fatalf("AC12: migrate under a held serve lock: %d %s%s", code, out, errOut)
	}
	assertFileStoreUntouched(t, runtime, file, "a refused migrate")

	if code, out, errOut := x.c.exec(x.repo, "", []string{"SATELLE_ITEM=" + id}, "ledger", "migrate", "--to", "sqlite"); code != 2 || !strings.Contains(errOut, "lease") {
		t.Fatalf("migrate under an item's lease: %d %s%s", code, out, errOut)
	}
	assertFileStoreUntouched(t, runtime, file, "a migrate under a lease")
	for _, bad := range [][]string{{"ledger"}, {"ledger", "migrate"}, {"ledger", "migrate", "--to", "postgres"}} {
		if code, _, errOut := x.c.exec(x.repo, "", nil, bad...); code == 0 || !strings.Contains(errOut, notice) {
			t.Fatalf("%v: %d %s", bad, code, errOut)
		}
	}

	out = x.c.expect(0, x.repo, "ledger", "migrate", "--to", "sqlite")
	if !strings.Contains(out, fmt.Sprintf("moved the ledger at head %d %s", head.Seq, head.Hash)) {
		t.Fatalf("AC12: migrate output:\n%s", out)
	}
	if _, err := os.Lstat(filepath.Join(runtime, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("AC12: state.json still in place: %v", err)
	}
	if !bytes.Equal(mustReadBytes(t, filepath.Join(runtime, "state.json.migrated")), file) {
		t.Fatal("AC12: state.json.migrated is not the file")
	}
	if !bytes.Equal(ledgerBytes(t, runtime), file) {
		t.Fatal("AC12: ledger.db does not hold the file's ledger")
	}
	if _, errOut := x.c.run2(x.repo, "status", "--json"); errOut != "" {
		t.Fatalf("AC12: a command after the move printed %q", errOut)
	}
	if code, _, errOut := x.c.exec(x.repo, "", nil, "ledger", "migrate", "--to", "sqlite"); code == 0 || !strings.Contains(errOut, "nothing to migrate") {
		t.Fatalf("a second migrate: %d %s", code, errOut)
	}
}

func mustReadBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
