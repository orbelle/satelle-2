package gate

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2ACheckRunsInItsOwnGroupAndEndsItWhenItEnds(t *testing.T) {
	own := syscall.Getpgrp()
	for _, tt := range []struct {
		name, tail, result string
		timeout            time.Duration
	}{
		{"passes", "exit 0", "pass", 10 * time.Second},
		{"fails", "exit 1", "reject", 10 * time.Second},
		{"times out", "sleep 30", "reject", time.Second},
	} {
		dir := t.TempDir()
		pids := filepath.Join(dir, "pids")
		c := check{command: `(trap '' TERM; sleep 60) & echo "$(cut -d' ' -f5 /proc/$$/stat) $$ $!" > ` + pids + "; " + tt.tail, timeout: tt.timeout}
		r := factory.CheckResult{Gate: "unit", Result: "pass"}
		c.runCommand(t.Context(), dir, "", nil, &r, nil)
		if r.Result != tt.result {
			t.Fatalf("AC2 %s: %+v", tt.name, r)
		}
		got := readPids(t, pids)
		if len(got) != 3 || got[0] != got[1] || got[0] == own {
			t.Fatalf("AC2 %s: the check shell does not lead a group of its own: pgrp %d shell %d (ours %d)", tt.name, got[0], got[1], own)
		}
		waitGone(t, "AC2 "+tt.name, got[1], got[2])
	}
}
