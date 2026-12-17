package ledgerpg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
)

func TestBlobsAreIndexedPerFactory_AC2_AC3_AC5(t *testing.T) {
	db, _ := newDB(t)
	a, _ := initFactory(t, db)
	b, _ := initFactory(t, db)
	if a.ID() == b.ID() {
		t.Fatal("two factories share an ID")
	}
	bucket := s3fake.New()
	shared := &s3store.Store{Client: bucket, Bucket: "satelle", Spool: t.TempDir()}
	storeOf := func(s *Store) blobstore.Indexed {
		return blobstore.Indexed{Store: shared, Index: db.Blobs(), Factory: s.ID}
	}
	ctx := context.Background()
	evidence := []byte("factory A's evidence")
	sum := blobstore.Digest(evidence)
	if got, err := storeOf(a).Put(ctx, bytes.NewReader(evidence), sum); err != nil || got.Size != int64(len(evidence)) {
		t.Fatalf("AC2: A's put: %+v %v", got, err)
	}
	var factory, sha string
	var size int64
	query := func() int {
		var n int
		if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM hub_blobs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := db.pool.QueryRow(ctx, `SELECT factory, sha256, size FROM hub_blobs`).Scan(&factory, &sha, &size); err != nil ||
		factory != a.ID() || sha != blobstore.Hex(sum) || size != int64(len(evidence)) {
		t.Fatalf("AC2: hub_blobs row (%s, %s, %d): %v", factory, sha, size, err)
	}
	key := blobstore.Key(sum)

	for _, body := range [][]byte{[]byte("factory B's forgery"), nil, evidence[:5]} {
		if _, err := storeOf(b).Put(ctx, bytes.NewReader(body), sum); !errors.Is(err, blobstore.ErrMismatch) {
			t.Fatalf("AC3: B's put of %q under A's digest: %v", body, err)
		}
	}
	if !bytes.Equal(bucket.Objects[key], evidence) || len(bucket.Objects) != 1 {
		t.Fatalf("AC3: A's object changed: %q", bucket.Objects[key])
	}
	if n := query(); n != 1 {
		t.Fatalf("AC3: B recorded something: %d rows", n)
	}
	if ok, err := storeOf(b).Has(ctx, sum); ok || err != nil {
		t.Fatalf("AC3: B sees A's blob: %v %v", ok, err)
	}
	if _, err := storeOf(b).Open(ctx, sum); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("AC5: B opens A's blob: %v", err)
	}
	r, err := storeOf(a).Open(ctx, sum)
	if err != nil {
		t.Fatalf("AC5: A opens its blob: %v", err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(got, evidence) {
		t.Fatalf("AC5: A reads %q", got)
	}

	if _, err := storeOf(b).Put(ctx, bytes.NewReader(evidence), sum); err != nil {
		t.Fatalf("B uploading the same bytes: %v", err)
	}
	if ok, err := storeOf(b).Has(ctx, sum); !ok || err != nil || query() != 2 || len(bucket.Objects) != 1 {
		t.Fatalf("the same bytes from B: recorded %v %v, %d objects", ok, err, len(bucket.Objects))
	}
}

func TestBlobIndexUnreachableIsAnErrorNeverAbsent_AC7(t *testing.T) {
	db, _ := newDB(t)
	a, _ := initFactory(t, db)
	db.Close()
	ok, err := db.Blobs().Recorded(context.Background(), a.ID(), blobstore.Digest(nil))
	if ok || err == nil {
		t.Fatalf("AC7: a closed database answered %v %v", ok, err)
	}
	if err := db.Blobs().Record(context.Background(), a.ID(), blobstore.Blob{Digest: blobstore.Digest(nil)}); err == nil {
		t.Fatal("AC7: a closed database recorded a blob")
	}
}
