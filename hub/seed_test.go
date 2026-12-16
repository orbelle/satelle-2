package hub

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestSeedInterruptionFreezesSourceAndPublishesOnlyCompleteStore(t *testing.T) {
	stores(t, seedInterruption)
}

func seedInterruption(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
	f := owned(t, "owner")
	volume, secret := t.TempDir(), strings.Repeat("d", 64)
	if _, err := EmptyVolume(volume, "", Server{}); err == nil {
		t.Fatal("missing secret accepted")
	}
	h, err := EmptyVolume(volume, secret, Server{})
	if err != nil {
		t.Fatal(err)
	}
	interrupt := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && interrupt {
			interrupt = false
			r.Body = http.MaxBytesReader(w, r.Body, 1200)
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Seed(t.Context(), f, "owner"); err == nil {
		t.Fatal("owner would be locked out")
	}
	if _, err := AddToken(f, "owner", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Seed(t.Context(), f, "owner"); err == nil {
		t.Fatal("truncated seed succeeded")
	}
	if _, err := os.Stat(filepath.Join(volume, "authority")); !os.IsNotExist(err) {
		t.Fatal("partial authority", err)
	}
	if _, err := AddToken(f, "owner", "owner"); err == nil {
		t.Fatal("retired writer issued a token")
	}
	if err := f.Retire("owner", "https://another.example", func(*factory.State) error { return nil }); err == nil {
		t.Fatal("second destination allowed")
	}
	pos, err := client.Seed(t.Context(), f, "owner")
	if err != nil {
		t.Fatal(err)
	}
	// The seeded volume holds the source's ledger at its head, as state.json.
	seeded, err := factory.Open(filepath.Join(volume, "authority"))
	if err != nil {
		t.Fatal(err)
	}
	if s, err := seeded.Snapshot(); err != nil || At(s) != pos {
		t.Fatalf("seeded %v, want %+v", err, pos)
	}
	if _, err := os.Stat(filepath.Join(volume, "authority", "state.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := EmptyVolume(volume, secret, Server{}); err == nil {
		t.Fatal("seed reopened after restart")
	}
}
