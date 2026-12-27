package blobtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/blob"
)

type Store struct {
	blob.Settings

	mu    sync.Mutex
	held  map[string][]byte
	fails func(method string, held int) bool
}

func New(t testing.TB) *Store {
	t.Helper()
	s := &Store{held: map[string][]byte{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	s.Settings = blob.Settings{Endpoint: server.URL, Bucket: "a-bucket", KeyID: "a-key-id", Secret: "a-store-secret"}
	return s
}

func (s *Store) Open(t testing.TB) *blob.Store {
	t.Helper()
	opened, err := blob.New(s.Settings)
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

func (s *Store) Fail(when func(method string, held int) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails = when
}

func (s *Store) Held() map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.held)
}

func (s *Store) signed(r *http.Request) bool {
	said := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 "), ",")
	if len(said) != 3 {
		return false
	}
	scope, ours := strings.CutPrefix(said[0], "Credential="+s.KeyID+"/")
	names := strings.TrimPrefix(said[1], "SignedHeaders=")
	parts, at, lines := strings.Split(scope, "/"), r.Header.Get("X-Amz-Date"), ""
	if !ours || len(parts) != 4 || !strings.HasPrefix(at, parts[0]) {
		return false
	}
	named := strings.Split(names, ";")
	for _, needed := range []string{"host", "x-amz-content-sha256", "x-amz-date"} {
		if !slices.Contains(named, needed) {
			return false
		}
	}
	for _, name := range named {
		value := r.Header.Get(name)
		if name == "host" {
			value = r.Host
		}
		lines += name + ":" + value + "\n"
	}
	canonical := sha256.Sum256([]byte(r.Method + "\n" + r.URL.EscapedPath() + "\n" + r.URL.RawQuery + "\n" + lines + "\n" + names + "\n" + r.Header.Get("X-Amz-Content-Sha256")))
	mac := func(key []byte, text string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(text))
		return m.Sum(nil)
	}
	key := mac(mac(mac(mac([]byte("AWS4"+s.Secret), parts[0]), parts[1]), parts[2]), parts[3])
	want := mac(key, "AWS4-HMAC-SHA256\n"+at+"\n"+scope+"\n"+hex.EncodeToString(canonical[:]))
	return said[2] == "Signature="+hex.EncodeToString(want)
}

func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, ours := strings.CutPrefix(r.URL.Path, "/"+s.Bucket+"/")
	s.mu.Lock()
	fails := s.fails != nil && s.fails(r.Method, len(s.held))
	s.mu.Unlock()
	switch {
	case !ours || !s.signed(r):
		http.Error(w, "the signature is wrong", http.StatusForbidden)
	case fails:
		http.Error(w, "the store fails", http.StatusInternalServerError)
	case r.Method == http.MethodPut:
		content, err := io.ReadAll(r.Body)
		sum := sha256.Sum256(content)
		if err != nil || r.ContentLength != int64(len(content)) || hex.EncodeToString(sum[:]) != r.Header.Get("X-Amz-Content-Sha256") {
			http.Error(w, "the content is not what was signed", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.held[key] = content
	case r.Method == http.MethodDelete:
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.held, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		s.mu.Lock()
		content, found := s.held[key]
		s.mu.Unlock()
		if !found {
			http.Error(w, "NoSuchKey", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		w.Write(content)
	}
}
