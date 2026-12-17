package hub

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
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
