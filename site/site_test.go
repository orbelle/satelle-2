package site_test

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/site"
	"github.com/orbelle/satelle/v2/web/assets"
)

const testServer = "http://127.0.0.1:27652"

func newSite(t *testing.T) http.Handler {
	t.Helper()
	h, err := site.New(site.Config{Server: testServer, Version: "9.9.9-test"})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustContain(t *testing.T, ac, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s: page lacks %q", ac, w)
		}
	}
}

// TestLanding is AC2: / says what Satelle does (gates and the ledger, Jidoka
// and Kaikaku), shows the install command with a copy button and the MCP
// URL <server>/mcp, and links Product, Docs, GitHub and Sign in
// (<server>/sign-in).
func TestLanding(t *testing.T) {
	rec := get(t, newSite(t), "/", nil)
	if rec.Code != 200 {
		t.Fatalf("AC2: GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, "AC2", body,
		"gates", "ledger", "Jidoka", "Kaikaku",
		`<code id="install">`+html.EscapeString(site.InstallCommand)+`</code>`,
		`data-copy="install"`,
		`<code id="mcp">`+testServer+`/mcp</code>`,
		`href="/product"`, `href="/docs"`, `href="`+site.Repository+`"`,
		`href="`+testServer+`/sign-in"`, ">Sign in<", ">GitHub<", ">Product<", ">Docs<",
	)
}

// TestServerURLRule is AC2: SATELLE_SITE_SERVER_URL is checked by
// server.Base's rule (the same accept, the same origin out), and each
// refusal names the setting.
func TestServerURLRule(t *testing.T) {
	cases := []struct {
		name, raw, want string // want "" is a refusal
	}{
		{"https origin", "https://app.satelle.dev", "https://app.satelle.dev"},
		{"trailing slash stripped", "https://app.satelle.dev/", "https://app.satelle.dev"},
		{"port kept", "https://app.satelle.dev:8443", "https://app.satelle.dev:8443"},
		{"http on a loopback IP", "http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"http on IPv6 loopback", "http://[::1]:8080", "http://[::1]:8080"},
		{"missing", "", ""},
		{"blank", "   ", ""},
		{"userinfo", "https://user:pw@app.satelle.dev", ""},
		{"user only", "https://user@app.satelle.dev", ""},
		{"path", "https://app.satelle.dev/app", ""},
		{"query", "https://app.satelle.dev?x=1", ""},
		{"fragment", "https://app.satelle.dev#top", ""},
		{"http not loopback", "http://app.satelle.dev", ""},
		{"http localhost name", "http://localhost:8080", ""},
		{"other scheme", "ftp://app.satelle.dev", ""},
		{"no scheme", "app.satelle.dev", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := site.ServerURL(c.raw)
			base, baseErr := server.Base(c.raw)
			if c.want == "" {
				if err == nil {
					t.Fatalf("AC2: %q accepted as %q", c.raw, got)
				}
				if !strings.Contains(err.Error(), site.ServerSetting) {
					t.Errorf("AC2: refusal does not name %s: %v", site.ServerSetting, err)
				}
				if strings.TrimSpace(c.raw) != "" && baseErr == nil {
					t.Errorf("AC2: server.Base accepts %q; the rules differ", c.raw)
				}
				if _, err := site.New(site.Config{Server: c.raw}); err == nil || !strings.Contains(err.Error(), site.ServerSetting) {
					t.Errorf("AC2: site.New with %q: %v", c.raw, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("AC2: ServerURL(%q) = %q, %v; want %q", c.raw, got, err, c.want)
			}
			if baseErr != nil || base != got {
				t.Errorf("AC2: server.Base(%q) = %q, %v; the rules differ", c.raw, base, baseErr)
			}
		})
	}
}

// TestProduct is AC3: /product describes members, workflows, stations and
// gates, the ledger, the Andon cord, and satelle tui as the local activity
// view with the web for lists and history.
func TestProduct(t *testing.T) {
	rec := get(t, newSite(t), "/product", nil)
	if rec.Code != 200 {
		t.Fatalf("AC3: GET /product = %d", rec.Code)
	}
	mustContain(t, "AC3", rec.Body.String(),
		"<h2>Members</h2>", "<h2>Workflows</h2>", "<h2>Stations and gates</h2>", "<h2>The ledger</h2>",
		"<h2>The Andon cord</h2>", "<code>satelle tui</code> is the local view of activity",
		"long story lists", "ledger history",
	)
}

var helpBlock = regexp.MustCompile(`(?s)<pre class="help">(.*?)</pre>`)

// TestDocs is AC4: /docs lists every satelle help topic, /docs/<topic>
// equals the help text of this build (what satelle help TOPIC prints, read
// from the same embedded help/topics), and the pages link the repository's
// RUN.md, HOSTING.md and SPEC.md. It compares against help at run time, so
// another story's change to a topic changes both sides and cannot fail it.
func TestDocs(t *testing.T) {
	h := newSite(t)
	rec := get(t, h, "/docs", nil)
	if rec.Code != 200 {
		t.Fatalf("AC4: GET /docs = %d", rec.Code)
	}
	docs := rec.Body.String()
	repoLinks := []string{`href="` + site.DocsURL + `RUN.md"`, `href="` + site.DocsURL + `HOSTING.md"`, `href="` + site.DocsURL + `SPEC.md"`}
	mustContain(t, "AC4", docs, repoLinks...)
	if len(site.Topics()) != len(help.Order) {
		t.Fatalf("AC4: the site has %d topics, satelle help has %d", len(site.Topics()), len(help.Order))
	}
	for _, name := range help.Order {
		want, _ := help.Lookup(name)
		mustContain(t, "AC4", docs, `href="/docs/`+name+`"`, html.EscapeString(want.Summary))
		rec := get(t, h, "/docs/"+name, nil)
		if rec.Code != 200 {
			t.Errorf("AC4: GET /docs/%s = %d", name, rec.Code)
			continue
		}
		m := helpBlock.FindStringSubmatch(rec.Body.String())
		if m == nil {
			t.Errorf("AC4: /docs/%s has no help block", name)
			continue
		}
		if got := html.UnescapeString(m[1]); got != want.Body {
			t.Errorf("AC4: /docs/%s differs from satelle help %s", name, name)
		}
		mustContain(t, "AC4 /docs/"+name, rec.Body.String(), repoLinks...)
	}
	if rec := get(t, h, "/docs/nope", nil); rec.Code != 404 {
		t.Errorf("AC4: GET /docs/nope = %d, want 404", rec.Code)
	}
}

// TestOneHelpSource is AC4: the site holds no copy of the help text. No
// file in site/ (or under it) is generated or carries a go:generate step,
// and site.Topics is help.Topics, topic for topic, so a change to a help
// topic needs no regeneration here.
func TestOneHelpSource(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, mark := range []string{"Code generated", "go:generate"} {
			if strings.Contains(string(src), mark) {
				t.Errorf("AC4: site/%s holds %q: the help text must have one source, help/topics", path, mark)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, want := site.Topics(), help.Topics()
	if len(got) != len(want) {
		t.Fatalf("AC4: the site has %d topics, satelle help has %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("AC4: topic %d is %q on the site, %q in satelle help", i, got[i].Name, want[i].Name)
		}
	}
}

// TestHelpCommandText is AC4: the text a topic page shows is what the
// satelle CLI prints for satelle help TOPIC (help.Lookup's Body, printed
// as is by cmd/satelle's helpCommand).
func TestHelpCommandText(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "cmd", "satelle", "kernel.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "topic, ok := help.Lookup(topics[0])") || !strings.Contains(string(src), "fmt.Print(topic.Body)") {
		t.Fatal("AC4: satelle help TOPIC no longer prints help.Lookup's Body; the site must render what it prints")
	}
}

// TestNoCookiesSameForAll is AC5: no response sets a cookie, and a request
// with cookies, credentials or another client gets the same bytes as one
// without; the site's code never reads or writes a cookie.
func TestNoCookiesSameForAll(t *testing.T) {
	h := newSite(t)
	paths := append(site.Paths(), "/healthz", "/missing", assets.Path("css/page.css"))
	for _, p := range paths {
		plain := get(t, h, p, nil)
		asked := get(t, h, p, http.Header{
			"Cookie":          {"satelle_session=abc; other=1"},
			"Authorization":   {"Bearer xyz"},
			"User-Agent":      {"another-client/1.0"},
			"Accept-Language": {"fr"},
			"X-Forwarded-For": {"203.0.113.9"},
		})
		for _, rec := range []*httptest.ResponseRecorder{plain, asked} {
			if v := rec.Header().Values("Set-Cookie"); len(v) != 0 {
				t.Errorf("AC5: %s sets a cookie: %v", p, v)
			}
		}
		if plain.Code != asked.Code || plain.Body.String() != asked.Body.String() {
			t.Errorf("AC5: %s differs by who asks", p)
		}
		if plain.Header().Get("Vary") != "" {
			t.Errorf("AC5: %s varies by %q", p, plain.Header().Get("Vary"))
		}
	}
	for _, dir := range []string{".", filepath.Join("..", "web", "assets"), filepath.Join("..", "cmd", "satelle-site")} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, banned := range []string{".Cookie(", ".Cookies(", ".AddCookie(", "SetCookie", "http.Cookie", `"Cookie"`, `"Set-Cookie"`} {
				if strings.Contains(string(src), banned) {
					t.Errorf("AC5: %s mentions %s", f, banned)
				}
			}
		}
	}
}

var resourceRef = regexp.MustCompile(`(?i)<(?:link|script|img|iframe|source|video|audio|embed|object)\b[^>]*\b(?:src|href|data)="([^"]*)"`)
var cssURL = regexp.MustCompile(`url\(\s*["']?([^"')]+)`)

// TestSecurityAndNoScript is AC6: every page and file sends nosniff and a
// CSP that allows only same-origin scripts, styles, fonts and images with
// frame-ancestors 'none'; no page or stylesheet loads a third-party
// resource; and every page reads fully with JavaScript off (all text is in
// the HTML; only the copy buttons and the theme toggle wait for script).
func TestSecurityAndNoScript(t *testing.T) {
	h := newSite(t)
	paths := append(site.Paths(), "/missing", "/healthz")
	paths = append(paths, assets.Paths()...)
	for _, p := range paths {
		rec := get(t, h, p, nil)
		hd := rec.Header()
		if hd.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("AC6: %s lacks nosniff", p)
		}
		csp := hd.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "font-src 'self'", "img-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("AC6: %s CSP %q lacks %q", p, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "http") || strings.Contains(csp, "*") {
			t.Errorf("AC6: %s CSP allows more than the same origin: %q", p, csp)
		}
		body := rec.Body.String()
		var refs []string
		for _, m := range resourceRef.FindAllStringSubmatch(body, -1) {
			refs = append(refs, m[1])
		}
		if strings.HasSuffix(p, ".css") {
			for _, m := range cssURL.FindAllStringSubmatch(body, -1) {
				refs = append(refs, m[1])
			}
			if strings.Contains(body, "@import") {
				t.Errorf("AC6: %s imports another sheet", p)
			}
		}
		for _, ref := range refs {
			if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
				t.Errorf("AC6: %s loads %q, not a same-origin path", p, ref)
			}
		}
		if !strings.HasPrefix(hd.Get("Content-Type"), "text/html") {
			continue
		}
		if strings.Contains(body, "<script>") || regexp.MustCompile(`\son[a-z]+=`).MatchString(body) || strings.Contains(body, "javascript:") {
			t.Errorf("AC6: %s has inline script", p)
		}
		if strings.Contains(body, "<noscript") {
			t.Errorf("AC6: %s needs a noscript fallback", p)
		}
		// With script off, only the copy buttons and the theme toggle stay
		// hidden; no content is.
		for _, m := range regexp.MustCompile(`<[^>]*\shidden[\s>][^>]*>?`).FindAllString(body, -1) {
			if !strings.Contains(m, "data-copy=") && !strings.Contains(m, "data-theme-toggle") {
				t.Errorf("AC6: %s hides %q until script runs", p, m)
			}
		}
	}
	// The landing's text is in the HTML: the commands read without script.
	body := get(t, h, "/", nil).Body.String()
	mustContain(t, "AC6", body, html.EscapeString(site.InstallCommand), testServer+"/mcp")
}

