package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeHub is a hub's sign-in metadata and token endpoint: the authorization
// endpoint is never called (the test acts as the browser).
type fakeHub struct {
	*httptest.Server
	tokenCalls atomic.Int32
	principal  string
}

func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()
	h := &fakeHub{principal: "bob"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": h.URL + "/v1", "authorization_servers": []string{h.URL}, "satelle_client_id": "satelle-cli"})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": h.URL, "authorization_endpoint": h.URL + "/oauth/authorize",
			"token_endpoint": h.URL + "/oauth/token", "code_challenge_methods_supported": []string{"S256"}})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		h.tokenCalls.Add(1)
		_ = r.ParseForm()
		if r.PostForm.Get("code") != "the-code" {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "sdat_token", "token_type": "Bearer", "expires_in": 43200, "principal": h.principal})
	})
	h.Server = httptest.NewServer(mux)
	t.Cleanup(h.Close)
	return h
}

// AC2: the CLI's loopback listener rejects a callback whose state is
// missing or differs from the one it sent and makes no token request; it
// accepts the one with the state it sent.
func TestLoopbackRejectsBadState(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := newFakeHub(t)
	authorize := make(chan string, 1)
	done := make(chan error, 1)
	var cred Credential
	go func() {
		var err error
		cred, err = Login{Hub: h.URL, Timeout: 30 * time.Second, Open: func(u string) error { authorize <- u; return nil }}.Run(context.Background())
		done <- err
	}()
	u, err := url.Parse(<-authorize)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for k, want := range map[string]string{"response_type": "code", "client_id": "satelle-cli", "code_challenge_method": "S256", "resource": h.URL + "/v1"} {
		if q.Get(k) != want {
			t.Errorf("authorize %s = %q, want %q", k, q.Get(k), want)
		}
	}
	redirect := q.Get("redirect_uri")
	if !strings.HasPrefix(redirect, "http://127.0.0.1:") || !strings.HasSuffix(redirect, "/callback") || q.Get("state") == "" || len(q.Get("code_challenge")) != 43 {
		t.Fatalf("authorize request %v", q)
	}
	for name, back := range map[string]url.Values{
		"missing state":  {"code": {"the-code"}},
		"empty state":    {"code": {"the-code"}, "state": {""}},
		"other state":    {"code": {"the-code"}, "state": {"forged"}},
		"repeated state": {"code": {"the-code"}, "state": {q.Get("state"), "forged"}},
	} {
		resp, err := http.Get(redirect + "?" + back.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("AC2: %s callback answered %s", name, resp.Status)
		}
		if n := h.tokenCalls.Load(); n != 0 {
			t.Fatalf("AC2: %s callback led to %d token requests", name, n)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("AC2: a rejected callback ended the sign-in: %v", err)
	default:
	}
	resp, err := http.Get(redirect + "?" + url.Values{"code": {"the-code"}, "state": {q.Get("state")}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("the right callback answered %s", resp.Status)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if h.tokenCalls.Load() != 1 || cred.Principal != "bob" || cred.AccessToken != "sdat_token" || cred.Resource != h.URL+"/v1" || cred.Kind != KindPerson {
		t.Errorf("credential %+v after %d token calls", cred, h.tokenCalls.Load())
	}
	if d := time.Until(cred.Expires); d < 11*time.Hour || d > 12*time.Hour {
		t.Errorf("credential expires in %s", d)
	}
}

// AC6 (CLI side): an account bound to no principal stores nothing.
func TestLoginRefusesUnboundAccount(t *testing.T) {
	h := newFakeHub(t)
	h.principal = ""
	_, err := Login{Hub: h.URL, Timeout: 30 * time.Second, Open: func(u string) error {
		q, _ := url.Parse(u)
		go func() {
			resp, err := http.Get(q.Query().Get("redirect_uri") + "?" + url.Values{"code": {"the-code"}, "state": {q.Query().Get("state")}}.Encode())
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}}.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not a member of this factory") {
		t.Errorf("login of an unbound account: %v", err)
	}
}

// AC9: login refuses plain HTTP except to a loopback host, naming HTTPS.
func TestCheckLoginURL(t *testing.T) {
	for _, ok := range []string{"https://hub.example", "https://hub.example/", "http://127.0.0.1:8080", "http://localhost:1", "http://[::1]:9"} {
		if _, err := CheckLoginURL(ok); err != nil {
			t.Errorf("AC9: %s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://hub.example", "http://10.0.0.1:80", "ftp://hub.example", "http://127.0.0.1.evil.example"} {
		if _, err := CheckLoginURL(bad); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Errorf("AC9: %s: %v", bad, err)
		}
	}
	if _, err := httpClient("http", "/nonexistent.pem"); err == nil || !strings.Contains(err.Error(), "--ca requires HTTPS") {
		t.Errorf("AC9: --ca over http: %v", err)
	}
}

// AC1 (CLI side): the RFC 9728 well-known URI of a resource inserts the
// well-known path between the origin and the resource's path.
func TestWellKnown(t *testing.T) {
	for in, want := range map[string]string{
		"https://hub.example/v1":          "https://hub.example/.well-known/oauth-protected-resource/v1",
		"https://hub.example:8443/f/x/v1": "https://hub.example:8443/.well-known/oauth-protected-resource/f/x/v1",
	} {
		if got, err := WellKnown(in, "oauth-protected-resource"); err != nil || got != want {
			t.Errorf("AC1: WellKnown(%s) = %s %v, want %s", in, got, err, want)
		}
	}
	if got := ResourceOf("https://hub.example/"); got != "https://hub.example/v1" {
		t.Errorf("AC1: ResourceOf = %s", got)
	}
}

// AC5: hubs.toml is written with mode 0600, one entry per (resource,
// principal); saving or removing one entry leaves the others alone.
func TestCredentialFile(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	path, err := CredentialsPath()
	if err != nil || path != filepath.Join(config, "satelle", "hubs.toml") {
		t.Fatalf("AC5: hubs.toml at %s %v", path, err)
	}
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a := Credential{Resource: "https://a.example/v1", Principal: "bob", Kind: KindPerson, AccessToken: "sdat_a", Expires: exp}
	b := Credential{Resource: "https://b.example/v1", Principal: "bob", Kind: KindPerson, AccessToken: "sdat_b", Expires: exp}
	for _, c := range []Credential{a, b, {Resource: a.Resource, Principal: "bob", Kind: KindPerson, AccessToken: "sdat_a2", Expires: exp}} {
		if err := SaveCredential(c); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("AC5: hubs.toml mode %v %v", info, err)
	}
	all, err := LoadCredentials()
	if err != nil || len(all) != 2 {
		t.Fatalf("AC5: entries %+v %v", all, err)
	}
	got, err := SignedIn("https://a.example/", "")
	if err != nil || got.AccessToken != "sdat_a2" {
		t.Errorf("AC5: a.example entry %+v %v", got, err)
	}
	if _, err := RemoveCredential(a.Resource, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := SignedIn("https://a.example", ""); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("AC9: after logout: %v", err)
	}
	if got, err := SignedIn("https://b.example", "bob"); err != nil || got.AccessToken != "sdat_b" {
		t.Errorf("logout touched another entry: %+v %v", got, err)
	}
	// Several entries and no person among them: refuse, naming them.
	all = []Credential{{Resource: "r", Principal: "w1", Kind: "device"}, {Resource: "r", Principal: "w2", Kind: "device"}}
	if _, err := SelectCredential(all, "r", ""); err == nil || !strings.Contains(err.Error(), "w1") || !strings.Contains(err.Error(), "w2") {
		t.Errorf("ambiguous entries: %v", err)
	}
	all = append(all, Credential{Resource: "r", Principal: "bob", Kind: KindPerson})
	if c, err := SelectCredential(all, "r", ""); err != nil || c.Principal != "bob" {
		t.Errorf("the one person entry: %+v %v", c, err)
	}
	// An expired entry names satelle login.
	if err := SaveCredential(Credential{Resource: "https://c.example/v1", Principal: "bob", Kind: KindPerson, AccessToken: "x", Expires: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := SignedIn("https://c.example", ""); err == nil || !strings.Contains(err.Error(), "satelle login https://c.example") {
		t.Errorf("expired entry: %v", err)
	}
}

// AC2/AC10: the loopback listener writes its whole answer before Run
// returns and tears the listener down, both for an error callback (where
// Run returns at once without a token request) and for a fast valid one;
// the browser never sees a reset connection.
func TestLoopbackAnswersBeforeShutdown(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for i := 0; i < 20; i++ {
		for _, tc := range []struct {
			name   string
			extra  url.Values
			status int
			body   string
		}{
			{"error", url.Values{"error": {"access_denied"}}, http.StatusBadRequest, "sign-in failed: access_denied"},
			{"valid", url.Values{"code": {"the-code"}}, http.StatusOK, "Signed in."},
		} {
			h := newFakeHub(t)
			got := make(chan string, 1)
			_, err := Login{Hub: h.URL, Timeout: 30 * time.Second, Open: func(u string) error {
				q, _ := url.Parse(u)
				back := url.Values{"state": {q.Query().Get("state")}}
				for k, v := range tc.extra {
					back[k] = v
				}
				go func() {
					resp, err := http.Get(q.Query().Get("redirect_uri") + "?" + back.Encode())
					if err != nil {
						got <- "error: " + err.Error()
						return
					}
					defer resp.Body.Close()
					b, err := io.ReadAll(resp.Body)
					if err != nil {
						got <- "error: " + err.Error()
						return
					}
					got <- fmt.Sprintf("%d %s", resp.StatusCode, b)
				}()
				return nil
			}}.Run(context.Background())
			if (tc.status == http.StatusOK) != (err == nil) {
				t.Fatalf("%s callback: Run returned %v", tc.name, err)
			}
			answer := <-got
			if !strings.HasPrefix(answer, fmt.Sprintf("%d %s", tc.status, tc.body)) {
				t.Fatalf("%s callback (round %d): browser got %q", tc.name, i, answer)
			}
		}
	}
}
