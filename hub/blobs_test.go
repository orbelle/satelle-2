package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/intake"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

type memIndex struct {
	mu   sync.Mutex
	rows map[string]int64
	fail error
}

func (m *memIndex) Record(_ context.Context, f string, b blobstore.Blob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.rows[f+" "+b.Digest] = b.Size
	return nil
}

func (m *memIndex) Recorded(_ context.Context, f, digest string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return false, m.fail
	}
	_, ok := m.rows[f+" "+digest]
	return ok, nil
}

func (m *memIndex) Holds(_ context.Context, f string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return false, m.fail
	}
	for row := range m.rows {
		if strings.HasPrefix(row, f+" ") {
			return true, nil
		}
	}
	return false, nil
}

func (m *memIndex) broken(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

func indexedHub(t *testing.T) (*Client, *memIndex) {
	t.Helper()
	dir := t.TempDir()
	f, err := factory.InitOwned(dir, "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	index := &memIndex{rows: map[string]int64{}}
	f.Blobs = blobstore.Indexed{Store: blobstore.FS{Dir: t.TempDir()}, Index: index, Factory: func() string { return "factory-a" }}
	s := httptest.NewTLSServer(Server{Factory: f, CheckBlobs: true})
	t.Cleanup(s.Close)
	c, err := NewClient(s.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	c.http = s.Client()
	return c, index
}

func TestCommandNamingAnUnrecordedBlobIsRefused_AC4(t *testing.T) {
	c, _ := indexedHub(t)
	ctx := context.Background()
	missing := factory.BlobDigest([]byte("never uploaded"))
	for _, cmd := range []Command{
		{Op: "replica.diverged", Evidence: missing},
		{Op: factory.OpTrainStep, Item: "x", Train: &factory.TrainStep{Step: "ran", Output: missing}},
		{Op: factory.OpTrainStep, Item: "x", Train: &factory.TrainStep{Step: "ran", Results: []factory.CheckResult{{Output: missing}}}},
		{Op: "policy.apply", Tree: missing},
	} {
		_, err := c.Command(ctx, cmd)
		var remote pool.RemoteError
		if !errors.As(err, &remote) || remote.StatusCode != 409 || !strings.Contains(remote.Message, missing) {
			t.Fatalf("AC4: %s naming an unrecorded blob: %v", cmd.Op, err)
		}
	}
	sum, err := c.PutBlob(ctx, []byte("uploaded"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(ctx, Command{Op: "replica.diverged", Evidence: sum}); err != nil && strings.Contains(err.Error(), "not recorded") {
		t.Fatalf("AC4: a recorded blob refused: %v", err)
	}
}

func TestUnreachableBlobStoreAnswers503_AC7(t *testing.T) {
	c, index := indexedHub(t)
	ctx := context.Background()
	sum, err := c.PutBlob(ctx, []byte("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	index.broken(errors.New("dial tcp 10.0.0.1:5432: connection refused"))
	check := func(what string, err error) {
		t.Helper()
		var remote pool.RemoteError
		if !errors.Is(err, ErrUnreachable) || !errors.As(err, &remote) || remote.StatusCode != 503 || remote.Message != ErrBlobStore.Error() {
			t.Fatalf("AC7: %s with the store unreachable: %v", what, err)
		}
	}
	_, err = c.PutBlob(ctx, []byte("more evidence"))
	check("PUT", err)
	_, err = c.Blob(ctx, sum)
	check("GET", err)
	_, err = c.Command(ctx, Command{Op: "replica.diverged", Evidence: sum})
	check("a command naming a blob", err)
}

func TestCommandBlobsAreTheFieldsThatNameBlobs_AC4(t *testing.T) {
	a, b, c, d := factory.BlobDigest([]byte("a")), factory.BlobDigest([]byte("b")), factory.BlobDigest([]byte("c")), factory.BlobDigest([]byte("d"))
	cmd := Command{
		Op: factory.OpTrainStep, Tree: a, Evidence: "a reason, not a blob",
		Train: &factory.TrainStep{Evidence: b, Output: c, Installed: d, Results: []factory.CheckResult{{Output: c, GateDigest: d}}},
	}
	if got := cmd.Blobs(); !slices.Equal(got, []string{a, b, c}) {
		t.Fatalf("AC4: blobs %v", got)
	}
}

const bucketURL = "https://fly.storage.tigris.dev/satelle-blobs"

func bucketHub(t *testing.T, intakeCheck bool) (*Client, *factory.Factory, *s3fake.Fake) {
	t.Helper()
	return bucketHubLogging(t, intakeCheck, nil)
}

func bucketHubLogging(t *testing.T, intakeCheck bool, logf func(string, ...any)) (*Client, *factory.Factory, *s3fake.Fake) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	bucket := s3fake.New()
	store := &s3store.Store{Client: bucket, Bucket: "satelle-blobs", Spool: t.TempDir()}
	f.Blobs = blobstore.Indexed{Store: store, Index: &memIndex{rows: map[string]int64{}}, Factory: func() string { return "factory-a" }}
	h := Server{Factory: f, CheckBlobs: true, Logf: logf}
	if intakeCheck {
		h.Intake = intake.Run
	}
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	c, err := NewClient(s.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	c.http = s.Client()
	return c, f, bucket
}

func TestPolicyApplyWithTheBucketUnreachableAnswers503WithoutTheBucketURL_AC5_AC7(t *testing.T) {
	c, _, bucket := bucketHub(t, false)
	ctx := context.Background()
	tree, err := c.UploadPolicy(ctx, map[string][]byte{"satelle.toml": []byte("name='test'\n[members.self]\n")})
	if err != nil {
		t.Fatal(err)
	}
	bucket.Break(errors.New("operation error S3: GetObject, " + bucketURL + ": dial tcp: connection refused"))
	_, err = c.Command(ctx, Command{Op: "policy.apply", Revision: strings.Repeat("a", 40), Branch: "main", Tree: tree})
	var remote pool.RemoteError
	if !errors.Is(err, ErrUnreachable) || !errors.As(err, &remote) || remote.StatusCode != 503 || remote.Message != ErrBlobStore.Error() {
		t.Fatalf("AC7: policy.apply with the bucket unreachable: %v", err)
	}
	if strings.Contains(err.Error(), bucketURL) {
		t.Fatalf("AC5: the reply carries the bucket URL: %v", err)
	}
}

func TestIntakeWithTheBucketUnreachableWarnsWithoutTheBucketURL_AC5_AC7(t *testing.T) {
	logged := make(chan string, 8)
	c, f, bucket := bucketHubLogging(t, true, func(format string, args ...any) { logged <- fmt.Sprintf(format, args...) })
	ctx := context.Background()
	flow := kernel.Flow{Name: "sample", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{"backlog": {Gates: []string{"probe"}, Next: "done"}, "done": {Terminal: true}}}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"sample": flow}}
	p.Members = map[string]kernel.Member{"self": {}}
	p.Gates = map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	load := func(kernel.Authority, string) (kernel.Process, string, error) { return p, strings.Repeat("1", 40), nil }
	if _, err := f.ApplyPolicy("owner", "", load); err != nil {
		t.Fatal(err)
	}
	bucket.Break(errors.New("operation error S3: PutObject, " + bucketURL + ": dial tcp: connection refused"))
	raised, err := c.Command(ctx, Command{Op: "story.new", Story: &factory.StoryFile{Title: "evidence"}})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := c.Command(ctx, Command{Op: factory.OpStoryConfirm, Item: raised.Result.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Intake runs after the answer (hub root cause, story 2 AC3): the answer
	// places the story, and the intake that could not store its evidence
	// is logged by the hub, without the bucket URL.
	if rep.Result == nil || rep.Result.Item.Station == "" {
		t.Fatalf("AC7: story.confirm with the bucket unreachable: %+v", rep.Result)
	}
	select {
	case line := <-logged:
		if !strings.Contains(line, ErrBlobStore.Error()) {
			t.Fatalf("AC7: the hub's log of the intake does not say the blob store is unavailable: %q", line)
		}
		if strings.Contains(line, bucketURL) {
			t.Fatalf("AC5: the log carries the bucket URL: %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("AC7: the intake that could not store its evidence was not logged")
	}
}
