package hub

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestProxyListener(t *testing.T) {
	for address, allowed := range map[string]bool{
		"127.0.0.1:27652": true, "[::1]:27652": false,
		"10.1.2.3:27652": true, "[fd00::2]:27652": false, ":27652": false, "0.0.0.0:27652": false, "[::]:27652": false,
		"192.0.2.1:27652": false, "factory.example:27652": false,
	} {
		_, err := ProxyAddresses(address)
		if got := err == nil; got != allowed {
			t.Errorf("plaintext on %q: got %t want %t", address, got, allowed)
		}
	}
}

func ipnet(s string) net.Addr {
	ip, n, _ := net.ParseCIDR(s)
	n.IP = ip
	return n
}

func TestProxyPrivateResolution(t *testing.T) {
	fly := []net.Addr{ipnet("127.0.0.1/8"), ipnet("172.19.0.18/29"), ipnet("172.19.2.82/29"), ipnet("fdaa:0:1:a7b:1::2/112"), ipnet("fe80::1/64"), ipnet("203.0.113.9/24")}
	for name, tc := range map[string]struct {
		ifaces []net.Addr
		want   []string
	}{
		"two private plus 6pn and public": {fly, []string{"172.19.0.18:8080", "172.19.2.82:8080"}},
		"one private":                     {[]net.Addr{ipnet("10.0.0.5/24"), ipnet("fdaa::2/112")}, []string{"10.0.0.5:8080"}},
		"duplicate address":               {[]net.Addr{ipnet("10.0.0.5/24"), ipnet("10.0.0.5/24")}, []string{"10.0.0.5:8080"}},
		"none":                            {[]net.Addr{ipnet("127.0.0.1/8"), ipnet("203.0.113.9/24"), ipnet("fdaa::2/112")}, nil},
	} {
		got, err := proxyAddresses("private:8080", tc.ifaces)
		if (err == nil) != (tc.want != nil) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, %v want %v", name, got, err, tc.want)
		}
	}
	if got, err := proxyAddresses("10.9.9.9:8080", fly); err != nil || len(got) != 1 {
		t.Errorf("explicit address: %v %v", got, err)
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

func TestAC1BehindTheProxyAServerServingHealthAnswersHealthzItself(t *testing.T) {
	var reached atomic.Int32
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable","failing":["postgres"]}`))
	})
	srv := httptest.NewServer(BehindProxyServingHealth(next))
	defer srv.Close()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, _ := http.NewRequest(method, srv.URL+"/healthz", nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || (method == http.MethodGet && !strings.Contains(string(body), "postgres")) {
			t.Errorf("AC1: %s /healthz without X-Forwarded-Proto = %s %q, want the server's own answer", method, resp.Status, body)
		}
	}
	resp, err := srv.Client().Get(srv.URL + "/v1/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || reached.Load() != 2 {
		t.Errorf("AC1: /v1/snapshot without X-Forwarded-Proto = %s, %d requests reached the server", resp.Status, reached.Load())
	}
}
