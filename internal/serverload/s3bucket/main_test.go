package main

import (
	"bytes"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/factory"
)

// The harness's bucket answers satelle-server's own blob store: the probe,
// a put, a second put of the same body, has and open.
func TestBucketServesSatelleServersBlobStore(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "load")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "load")
	t.Setenv("AWS_REGION", "auto")
	ts := httptest.NewServer(newBucket())
	defer ts.Close()
	store, err := s3store.New(t.Context(), s3store.Config{Bucket: "satelle-load", Endpoint: ts.URL, Spool: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Probe(t.Context()); err != nil {
		t.Fatalf("probe: %v", err)
	}
	body := bytes.Repeat([]byte("gate output "), 10000)
	digest := factory.BlobDigest(body)
	if has, err := store.Has(t.Context(), digest); err != nil || has {
		t.Fatalf("has before the put: %v %v", has, err)
	}
	for range 2 {
		if _, err := store.Put(t.Context(), bytes.NewReader(body), digest); err != nil {
			t.Fatalf("put: %v", err)
		}
	}
	if has, err := store.Has(t.Context(), digest); err != nil || !has {
		t.Fatalf("has after the put: %v %v", has, err)
	}
	rc, err := store.Open(t.Context(), digest)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if got, err := io.ReadAll(rc); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("open: %d bytes, %v", len(got), err)
	}
}
