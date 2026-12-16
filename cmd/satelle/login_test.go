package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

// stderr runs fn and returns what it wrote to standard error.
func stderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	done := make(chan []byte)
	go func() {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		done <- b.Bytes()
	}()
	runErr := fn()
	os.Stderr = saved
	w.Close()
	return string(<-done), runErr
}

// signInHub is a sign-in hub's metadata, revocation endpoint and whoami.
func signInHub(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var revoked []string
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": srv.URL + "/v1", "authorization_servers": []string{srv.URL}, "satelle_client_id": "satelle-cli"})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/oauth/authorize", "token_endpoint": srv.URL + "/oauth/token",
			"revocation_endpoint": srv.URL + "/oauth/revoke", "code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		revoked = append(revoked, r.PostFormValue("token"))
		mu.Unlock()
	})
	mux.HandleFunc("GET /v1/whoami", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-1" {
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(hub.Reply{Protocol: hub.Protocol, Error: "invalid hub token"})
			return
		}
		_ = json.NewEncoder(w).Encode(hub.Reply{Protocol: hub.Protocol, Principal: "bob", Identity: &hub.Identity{
			Principal: "bob", Kind: "person", Roles: []string{"operator", "owner"}, Credential: "person",
		}})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), revoked...)
	}
}

func saveEntry(t *testing.T, url string) hub.Credential {
	t.Helper()
	c := hub.Credential{Resource: url + "/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: "access-1", RefreshToken: "refresh-1", Expires: time.Now().Add(time.Hour)}
	if err := hub.SaveCredential(c); err != nil {
		t.Fatal(err)
	}
	return c
}

// AC6: satelle whoami prints the hub URL, principal, kind and roles.
func TestWhoamiPrints(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, _ := signInHub(t)
	saveEntry(t, srv.URL)
	out, err := stdout(t, func() error { return whoamiCommand(t.Context(), []string{srv.URL}, globals{}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hub:        " + srv.URL, "principal:  bob", "kind:       person", "roles:      operator, owner", "credential: person"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC6: whoami lacks %q:\n%s", want, out)
		}
	}
	if _, err := stdout(t, func() error { return whoamiCommand(t.Context(), []string{srv.URL}, globals{actor: "carol"}) }); err == nil {
		t.Error("AC6: whoami --actor carol with bob's entry")
	}
	// Outside a joined checkout, with no URL, whoami names what is missing.
	if _, err := stdout(t, func() error { return whoamiCommand(t.Context(), nil, globals{}) }); err == nil {
		t.Error("AC6: whoami outside a joined checkout")
	}
}

// AC5: satelle logout posts the refresh token to the advertised revocation
// endpoint and deletes the entry; when the hub cannot be reached the entry
// is deleted all the same and the CLI says the revocation was not
// confirmed.
func TestLogoutRevokes(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, revoked := signInHub(t)
	saveEntry(t, srv.URL)
	out, err := stdout(t, func() error { return loginCommand(t.Context(), "logout", []string{srv.URL}, globals{}) })
	if err != nil {
		t.Fatal(err)
	}
	if got := revoked(); len(got) != 1 || got[0] != "refresh-1" {
		t.Errorf("AC5: revocation endpoint got %v, want the refresh token", got)
	}
	if !strings.Contains(out, "Signed out of "+srv.URL) || !strings.Contains(out, "revoked") {
		t.Errorf("AC5: logout output:\n%s", out)
	}
	if all, _ := hub.LoadCredentials(); len(all) != 0 {
		t.Errorf("AC5: entry kept: %+v", all)
	}

	down := httptest.NewServer(http.NotFoundHandler())
	url := down.URL
	down.Close()
	saveEntry(t, url)
	var stdoutText string
	errText, err := stderr(t, func() error {
		var err error
		stdoutText, err = stdout(t, func() error { return loginCommand(t.Context(), "logout", []string{url}, globals{}) })
		return err
	})
	if err != nil {
		t.Fatalf("AC5: logout from an unreachable hub: %v", err)
	}
	if all, _ := hub.LoadCredentials(); len(all) != 0 {
		t.Errorf("AC5: entry kept when the hub is unreachable: %+v", all)
	}
	if !strings.Contains(stdoutText, "Signed out of "+url) || !strings.Contains(errText, "server-side revocation was not confirmed") {
		t.Errorf("AC5: unreachable logout said:\n%s\n%s", stdoutText, errText)
	}
}

// AC7: hub grants ls prints id, principal, kind, host label, created and
// last used for every grant the hub returns.
func TestPrintGrants(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	var b bytes.Buffer
	printGrants(&b, []hub.GrantInfo{
		{ID: "grt_0123456789abcdef", Principal: "bob", Kind: "person", Host: "bob-laptop", Created: at, LastUsed: at.Add(time.Hour)},
		{ID: "grt_fedcba9876543210", Principal: "carol", Kind: "device", Created: at},
	})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.Contains(lines[0], "LAST USED") {
		t.Fatalf("AC7: grants table:\n%s", b.String())
	}
	for i, want := range [][]string{
		{"grt_0123456789abcdef", "bob", "person", "bob-laptop", "2026-12-01T09:30:00Z", "2026-12-01T10:30:00Z"},
		{"grt_fedcba9876543210", "carol", "device", "-", "2026-12-01T09:30:00Z"},
	} {
		if got := strings.Fields(lines[i+1]); len(got) != 6 || !equalPrefix(got, want) {
			t.Errorf("AC7: row %d %q, want %q", i, got, want)
		}
	}
}

func equalPrefix(got, want []string) bool {
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
