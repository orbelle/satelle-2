package hub

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// AC3: a device sign-in for worker and then for grok on the same host add
// their own entries (kind device, host label) beside a person's sign-in,
// which is untouched; hubs.toml stays mode 0600. With no acting principal
// the person's entry is chosen; a headless box holding only worker's device
// grant uses it.
func TestDeviceEntriesSideBySide(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	res := "https://hub.example/v1"
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	person := Credential{Resource: res, Principal: "bob", Kind: KindPerson, AccessToken: "sdat_bob", Expires: exp}
	for _, c := range []Credential{
		person,
		{Resource: res, Principal: "worker", Kind: KindDevice, Host: "nuc-agents", AccessToken: "sdat_worker", Expires: exp},
		{Resource: res, Principal: "grok", Kind: KindDevice, Host: "nuc-agents", AccessToken: "sdat_grok", Expires: exp},
	} {
		if err := SaveCredential(c); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(config, "satelle", "hubs.toml"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("AC3: hubs.toml mode %v %v", info, err)
	}
	all, err := LoadCredentials()
	if err != nil || len(all) != 3 {
		t.Fatalf("AC3: entries %+v %v", all, err)
	}
	for principal, token := range map[string]string{"bob": "sdat_bob", "worker": "sdat_worker", "grok": "sdat_grok"} {
		if c, err := SignedIn("https://hub.example", principal); err != nil || c.AccessToken != token {
			t.Errorf("AC3: the entry of %s: %+v %v", principal, c, err)
		}
	}
	if c, _ := SignedIn("https://hub.example", "worker"); c.Kind != KindDevice || c.Host != "nuc-agents" {
		t.Errorf("AC3: worker's entry %+v", c)
	}
	if c, err := SignedIn("https://hub.example", ""); err != nil || c != person {
		t.Errorf("AC3: no acting principal on a host with a person's sign-in: %+v %v", c, err)
	}
	// A headless box: only worker's device grant.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := SaveCredential(Credential{Resource: res, Principal: "worker", Kind: KindDevice, Host: "build-box", AccessToken: "sdat_w", Expires: exp}); err != nil {
		t.Fatal(err)
	}
	if c, err := SignedIn("https://hub.example", ""); err != nil || c.Principal != "worker" {
		t.Errorf("AC3: no acting principal on a box with one device grant: %+v %v", c, err)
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
