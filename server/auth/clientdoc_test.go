package auth

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestClientURLRefusedBeforeFetchAC3(t *testing.T) {
	var resolved atomic.Int32
	f := &ClientFetcher{Resolve: func(context.Context, string) ([]netip.Addr, error) {
		resolved.Add(1)
		return nil, errors.New("no resolution in this test")
	}}
	for _, raw := range []string{
		"http://client.example/meta.json",
		"https://client.example",
		"https://client.example/",
		"https://user@client.example/meta.json",
		"https://user:pw@client.example/meta.json",
		"https://client.example/meta.json#frag",
		"https://client.example/meta.json#",
		"https://client.example/meta.json?x=1",
		"https://client.example/meta.json?",
		"https://client.example/a/../meta.json",
		"https://client.example/./meta.json",
		"https://client.example/a/%2e%2e/meta.json",
		"https://client.example/a/%2E/meta.json",
		"https://client.example/a/..",
		"https://127.0.0.1/meta.json",
		"https://[::1]/meta.json",
		"https://[::ffff:127.0.0.1]/meta.json",
		"https://169.254.169.254/latest/meta-data",
		"https://client.example:99999/meta.json",
		"https:client.example/meta.json",
		"https://client.example/meta json",
		"https://client.example\\@evil.example/meta.json",
	} {
		if _, err := f.Fetch(context.Background(), raw); !errors.Is(err, ErrClientURL) {
			t.Errorf("AC3: %q: %v, want refused before the fetch", raw, err)
		}
	}
	if n := resolved.Load(); n != 0 {
		t.Errorf("AC3: %d refused client ids were resolved", n)
	}
	if _, err := CheckClientURL("https://client.example/oauth/client-metadata.json"); err != nil {
		t.Errorf("AC3: a good client id URL refused: %v", err)
	}
}

func TestGlobalUnicastAC3(t *testing.T) {
	for raw, want := range map[string]bool{
		"8.8.8.8": true, "2001:4860:4860::8888": true, "::ffff:8.8.8.8": true,
		"127.0.0.1": false, "127.9.9.9": false, "::1": false, "::ffff:127.0.0.1": false,
		"10.1.2.3": false, "172.16.0.1": false, "172.31.255.255": false, "192.168.1.1": false,
		"100.64.0.1": false, "100.127.255.254": false, "169.254.169.254": false, "::ffff:169.254.169.254": false,
		"fe80::1": false, "fc00::1": false, "fdaa::3": false, "fdaa:0:1::2": false,
		"224.0.0.1": false, "ff02::1": false, "0.0.0.0": false, "::": false, "::ffff:10.0.0.1": false,
		"255.255.255.255": false,
	} {
		if got := GlobalUnicast(netip.MustParseAddr(raw)); got != want {
			t.Errorf("AC3: GlobalUnicast(%s) = %v, want %v", raw, got, want)
		}
	}
}

func metadataServer(t *testing.T, handlers map[string]http.HandlerFunc) (port int, pool *x509.CertPool) {
	t.Helper()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := handlers[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	pool = x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	return ts.Listener.Addr().(*net.TCPAddr).Port, pool
}

func resolveTo(addr string) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(addr)}, nil
	}
}

func goodDocument(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"client_id": "https://example.com" + ":" + strings.Split(r.Host, ":")[1] + r.URL.Path, "client_name": "Doc client",
		"redirect_uris": []string{"http://127.0.0.1:7777/callback"}, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"},
	})
}