var linkRef = regexp.MustCompile(`(?i)\b(?:href|src)="([^"]*)"`)

// TestLinkCheck is AC8: crawling the site in process from / (pages,
// stylesheets and the files they name), no internal link is broken.
func TestLinkCheck(t *testing.T) {
	ts := httptest.NewServer(newSite(t))
	defer ts.Close()
	seen := map[string]bool{}
	queue := []string{"/"}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("AC8: broken internal link %s: %d", p, resp.StatusCode)
			continue
		}
		body := string(raw)
		var refs []string
		for _, m := range linkRef.FindAllStringSubmatch(body, -1) {
			refs = append(refs, html.UnescapeString(m[1]))
		}
		if strings.HasSuffix(p, ".css") {
			for _, m := range cssURL.FindAllStringSubmatch(body, -1) {
				refs = append(refs, m[1])
			}
		}
		for _, ref := range refs {
			u, err := url.Parse(ref)
			if err != nil {
				t.Errorf("AC8: %s links %q: %v", p, ref, err)
				continue
			}
			if u.Scheme != "" || u.Host != "" {
				continue // external: GitHub, the server
			}
			target := u.Path
			if !strings.HasPrefix(target, "/") {
				target = "/" + target
			}
			queue = append(queue, target)
		}
	}
	for _, p := range site.Paths() {
		if !seen[p] {
			t.Errorf("AC8: %s is not reachable from /", p)
		}
	}
	if len(seen) < len(site.Paths())+4 {
		t.Errorf("AC8: crawled only %d paths", len(seen))
	}
}

