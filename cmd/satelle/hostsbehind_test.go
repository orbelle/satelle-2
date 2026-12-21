package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/release"
)

func TestAC3StatusNamesEachHostWhoseDriverOrHooksAreBehindTheLatestRelease(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	release.NewSource().Record("2.2.237", time.Now())
	now := time.Now().UnixMilli()
	s := &factory.State{Drivers: map[string]*factory.DriverReport{
		"home":  {Host: "home", Version: "2.2.232", Hooks: "2.2.79-dev", At: now},
		"nuc":   {Host: "nuc", Version: "2.2.237", Hooks: "2.2.237", At: now},
		"dev":   {Host: "dev", Version: "2.2.240-dev", At: now},
		"gone":  {Host: "gone", Version: "2.2.1", At: now - factory.HostLive.Milliseconds()},
		"blank": {Host: "blank", Version: "2.2.237", Hooks: "unknown", At: now},
	}}
	var out bytes.Buffer
	if err := printHostsBehind(&out, s); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("AC3: want three lines (blank's hooks, home's driver and hooks):\n%s", out.String())
	}
	for _, want := range []string{"Host home is behind: its satelle serve runs 2.2.232, the factory's latest release is 2.2.237; repair on home: satelle update",
		"Host home is behind: its hooks run satelle 2.2.79-dev, the factory's latest release is 2.2.237; repair on home: satelle update, then restart its satelle serve",
		"Host blank is behind: its hooks run satelle a build that printed no version"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("AC3: status does not say %q:\n%s", want, out.String())
		}
	}
	for _, host := range []string{"nuc", "dev", "gone"} {
		if strings.Contains(out.String(), "Host "+host+" ") {
			t.Fatalf("AC3: %s is named though it is current or lapsed:\n%s", host, out.String())
		}
	}
	if got := hostsBehindLines(s.HostBuilds(now), ""); got != nil {
		t.Fatalf("AC3: with no release known status named hosts: %v", got)
	}
}

func TestAC4ADownloadedBuildFailingItsSelfTestLeavesTheInstalledBuild(t *testing.T) {
	broken := []byte("#!/bin/sh\necho broken >&2\nexit 1\n")
	sum := sha256.Sum256(broken)
	asset := release.Asset(hostPlatform())
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v2.9.9", http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v2.9.9/"+release.Sums, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n"))
	})
	mux.HandleFunc("/releases/download/v2.9.9/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(broken) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv(release.BaseEnv, srv.URL+"/releases")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	if err := os.WriteFile(bin, []byte("installed build"), 0o755); err != nil {
		t.Fatal(err)
	}
	from, to, err := driverUpdate(context.Background(), bin)
	if err == nil || !strings.Contains(err.Error(), "self-test failed") || from != Version || to != "2.9.9" {
		t.Fatalf("AC4: driverUpdate = %q, %q, %v", from, to, err)
	}
	got, rerr := os.ReadFile(bin)
	if rerr != nil || string(got) != "installed build" {
		t.Fatalf("AC4: the installed build changed: %q %v", got, rerr)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("AC4: the failed update left files beside the build: %v", entries)
	}
}
