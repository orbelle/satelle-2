package storetest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// File is the harness of the file store: state.json under a flock.
var File = Harness{
	Name: "file",
	New: func(t *testing.T) factory.LedgerStore {
		return factory.NewFileStore(filepath.Join(t.TempDir(), "authority"))
	},
	TamperEvent: func(t *testing.T, store factory.LedgerStore, seq uint64) {
		editFile(t, store, func(s map[string]any) {
			e := s["Events"].([]any)[seq-1].(map[string]any)
			e["Evidence"] = e["Evidence"].(string) + " (changed)"
		})
	},
	TamperState: func(t *testing.T, store factory.LedgerStore) {
		editFile(t, store, func(s map[string]any) {
			auth := s["Authority"].(map[string]any)
			auth["mallory"] = auth["bob"]
		})
	},
	TamperManifest: func(t *testing.T, store factory.LedgerStore, id string) {
		editFile(t, store, func(s map[string]any) {
			s["Manifest"].(map[string]any)[id].(map[string]any)["Item"] = OtherDigest
		})
	},
}

// OtherDigest is the item digest a tamper hook writes into a manifest.
const OtherDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

// Mem is the harness of the reference store, run behind a cache.
var Mem = Harness{
	Name:        "mem",
	New:         func(*testing.T) factory.LedgerStore { return NewMemStore() },
	TamperEvent: func(_ *testing.T, store factory.LedgerStore, seq uint64) { store.(*MemStore).TamperEvent(seq) },
	TamperState: func(_ *testing.T, store factory.LedgerStore) { store.(*MemStore).TamperState() },
	TamperManifest: func(_ *testing.T, store factory.LedgerStore, id string) {
		store.(*MemStore).TamperManifest(id)
	},
	Cached: true,
}

func editFile(t *testing.T, store factory.LedgerStore, edit func(map[string]any)) {
	t.Helper()
	path := filepath.Join(store.(*factory.FileStore).Dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	edit(s)
	if b, err = json.Marshal(s); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
