//go:build linux || darwin

package gate

import (
	"context"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestStartedShellOwnsNoWaitDecision(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct {
		command, result string
		exit            int
	}{
		{"echo SATELLE-WAIT busy; kill -TERM $$", "reject", -1},
		{"sleep 5 & exit 0", "pass", 0}, // child inherits the output pipe
	} {
		c := check{command: tt.command, timeout: 4 * time.Second}
		r := factory.CheckResult{Gate: "test", Result: "pass"}
		c.runCommand(t.Context(), dir, "", nil, &r, nil)
		if r.Result != tt.result || r.Exit != tt.exit {
			t.Errorf("%s: %+v", tt.command, r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := check{command: "exit 1", timeout: time.Second}
	r := factory.CheckResult{Gate: "test", Result: "pass"}
	c.runCommand(ctx, dir, "", nil, &r, nil)
	if r.Result != "wait" {
		t.Fatalf("host cancellation: %+v", r)
	}
}
