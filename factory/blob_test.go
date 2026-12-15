package factory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvidenceBlobs(t *testing.T) {
	f := Factory{Dir: t.TempDir()}
	data := []byte("abc")
	const want = "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	for range 2 {
		if got, err := f.PutBlob(data); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	if b, err := f.Blob(want); err != nil || string(b) != "abc" {
		t.Fatal(string(b), err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, "blobs", want[7:]), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PutBlob(data); err == nil {
		t.Fatal("overwrote a conflicting blob")
	}
	for _, sum := range []string{want, "../state.json"} {
		if _, err := f.Blob(sum); err == nil {
			t.Fatal("read invalid blob", sum)
		}
	}
}
