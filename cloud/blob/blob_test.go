package blob_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
)

func put(t *testing.T, s *blob.Store, key, content string) error {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	return s.Put(t.Context(), key, int64(len(content)), hex.EncodeToString(sum[:]), strings.NewReader(content))
}

func TestContentComesBackAsItWasPut(t *testing.T) {
	t.Parallel()
	s := blobtest.New(t).Open(t)
	for key, content := range map[string]string{"7/ab": "a door\x00\xff", "7/cd": "", "8/ab": strings.Repeat("long", 100_000)} {
		if err := put(t, s, key, content); err != nil {
			t.Fatal(err)
		}
		got, size, err := s.Get(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(got)
		got.Close()
		if err != nil || string(data) != content || size != int64(len(content)) {
			t.Errorf("%s comes back with %d bytes, said to be %d, and not %d: %v", key, len(data), size, len(content), err)
		}
	}
	if _, _, err := s.Get(t.Context(), "8/cd"); !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("content that nobody put: %v", err)
	}
}

func TestDeletedContentIsGoneAndDeletingItAgainIsNoFault(t *testing.T) {
	t.Parallel()
	held := blobtest.New(t)
	s := held.Open(t)
	for _, key := range []string{"7/ab", "7/cd"} {
		if err := put(t, s, key, "a door"); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.Delete(t.Context(), "7/ab"); err != nil {
			t.Errorf("content is not deleted: %v", err)
		}
	}
	if _, _, err := s.Get(t.Context(), "7/ab"); !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("deleted content: %v", err)
	}
	if left := held.Held(); len(left) != 1 || left["7/cd"] == nil {
		t.Errorf("%d are left", len(left))
	}
	none := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(none.Close)
	settings := held.Settings
	settings.Endpoint = none.URL
	missing, err := blob.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := missing.Delete(t.Context(), "7/ab"); err == nil {
		t.Error("a bucket that is not there deletes content")
	}
}

func TestAFaultOfTheStoreHoldsNoSecret(t *testing.T) {
	t.Parallel()
	held := blobtest.New(t)
	elsewhere := httptest.NewServer(http.RedirectHandler(held.Endpoint, http.StatusTemporaryRedirect))
	t.Cleanup(elsewhere.Close)
	gone := httptest.NewServer(nil)
	gone.Close()
	for want, change := range map[string]func(*blob.Settings){
		"it answers 403": func(s *blob.Settings) { s.Secret = "another-store-secret" },
		"it answers 307": func(s *blob.Settings) { s.Endpoint = elsewhere.URL },
		"refused":        func(s *blob.Settings) { s.Endpoint = gone.URL },
	} {
		settings := held.Settings
		change(&settings)
		s, err := blob.New(settings)
		if err != nil {
			t.Fatal(err)
		}
		_, _, got := s.Get(t.Context(), "7/ab")
		for _, err := range []error{put(t, s, "7/ab", "a door"), got, s.Delete(t.Context(), "7/ab")} {
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "store-secret") || strings.Contains(err.Error(), settings.KeyID) || strings.Contains(err.Error(), "7/ab") {
				t.Errorf("a store where %q is expected says %v", want, err)
			}
		}
	}
}