// TestHealthzAndMethods is AC1: GET /healthz answers 200; the pages answer
// GET and HEAD, and refuse a write.
func TestHealthzAndMethods(t *testing.T) {
	h := newSite(t)
	if rec := get(t, h, "/healthz", nil); rec.Code != 200 {
		t.Errorf("AC1: /healthz = %d", rec.Code)
	}
	for _, p := range site.Paths() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("HEAD", p, nil))
		if rec.Code != 200 || rec.Body.Len() != 0 {
			t.Errorf("AC1: HEAD %s = %d with %d bytes", p, rec.Code, rec.Body.Len())
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", p, strings.NewReader("x")))
		if rec.Code != 405 {
			t.Errorf("AC1: POST %s = %d, want 405", p, rec.Code)
		}
	}
	if rec := get(t, h, "/nowhere", nil); rec.Code != 404 {
		t.Errorf("AC1: /nowhere = %d", rec.Code)
	}
}

var firstHeadingAndParagraph = regexp.MustCompile(`(?s)<main>\s*<h1>(.*?)</h1>\s*<p[^>]*>(.*?)</p>`)

func landingBody(t *testing.T) string {
	t.Helper()
	rec := get(t, newSite(t), "/", nil)
	if rec.Code != 200 {
		t.Fatalf("GET / = %d", rec.Code)
	}
	return rec.Body.String()
}

