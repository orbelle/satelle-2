package assets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestHashedNamesAndCache is AC7: every static file is served from /static/
// under a name that carries the hash of the bytes served, with a long,
// immutable cache lifetime and nosniff; the unhashed name is not served.
func TestHashedNamesAndCache(t *testing.T) {
	h := Handler()
	for _, name := range []string{"css/tokens.css", "css/page.css", "css/header.css", "css/footer.css", "css/pages.css", "js/site.js", "favicon.svg", "fonts/space-grotesk-latin.woff2"} {
		p := Path(name)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 {
			t.Fatalf("AC7: GET %s = %d", p, rec.Code)
		}
		sum := sha256.Sum256(rec.Body.Bytes())
		if !strings.Contains(p, "."+hex.EncodeToString(sum[:5])+".") {
			t.Errorf("AC7: %s does not carry the hash of its content", p)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("AC7: %s Cache-Control %q", p, got)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Type") == "" {
			t.Errorf("AC7: %s headers %v", p, rec.Header())
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", Prefix+name, nil))
		if rec.Code != 404 {
			t.Errorf("AC7: the unhashed %s answered %d", name, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", Path("css/page.css"), nil))
	if rec.Code != 405 {
		t.Errorf("AC7: POST a static file = %d", rec.Code)
	}
}

// TestTokens is AC7: the 1.x design tokens live here: the self-hosted
// Space Grotesk face, the light palette and the dark one; the font is named
// by its hashed path, so a stylesheet never names a stale file.
func TestTokens(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", Path("css/tokens.css"), nil))
	css := rec.Body.String()
	for _, want := range []string{
		`font-family: "Space Grotesk"`,
		`url("` + Path("fonts/space-grotesk-latin.woff2") + `")`,
		"--accent: #2f6f4f;", "--bg: #fbfbfa;", "--ink: #16181d;",
		`[data-theme="dark"]`, "--accent: #5fae86;", "--bg: #0e1013;",
		"--content-max: 1600px;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("AC7: tokens.css lacks %q", want)
		}
	}
	for _, m := range regexp.MustCompile(`url\("([^"]+)"\)`).FindAllStringSubmatch(css, -1) {
		if _, ok := served[m[1]]; !ok {
			t.Errorf("AC7: tokens.css names %s, which is not served", m[1])
		}
	}
}

// TestPartials is AC7: a page parsed with Page renders the shared head
// (every stylesheet and the script at their hashed paths), header (the
// brand and the given nav) and footer (source link and version).
func TestPartials(t *testing.T) {
	p := Page("t", `{{template "head" .Layout}}<body>{{template "header" .Layout}}<main>x</main>{{template "footer" .Layout}}</body></html>`)
	var b bytes.Buffer
	err := p.Execute(&b, map[string]any{"Layout": Layout{
		Title: "T <1>", Home: "/", Version: "1.2.3", Styles: []string{"css/pages.css"},
		Nav: []Link{{Href: "/a", Label: "A", Active: true}, {Href: "/b", Label: "B"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"<title>T &lt;1&gt;</title>",
		`href="` + Path("css/tokens.css") + `"`, `href="` + Path("css/page.css") + `"`,
		`href="` + Path("css/header.css") + `"`, `href="` + Path("css/footer.css") + `"`,
		`<link rel="stylesheet" href="` + Path("css/pages.css") + `">`,
		`<script src="` + Path("js/site.js") + `"></script>`,
		`<header class="site-header">`, `<a class="brand" href="/" aria-label="satelle, home">`,
		`<a href="/a" class="active" aria-current="page">A</a>`, `<a href="/b">B</a>`,
		`<footer class="site-footer">`, `href="` + Repository + `"`, "v1.2.3",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC7: page lacks %q:\n%s", want, out)
		}
	}
}

func TestTheAccountWithoutAnEmailShowsTheNameAC4(t *testing.T) {
	p := Page("t", `{{template "header" .}}`)
	for _, c := range []struct{ name, email, letter string }{{"bob", "bob@example.com", "B"}, {"élodie", "", "É"}} {
		var b bytes.Buffer
		if err := p.Execute(&b, Layout{Account: &Account{Name: c.name, Email: c.email}}); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		if !strings.Contains(out, `aria-label="Account of `+c.name+`">`+c.letter+`</button>`) || !strings.Contains(out, `<p class="account-name">`+c.name+`</p>`) {
			t.Errorf("AC4: the account of %s:\n%s", c.name, out)
		}
		if got := strings.Contains(out, `<p class="account-email">`); got != (c.email != "") {
			t.Errorf("AC4: the account of %s shows an email: %t", c.name, got)
		}
	}
}
