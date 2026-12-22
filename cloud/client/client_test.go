package client_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
	s, err := client.Login(t.Context(), server+"/", func(format string, args ...any) {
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
	info, err := os.Stat(filepath.Join(config, "satelle", "sign-ins.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("AC4: the file: %v %v", info, err)
	}

	b = s.SignIn(second, cloudtest.Ann)
	if _, _, err := login(t, b, second, "approve"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Which(""); err == nil || !strings.Contains(err.Error(), "say which one") {
		t.Errorf("AC4: with two servers: %v", err)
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
	if left, err := client.Which(""); err != nil || left.Server != second {
		t.Errorf("AC4: the other server's sign-in: %+v %v", left.Server, err)
	}
}

func TestAC4LoginTakesOnlyHTTPSOrLoopbackAndNeverAFactoryToKeepItIn(t *testing.T) {
	factory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(factory, "config"))
	never := func(string, ...any) { t.Error("AC4: a sign-in was started") }
	for _, address := range []string{"http://server.example", "http://10.0.0.1", "ftp://127.0.0.1", "server.example", "https://a:b@server.example", "https://server.example/path", ""} {
		if _, err := client.Login(t.Context(), address, never); err == nil || !strings.Contains(err.Error(), "https") {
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
	if _, err := client.Login(t.Context(), "https://server.example", never); err == nil || !strings.Contains(err.Error(), "is in the factory") {
		t.Errorf("AC4: a sign-in kept in a factory: %v", err)
	}
}

func TestAC4ASignInIsFoundByEveryAddressThatLoginTakes(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.Mkdir(filepath.Join(config, "satelle"), 0o700); err != nil {
		t.Fatal(err)
	}
	kept := `[{"server":"https://server.example"},{"server":"https://other.example"}]`
	if err := os.WriteFile(filepath.Join(config, "satelle", "sign-ins.json"), []byte(kept), 0o600); err != nil {
		t.Fatal(err)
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
