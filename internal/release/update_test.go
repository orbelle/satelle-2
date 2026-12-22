package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureServer(t *testing.T, binary []byte, sums string, delay time.Duration) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	asset := Asset(Platform{"linux", "amd64"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		switch r.URL.Path {
		case "/releases/latest":
			asked.Add(1)
			http.Redirect(w, r, "/releases/tag/v2.1.7", http.StatusFound)
		case "/releases/download/v2.1.7/" + Sums:
			fmt.Fprint(w, sums)
		case "/releases/download/v2.1.7/" + asset:
			w.Write(binary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &asked
}

func TestAC3LatestFollowsTheLatestRedirect(t *testing.T) {
	srv, _ := fixtureServer(t, nil, "", 0)
	got, err := Source{Base: srv.URL + "/releases"}.Latest(context.Background())
	if err != nil || got != "2.1.7" {
		t.Fatalf("AC3: latest %q %v", got, err)
	}
	if _, err := (Source{Base: srv.URL + "/missing"}).Latest(context.Background()); err == nil {
		t.Fatal("AC3: a host with no latest release answered")
	}
}

func TestAC4FetchVerifiesAgainstTheSums(t *testing.T) {
	binary := []byte("#!/bin/sh\necho satelle\n")
	asset := Asset(Platform{"linux", "amd64"})
	good := fmt.Sprintf("%x  %s\n", sha256.Sum256(binary), asset)
	srv, _ := fixtureServer(t, binary, good, 0)
	dir := t.TempDir()
	path, sum, err := Source{Base: srv.URL + "/releases"}.Fetch(context.Background(), "2.1.7", Platform{"linux", "amd64"}, dir, ".satelle.new.")
	if err != nil || sum != fmt.Sprintf("%x", sha256.Sum256(binary)) || filepath.Dir(path) != dir {
		t.Fatalf("AC4: fetch %q %q %v", path, sum, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("AC4: the staged file is not executable: %v", err)
	}
	bad, _ := fixtureServer(t, binary, strings.Repeat("0", 64)+"  "+asset+"\n", 0)
	empty := t.TempDir()
	if _, _, err := (Source{Base: bad.URL + "/releases"}).Fetch(context.Background(), "2.1.7", Platform{"linux", "amd64"}, empty, ".x."); !errors.Is(err, ErrChecksum) {
		t.Fatalf("AC4: a mismatch: %v", err)
	}
	if _, _, err := (Source{Base: srv.URL + "/releases"}).Fetch(context.Background(), "9.9.9", Platform{"linux", "amd64"}, empty, ".x."); err == nil || !strings.Contains(err.Error(), "download of") {
		t.Fatalf("AC4: a failed download: %v", err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("AC4: a failed fetch left %v", entries)
	}
}

func TestAC5ReplaceKeepsPrevAndRollbackSwapsItBack(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "satelle")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if err := Rollback(target); err == nil {
		t.Fatal("AC5: rollback with nothing installed")
	}
	write(target, "old")
	write(filepath.Join(dir, ".new"), "new")
	prev, err := Replace(target, filepath.Join(dir, ".new"))
	if err != nil || prev != target+".prev" || read(target) != "new" || read(prev) != "old" {
		t.Fatalf("AC4: replace %q %v", prev, err)
	}
	if err := Rollback(target); err != nil || read(target) != "old" || read(target+".prev") != "new" {
		t.Fatalf("AC5: rollback %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("AC5: %v", entries)
	}
}

func TestAC7CachedWaitsAtMostTwoSecondsAndCaches(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	srv, asked := fixtureServer(t, nil, "", 0)
	src := Source{Base: srv.URL + "/releases"}
	now := time.Now()
	if c := src.Cached(context.Background(), false, now); c.Latest != "" || asked.Load() != 0 {
		t.Fatalf("AC7: a cache-only read asked the network: %+v", c)
	}
	if c := src.Cached(context.Background(), true, now); c.Latest != "2.1.7" || asked.Load() != 1 {
		t.Fatalf("AC7: first check %+v", c)
	}
	if c := src.Cached(context.Background(), true, now.Add(time.Minute)); c.Latest != "2.1.7" || asked.Load() != 1 {
		t.Fatalf("AC7: a fresh cache was not used: %+v", c)
	}
	if c := src.Cached(context.Background(), true, now.Add(2*CheckAge)); c.Latest != "2.1.7" || asked.Load() != 2 {
		t.Fatalf("AC7: a stale cache was not refreshed: %+v", c)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	slow, arrived := silentServer(t)
	slowSrc := Source{Base: slow.URL + "/releases"}
	if c := slowSrc.Cached(context.Background(), true, time.Now()); c.Error == "" || c.Latest != "" || arrived.Load() != 1 {
		t.Fatalf("AC7: a host that does not answer did not fail the check (asked %d times): %+v", arrived.Load(), c)
	}
	if c := slowSrc.Cached(context.Background(), true, time.Now()); c.Error == "" || arrived.Load() != 1 {
		t.Fatalf("AC7: a failed check was not cached (asked %d times): %+v", arrived.Load(), c)
	}
}

func silentServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var arrived atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived.Add(1)
		select {
		case <-time.After(time.Minute):
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &arrived
}

func TestAC2FetchAssetVerifiesTheInstallerAndSaysWhenItIsNotListed(t *testing.T) {
	installer := []byte("#!/bin/sh\nexit 0\n")
	asset := Installer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/download/v2.1.7/" + Sums:
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(installer), asset)
		case "/releases/download/v2.1.7/" + asset:
			w.Write(installer)
		case "/old/download/v2.1.7/" + Sums:
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(installer), Asset(Platform{"linux", "amd64"}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	path, sum, err := Source{Base: srv.URL + "/releases"}.FetchAsset(context.Background(), "2.1.7", asset, dir, ".installer.new.")
	if err != nil || sum != fmt.Sprintf("%x", sha256.Sum256(installer)) {
		t.Fatalf("AC2: fetch installer %q %q %v", path, sum, err)
	}
	if data, _ := os.ReadFile(path); string(data) != string(installer) {
		t.Fatalf("AC2: staged installer %q", data)
	}
	empty := t.TempDir()
	if _, _, err := (Source{Base: srv.URL + "/old"}).FetchAsset(context.Background(), "2.1.7", asset, empty, ".x."); !errors.Is(err, ErrNotListed) {
		t.Fatalf("AC2: a release without the installer: %v", err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("AC2: an unlisted installer left %v", entries)
	}
}
