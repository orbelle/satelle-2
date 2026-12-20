package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC3AHostSetsItsOwnPressureLimitInPlaceOfThePolicys(t *testing.T) {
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
	h, err := load("[driver]\nmax_parallel = 2\n")
	if err != nil || h.Driver.Pressure(25) != 25 {
		t.Fatalf("AC3: with no host pressure_limit the policy's 25 holds: %v %v", h.Driver.Pressure(25), err)
	}
	h, err = load("[driver]\npressure_limit = 40.5\n")
	if err != nil || h.Driver.Pressure(25) != 40.5 {
		t.Fatalf("AC3: the host's pressure_limit 40.5: %v %v", h.Driver.Pressure(25), err)
	}
	for _, body := range []string{"[driver]\npressure_limit = -1\n", "[driver]\npressure_limit = 101\n"} {
		if _, err := load(body); err == nil || !strings.Contains(err.Error(), "not a percentage from 0 (no limit) to 100") {
			t.Errorf("AC3: %q: %v", body, err)
		}
	}
}
