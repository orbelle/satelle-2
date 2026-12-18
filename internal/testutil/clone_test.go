package testutil

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAC3CloneFileGivesEachTestItsOwnCopyOfTheBinary(t *testing.T) {
	dir := TempDir(t)
	src, dst := filepath.Join(dir, "built"), filepath.Join(dir, "copy")
	body := bytes.Repeat([]byte("satelle\n"), 1<<16)
	if err := os.WriteFile(src, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("an older binary that is longer than nothing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CloneFile(src, dst, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("AC3: the clone holds %d bytes, want the %d of its source", len(got), len(body))
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("AC3: the clone's mode is %v, want 0755", info.Mode().Perm())
	}
	if err := os.WriteFile(dst, []byte("replaced in place\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(after, body) {
		t.Fatalf("AC3: writing the clone in place changed its source (%v)", err)
	}
}
