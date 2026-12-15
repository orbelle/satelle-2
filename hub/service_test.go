package hub

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestServerReplacementPreservesAuthority(t *testing.T) {
	dir := t.TempDir()
	f, err := factory.InitOwned(dir, "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(f, "owner", "unknown"); err == nil {
		t.Fatal("unknown principal received token")
	}
	if err := f.AddPrincipal("owner", "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(f, "worker", "owner"); err == nil {
		t.Fatal("worker issued token")
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(tokenPath(dir, token)); err != nil || string(data) != "owner" {
		t.Fatal("expected only principal at digest")
	}
	start := func() (*httptest.Server, *Client) {
		f, err := factory.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewTLSServer(NewHandler(f))
		t.Cleanup(s.Close)
		c, err := NewClient(s.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		c.http = s.Client()
		return s, c
	}
	ctx := context.Background()
	old, c := start()
	before, err := c.Command(ctx, Command{Op: "story.new", Story: &factory.StoryFile{Title: "persist me"}})
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	next, c := start()
	for _, path := range []string{"/v1/snapshot", "/v1/command", "/v1/events?after=0", "/v1/blobs/abc", "/healthz"} {
		resp, err := next.Client().Get(next.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatal(path, resp.Status)
		}
	}
	after, err := c.Snapshot(ctx)
	if err != nil || after.Position != before.Position || after.State.Items[before.Result.ID] == nil {
		t.Fatal("replacement lost or mutated work", err)
	}
	if _, err := c.Command(ctx, Command{Op: "story.new", Expected: "worker", Story: &factory.StoryFile{Title: "forged"}}); err == nil {
		t.Fatal("wrong principal accepted")
	}
	for _, body := range []string{`{"op":"story.new","actor":"owner"}`, `{"op":"exec"}`, `{}{}`, `{"op":"observe","observation":{"op":"claim"}}`} {
		req, _ := http.NewRequest("POST", next.URL+"/v1/command", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := next.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatal(body)
		}
	}
	data := []byte("evidence")
	sum, err := c.PutBlob(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutBlob(ctx, data); err != nil {
		t.Fatal(err)
	}
	if _, err := c.call(ctx, "PUT", "/v1/blobs/"+sum, strings.NewReader("different"), nil); err == nil {
		t.Fatal("wrong digest")
	}
	got, err := c.Blob(ctx, sum)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal(got, err)
	}
	if _, err := c.call(ctx, "PUT", "/v1/blobs/"+sum, bytes.NewReader(make([]byte, MaxBlob+1)), nil); err == nil {
		t.Fatal("oversize accepted")
	}
}
