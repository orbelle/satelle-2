package server_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

// AC9 (SQLite story): satelle-dev opens /data/authority/state.json as
// before, even in a process that keeps factory runtimes in SQLite: no
// import runs on a volume, and its commands still write state.json.
func TestVolumeLedgerStaysStateJSON(t *testing.T) {
	was := factory.SQLiteRuntimes
	factory.SQLiteRuntimes = true
	t.Cleanup(func() { factory.SQLiteRuntimes = was })
	data := t.TempDir()
	authority := filepath.Join(data, "authority")
	if _, err := factory.InitOwned(authority, "press", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	f, err := server.OpenFactory(data)
	if err != nil {
		t.Fatal(err)
	}
	if f.Dir != authority {
		t.Fatalf("opened %s", f.Dir)
	}
	before, err := os.Stat(filepath.Join(authority, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "ada", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filepath.Join(authority, "state.json"))
	if err != nil || os.SameFile(before, after) {
		t.Fatalf("the command did not rewrite state.json: %v", err)
	}
	for _, name := range []string{factory.LedgerDB, "state.json.migrated"} {
		if _, err := os.Stat(filepath.Join(authority, name)); !os.IsNotExist(err) {
			t.Fatalf("%s on the volume: %v", name, err)
		}
	}
}
