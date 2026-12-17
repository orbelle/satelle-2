package storetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
)

type Subject struct {
	Store   blobstore.Store
	Objects func(t *testing.T) int
	Broken  blobstore.Store
}

func Run(t *testing.T, open func(t *testing.T) Subject) {
	ctx := context.Background()
	evidence := []byte("gate output: 3 passed")
	sum := blobstore.Digest(evidence)

	t.Run("AC1_put_returns_digest_and_size_and_open_returns_the_bytes", func(t *testing.T) {
		s := open(t)
		b, err := s.Store.Put(ctx, bytes.NewReader(evidence), "")
		if err != nil || b.Digest != sum || b.Size != int64(len(evidence)) {
			t.Fatalf("put: %+v %v", b, err)
		}
		if got := read(t, s.Store, sum); !bytes.Equal(got, evidence) {
			t.Fatalf("open: %q", got)
		}
		empty, err := s.Store.Put(ctx, bytes.NewReader(nil), blobstore.Digest(nil))
		if err != nil || empty.Size != 0 || !bytes.Equal(read(t, s.Store, empty.Digest), nil) {
			t.Fatalf("empty blob: %+v %v", empty, err)
		}
	})

	t.Run("AC1_a_second_put_of_the_same_bytes_stores_one_object", func(t *testing.T) {
		s := open(t)
		for range 2 {
			if _, err := s.Store.Put(ctx, bytes.NewReader(evidence), sum); err != nil {
				t.Fatal(err)
			}
		}
		if n := s.Objects(t); n != 1 {
			t.Fatalf("objects after two puts: %d", n)
		}
	})

	t.Run("AC1_has_reports_presence_and_absence", func(t *testing.T) {
		s := open(t)
		if ok, err := s.Store.Has(ctx, sum); ok || err != nil {
			t.Fatalf("has before put: %v %v", ok, err)
		}
		if _, err := s.Store.Open(ctx, sum); !errors.Is(err, blobstore.ErrNotFound) {
			t.Fatalf("open before put: %v", err)
		}
		if _, err := s.Store.Put(ctx, bytes.NewReader(evidence), sum); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.Store.Has(ctx, sum); !ok || err != nil {
			t.Fatalf("has after put: %v %v", ok, err)
		}
		if _, err := s.Store.Has(ctx, "sha256:"+strings.Repeat("Z", 64)); !errors.Is(err, blobstore.ErrInvalid) {
			t.Fatalf("has of an invalid digest: %v", err)
		}
	})

	t.Run("AC1_a_transport_error_is_an_error_never_absent", func(t *testing.T) {
		s := open(t)
		ok, err := s.Broken.Has(ctx, sum)
		if ok || err == nil {
			t.Fatalf("has through a broken transport: %v %v", ok, err)
		}
		if _, err := s.Broken.Open(ctx, sum); err == nil || errors.Is(err, blobstore.ErrNotFound) {
			t.Fatalf("open through a broken transport: %v", err)
		}
		if _, err := s.Broken.Put(ctx, bytes.NewReader(evidence), sum); err == nil {
			t.Fatal("put through a broken transport succeeded")
		}
	})

	t.Run("AC2_a_mismatch_writes_nothing", func(t *testing.T) {
		s := open(t)
		for _, body := range [][]byte{[]byte("other bytes"), nil, evidence[:4]} {
			if _, err := s.Store.Put(ctx, bytes.NewReader(body), sum); !errors.Is(err, blobstore.ErrMismatch) {
				t.Fatalf("put of %q under another digest: %v", body, err)
			}
		}
		if ok, err := s.Store.Has(ctx, sum); ok || err != nil {
			t.Fatalf("has after mismatches: %v %v", ok, err)
		}
		if n := s.Objects(t); n != 0 {
			t.Fatalf("objects after mismatches: %d", n)
		}
	})

	t.Run("AC6_a_body_over_the_limit_writes_nothing", func(t *testing.T) {
		s := open(t)
		big := bytes.Repeat([]byte{'x'}, blobstore.MaxSize+1)
		if _, err := s.Store.Put(ctx, bytes.NewReader(big), ""); !errors.Is(err, blobstore.ErrTooLarge) {
			t.Fatalf("put over the limit: %v", err)
		}
		if n := s.Objects(t); n != 0 {
			t.Fatalf("objects after an oversized put: %d", n)
		}
		limit := big[:blobstore.MaxSize]
		if b, err := s.Store.Put(ctx, bytes.NewReader(limit), ""); err != nil || b.Size != blobstore.MaxSize {
			t.Fatalf("put at the limit: %+v %v", b, err)
		}
	})
}

func read(t *testing.T, s blobstore.Store, digest string) []byte {
	t.Helper()
	r, err := s.Open(context.Background(), digest)
	if err != nil {
		t.Fatalf("open %s: %v", digest, err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
