package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestIndependentArchives(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("docs", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES", "docs/SERVER.md", "docs/PLATFORMS.md", "satelle", "satelle-server-2.exe"} {
		if err := os.WriteFile(name, []byte(filepath.Base(name)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if target(false).output == target(true).output {
		t.Fatal("CLI and server would overwrite each other's checksums")
	}
	checkArchive(t, target(false).files(".", "linux"), "satelle", "PLATFORMS.md")
	checkArchive(t, target(true).files(".", "windows"), "satelle-server-2.exe", "SERVER.md")
}

func checkArchive(t *testing.T, paths []string, binary, guide string) {
	t.Helper()
	var data bytes.Buffer
	if err := pack(&data, paths); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	want := []string{binary, "LICENSE", "THIRD_PARTY_NOTICES", guide}
	if err != nil || len(z.File) != len(want) {
		t.Fatalf("invalid archive: %v", err)
	}
	for i, file := range z.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(content) != want[i] || file.Name != string(content) || (file.Mode()&0111 != 0) != (i == 0) {
			t.Fatalf("bad entry: %s %v %v", file.Name, file.Mode(), err)
		}
	}
}