func TestClientFetchDialsOnlyGlobalUnicastAC3(t *testing.T) {
	var hits atomic.Int32
	port, pool := metadataServer(t, map[string]http.HandlerFunc{"/client.json": func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		goodDocument(w, r)
	}})
	id := fmt.Sprintf("https://example.com:%d/client.json", port)
	for _, addr := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "fdaa::3", "10.0.0.1", "100.64.0.1"} {
		f := &ClientFetcher{Resolve: resolveTo(addr), RootCAs: pool}
		if _, err := f.Fetch(context.Background(), id); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("AC3: a client id resolving to %s: %v, want refused at the dialer", addr, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("AC3: the server was reached %d times", n)
	}
	f := &ClientFetcher{Resolve: resolveTo("127.0.0.1"), Permit: func(a netip.Addr) bool { return a.IsLoopback() }, RootCAs: pool}
	c, err := f.Fetch(context.Background(), id)
	if err != nil || c.ID != id || c.Name != "Doc client" || hits.Load() != 1 {
		t.Fatalf("AC3: the fixture's own fetch: %+v %v", c, err)
	}
}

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
			if d := time.Since(start); testutil.Overran(d, MetadataTimeout+time.Second) {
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

func TestClientDocumentChecksAC4(t *testing.T) {
	const id = "https://client.example/meta.json"
	good := func() ClientDocument {
		return ClientDocument{ClientID: id, ClientName: "Client", RedirectURIs: []string{"https://client.example/cb", "http://localhost:8080/cb"},
			GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none"}
	}
	if c, err := CheckClientDocument(id, good()); err != nil || c.ID != id || len(c.RedirectURIs) != 2 {
		t.Fatalf("AC4: a good document refused: %+v %v", c, err)
	}
	for name, edit := range map[string]func(*ClientDocument){
		"other client_id":      func(d *ClientDocument) { d.ClientID = "https://client.example/other.json" },
		"client_id case":       func(d *ClientDocument) { d.ClientID = "https://Client.example/meta.json" },
		"client_id slash":      func(d *ClientDocument) { d.ClientID = id + "/" },
		"no auth method":       func(d *ClientDocument) { d.TokenEndpointAuthMethod = "" },
		"secret auth method":   func(d *ClientDocument) { d.TokenEndpointAuthMethod = "client_secret_post" },
		"client secret":        func(d *ClientDocument) { d.ClientSecret = "s" },
		"no code grant":        func(d *ClientDocument) { d.GrantTypes = []string{"refresh_token", "implicit"} },
		"client credentials":   func(d *ClientDocument) { d.GrantTypes = []string{"client_credentials"} },
		"no redirect":          func(d *ClientDocument) { d.RedirectURIs = nil },
		"http redirect":        func(d *ClientDocument) { d.RedirectURIs = []string{"http://client.example/cb"} },
		"custom scheme":        func(d *ClientDocument) { d.RedirectURIs = []string{"https://client.example/cb", "app://cb"} },
		"fragment in redirect": func(d *ClientDocument) { d.RedirectURIs = []string{"https://client.example/cb#x"} },
		"token response":       func(d *ClientDocument) { d.ResponseTypes = []string{"code", "token"} },
	} {
		d := good()
		edit(&d)
		if _, err := CheckClientDocument(id, d); err == nil {
			t.Errorf("AC4: %s accepted", name)
		}
	}
}

func TestClientDocumentExtraGrantTypesAC1AC2(t *testing.T) {
	const id = "https://claude.ai/oauth/mcp-oauth-client-metadata"
	doc := func(grants ...string) ClientDocument {
		return ClientDocument{ClientID: id, ClientName: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"},
			GrantTypes: grants, TokenEndpointAuthMethod: "none"}
	}
	for _, grants := range [][]string{
		{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:jwt-bearer"},
		{"urn:ietf:params:oauth:grant-type:jwt-bearer", "refresh_token", "authorization_code", "authorization_code"},
		{"authorization_code", "client_credentials", "implicit", "refresh_token"},
	} {
		c, err := CheckClientDocument(id, doc(grants...))
		if err != nil || !slices.Equal(c.GrantTypes, []string{"authorization_code", "refresh_token"}) {
			t.Errorf("AC1: grant_types %v: %v %v", grants, c.GrantTypes, err)
		}
	}
	if c, err := CheckClientDocument(id, doc("authorization_code", "urn:ietf:params:oauth:grant-type:jwt-bearer")); err != nil || !slices.Equal(c.GrantTypes, []string{"authorization_code"}) {
		t.Errorf("AC1: authorization_code with jwt-bearer: %v %v", c.GrantTypes, err)
	}
	for _, grants := range [][]string{
		{"refresh_token", "urn:ietf:params:oauth:grant-type:jwt-bearer"},
		{"client_credentials"},
		{},
	} {
		if _, err := CheckClientDocument(id, doc(grants...)); err == nil {
			t.Errorf("AC2: grant_types %v without authorization_code accepted", grants)
		}
	}
}
