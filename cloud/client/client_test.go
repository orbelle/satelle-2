package client_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func login(t *testing.T, b *browsertest.Browser, server, decision string) (client.SignIn, string, error) {
	t.Helper()
	said := ""
	s, err := client.Login(t.Context(), server+"/", false, func(format string, args ...any) {
		said += fmt.Sprintf(format, args...)
		word := regexp.MustCompile(`[A-Z]{4}-[A-Z]{4}`).FindString(said)
		if page, _ := cloudtest.Confirm(b, server, word, decision); page.Status != http.StatusOK {
			t.Errorf("the code %q was not taken: %d", word, page.Status)
		}
	})
	return s, said, err
}

func TestAC4LoginKeepsOneCredentialForAServerInAPrivateFile(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server, second := s.StartServer(cloudtest.Ann, hub).URL, s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	first, said, err := login(t, b, server, "approve")
	if err != nil || first.Principal != "ann" || first.Server != server || first.Hub != hub || !strings.Contains(said, server+"/device") || !strings.Contains(said, machine) {
		t.Fatalf("AC4: %q %v", said, err)
	}
	if strings.Contains(said, first.Token) {
		t.Error("AC8: login says the token")
	}
	again, _, err := login(t, b, server, "approve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Head(t.Context(), "trial"); client.Status(err) != http.StatusUnauthorized {
		t.Errorf("AC4: the sign-in that was replaced is still good: %v", err)
	}
	if _, err := again.Head(t.Context(), "trial"); client.Status(err) != http.StatusNotFound {
		t.Errorf("AC4: the new sign-in: %v", err)
	}
	if _, _, err := login(t, b, server, "deny"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("AC4: a sign-in that was denied: %v", err)
	}
	if all, err := client.SignIns(); err != nil || len(all) != 1 || all[0] != again {
		t.Errorf("AC4: %d sign-ins are kept, %v", len(all), err)
	}
	private := func(server, token string) string {
		t.Helper()
		path := filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server)+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("AC4: %v", err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("AC4: the file: %v %v", info, err)
		}
		if !strings.Contains(string(data), token) {
			t.Errorf("AC4: the file of %s does not hold its credential", server)
		}
		return string(data)
	}
	before := private(server, again.Token)

	b = s.SignIn(second, cloudtest.Ann)
	other, _, err := login(t, b, second, "approve")
	if err != nil {
		t.Fatal(err)
	}
	if private(server, again.Token) != before || strings.Contains(private(second, other.Token), again.Token) {
		t.Error("AC4: the credentials of two hosts are not in a file each")
	}
	if _, err := client.Which(""); err == nil || !strings.Contains(err.Error(), "say which one") {
		t.Errorf("AC4: with two servers: %v", err)
	}
	broken := filepath.Join(config, "satelle", "sign-ins", url.PathEscape(second)+".json")
	whole := private(second, other.Token)
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SignedIn(second); err == nil || !strings.Contains(err.Error(), "satelle login "+second) {
		t.Errorf("AC4: a file that cannot be read: %v", err)
	}
	lock, err := os.Open(broken + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if again, _, err = login(t, s.SignIn(server, cloudtest.Ann), server, "approve"); err != nil {
		t.Fatalf("AC4: login beside a broken and held file of another host: %v", err)
	}
	if _, err := client.Logout(t.Context(), server+"/"); err != nil {
		t.Errorf("AC4: logout: %v", err)
	}
	if _, err := again.Head(t.Context(), "trial"); client.Status(err) != http.StatusUnauthorized {
		t.Errorf("AC4: logout did not revoke: %v", err)
	}
	if _, err := client.SignedIn(server); err == nil || !strings.Contains(err.Error(), "satelle login "+server) {
		t.Errorf("AC4: after logout: %v", err)
	}
	if err := os.WriteFile(broken, []byte(whole), 0o600); err != nil {
		t.Fatal(err)
	}
	if left, err := client.Which(""); err != nil || left.Server != second {
		t.Errorf("AC4: the other server's sign-in: %+v %v", left.Server, err)
	}
}

