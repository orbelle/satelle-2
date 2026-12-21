package hub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAHostHoldsOneSignInForEachHub(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	res := "https://hub.example/v1"
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	other := Credential{Resource: "https://other.example/v1", Principal: "bob", Kind: KindPerson, AccessToken: "sdat_other", Expires: exp}
	person := Credential{Resource: res, Principal: "bob", Kind: KindPerson, AccessToken: "sdat_bob", Expires: exp}
	device := Credential{Resource: res, Principal: "worker", Kind: KindDevice, Host: "nuc-agents", AccessToken: "sdat_worker", Expires: exp}
	if err := SaveCredential(other); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Credential{person, device, person} {
		if err := SaveCredential(c); err != nil {
			t.Fatal(err)
		}
		all, err := LoadCredentials()
		if err != nil || len(all) != 2 {
			t.Fatalf("after signing in as %s: %+v %v", c.Principal, all, err)
		}
		if got, err := SignedIn("https://hub.example", ""); err != nil || got != c {
			t.Errorf("the host acts as %+v %v, want its latest sign-in %+v", got, err, c)
		}
	}
	if got, err := SignedIn("https://other.example", ""); err != nil || got != other {
		t.Errorf("another hub's sign-in changed: %+v %v", got, err)
	}
	if _, err := SignedIn("https://hub.example", "worker"); !errors.Is(err, ErrNotSignedIn) || !strings.Contains(err.Error(), "signed in as bob") {
		t.Errorf("a principal the host is not signed in as: %v", err)
	}
	info, err := os.Stat(filepath.Join(config, "satelle", "hubs.toml"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("hubs.toml mode %v %v", info, err)
	}
}

// AC7: when the browser never reaches the loopback callback within the
// wait, the message names --device.
func TestLoginTimeoutNamesDevice(t *testing.T) {
	h := newFakeHub(t)
	_, err := Login{Hub: h.URL, Timeout: 50 * time.Millisecond, Open: func(string) error { return nil }}.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "satelle login "+h.URL+" --device") || !strings.Contains(err.Error(), "browser is elsewhere") {
		t.Errorf("AC7: timeout message: %v", err)
	}
}

// AC1: a hub whose metadata names no device authorization endpoint refuses
// a device sign-in before asking for a code.
func TestDeviceLoginNeedsEndpoint(t *testing.T) {
	h := newFakeHub(t)
	_, err := DeviceLogin{Hub: h.URL, Show: func(DevicePrompt) { t.Error("a prompt without an endpoint") }}.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "offers no device sign-in") {
		t.Errorf("AC1: %v", err)
	}
}

// AC1: the host label is printable and at most 64 characters.
func TestHostLabel(t *testing.T) {
	h := HostLabel()
	if h == "" || len([]rune(h)) > 64 || strings.ContainsAny(h, "\n\r\t") {
		t.Errorf("AC1: host label %q", h)
	}
}
