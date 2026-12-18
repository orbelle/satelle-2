package web

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/web/assets"
)

func footerOf(t *testing.T, name, body string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<footer class="site-footer">`)
	footer, _, closed := strings.Cut(rest, "</footer>")
	if !ok || !closed {
		t.Fatalf("%s has no footer:\n%s", name, body)
	}
	return footer
}

func withBuild(t *testing.T, b Build) {
	t.Helper()
	before := CurrentBuild()
	SetBuild(b)
	t.Cleanup(func() { SetBuild(before) })
}

func TestEveryPageFooterShowsTheServerVersionAndShortCommitAC1AC4(t *testing.T) {
	withBuild(t, Build{Version: "2.2.107", Commit: "d542f57c0ffee0123456789abcdef0123456789a"})
	want := `<span class="footer-version">satelle-server 2.2.107 d542f57</span>`
	for _, p := range renderEveryPage(t) {
		if footer := footerOf(t, p.name, p.body); !strings.Contains(footer, want) {
			t.Errorf("AC1: %s footer lacks %q:\n%s", p.name, want, footer)
		}
	}
}

func TestTheFooterStampIsInTheMutedColourAC1(t *testing.T) {
	rec := httptest.NewRecorder()
	Static().ServeHTTP(rec, httptest.NewRequest("GET", assets.Path("css/footer.css"), nil))
	if rec.Code != 200 {
		t.Fatalf("the footer stylesheet = %d", rec.Code)
	}
	footer := rules(regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(rec.Body.String(), ""))
	if got := footer[".site-footer"]["color"]; got != "var(--muted)" {
		t.Errorf("AC1: the footer's colour is %q, not var(--muted)", got)
	}
	for _, css := range []map[string]map[string]string{footer, rules(stylesheet(t))} {
		for sel, decls := range css {
			if _, ok := decls["color"]; ok && strings.Contains(sel, "footer-version") {
				t.Errorf("AC1: %s gives the version stamp its own colour %q", sel, decls["color"])
			}
		}
	}
}

func TestADevBuildsFooterShowsDevAndTheCommitWhenKnownAC2AC4(t *testing.T) {
	for _, c := range []struct {
		build Build
		want  string
	}{
		{Build{Commit: "abc1234def5678"}, "satelle-server dev abc1234"},
		{Build{Version: DevVersion, Commit: "abc1234def5678"}, "satelle-server dev abc1234"},
		{Build{Version: DevVersion}, "satelle-server dev"},
		{Build{}, "satelle-server dev"},
	} {
		withBuild(t, c.build)
		for _, p := range renderEveryPage(t) {
			footer := footerOf(t, p.name, p.body)
			if !strings.Contains(footer, `<span class="footer-version">`+c.want+`</span>`) {
				t.Errorf("AC2: %+v: %s footer lacks %q:\n%s", c.build, p.name, c.want, footer)
			}
			if strings.Contains(footer, `<span class="footer-version"></span>`) || strings.Contains(footer, "satelle-server  ") {
				t.Errorf("AC2: %+v: %s footer shows an empty value:\n%s", c.build, p.name, footer)
			}
		}
	}
}
