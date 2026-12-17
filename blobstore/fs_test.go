package blobstore_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/storetest"
)

func TestFSContract_AC1(t *testing.T) {
	storetest.Run(t, func(t *testing.T) storetest.Subject {
		dir := filepath.Join(t.TempDir(), "blobs")
		notDir := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(notDir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return storetest.Subject{
			Store:  blobstore.FS{Dir: dir, Limit: blobstore.MaxSize},
			Broken: blobstore.FS{Dir: notDir},
			Objects: func(t *testing.T) int {
				entries, err := os.ReadDir(dir)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				return len(entries)
			},
		}
	})
}

func TestFSKeepsTheVolumeLayout_AC8(t *testing.T) {
	dir := t.TempDir()
	b, err := blobstore.FS{Dir: dir}.Put(context.Background(), strings.NewReader("evidence"), "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, blobstore.Hex(b.Digest)))
	if err != nil || !bytes.Equal(got, []byte("evidence")) {
		t.Fatalf("blob at <dir>/<sha256>: %q %v", got, err)
	}
}

func TestKeyIsShardedByContentAddress_AC1(t *testing.T) {
	sum := blobstore.Digest([]byte("x"))
	h := blobstore.Hex(sum)
	if got, want := blobstore.Key(sum), "sha256/"+h[:2]+"/"+h; got != want {
		t.Fatalf("key %q, want %q", got, want)
	}
}

func TestFSWithoutALimitKeepsLocalBlobsUnbounded_AC8(t *testing.T) {
	big := bytes.Repeat([]byte{'x'}, blobstore.MaxSize+1)
	b, err := blobstore.FS{Dir: t.TempDir()}.Put(context.Background(), bytes.NewReader(big), "")
	if err != nil || b.Size != int64(len(big)) {
		t.Fatalf("AC8: a local blob over 16 MiB: %+v %v", b, err)
	}
}
