package replica

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func joinedWithSetting(t *testing.T, line string) string {
	t.Helper()
	f, srv, _ := newHub(t)
	token, err := hub.AddToken(f, "bob", "agent")
	check(t, err)
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, Join(t.Context(), dir, srv.URL, token))
	if line != "" {
		settings := filepath.Join(filepath.Dir(dir), "hub.local.toml")
		b, err := os.ReadFile(settings)
		check(t, err)
		check(t, os.WriteFile(settings, append(b, line+"\n"...), 0o600))
	}
	return dir
}

func TestAC2AJoinedReplicaWaitsOnItsHubForTheTimeoutHubLocalTomlNames(t *testing.T) {
	s, err := Open(joinedWithSetting(t, `timeout = "5m"`))
	check(t, err)
	if s.Timeout != 5*time.Minute {
		t.Fatalf("AC2: timeout = \"5m\" opens a replica waiting %s on its hub, want 5m0s", s.Timeout)
	}
	s, err = Open(joinedWithSetting(t, ""))
	check(t, err)
	if s.Timeout != DefaultTimeout {
		t.Fatalf("AC2: without a timeout the replica waits %s on its hub, want %s", s.Timeout, DefaultTimeout)
	}
	for _, bad := range []string{`timeout = "soon"`, `timeout = "-1s"`} {
		if _, err := Open(joinedWithSetting(t, bad)); err == nil || !strings.Contains(err.Error(), "not a positive duration") {
			t.Fatalf("AC2: %s opens with %v, want a refusal naming a positive duration", bad, err)
		}
	}
}
