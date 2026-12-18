package server_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/server"
)

const bucketName, bucketEndpoint = "satelle-blobs-test", "https://bucket-endpoint.invalid"

func withBucket(bucket *s3fake.Fake) func(*server.Config) {
	return func(c *server.Config) {
		c.BlobBucket, c.BlobEndpoint, c.BlobClient = bucketName, bucketEndpoint, bucket
	}
}

func (e *env) blob(method, sum, token string, body []byte) (*http.Response, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.ts.URL+"/v1/blobs/"+sum, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := e.do(req)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func noBucketURL(t *testing.T, what string, resp *http.Response, body string) {
	t.Helper()
	all := body
	for name, values := range resp.Header {
		all += name + ": " + strings.Join(values, ",") + "\n"
	}
	if strings.Contains(all, bucketName) || strings.Contains(all, "bucket-endpoint") || resp.Header.Get("Location") != "" {
		t.Fatalf("AC5: %s carries a bucket URL:\n%s", what, all)
	}
}

func TestBlobsInTheBucketIndexedInPostgres_AC2_AC4_AC5_AC6_AC7(t *testing.T) {
	u := pgtest.Schema(t)
	bucket := s3fake.New()
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBucket(bucket)))
	t.Cleanup(func() { e.srv.Close() })
	token, _ := e.accessToken(bob)
	c := e.client(token)
	if _, err := c.Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.logs.String(), "blobs in bucket "+bucketName) {
		t.Fatalf("AC2: the start does not name the bucket:\n%s", e.logs.String())
	}

	evidence := []byte("gate output: all passed")
	sum, err := c.PutBlob(t.Context(), evidence)
	if err != nil {
		t.Fatalf("AC2: put: %v", err)
	}
	if got, ok := bucket.Object(blobstore.Key(sum)); !ok || !bytes.Equal(got, evidence) {
		t.Fatalf("AC2: the bucket holds %q at %s", got, blobstore.Key(sum))
	}
	var factory, sha string
	var size int64
	query(t, u, `SELECT factory, sha256, size FROM hub_blobs`, &factory, &sha, &size)
	if factory != e.srv.Ledger.ID() || sha != blobstore.Hex(sum) || size != int64(len(evidence)) {
		t.Fatalf("AC2: hub_blobs holds (%s, %s, %d)", factory, sha, size)
	}
	if _, err := os.Lstat(filepath.Join(e.data, server.HostedDir, "blobs")); !os.IsNotExist(err) {
		t.Fatalf("AC2: blobs were written to the volume: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.data, server.HostedDir, "spool")); len(entries) != 0 {
		t.Fatalf("AC2: the spool keeps %d files", len(entries))
	}

	resp, body := e.blob("GET", sum, token, nil)
	if resp.StatusCode != 200 || body != string(evidence) {
		t.Fatalf("AC5: GET %s = %s %q", sum, resp.Status, body)
	}
	noBucketURL(t, "GET", resp, body)
	if got, err := c.Blob(t.Context(), sum); err != nil || !bytes.Equal(got, evidence) {
		t.Fatalf("AC5: client read %q %v", got, err)
	}

	other := blobstore.Digest([]byte("the bytes that should have been sent"))
	resp, body = e.blob("PUT", other, token, []byte("other bytes"))
	if resp.StatusCode != 400 {
		t.Fatalf("AC2: a mismatch answered %s %s", resp.Status, body)
	}
	noBucketURL(t, "a refused PUT", resp, body)
	big := bytes.Repeat([]byte{'x'}, blobstore.MaxSize+1)
	if resp, body := e.blob("PUT", blobstore.Digest(big), token, big); resp.StatusCode != 413 {
		t.Fatalf("AC6: an oversized body answered %s %s", resp.Status, body)
	}
	var rows int
	query(t, u, `SELECT count(*) FROM hub_blobs`, &rows)
	if bucket.Count() != 1 || rows != 1 {
		t.Fatalf("AC2, AC6: refused bodies reached the bucket (%d objects) or the index (%d rows)", bucket.Count(), rows)
	}
	if resp, _ := e.blob("GET", other, token, nil); resp.StatusCode != 404 {
		t.Fatalf("AC5: an unrecorded digest answered %s", resp.Status)
	}

	_, err = c.Command(t.Context(), hub.Command{Op: "replica.diverged", Evidence: other})
	var remote pool.RemoteError
	if !errors.As(err, &remote) || remote.StatusCode != 409 || !strings.Contains(remote.Message, other) {
		t.Fatalf("AC4: a command naming an unrecorded blob: %v", err)
	}

	bucket.Break(errors.New("dial tcp: lookup bucket-endpoint.invalid: no such host"))
	resp, body = e.blob("GET", sum, token, nil)
	if resp.StatusCode != 503 {
		t.Fatalf("AC7: GET with the bucket unreachable = %s %s", resp.Status, body)
	}
	noBucketURL(t, "a 503", resp, body)
	if resp, body := e.blob("PUT", blobstore.Digest([]byte("new")), token, []byte("new")); resp.StatusCode != 503 {
		t.Fatalf("AC7: PUT with the bucket unreachable = %s %s", resp.Status, body)
	}
	if _, err := c.Blob(t.Context(), sum); !errors.Is(err, hub.ErrUnreachable) {
		t.Fatalf("AC7: the client reads a 503 as %v, not unreachable", err)
	}
}

func TestBlobBucketNeedsTheDatabase_AC2(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	if _, err := e.start(withBucket(s3fake.New())); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_DATABASE_URL") {
		t.Fatalf("AC2: a bucket without a database: %v", err)
	}
}

func TestVolumeLedgerKeepsItsBlobsBesideABucket_AC8(t *testing.T) {
	e := newEnv(t, volume(t), withDatabase(pgtest.Schema(t), withBucket(s3fake.New())))
	t.Cleanup(func() { e.srv.Close() })
	if e.srv.Factory.Blobs != nil || !strings.Contains(e.logs.String(), "blobs stay under") {
		t.Fatalf("AC8: a volume ledger's blobs left the volume:\n%s", e.logs.String())
	}
}

func TestNoBucketKeepsBlobsOnTheVolume_AC8(t *testing.T) {
	cfg := server.FromEnv(func(name string) string {
		return map[string]string{"SATELLE_SERVER_BLOB_BUCKET": " b ", "SATELLE_SERVER_BLOB_ENDPOINT": "https://e"}[name]
	})
	if cfg.BlobBucket != "b" || cfg.BlobEndpoint != "https://e" {
		t.Fatalf("FromEnv: bucket %q, endpoint %q", cfg.BlobBucket, cfg.BlobEndpoint)
	}
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := e.accessToken(bob)
	c := e.client(token)
	if _, err := c.Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	sum, err := c.PutBlob(t.Context(), []byte("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(e.data, "authority", "blobs", blobstore.Hex(sum)))
	if err != nil || string(got) != "evidence" {
		t.Fatalf("AC8: /data/authority/blobs/<sha256> holds %q: %v", got, err)
	}
	if _, err := c.Command(t.Context(), hub.Command{Op: "replica.diverged", Evidence: blobstore.Digest([]byte("absent"))}); err != nil && strings.Contains(err.Error(), "not recorded") {
		t.Fatalf("AC8: the volume hub checks blobs: %v", err)
	}
}
