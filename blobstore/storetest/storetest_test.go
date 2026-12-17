package storetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/storetest"
)

type index struct {
	mu   sync.Mutex
	rows map[string]bool
	fail error
}

func (x *index) Record(_ context.Context, f string, b blobstore.Blob) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.fail != nil {
		return x.fail
	}
	x.rows[f+" "+b.Digest] = true
	return nil
}

func (x *index) Recorded(_ context.Context, f, digest string) (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.rows[f+" "+digest], x.fail
}

func (x *index) Holds(_ context.Context, f string) (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for row := range x.rows {
		if strings.HasPrefix(row, f+" ") {
			return true, x.fail
		}
	}
	return false, x.fail
}

func TestIndexedStoreContract_AC1_AC3(t *testing.T) {
	storetest.Run(t, func(t *testing.T) storetest.Subject {
		dir := filepath.Join(t.TempDir(), "blobs")
		fs := blobstore.FS{Dir: dir, Limit: blobstore.MaxSize}
		factory := func() string { return "factory-a" }
		return storetest.Subject{
			Store:  blobstore.Indexed{Store: fs, Index: &index{rows: map[string]bool{}}, Factory: factory},
			Broken: blobstore.Indexed{Store: fs, Index: &index{rows: map[string]bool{}, fail: errors.New("connection refused")}, Factory: factory},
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

func TestIndexedStoreWithoutAFactoryWritesNothing_AC2(t *testing.T) {
	dir := t.TempDir()
	s := blobstore.Indexed{Store: blobstore.FS{Dir: dir}, Index: &index{rows: map[string]bool{}}, Factory: func() string { return "" }}
	if _, err := s.Put(context.Background(), nil, ""); !errors.Is(err, blobstore.ErrNoFactory) {
		t.Fatalf("AC2: put with no factory: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("AC2: %d objects written with no factory", len(entries))
	}
}
