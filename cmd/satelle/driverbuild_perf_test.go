//go:build perf

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/internal/perf"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/tui"
)

func TestAC4StatusDoesNotWaitWithNoNetwork(t *testing.T) {
	b := newBuildRepos(t, "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, os.Getpid())
	start := time.Now()
	refreshLatest(context.Background(), b.project())
	fr, err := monitorFrame(b.state(), b.project(), "")
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if lines := tui.Status(fr, 200); len(lines) < 2 || !strings.Contains(lines[1], "latest release unknown") {
		t.Fatalf("AC4: header %q", lines)
	}
	perf.ReportDuration(t, "status-with-no-network", took, 3, time.Second)
}
