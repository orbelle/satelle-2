package integration

import (
	"bytes"
	"encoding/pem"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// devHub is satelle-server serving HTTPS on 127.0.0.1 against a fixture
// issuer, with a private CA the CLI is given by --ca.
type devHub struct {
	t       *testing.T
	ts      *httptest.Server
	iss     *oidctest.Issuer
	data    string
	ca      string
	owner   string // SATELLE_SERVER_OWNER_PRINCIPAL
	logs    *lockedBuffer
	srv     *server.Server
	handler atomic.Pointer[http.Handler]
}

func startDevHub(t *testing.T) *devHub {
	t.Helper()
	data := testutil.TempDir(t)
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	return startDevHubOn(t, data, "bob")
}

// startDevHubOn serves satelle-server on the volume data, with owner as
// SATELLE_SERVER_OWNER_PRINCIPAL and bob@example.com as the owner email.
func startDevHubOn(t *testing.T, data, owner string) *devHub {
	t.Helper()
	d := &devHub{t: t, data: data, owner: owner, logs: &lockedBuffer{}}
	d.iss = oidctest.New(t, "satelle-server-test", "fixture-secret")
	d.ts = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*d.handler.Load()).ServeHTTP(w, r)
	}))
	d.ts.StartTLS()
	t.Cleanup(d.ts.Close)
	d.ca = filepath.Join(testutil.TempDir(t), "ca.pem")
	writeFile(t, d.ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d.ts.Certificate().Raw})))
	d.serve(false)
	return d
}

// serve (re)starts satelle-server on the volume, with or without --token-files.
func (d *devHub) serve(tokenFiles bool) {
	d.t.Helper()
	srv, err := server.New(server.Config{
		Data: d.data, TokenFiles: tokenFiles, BaseURL: d.ts.URL, Issuer: d.iss.URL,
		ClientID: "satelle-server-test", ClientSecret: "fixture-secret", Namespace: "fixture",
		OwnerEmail: "bob@example.com", OwnerPrincipal: d.owner, Log: log.New(d.logs, "", 0),
	})
	if err != nil {
		d.t.Fatal(err)
	}
	d.srv = srv
	var h http.Handler = srv
	d.handler.Store(&h)
}

var signInBob = oidctest.Identity{Subject: "sub-bob", Email: "Bob@Example.com", EmailVerified: true}

// AC10: docs/HOSTING.md describes the shipped sign-in flow, not a future one.
func TestHostingDocumentsSignIn(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"GET /.well-known/oauth-protected-resource/v1", "GET /.well-known/oauth-authorization-server",
		"GET /oauth/authorize", "POST /oauth/token", "`satelle_client_id` = `satelle-cli`",
		"http://127.0.0.1:PORT/callback", "within 60 seconds", "lasting 1h",
		// Story 02: refresh rotation, revocation, whoami and grants.
		"POST /oauth/revoke", "lapse after 30 days\nunused", "hubs.toml.lock", "satelle whoami", "GET /v1/grants",
		"$XDG_CONFIG_HOME/satelle/hubs.toml", "`auth = \"login\"`", "satelle login \"$URL\" [--no-browser] [--ca FILE]",
		"`SATELLE_TOKEN_FILE`, the\nsign-in credential in `hubs.toml`, then `hub.local.toml`'s token file",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("AC10: docs/HOSTING.md does not describe %q", want)
		}
	}
	if strings.Contains(doc, "`satelle login` arrives with story 01b") {
		t.Error("AC10: docs/HOSTING.md still says satelle login has not shipped")
	}
}
