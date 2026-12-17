package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAC6HostSettingsDeclareTheDriverUpdate(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".satelle"), 0o700); err != nil {
		t.Fatal(err)
	}
	if h, err := LoadHostSettings(repo); err != nil || h.Driver.Update != "" {
		t.Fatalf("AC6: with no file the driver never updates: %+v %v", h, err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, ".satelle", HostFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[driver]\nupdate = \"release\"\nupdate_every = \"5m\"\n")
	h, err := LoadHostSettings(repo)
	if err != nil || h.Driver.Update != UpdateRelease || h.Driver.Every(time.Hour) != 5*time.Minute {
		t.Fatalf("AC6: %+v %v", h, err)
	}
	write("[driver]\nupdate = \"release\"\n")
	if h, _ := LoadHostSettings(repo); h.Driver.Every(15*time.Minute) != 15*time.Minute {
		t.Fatalf("AC6: the default interval: %+v", h)
	}
	for body, want := range map[string]string{
		"[driver]\nupdate = \"nightly\"\n":                          `the only value is "release"`,
		"[driver]\nupdate = \"release\"\nupdate_every = \"soon\"\n": "not a positive duration",
		"[driver]\nupdates = \"release\"\n":                         "updates",
	} {
		write(body)
		if _, err := LoadHostSettings(repo); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AC6: %q: %v", body, err)
		}
	}
}
