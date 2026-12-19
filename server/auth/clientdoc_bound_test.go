//go:build !race

package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientFetchRedirectSlowAndLargeAC3(t *testing.T) {
	if MetadataTimeout != 5*time.Second || MetadataMaxBytes != 64<<10 {
		t.Fatalf("AC3: timeout %v and limit %d, want 5s and 64 KiB", MetadataTimeout, MetadataMaxBytes)
	}
	var followed atomic.Int32
	big := strings.Repeat(" ", 1<<20)
	port, pool := metadataServer(t, map[string]http.HandlerFunc{
		"/redirect.json": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/client.json", http.StatusFound)
		},
		"/client.json": func(w http.ResponseWriter, r *http.Request) {
			followed.Add(1)
			goodDocument(w, r)
		},
		"/slow.json": func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(MetadataTimeout + 2*time.Second):
				goodDocument(w, r)
			case <-r.Context().Done():
			}
		},
		"/large.json": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(big))
		},
		"/large-chunked.json": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			for i := 0; i < 16; i++ {
				_, _ = w.Write([]byte(big[:1<<16]))
				w.(http.Flusher).Flush()
			}
		},
	})
	f := &ClientFetcher{Resolve: resolveTo("127.0.0.1"), Permit: func(a netip.Addr) bool { return a.IsLoopback() }, RootCAs: pool}
	for _, path := range []string{"/redirect.json", "/slow.json", "/large.json", "/large-chunked.json"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			_, err := f.Fetch(context.Background(), fmt.Sprintf("https://example.com:%d%s", port, path))
			if err == nil {
				t.Errorf("AC3: %s was accepted", path)
			}
			if d := time.Since(start); d > MetadataTimeout+time.Second {
				t.Errorf("AC3: %s took %v", path, d)
			}
		})
	}
	t.Cleanup(func() {
		if n := followed.Load(); n != 0 {
			t.Errorf("AC3: a redirect was followed %d times", n)
		}
	})
}
