//go:build !race

package integration

import (
	"github.com/orbelle/satelle/v2/internal/testutil"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A successful hook whose descendant outlives it must not hold the shim: its
// output arrives and the shim returns inside the budget.
func TestShimIsNotHeldByADescendantOfASuccessfulHook(t *testing.T) {
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout utility")
	}
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	assertShimBoundInsideHarnessBudget(t, c.root, "PreToolUse")
	bin := filepath.Join(testutil.TempDir(t), "satelle")
	if err := writeLocked(bin, []byte("#!/bin/sh\nsleep 30 &\necho '{\"ok\":true}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+bin)
	if strings.TrimSpace(out) != "{\"ok\":true}" || time.Since(start) > 10*time.Second {
		t.Fatalf("output %q after %v", out, time.Since(start))
	}
}
