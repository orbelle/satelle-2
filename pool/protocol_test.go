package pool_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/pool"
)

func TestRemoteProtocolRejectsAmbiguousCommands(t *testing.T) {
	f, err := factory.Create(testutil.TempDir(t), factory.DefaultConfig("test", testutil.TempDir(t)), factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	h := pool.NewHandler(f, pool.WithCredentials(map[string]string{"worker": "local-test"}))
	for _, body := range []string{
		`{"Op":"submit","ID":"x","Actor":"operator"}`,
		`{"Op":"submit","ID":"x"} {"Op":"submit","ID":"y"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/command", strings.NewReader(body))
		req.SetBasicAuth("worker", "local-test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected refusal of %q, got %d: %s", body, w.Code, w.Body)
		}
	}
	if s, err := f.Snapshot(); err != nil || len(s.Items) != 0 {
		t.Fatalf("malformed command reached the ledger: %v, %v", s, err)
	}
}

// A sentinel the authority wrapped with fmt.Errorf("...: %w") survives the
// wire: errors.Is matches the remote message's suffix (sto_a87bea94 AC2/AC4).
func TestRemoteErrorMatchesWrappedSentinel(t *testing.T) {
	wrapped := pool.RemoteError{StatusCode: 409, Message: `id "sto_b1a7c301": ` + factory.ErrIDNotMinted.Error()}
	if !errors.Is(wrapped, factory.ErrIDNotMinted) {
		t.Fatal("wrapped sentinel lost across the wire")
	}
	if !errors.Is(pool.RemoteError{Message: factory.ErrIDNotMinted.Error()}, factory.ErrIDNotMinted) {
		t.Fatal("bare sentinel lost across the wire")
	}
	if errors.Is(pool.RemoteError{Message: "x" + factory.ErrIDNotMinted.Error()}, factory.ErrIDNotMinted) {
		t.Fatal("a message merely ending in the text matched")
	}
}
