package factory

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	sqliteSynchronousOff  = 0
	sqliteSynchronousFull = 2
)

func TestAC1ATestLedgerRecordsEventsWithSynchronousOff(t *testing.T) {
	sqliteRuntimes(t)
	dir := newRuntime(t)
	f, err := InitOwned(dir, "app", testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantDeveloper(f, "dev"); err != nil {
		t.Fatal(err)
	}
	s, err := sharedSQLite(dir)
	if err != nil {
		t.Fatal(err)
	}
	var events int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM events").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events < 2 {
		t.Fatalf("AC1: the test ledger recorded %d events, want the init and the grant", events)
	}
	var mode int
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != sqliteSynchronousOff {
		t.Fatalf("AC1: a test ledger runs with synchronous %d, want OFF (%d)", mode, sqliteSynchronousOff)
	}
}

func TestAC1BProductionOpenUsesSynchronousFull(t *testing.T) {
	for _, c := range []struct {
		name      string
		tags      []string
		want      int
		throwaway bool
	}{
		{"production build", nil, sqliteSynchronousFull, false},
		{"test fixture build", []string{"-tags", "satelle_testfixture"}, sqliteSynchronousOff, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			probe := filepath.Join(root, "syncprobe")
			args := append(append([]string{"build", "-o", probe}, c.tags...), "./testdata/syncprobe")
			if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
				t.Fatalf("go build the probe: %v\n%s", err, out)
			}
			out, err := exec.Command(probe, filepath.Join(root, "runtime")).CombinedOutput()
			if err != nil {
				t.Fatalf("probe: %v\n%s", err, out)
			}
			want := strconv.Itoa(c.want) + " " + strconv.FormatBool(c.throwaway)
			if got := strings.TrimSpace(string(out)); got != want {
				t.Fatalf("AC1: the %s opens the ledger with synchronous and throwaway writes %q, want %q", c.name, got, want)
			}
		})
	}
}

func TestAC1CTestFixtureTagStaysOutOfProductionBuilds(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{filepath.Join("internal", "hostfs", "fixturebuild.go"): true, filepath.Join("internal", "hostfs", "fixturebuild_testfixture.go"): true}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && rel != "." && d.Name() != ".github" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".md") || allowed[rel] || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "satelle_testfixture") {
			t.Errorf("AC1: %s names the test fixture build tag, which only tests may take", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
