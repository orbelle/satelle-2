package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3ARetryOfACommandWhoseCommitFailedAfterItsIntentWasRecordedIsCheckedForItsBlobsAgain(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	f.Blobs = blobstore.Indexed{Store: blobstore.FS{Dir: t.TempDir()}, Index: &memIndex{rows: map[string]int64{}}, Factory: func() string { return "factory-a" }}
	srv := httptest.NewTLSServer(Server{Factory: f, CheckBlobs: true})
	t.Cleanup(srv.Close)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	key := "intent-left-by-a-failed-commit"
	sum := sha256.Sum256([]byte(s.HubID + "\x00owner\x00" + key))
	dir := filepath.Join(f.Dir, factory.CommandsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	intent, err := json.Marshal(map[string]any{"at": time.Now(), "hub": s.HubID, "actor": "owner", "key": key, "committed": factory.Head{Seq: s.Sequence + 1, Hash: "never-committed"}, "pending": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), intent, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := factory.BlobDigest([]byte("never uploaded"))
	body, err := json.Marshal(Command{Op: "replica.diverged", Evidence: missing})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", srv.URL+"/v1/command", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(IdempotencyKey, key)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	if resp.StatusCode != 409 || !strings.Contains(rep.Error, missing) {
		t.Fatalf("AC3: a retry whose earlier commit never landed skipped the blob check: %d %+v", resp.StatusCode, rep)
	}
	after, err := f.Head()
	if err != nil {
		t.Fatal(err)
	}
	if after.Seq != s.Sequence {
		t.Fatalf("AC3: the refused retry committed: head %d, was %d", after.Seq, s.Sequence)
	}
}
