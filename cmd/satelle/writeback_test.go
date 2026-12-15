package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteBackIDKeepsChangedOrReplacedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "story.md")
	original := []byte("+++\ntitle = \"x\"\n+++\nbody\n")
	setup := func() os.FileInfo {
		t.Helper()
		os.Remove(path)
		if err := os.WriteFile(path, original, 0640); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}

	// The mode kept is the file's own: 0640 on Unix; Windows keeps only the
	// read-only attribute, so a writable file reads back as 0666 there.
	info := setup()
	if err := writeBackID(path, info, original, "sto_1a2b3c4d"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if mode, _ := os.Stat(path); !strings.HasPrefix(string(got), "+++\nid = \"sto_1a2b3c4d\"\n") || mode.Mode().Perm() != info.Mode().Perm() {
		t.Fatalf("write-back: %q %v, want mode %v", got, mode.Mode(), info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0640 {
		t.Fatalf("fixture mode %v", info.Mode())
	}

	// Edited while the ledger was busy: the edit is kept.
	info = setup()
	edited := append(append([]byte{}, original...), "more\n"...)
	if err := os.WriteFile(path, edited, 0640); err != nil {
		t.Fatal(err)
	}
	if err := writeBackID(path, info, original, "sto_1a2b3c4d"); err == nil {
		t.Fatal("overwrote an edited file")
	}
	if got, _ := os.ReadFile(path); string(got) != string(edited) {
		t.Fatalf("edit lost: %q", got)
	}

	// Edited while the replacement was being written: the edit is kept, and
	// no temporary file is left behind.
	info = setup()
	writeBackPrepared = func() {
		if err := os.WriteFile(path, edited, 0640); err != nil {
			t.Fatal(err)
		}
	}
	err := writeBackID(path, info, original, "sto_1a2b3c4d")
	writeBackPrepared = func() {}
	if err == nil {
		t.Fatal("overwrote a file edited during the write-back")
	}
	if got, _ := os.ReadFile(path); string(got) != string(edited) {
		t.Fatalf("edit lost: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".story-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}

	// Replaced by a symlink: the target is not touched.
	info = setup()
	target := filepath.Join(dir, "elsewhere.md")
	if err := os.WriteFile(target, original, 0640); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := writeBackID(path, info, original, "sto_1a2b3c4d"); err == nil {
		t.Fatal("wrote through a symlink")
	}
	if got, _ := os.ReadFile(target); string(got) != string(original) {
		t.Fatalf("symlink target changed: %q", got)
	}
}
