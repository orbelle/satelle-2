//go:build !race

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/tui"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAC1AC4StatusComparesTheDriverWithTheLatestPublishedRelease(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "/releases/tag/v2.0.5", http.StatusFound)
	}))
	defer srv.Close()
	b := newBuildRepos(t, "")
	header := func() (frame.Frame, string) {
		t.Helper()
		fr, err := monitorFrame(b.state(), b.project(), "")
		if err != nil {
			t.Fatal(err)
		}
		lines := tui.Render(fr, tui.View{}, 200, 0)
		if len(lines) < 2 {
			t.Fatalf("no header: %q", lines)
		}
		return fr, lines[1]
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, os.Getpid())
	start := time.Now()
	refreshLatest(context.Background(), b.project())
	fr, line := header()
	if took := time.Since(start); took > time.Second {
		t.Fatalf("AC4: status waited %s with no network", took)
	}
	if want := fmt.Sprintf("driver 2.0.1 %.7s dev build (running)  latest release unknown", b.commits[2]); !strings.HasPrefix(line, want) {
		t.Fatalf("AC4: header %q, want %q", line, want)
	}
	if fr.Driver.Build != "dev" || fr.Driver.Latest != "" || fr.Driver.LatestWhy == "" {
		t.Fatalf("AC4: %+v", fr.Driver)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, srv.URL+"/releases")
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, 1<<30)
	refreshLatest(context.Background(), b.project())
	if n := asked.Load(); n != 0 {
		t.Fatalf("AC1: with no live driver status asked for the latest release %d times", n)
	}
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, os.Getpid())
	refreshLatest(context.Background(), b.project())
	fr, line = header()
	if want := fmt.Sprintf("driver 2.0.1 %.7s dev build (running)  4 releases behind release 2.0.5", b.commits[2]); !strings.HasPrefix(line, want) {
		t.Fatalf("AC1: header %q, want %q", line, want)
	}
	data, _ := json.Marshal(fr)
	for _, want := range []string{`"build":"dev"`, `"latest":"2.0.5"`, `"releases_behind":4`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("AC1: status --json lacks %s: %s", want, data)
		}
	}

	b.runtimeOf(driver.Build{Version: "2.0.5", Commit: b.commits[2], Kind: "release"}, os.Getpid())
	if _, line = header(); !strings.HasPrefix(line, fmt.Sprintf("driver 2.0.5 %.7s release build (running)  latest release 2.0.5", b.commits[2])) {
		t.Fatalf("AC1: a current release build: %q", line)
	}
}
