package server_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/server"
)

func footerVersion(t *testing.T, page string) string {
	t.Helper()
	_, rest, _ := strings.Cut(page, `<span class="footer-version">`)
	stamp, _, ok := strings.Cut(rest, "</span>")
	if !ok {
		t.Fatalf("the page has no footer version:\n%s", page)
	}
	return stamp
}

func TestInfoCarriesTheFootersVersionAndCommitAC3(t *testing.T) {
	const commit = "d542f57c0ffee0123456789abcdef0123456789a"
	for _, c := range []struct {
		version, commit, wantVersion, footer string
	}{
		{"2.2.107", commit, "2.2.107", "satelle-server 2.2.107 d542f57"},
		{"", commit, "dev", "satelle-server dev d542f57"},
		{"dev", "", "dev", "satelle-server dev"},
	} {
		e := newEnv(t, volume(t), func(cfg *server.Config) { cfg.Version, cfg.Commit = c.version, c.commit })
		resp, body := e.get(server.InfoPath, nil)
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("AC3: GET %s = %s %s", server.InfoPath, resp.Status, resp.Header.Get("Content-Type"))
		}
		var info server.Info
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatalf("AC3: %s: %v", body, err)
		}
		if info.Name != "satelle-server" || info.Version != c.wantVersion || info.Commit != c.commit {
			t.Errorf("AC3: %s answered %+v, want version %q commit %q", server.InfoPath, info, c.wantVersion, c.commit)
		}
		_, page := e.get("/", nil)
		footer := footerVersion(t, page)
		if footer != c.footer {
			t.Errorf("AC1: the footer shows %q, want %q", footer, c.footer)
		}
		fromInfo := info.Name + " " + info.Version
		if info.Commit != "" {
			fromInfo += " " + info.Commit[:7]
		}
		if footer != fromInfo {
			t.Errorf("AC3: the footer shows %q but %s carries %q", footer, server.InfoPath, fromInfo)
		}
	}
}

func TestTwoServersInOneProcessEachShowTheirOwnBuildAC1AC3(t *testing.T) {
	older := newEnv(t, volume(t), func(cfg *server.Config) { cfg.Version, cfg.Commit = "2.2.106", "1111111aaaaaaa" })
	newer := newEnv(t, volume(t), func(cfg *server.Config) { cfg.Version, cfg.Commit = "2.2.107", "2222222bbbbbbb" })
	for _, c := range []struct {
		e                       *env
		footer, version, commit string
	}{
		{older, "satelle-server 2.2.106 1111111", "2.2.106", "1111111aaaaaaa"},
		{newer, "satelle-server 2.2.107 2222222", "2.2.107", "2222222bbbbbbb"},
	} {
		_, page := c.e.get("/", nil)
		if got := footerVersion(t, page); got != c.footer {
			t.Errorf("AC1: the footer shows %q, want %q", got, c.footer)
		}
		_, body := c.e.get(server.InfoPath, nil)
		var info server.Info
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatalf("AC3: %s: %v", body, err)
		}
		if info.Version != c.version || info.Commit != c.commit {
			t.Errorf("AC3: %s answered %+v, want version %q commit %q", server.InfoPath, info, c.version, c.commit)
		}
	}
}

func TestConcurrentInfoRequestsAnswerTheSameBodyAC3(t *testing.T) {
	e := newEnv(t, volume(t), func(cfg *server.Config) { cfg.Version = "" })
	bodies := make([]string, 16)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			e.srv.ServeHTTP(rec, httptest.NewRequest("GET", server.InfoPath, nil))
			bodies[i] = rec.Body.String()
		})
	}
	wg.Wait()
	for _, b := range bodies {
		if b != bodies[0] || !strings.HasSuffix(b, "}\n") || strings.Count(b, "\n") != 1 {
			t.Errorf("AC3: concurrent %s answered %q and %q", server.InfoPath, b, bodies[0])
		}
	}
}
