package site_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/site"
)

func TestPageRenderCheck(t *testing.T) {
	h := newSite(t)
	for _, p := range site.Paths() {
		rec := get(t, h, p, nil)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
			t.Errorf("AC1: GET %s = %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		for _, want := range []string{"<main", "</main>", "</html>", "9.9.9-test"} {
			if !strings.Contains(body, want) {
				t.Errorf("AC1: %s rendered without %q", p, want)
			}
		}
		if strings.Contains(body, "<no value>") || strings.Contains(body, "%!") {
			t.Errorf("AC1: %s rendered a missing value", p)
		}
	}
}

func TestReleaseAC2SiteHealthzAnswers200NamingItsCommitAndMachine(t *testing.T) {
	commit := "c0ffee1234567890c0ffee1234567890c0ffee12"
	h, err := site.New(site.Config{Server: testServer, Version: "2.2.7", Commit: commit, Machine: " 148e0d4a \n"})
	if err != nil {
		t.Fatal(err)
	}
	rec := get(t, h, site.HealthzPath, nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("AC2: /healthz = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"))
	}
	var got server.Healthz
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("AC2: /healthz is not the healthz validate-release reads: %v", err)
	}
	if got.Status != "ok" || got.Name != "satelle-site" || got.Version != "2.2.7" || got.Commit != commit || got.Machine != "148e0d4a" {
		t.Errorf("AC2: /healthz = %+v", got)
	}
	if site.HealthzPath != server.HealthzPath || site.MachineSetting != server.MachineSetting {
		t.Errorf("AC2: the site's healthz path %q and machine setting %q differ from the server's %q and %q", site.HealthzPath, site.MachineSetting, server.HealthzPath, server.MachineSetting)
	}
}

func TestReleaseAC2SiteHealthzServesConcurrentRequestsWithoutSharingWrites(t *testing.T) {
	commit := "c0ffee1234567890c0ffee1234567890c0ffee12"
	h, err := site.New(site.Config{Server: testServer, Version: "2.2.107", Commit: commit, Machine: "e784079b449483"})
	if err != nil {
		t.Fatal(err)
	}
	want := get(t, h, site.HealthzPath, nil).Body.String()
	if !strings.HasSuffix(want, "}\n") || strings.Count(want, "\n") != 1 {
		t.Fatalf("AC2: /healthz body %q is not one JSON line", want)
	}
	var wg sync.WaitGroup
	bodies := make([]string, 32)
	for i := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, site.HealthzPath, nil))
			bodies[i] = rec.Body.String()
		}()
	}
	wg.Wait()
	for i, got := range bodies {
		if got != want {
			t.Errorf("AC2: concurrent /healthz %d = %q, want %q", i, got, want)
		}
	}
}
