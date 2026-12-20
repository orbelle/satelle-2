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

func TestAC3AHostMaxParallelLowersThePolicysLimitAndIsRefusedAboveIt(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".satelle"), 0o700); err != nil {
		t.Fatal(err)
	}
	load := func(body string) (HostSettings, error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, ".satelle", HostFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadHostSettings(repo)
	}
	h, err := load("[driver]\nupdate = \"release\"\n")
	if n, err2 := h.Driver.Sessions(3); err != nil || err2 != nil || n != 3 {
		t.Fatalf("AC3: with no host max_parallel the policy's 3 holds: %d %v %v", n, err, err2)
	}
	for body, want := range map[string]int{"[driver]\nmax_parallel = 2\n": 2, "[driver]\nmax_parallel = 0\n": 0, "[driver]\nmax_parallel = 3\n": 3} {
		h, err := load(body)
		if n, err2 := h.Driver.Sessions(3); err != nil || err2 != nil || n != want {
			t.Errorf("AC1, AC2: %q against the policy's 3: %d %v %v, want %d", body, n, err, err2, want)
		}
	}
	h, err = load("[driver]\nmax_parallel = 4\n")
	if err != nil {
		t.Fatal(err)
	}
	n, err := h.Driver.Sessions(3)
	if err == nil || n != 3 || !strings.Contains(err.Error(), "max_parallel = 4 is above the policy's [driver] max_parallel = 3") {
		t.Fatalf("AC3: a host limit of 4 above the policy's 3: %d %v", n, err)
	}
	if _, err := load("[driver]\nmax_parallel = -1\n"); err == nil || !strings.Contains(err.Error(), "not zero or more") {
		t.Fatalf("AC3: a negative host limit: %v", err)
	}
}
