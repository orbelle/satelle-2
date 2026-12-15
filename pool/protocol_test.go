package pool_test

import (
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
