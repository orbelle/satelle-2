package serverload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAContainerWhosePortWasTakenIsStartedAgain(t *testing.T) {
	for _, c := range []struct {
		name, fault string
		runs        int
		starts      bool
	}{
		{"taken", "listen tcp4 127.0.0.1:36106: bind: address already in use", 3, true},
		{"other", "no such image", 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			script := `#!/bin/sh
cd "$FAKE_DOCKER"
echo "$1" >> calls
[ "$1" = run ] || exit 0
[ "$(grep -c run calls)" -lt 3 ] || { echo container; exit 0; }
echo "$FAKE_FAULT" >&2
exit 125
`
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_DOCKER", dir)
			t.Setenv("FAKE_FAULT", c.fault)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			s := &Stack{stopped: make(chan struct{})}
			id, err := s.run(t.Context(), "server", "-p", "127.0.0.1::8080", "image")
			s.Close()
			if c.starts != (err == nil && id == "container") {
				t.Fatalf("run gave %q, %v", id, err)
			}
			if !c.starts && !strings.Contains(err.Error(), c.fault) {
				t.Errorf("the error %v does not say %q", err, c.fault)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			if want := strings.Repeat("run\nrm\n", c.runs); string(calls) != want {
				t.Errorf("docker was called with %q, want %q", calls, want)
			}
		})
	}
}
