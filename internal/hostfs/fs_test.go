package hostfs

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceWithActiveReader(t *testing.T) {
	dir := t.TempDir()
	state, next := filepath.Join(dir, "state"), filepath.Join(dir, "next")
	if err := os.WriteFile(state, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenSnapshot(state)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := os.WriteFile(next, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Replace(next, state); err != nil {
		t.Fatal(err)
	}
	if err := SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(reader); err != nil || string(data) != "first" {
		t.Fatalf("old reader: %q, %v", data, err)
	}
	if data, err := os.ReadFile(state); err != nil || string(data) != "second" {
		t.Fatalf("new reader: %q, %v", data, err)
	}
}
