package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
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

// waitingHub serves only a hub's sign-in metadata; no browser ever calls
// back, so a sign-in against it waits until it times out or is cancelled.
func waitingHub(t *testing.T) string {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": srv.URL + "/v1", "authorization_servers": []string{srv.URL}, "satelle_client_id": "satelle-cli"})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/oauth/authorize",
			"token_endpoint": srv.URL + "/oauth/token", "code_challenge_methods_supported": []string{"S256"}})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// stepClock is an injected clock whose ticks the test sends.
type stepClock struct {
	mu      sync.Mutex
	now     time.Time
	tick    chan time.Time
	tickers int
}

func (c *stepClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *stepClock) Ticker(time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tickers++
	return c.tick, func() {}
}

func (c *stepClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	c.tick <- time.Time{}
}

// syncBuffer is a stderr the test reads while the sign-in writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// waitFor polls stderr until it holds want.
func waitFor(t *testing.T, stderr *syncBuffer, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if strings.Contains(stderr.String(), want) {
			return
		}
	}
	t.Fatalf("stderr never said %q:\n%s", want, stderr.String())
}

// AC1, AC2, AC3, AC5: on a terminal, satelle login prints the URL, then
// that the browser must run on this machine and the limit, a line per
// minute with the time left, and at the limit the timeout text.
func TestBrowserLoginWaitOnTerminal(t *testing.T) {
	url := waitingHub(t)
	stderr := &syncBuffer{}
	clock := &stepClock{now: time.Now(), tick: make(chan time.Time)}
	l := browserLogin(url, "", true, stderr, true)
	l.Timeout, l.Clock = 3*time.Minute, clock
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, err := l.Run(ctx); done <- err }()
	waitFor(t, stderr, "Waiting up to 3m; press Ctrl-C to cancel.")
	out := stderr.String()
	for _, want := range []string{"open this URL in a browser", "--device instead", "must run on this machine", "127.0.0.1:"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: stderr lacks %q:\n%s", want, out)
		}
	}
	clock.advance(time.Minute)
	waitFor(t, stderr, "Still waiting for the browser: 2m left.\n")
	clock.advance(time.Minute)
	waitFor(t, stderr, "Still waiting for the browser: 1m left.\n")
	if n := strings.Count(stderr.String(), "Still waiting"); n != 2 {
		t.Errorf("AC2: %d reminder lines after two minutes", n)
	}
	cancel()
	if err := <-done; err == nil || refused(err).Error() != "refused: sign-in cancelled" {
		t.Errorf("AC4: %v", err)
	}
}

