package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestTheCommandAndTheHubArePackedInArchivesOfTheirOwn(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("docs", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES", "docs/HOSTING.md", "docs/PLATFORMS.md", "satelle", "satelle-hub"} {
		if err := os.WriteFile(name, []byte(filepath.Base(name)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if target(false).output == target(true).output {
		t.Fatal("CLI and server would overwrite each other's checksums")
	}
	checkArchive(t, target(false).files("."), "satelle", "PLATFORMS.md")
	checkArchive(t, target(true).files("."), "satelle-hub", "HOSTING.md")
}

func TestAC4EveryArchiveHoldsAProgramOfThisRepository(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(filepath.Join("..", ".."))
	for _, server := range []bool{false, true} {
		p := target(server)
		build := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", dir, "./cmd/"+p.binary)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("AC4: go build ./cmd/%s: %v\n%s", p.binary, err, out)
		}
		if err := pack(io.Discard, p.files(dir)); err != nil {
			t.Errorf("AC4: %v", err)
		}
	}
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
