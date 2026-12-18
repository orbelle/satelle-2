package server_test

import (
	"encoding/json"
	"strings"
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
