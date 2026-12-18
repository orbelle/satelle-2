package hostfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAC3TestBinaryWritesAreThrowawayAndStillReachTheFile(t *testing.T) {
	if !Throwaway() {
		t.Fatal("AC3: a test binary's writes are not throwaway")
	}
	path := filepath.Join(t.TempDir(), "state")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("event\n"); err != nil {
		t.Fatal(err)
	}
	if err := Sync(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := SyncDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "event\n" {
		t.Fatalf("AC3: the written file reads %q (%v)", b, err)
	}
}
