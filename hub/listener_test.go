package hub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestProxyListener(t *testing.T) {
	for address, allowed := range map[string]bool{
		"127.0.0.1:27652": true, "[::1]:27652": true,
		"10.1.2.3:27652": true, "[fd00::2]:27652": true, ":27652": false, "0.0.0.0:27652": false, "[::]:27652": false,
		"192.0.2.1:27652": false, "factory.example:27652": false,
	} {
		_, err := ProxyAddress(address)
		if got := err == nil; got != allowed {
			t.Errorf("plaintext on %q: got %t want %t", address, got, allowed)
		}
	}
}

func TestProxyHealthAndTransport(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(BehindProxy(NewHandler(f)))
	defer srv.Close()
	for _, tc := range []struct {
		path, proto, token string
		status             int
	}{
		{"/healthz", "", "", 200}, {"/v1/snapshot", "", token, 403}, {"/v1/snapshot", "http", token, 403}, {"/v1/snapshot", "https", "", 401}, {"/v1/snapshot", "https", token, 200},
	} {
		req, err := http.NewRequest("GET", srv.URL+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Forwarded-Proto", tc.proto)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status {
			t.Fatal(tc.path, resp.Status, err)
		}
		if tc.path == "/healthz" && (len(body) != 0 || resp.Header.Get("Satelle-Hub") != "" || resp.Header.Get("Satelle-Protocol") != "") {
			t.Fatal("health check leaked metadata")
		}
	}
}
