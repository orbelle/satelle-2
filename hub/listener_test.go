package hub

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
	h := BehindProxy(NewHandler(nil))
	for _, tc := range []struct {
		path, proto string
		status      int
	}{
		{"/healthz", "", 200}, {"/v1/snapshot", "", 403}, {"/v1/snapshot", "http", 403}, {"/v1/snapshot", "https", 401},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("X-Forwarded-Proto", tc.proto)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.status || tc.status == http.StatusOK && (rec.Body.Len() != 0 || len(rec.Header()) != 0) {
			t.Fatal(tc, rec)
		}
	}
}
