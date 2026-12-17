package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

// fakeSignIn is a sign-in hub: the /v1 of f whose bearers are its access
// tokens, the metadata the CLI discovers, and a token endpoint that
// rotates refresh tokens.
type fakeSignIn struct {
	mu        sync.Mutex
	access    map[string]string // access token -> principal
	refresh   map[string]string // live refresh token -> principal
	n         int
	rotations int
	polls     chan struct{}
}

func (s *fakeSignIn) Authenticate(bearer string) (string, error) {
	p, _, _, err := s.AuthenticateKind(bearer)
	return p, err
}

// AuthenticateKind reports every access token as a person's sign-in.
func (s *fakeSignIn) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.access[bearer]; ok {
		return p, hub.KindPerson, nil, nil
	}
	return "", "", nil, hub.ErrUnauthenticated
}

// issue mints a pair for principal.
func (s *fakeSignIn) issue(principal string) (string, string) {
	s.n++
	a, r := fmt.Sprintf("access-%d", s.n), fmt.Sprintf("refresh-%d", s.n)
	s.access[a], s.refresh[r] = principal, principal
	return a, r
}

func (s *fakeSignIn) rotated() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rotations
}

// expire lapses every access token, as an hour passing would.
func (s *fakeSignIn) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.access)
}

func newSignInHub(t *testing.T) (*factory.Factory, *fakeSignIn, *httptest.Server) {
	t.Helper()
	f, _, _ := newHub(t)
	fake := &fakeSignIn{access: map[string]string{}, refresh: map[string]string{}, polls: make(chan struct{}, 4)}
	v1 := hub.Server{Factory: f, Auth: fake}
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.Handle("/v1/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("wait") == "25" {
			if _, err := fake.Authenticate(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err == nil {
				fake.polls <- struct{}{}
			}
		}
		v1.ServeHTTP(w, r)
	}))
	mux.HandleFunc("/.well-known/oauth-protected-resource/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": srv.URL + "/v1", "authorization_servers": []string{srv.URL}, "satelle_client_id": "satelle-cli"})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/oauth/authorize", "token_endpoint": srv.URL + "/oauth/token",
			"revocation_endpoint": srv.URL + "/oauth/revoke", "code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		p, ok := fake.refresh[r.PostFormValue("refresh_token")]
		if r.PostFormValue("grant_type") != "refresh_token" || !ok {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "refresh token invalid"})
			return
		}
		delete(fake.refresh, r.PostFormValue("refresh_token"))
		fake.rotations++
		a, rt := fake.issue(p)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": a, "token_type": "Bearer", "expires_in": 3600, "refresh_token": rt, "principal": p})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, fake, srv
}

// AC2 (story 02): in a checkout joined by sign-in, an expired access token
// is refreshed on the 401 of a sync and of the monitor's long poll, the
// rotated pair is written to hubs.toml, and the call is retried once. The
// whoami and hub grants commands reach the hub through Client (AC6, AC7).
func TestSignInCheckoutRefreshesOn401(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, fake, srv := newSignInHub(t)
	fake.mu.Lock()
	a, r := fake.issue("bob")
	fake.mu.Unlock()
	check(t, hub.SaveCredential(hub.Credential{Resource: srv.URL + "/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: a, RefreshToken: r, Expires: time.Now().Add(time.Hour)}))
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, JoinLogin(t.Context(), dir, srv.URL, "bob", ""))
	s, err := Open(dir)
	check(t, err)

	fake.expire()
	check(t, s.Sync(t.Context(), false))
	if fake.rotated() != 1 {
		t.Fatalf("AC2: sync after expiry: %d rotations, want 1", fake.rotated())
	}
	all, err := hub.LoadCredentials()
	check(t, err)
	if len(all) != 1 || all[0].AccessToken == a || all[0].RefreshToken == r {
		t.Fatalf("AC2: hubs.toml not rotated: %+v", all)
	}

	// The long poll: its 401 refreshes, and the retried poll waits.
	fake.expire()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Wait(ctx) }()
	select {
	case <-fake.polls:
	case <-ctx.Done():
		t.Fatal("AC2: the long poll was not retried after its 401")
	}
	check(t, f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"reviewer"}}))
	check(t, <-done)
	if fake.rotated() != 2 {
		t.Errorf("AC2: long poll after expiry: %d rotations, want 2", fake.rotated())
	}
	snap, err := s.Snapshot()
	check(t, err)
	if _, ok := snap.Authority["carol"]; !ok {
		t.Error("AC2: the replica did not catch up after the long poll")
	}

	// A refused refresh names satelle login URL.
	fake.expire()
	fake.mu.Lock()
	clear(fake.refresh)
	fake.mu.Unlock()
	if err := s.Sync(t.Context(), false); err == nil || !strings.Contains(err.Error(), "run satelle login "+srv.URL) {
		t.Errorf("AC4: refused refresh: %v", err)
	}

	// Client serves whoami for the joined checkout.
	fake.mu.Lock()
	a, r = fake.issue("bob")
	fake.mu.Unlock()
	check(t, hub.SaveCredential(hub.Credential{Resource: srv.URL + "/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: a, RefreshToken: r}))
	c, url, err := Client(dir)
	check(t, err)
	id, err := c.Whoami(t.Context())
	check(t, err)
	if url != srv.URL || id.Principal != "bob" || id.Kind != "person" || id.Credential != hub.KindPerson {
		t.Errorf("AC6: whoami %s %+v", url, id)
	}
	if _, err := c.ListGrants(t.Context()); err == nil || !strings.Contains(err.Error(), "no sign-in grants") {
		t.Errorf("AC7: a hub without a grant store: %v", err)
	}
}