func TestAC4LoginTakesOnlyHTTPSOrLoopbackAndNeverAFactoryToKeepItIn(t *testing.T) {
	factory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(factory, "config"))
	never := func(string, ...any) { t.Error("AC4: a sign-in was started") }
	for _, address := range []string{"http://server.example", "http://10.0.0.1", "ftp://127.0.0.1", "server.example", "https://a:b@server.example", "https://server.example/path", ""} {
		if _, err := client.Login(t.Context(), address, false, never); err == nil || !strings.Contains(err.Error(), "https") {
			t.Errorf("AC4: login %q: %v", address, err)
		}
	}
	for _, address := range []string{"https://Server.example/", "http://127.0.0.1:8080", "http://localhost:1", "http://LocalHost:1", "http://[::1]:1"} {
		if got, err := cloud.Origin(address); err != nil || got != strings.ToLower(strings.TrimRight(address, "/")) {
			t.Errorf("AC4: %q is %q, %v", address, got, err)
		}
	}
	if err := os.Mkdir(filepath.Join(factory, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(factory, ".satelle", "satelle.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Login(t.Context(), "https://server.example", false, never); err == nil || !strings.Contains(err.Error(), "is in the factory") {
		t.Errorf("AC4: a sign-in kept in a factory: %v", err)
	}
}

func TestAC4ASignInIsFoundByEveryAddressThatLoginTakes(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	folder := filepath.Join(config, "satelle", "sign-ins")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, server := range []string{"https://server.example", "https://other.example"} {
		if err := os.WriteFile(filepath.Join(folder, url.PathEscape(server)+".json"), []byte(`{"server":"`+server+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, address := range []string{"https://server.example", "https://Server.Example", "https://Server.Example/", "HTTPS://server.example", " https://server.example "} {
		if s, err := client.Which(address); err != nil || s.Server != "https://server.example" {
			t.Errorf("AC4: %q finds %q, %v", address, s.Server, err)
		}
	}
	if _, err := client.Which("server.example"); err == nil || !strings.Contains(err.Error(), "https://HOST") {
		t.Errorf("AC4: an address that login refuses: %v", err)
	}
}

func TestAC1AServerThatDoesNotKnowKeysForWorkGivesNone(t *testing.T) {
	t.Parallel()
	var asked cloud.NewKey
	var revoked cloud.RevokeKey
	answer := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+cloud.KeysPath, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&asked)
		answer(w, cloud.Device{Word: "BCDF-GHJK"})
	})
	mux.HandleFunc("GET "+cloud.KeyPath, func(w http.ResponseWriter, r *http.Request) {
		answer(w, cloud.Key{Name: asked.Name, Factory: asked.Factory})
	})
	mux.HandleFunc("POST "+cloud.KeyRevokePath, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&revoked)
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	_, err := client.SignIn{Server: server.URL}.NewKey(t.Context(), "remotes", "trial", true, func(string, ...any) {}, func(string) error {
		t.Error("AC1: the private half of a stronger key was given out")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "does not make a key for work only") || !asked.Work || revoked.Key != cloud.Fingerprint(asked.Public) {
		t.Errorf("AC1: %v, and %q was revoked", err, revoked.Key)
	}
}

func TestAKeyWhoseAnswerIsLostIsRevoked(t *testing.T) {
	t.Parallel()
	var asked cloud.NewKey
	var revoked cloud.RevokeKey
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+cloud.KeysPath, func(_ http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&asked)
		panic(http.ErrAbortHandler)
	})
	mux.HandleFunc("POST "+cloud.KeyRevokePath, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&revoked)
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	_, err := client.SignIn{Server: server.URL}.NewKey(t.Context(), "remotes", "trial", true, func(string, ...any) {}, func(string) error {
		t.Error("the private half was given out")
		return nil
	})
	if err == nil || len(asked.Public) == 0 || revoked.Key != cloud.Fingerprint(asked.Public) {
		t.Errorf("%v, and %q was revoked", err, revoked.Key)
	}
}

func TestLogoutWithTheServerAwayStaysSignedIn(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	kept, err := json.Marshal(client.SignIn{Server: server.URL, Hub: server.URL, Principal: "ann", Token: "a-token"})
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(config, "satelle", "sign-ins")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, url.PathEscape(server.URL)+".json"), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Logout(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "this machine stays signed in") {
		t.Errorf("logout with the server away: %v", err)
	}
	if s, err := client.SignedIn(server.URL); err != nil || s.Token != "a-token" {
		t.Errorf("after it the sign-in to %q is kept, %v", s.Server, err)
	}
}

func TestAServerWithoutTheCallForItsServicesIsToldFromAFactoryThatIsNotThere(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, s.StartHub().URL).URL
	signed, _, err := login(t, s.SignIn(server, cloudtest.Ann), server, "approve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signed.Services(t.Context(), "nowhere"); client.Status(err) != http.StatusNotFound || !strings.HasSuffix(err.Error(), "no such factory") {
		t.Errorf("for a factory that is not there it says %v", err)
	}
	earlier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(cloud.Fault{Text: "the hub has nothing here"})
	}))
	defer earlier.Close()
	if _, err := (client.SignIn{Server: earlier.URL}).Services(t.Context(), "trial"); err == nil || err.Error() != earlier.URL+" is of an earlier release, which cannot say how its services do" {
		t.Errorf("for a server without the call it says %v", err)
	}
}