func TestHomeAC1LeadsWithVibeCodingAndQualityInProcess(t *testing.T) {
	m := firstHeadingAndParagraph.FindStringSubmatch(landingBody(t))
	if m == nil {
		t.Fatal("AC1: the home page has no first heading and paragraph")
	}
	mustContain(t, "AC1 heading", m[1], "vibe coding", "industrial scale")
	mustContain(t, "AC1 paragraph", m[2], "stops vibe coding at industrial scale", "quality into the process instead of the pull request")
}

var principleCard = regexp.MustCompile(`(?s)<div class="card"><h3>([^<]+)</h3><p>([^<]+)</p></div>`)

func TestHomeAC2NamesEachPrincipleInOneSentence(t *testing.T) {
	body := landingBody(t)
	mustContain(t, "AC2", body, `<h2 id="principles">The principles</h2>`)
	got := map[string]string{}
	for _, m := range principleCard.FindAllStringSubmatch(body, -1) {
		got[m[1]] = m[2]
	}
	for _, name := range []string{"BDD", "Jidoka", "Kaizen", "Kaikaku"} {
		text, ok := got[name]
		if !ok {
			t.Errorf("AC2: no section names %s", name)
			continue
		}
		if n := strings.Count(text, ". ") + 1; n != 1 || !strings.HasSuffix(text, ".") {
			t.Errorf("AC2: %s is not one sentence: %q", name, text)
		}
		if !strings.Contains(text, "factory") && !strings.Contains(text, "story") && !strings.Contains(text, "process") && !strings.Contains(text, "work") {
			t.Errorf("AC2: %s does not say what it does in a factory: %q", name, text)
		}
	}
}

func TestHomeAC3ShowsFactoryWorkersWorkflowAndColdReviewer(t *testing.T) {
	body := landingBody(t)
	i := strings.Index(body, `<h2 id="factory">`)
	if i < 0 {
		t.Fatal("AC3: no factory section")
	}
	section := body[i:]
	if j := strings.Index(section[1:], "<h2"); j >= 0 {
		section = section[:j+1]
	}
	mustContain(t, "AC3", section,
		"<strong>factory</strong>", "<strong>workers</strong>",
		"<strong>workflow is the operator's configuration</strong>",
		"<ol>", "<strong>code</strong>", "<strong>review</strong>", "<strong>land</strong>", "gates",
		"<strong>cold reviewer</strong>",
	)
}

func TestHomeAC4InstallAndConnectReachableFromFirstScreen(t *testing.T) {
	body := landingBody(t)
	firstScreen := body[:strings.Index(body, `<h2`)]
	mustContain(t, "AC4", firstScreen, `href="#get-satelle"`, `href="#connect"`)
	mustContain(t, "AC4", body, `<h2 id="get-satelle">Install</h2>`, `<h2 id="connect">Connect an AI client</h2>`,
		`<code id="install">`+html.EscapeString(site.InstallCommand)+`</code>`, `<code id="mcp">`+testServer+`/mcp</code>`)
	if n := strings.Count(body, ">Install</h2>"); n != 1 {
		t.Errorf("AC4: the home page has %d Install headings, want 1", n)
	}
}

func TestHomeAC5EveryStatementIsChecked(t *testing.T) {
	src, err := os.ReadFile("site_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AC1", "AC2", "AC3", "AC4"} {
		if !strings.Contains(string(src), "func TestHome"+name) {
			t.Errorf("AC5: no test checks %s on the home page", name)
		}
	}
}