// AC2, AC3, AC5: when stderr is not a terminal there are no reminder
// lines, and the timeout names the limit and the --device way, not
// "context deadline exceeded".
func TestBrowserLoginTimeoutOffTerminal(t *testing.T) {
	url := waitingHub(t)
	stderr := &syncBuffer{}
	clock := &stepClock{now: time.Now(), tick: make(chan time.Time)}
	l := browserLogin(url, "", true, stderr, false)
	l.Timeout, l.Clock = 200*time.Millisecond, clock
	_, err := l.Run(context.Background())
	want := "sign-in not completed within 200ms: no browser reached this machine; use satelle login " + url + " --device if the browser is elsewhere"
	if err == nil || err.Error() != want {
		t.Fatalf("AC3: %v, want %q", err, want)
	}
	clock.mu.Lock()
	tickers := clock.tickers
	clock.mu.Unlock()
	if tickers != 0 || strings.Contains(stderr.String(), "Still waiting") {
		t.Errorf("AC2: reminders off a terminal:\n%s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Waiting up to 200ms; press Ctrl-C to cancel.") {
		t.Errorf("AC1: %s", stderr.String())
	}
}

// AC4, AC5: Ctrl-C (the cancelled context) ends the wait with "sign-in
// cancelled", refused (exit 2), and no timeout text.
func TestBrowserLoginCancelled(t *testing.T) {
	url := waitingHub(t)
	stderr := &syncBuffer{}
	l := browserLogin(url, "", true, stderr, false)
	l.Timeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	open := l.Open
	l.Open = func(u string) error { err := open(u); go cancel(); return err }
	_, err := l.Run(ctx)
	if err == nil {
		t.Fatal("AC4: a cancelled sign-in succeeded")
	}
	msg := refused(err).Error()
	if msg != "refused: sign-in cancelled" || strings.Contains(msg, "within") || strings.Contains(msg, "deadline") {
		t.Errorf("AC4: %q", msg)
	}
}

func TestPrintGrantsMCPAC8(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	var b bytes.Buffer
	printGrants(&b, []hub.GrantInfo{
		{ID: "grt_0123456789abcdef", Principal: "bob", Kind: "person", Host: "bob-laptop", Created: at, LastUsed: at},
		{ID: "grt_fedcba9876543210", Principal: "carol", Kind: hub.KindMCP, Created: at, LastUsed: at, ClientID: "sdmc_1", ClientName: "Claude Desktop", Factories: []string{"lab", "other"}, Scope: "satelle.read satelle.write"},
	})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "CLIENT") || !strings.Contains(lines[0], "FACTORIES") || !strings.Contains(lines[0], "SCOPE") {
		t.Fatalf("AC8: grants table:\n%s", b.String())
	}
	want := []string{"grt_fedcba9876543210", "carol", "mcp", "-", "2026-12-01T09:30:00Z", "2026-12-01T09:30:00Z", "Claude_Desktop", "lab,other", "satelle.read,satelle.write"}
	if got := strings.Fields(lines[2]); !slices.Equal(got, want) {
		t.Errorf("AC8: row %q, want %q", got, want)
	}
	if got := strings.Fields(lines[1]); len(got) != 9 || got[6] != "-" || got[7] != "-" || got[8] != "-" {
		t.Errorf("AC8: a CLI grant's row %q", got)
	}
}

func TestANewSignInReplacesTheHostsSignInAndRevokesItsGrant(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, revoked := signInHub(t)
	saveEntry(t, srv.URL)
	device := hub.Credential{Resource: srv.URL + "/v1", Principal: "worker", Kind: hub.KindDevice, Host: "nuc", AccessToken: "access-2", Expires: time.Now().Add(time.Hour).UTC().Truncate(time.Second)}
	out, err := stdout(t, func() error { return replaceSignIn(t.Context(), device, srv.URL, "") })
	if err != nil {
		t.Fatal(err)
	}
	if all, err := hub.LoadCredentials(); err != nil || len(all) != 1 || all[0] != device {
		t.Errorf("hubs.toml holds %+v %v, want the new sign-in alone", all, err)
	}
	if got := revoked(); !slices.Equal(got, []string{"refresh-1"}) {
		t.Errorf("revoked %v, want the replaced sign-in's grant", got)
	}
	if !strings.Contains(out, "Replaced this host's sign-in as bob (person)") {
		t.Errorf("output:\n%s", out)
	}
}

func TestSignInsAtOnceLeaveOneGrant(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, revoked := signInHub(t)
	saveEntry(t, srv.URL)
	const logins = 16
	grants := []string{"refresh-1"}
	errs := make(chan error, logins)
	if _, err := stdout(t, func() error {
		var wg sync.WaitGroup
		for i := range logins {
			id := strconv.Itoa(i)
			grants = append(grants, "refresh-at-once-"+id)
			c := hub.Credential{Resource: srv.URL + "/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: "access-at-once-" + id, RefreshToken: "refresh-at-once-" + id}
			wg.Go(func() { errs <- replaceSignIn(t.Context(), c, srv.URL, "") })
		}
		wg.Wait()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	all, err := hub.LoadCredentials()
	if err != nil || len(all) != 1 {
		t.Fatalf("hubs.toml holds %+v %v, want one sign-in", all, err)
	}
	want := slices.DeleteFunc(grants, func(g string) bool { return g == all[0].RefreshToken })
	got := revoked()
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("revoked %v, want every grant but the one held: %v", got, want)
	}
}
