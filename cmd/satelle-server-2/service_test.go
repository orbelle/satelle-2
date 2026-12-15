package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/pool"
)

func TestServerReplacementPreservesAuthority(t *testing.T) {
	dir := testutil.TempDir(t)
	f, err := factory.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	credentials := map[string]string{"worker": "fixture"}
	if _, err := newHandler(dir, credentials, ""); err == nil {
		t.Fatal("blank authority started serving")
	}
	if err := f.Commission(factory.DefaultConfig("test", testutil.TempDir(t)), factory.DefaultAuthority()); err != nil {
		t.Fatal(err)
	}
	if _, err := newHandler(dir, map[string]string{"unknown": "fixture"}, ""); err == nil {
		t.Fatal("accepted credentials provisioned for a different authority")
	}
	start := func() (*httptest.Server, *pool.Client) {
		t.Helper()
		h, err := newHandler(dir, credentials, "")
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewTLSServer(h)
		t.Cleanup(s.Close)
		client, err := pool.NewClient(s.URL, pool.WithHTTPClient(s.Client()), pool.WithClientCredentials("worker", "fixture"))
		if err != nil {
			t.Fatal(err)
		}
		return s, client
	}
	old, client := start()
	if _, err := client.Do("worker", factory.Command{Op: "submit", ID: "shared", Fields: map[string]string{"intent": "persist me"}}); err != nil {
		t.Fatal(err)
	}
	before, err := client.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	next, client := start()
	for path, want := range map[string]int{"/healthz": http.StatusOK, "/v1/snapshot": http.StatusUnauthorized} {
		resp, err := next.Client().Get(next.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != want || (path == "/healthz" && len(data) != 0) {
			t.Fatalf("public %s: %d %q, %v", path, resp.StatusCode, data, err)
		}
	}
	after, err := client.Snapshot()
	if err != nil || after.Sequence != before.Sequence || after.Items["shared"] == nil {
		t.Fatalf("replacement lost or mutated work: %v, %v", after, err)
	}
}
