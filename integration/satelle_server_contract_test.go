package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAC1SatelleServerBuildsAndNamesItself(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "satelle-server")
	build := toolchainCommand("go", "build", "-o", bin, "./cmd/satelle-server")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC1: go build ./cmd/satelle-server: %v\n%s", err, out)
	}
	out, err := fixtureCommand(t, bin, "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "satelle-server version ") {
		t.Errorf("AC1: satelle-server version printed %q (%v)", out, err)
	}
	usage, _ := fixtureCommand(t, bin).CombinedOutput()
	for _, want := range []string{
		"usage: satelle-server serve", "SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_OIDC_ISSUER",
		"SATELLE_SERVER_OIDC_CLIENT_ID", "SATELLE_SERVER_OIDC_CLIENT_SECRET", "SATELLE_SERVER_OIDC_NAMESPACE",
		"SATELLE_SERVER_OWNER_EMAIL", "SATELLE_SERVER_OWNER_PRINCIPAL", "SATELLE_SERVER_DATABASE_URL", "SATELLE_SERVER_SITE_URL", "SATELLE_SERVER_HUB_URL",
	} {
		if !strings.Contains(string(usage), want) {
			t.Errorf("AC1: usage lacks %q:\n%s", want, usage)
		}
	}
}
