package web_test

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/blog"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/web/assets"
)

const homeLine = `<h1>You raise the story. <span class="wordmark">`

var (
	posts, postsFault = blog.Posts()
	publicPaths       = append([]string{"/", "/install", "/docs", "/blog"}, postPaths()...)
)

func postPaths() (paths []string) {
	for _, p := range posts {
		paths = append(paths, "/blog/"+p.Slug)
	}
	return paths
}

func public(t *testing.T) (*cloudtest.Stage, string) {
	t.Helper()
	s := cloudtest.New(t)
	return s, s.StartServer(cloudtest.Ann, "https://hub.example").URL
}

func headerOf(page *browsertest.Page) string {
	_, header, _ := strings.Cut(page.Body, "<header")
	header, _, _ = strings.Cut(header, "</header>")
	return header
}

func offersSignIn(page *browsertest.Page) bool {
	header := headerOf(page)
	return strings.Contains(header, ">Sign in</a>") && !strings.Contains(header, `class="account"`)
}

func without(page *browsertest.Page) string { return strings.Replace(page.Body, headerOf(page), "", 1) }

func shownIn(page *browsertest.Page, id string) string {
	_, text, _ := strings.Cut(page.Body, `<code id="`+id+`">`)
	text, _, _ = strings.Cut(text, "</code>")
	return html.UnescapeString(text)
}

func TestAVisitorFindsTheHomePageAC1(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	page := browsertest.New(t, nil).Open(server + "/")
	if page.Status != http.StatusOK {
		t.Fatalf("AC1: / answers %d", page.Status)
	}
	_, title, _ := strings.Cut(page.Body, "<h1>")
	title, _, _ = strings.Cut(title, "</h1>")
	if !strings.Contains(title, `<svg class="mark-sweep"`) {
		t.Errorf("AC1: the title has no mark: %s", title)
	}
	line := html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(title, ""))
	if got := strings.Join(strings.Fields(line), " "); got != "You raise the story. satelle holds the gates." {
		t.Errorf("AC1: the line is %q", got)
	}
	for _, want := range []string{"A story moves on only when its gates have passed.", `data-copy="install"`, `data-copy="client"`,
		`<a class="button primary" href="/install">`, `<a class="button" href="` + assets.Repository + `">GitHub</a>`} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC1: the home page lacks %q", want)
		}
	}
	if install, client := shownIn(page, "install"), shownIn(page, "client"); !strings.HasPrefix(install, "curl ") || client != server+"/mcp" {
		t.Errorf("AC1: the commands are %q and %q", install, client)
	}
	_, terminal, _ := strings.Cut(page.Body, `<figure class="terminal">`)
	terminal, _, _ = strings.Cut(terminal, "</pre>")
	raised, failed, passed := strings.Index(terminal, "$ satelle story new"), strings.Index(terminal, "finished check failed"), strings.Index(terminal, "finished check passed")
	if raised < 0 || failed < raised || passed < failed || !strings.Contains(terminal[passed:], "moved to done") {
		t.Errorf("AC1: the terminal does not play a gate that fails and then passes:\n%s", terminal)
	}
}

func TestTheInstallCommandIsThatOfTheReleaseAC2(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	script, err := os.ReadFile("../../scripts/release/publish.sh")
	if err != nil {
		t.Fatal(err)
	}
	b := browsertest.New(t, nil)
	install := b.Open(server + "/install")
	command := shownIn(install, "install")
	released := strings.ReplaceAll(string(script), "$GH_REPO", strings.TrimPrefix(assets.Repository, "https://github.com/"))
	if command == "" || !strings.Contains(released, "\n"+command+"\n") {
		t.Errorf("AC2: %q is not the install command of the release", command)
	}
	if home := shownIn(b.Open(server+"/"), "install"); home != command {
		t.Errorf("AC2: the home page has another command: %q", home)
	}
	if got := shownIn(install, "update"); got != "satelle update" {
		t.Errorf("AC2: the command for an update is %q", got)
	}
	if got := shownIn(install, "client"); got != server+"/mcp" {
		t.Errorf("AC2: the address for an AI client is %q", got)
	}
}

func TestTheDocsPageNamesOnlyWhatIsThereAC3(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	b := browsertest.New(t, nil)
	page := b.Open(server + "/docs")
	files, err := filepath.Glob("../../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var there, named []string
	for _, file := range files {
		there = append(there, filepath.Base(file))
	}
	root := assets.Repository + "/blob/main/docs/"
	for _, m := range regexp.MustCompile(`<dt><a href="`+regexp.QuoteMeta(root)+`([^"]+)">([^<]+)</a></dt><dd>[^<]{40,}</dd>`).FindAllStringSubmatch(page.Body, -1) {
		if m[1] != m[2] {
			t.Errorf("AC3: the link of %s leads to %s", m[2], m[1])
		}
		named = append(named, m[1])
	}
	if len(named) == 0 || named[0] != "FACTORY.md" {
		t.Errorf("/docs does not list the page to read first before the others: %q", named)
	}
	if at := slices.Index(named, "START.md"); at < 0 || at+1 == len(named) || named[at+1] != "STAGES.md" {
		t.Errorf("/docs does not list the page on how a factory grows right after the page to start with: %q", named)
	}
	slices.Sort(named)
	if !slices.Equal(named, there) || !strings.Contains(page.Body, "<code>satelle help</code> lists every command") {
		t.Errorf("AC3: /docs names %q, and docs holds %q:\n%s", named, there, page.Body)
	}
	if start, commands, long := strings.Index(page.Body, ">START.md<"), strings.Index(page.Body, "<code>satelle help</code>"), strings.Index(page.Body, ">RUN.md<"); start < 0 || start > commands || start > long {
		t.Errorf("/docs names the page to start with at %d, the list of commands at %d and the first long page at %d", start, commands, long)
	}
	for _, path := range publicPaths {
		for _, m := range regexp.MustCompile(regexp.QuoteMeta(root)+`([^"#]+)(?:#([^"]+))?"`).FindAllStringSubmatch(b.Open(server+path).Body, -1) {
			text, err := os.ReadFile("../../docs/" + m[1])
			if err != nil {
				t.Errorf("AC3: %s links a document that is not there: %v", path, err)
			}
			if heading := strings.ReplaceAll(m[2], "-", " "); heading != "" && !strings.Contains(strings.ToLower(string(text)), "\n## "+heading) {
				t.Errorf("AC3: %s links %s, which has no part %q", path, m[1], heading)
			}
		}
	}
}

func TestTheHeaderOfThePublicPagesAC4(t *testing.T) {
	t.Parallel()
	s, server := public(t)
	visitor, ann := browsertest.New(t, nil), s.SignIn(server, cloudtest.Ann)
	links := regexp.MustCompile(`<a [^>]*href="([^"]*)"|<button class="(theme-toggle)"|<button type="button" class="(account)"`)
	in := func(header string) (found []string) {
		for _, m := range links.FindAllStringSubmatch(header, -1) {
			found = append(found, m[1]+m[2]+m[3])
		}
		return found
	}
	for _, path := range append([]string{"/nothing"}, publicPaths...) {
		header := headerOf(visitor.Open(server + path))
		if got, want := in(header), []string{"/", "/install", "/docs", "/blog", assets.Repository, "theme-toggle", "/auth/login"}; !slices.Equal(got, want) {
			t.Errorf("AC4: the header of %s for a visitor holds %q", path, got)
		}
		if !strings.Contains(header, `aria-label="GitHub"`) || !strings.Contains(header, ">Sign in</a>") {
			t.Errorf("AC4: the header of %s for a visitor:\n%s", path, header)
		}
	}
	for _, path := range publicPaths {
		header := headerOf(ann.Open(server + path))
		if got, want := in(header), []string{"/", "/f/", "/install", "/docs", "/blog", assets.Repository, "theme-toggle", "account", "/settings", "/clients"}; !slices.Equal(got, want) {
			t.Errorf("AC4: the header of %s for ann holds %q", path, got)
		}
		if !strings.Contains(header, `aria-label="Account of ann"`) || !strings.Contains(header, ">Factories</a>") || strings.Contains(header, "Sign in") {
			t.Errorf("AC4: the header of %s for ann:\n%s", path, header)
		}
	}
	for who, b := range map[string]*browsertest.Browser{"a visitor": visitor, "ann": ann} {
		for _, path := range publicPaths {
			page := b.Open(server + path)
			for _, m := range regexp.MustCompile(`(?:href|src)="(/[^"#]*)`).FindAllStringSubmatch(page.Body, -1) {
				if got := b.Open(server + m[1]); got.Status != http.StatusOK && got.Status != http.StatusSeeOther {
					t.Errorf("AC4: %s leads %s to %s, which answers %d", path, who, m[1], got.Status)
				}
			}
		}
	}
	if out := ann.Submit(ann.Open(server+"/install"), "/auth/logout", nil); out.Status != http.StatusSeeOther || ann.Open(server+"/settings").Status != http.StatusSeeOther {
		t.Errorf("AC4: the menu of a public page does not sign out: %d", out.Status)
	}
}

func TestAPersonWhoSignsInArrivesAtTheirFactories(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	joined(t, signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann)), "north")

	b := browsertest.New(t, nil)
	s.Issuer.SignIn(annIdentity)
	if page := b.Follow(b.Open(server + "/f/north/stories")); page.URL.Path != "/f/north/stories" || page.Status != http.StatusOK {
		t.Errorf("a sign-in that began at the stories of north ends at %s with %d", page.URL, page.Status)
	}
	gone := browsertest.New(t, nil)
	if page := gone.Post(gone.Open(server+"/install"), "/keys", nil); page.Status != http.StatusSeeOther || page.Header.Get("Location") != "/auth/login?to=%2Ff%2F" {
		t.Errorf("a form without a session leads to %s with %d", page.Header.Get("Location"), page.Status)
	}

	c := browsertest.NewChromium(t)
	c.Look(1200, 900, "light", "reduce")
	c.Open(server + "/")
	c.Wait("location.pathname === '/' && document.querySelector('.hero h1')")
	c.Click("a[href='/auth/login']")
	c.Wait("location.pathname === '/f/' && document.querySelector('.account') && document.querySelector('main a[href=\"/f/north/\"]')")
	c.Click(".brand")
	c.Wait("location.pathname === '/' && document.querySelector('.hero h1') && document.querySelector('.account')")
}

func TestTheAddressForAnAIClientAnswersAC6(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	b := browsertest.New(t, nil)
	for _, path := range []string{"/", "/install"} {
		resp, err := http.Post(shownIn(b.Open(server+path), "client"), "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
			t.Errorf("AC6: the address on %s answers %d %v", path, resp.StatusCode, resp.Header)
		}
	}
}

func TestThePublicPagesAskNothingOfTheDatabaseAC7(t *testing.T) {
	t.Parallel()
	s, server := public(t)
	visitor := browsertest.New(t, nil)
	kept := map[string]*browsertest.Page{}
	for _, path := range publicPaths {
		kept[path] = visitor.Open(server + path)
		if again := visitor.Open(server + path); again.Body != kept[path].Body {
			t.Errorf("AC7: %s is not the same twice", path)
		}
	}
	for _, path := range []string{"/robots.txt", "/sitemap.xml", "/blog/feed.xml"} {
		if page := visitor.Open(server + path); page.Status != http.StatusOK || page.Header.Get("Set-Cookie") != "" {
			t.Errorf("AC7: %s answers %d %v", path, page.Status, page.Header)
		}
	}
	leadsHome := func(who string, b *browsertest.Browser) {
		t.Helper()
		if page := b.Open(server + "/about"); page.Status != http.StatusMovedPermanently || page.Header.Get("Location") != "/" {
			t.Errorf("/about leads %s to %q with %d", who, page.Header.Get("Location"), page.Status)
		}
	}
	leadsHome("a visitor", visitor)
	metrics := func() string {
		rec := httptest.NewRecorder()
		s.Report.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}
	type answered struct{ status, times int }
	routes := map[string]answered{"{$}": {200, 2}, "about": {301, 1}, "robots.txt": {200, 1}, "sitemap.xml": {200, 1}, "blog/feed.xml": {200, 1}}
	for _, path := range publicPaths[1:] {
		routes[path[1:]] = answered{200, 2}
	}
	for route, want := range routes {
		label := `{service="satelle-server",route="GET /` + route + `",kind="public"`
		testutil.Until(t, 10*time.Millisecond, "the requests of /"+route+" are counted", func() bool {
			return strings.Contains(metrics(), fmt.Sprintf("satelle_requests_total%s,status=\"%d\"} %d\n", label, want.status, want.times))
		}, nil)
		if !strings.Contains(metrics(), "satelle_database_statements_total"+label+"} 0\n") {
			t.Errorf("AC7: /%s asks the database for a visitor:\n%s", route, metrics())
		}
	}
	ann, stale := s.SignIn(server, cloudtest.Ann), browsertest.New(t, nil)
	stale.SetCookie(server, &http.Cookie{Name: "satelle-session", Value: "ended", Path: "/"})
	check := func(who, path, cache string, page *browsertest.Page) {
		t.Helper()
		h := page.Header
		if page.Status != http.StatusOK || h.Get("Cache-Control") != cache || h.Get("Vary") != "Cookie" || h.Get("Set-Cookie") != "" ||
			h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Security-Policy"), assets.CSP) {
			t.Errorf("AC7: %s is sent %s with %d %v", who, path, page.Status, h)
		}
	}
	for _, path := range publicPaths {
		check("a visitor", path, "private, max-age=300", kept[path])
		old := stale.Open(server + path)
		check("a person whose session ended", path, "no-store", old)
		if old.Body != kept[path].Body {
			t.Errorf("AC7: a person whose session ended does not see the page of a visitor at %s", path)
		}
		hers := ann.Open(server + path)
		check("ann", path, "no-store", hers)
		if without(hers) != without(kept[path]) || !strings.Contains(headerOf(hers), "ann@example.com") {
			t.Errorf("AC7: %s for ann differs in more than its header", path)
		}
	}
	leadsHome("ann", ann)
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.sessions RENAME TO away")
	for _, path := range publicPaths {
		page := ann.Open(server + path)
		check("ann without a database", path, "no-store", page)
		if page.Body != kept[path].Body {
			t.Errorf("AC7: %s without a database is not the page of a visitor", path)
		}
	}
	if !strings.Contains(s.Log.String(), "/install is shown as to a visitor: ") {
		t.Errorf("AC7: the log does not say that the database failed:\n%s", s.Log.String())
	}
}

func TestThePublicPagesInABrowserAC8(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	c := browsertest.NewChromium(t)
	shots := os.Getenv("SATELLE_TEST_SHOTS")
	for _, scripts := range []bool{true, false} {
		c.Scripts(scripts)
		for _, width := range []int{360, 1200} {
			for scheme, ground := range map[string]string{"light": "rgb(251, 251, 250)", "dark": "rgb(14, 16, 19)"} {
				c.Look(width, 900, scheme, "reduce")
				for _, path := range publicPaths {
					c.Open(server + path)
					c.Wait("location.pathname === '" + path + "'")
					var wide []string
					c.Run(`[...document.querySelectorAll('body *')].filter(e => !e.closest('.skip, [popover], .md table *') && e.checkVisibility() && (e.getBoundingClientRect().right > innerWidth + 1 || e.matches('pre') && e.scrollWidth > e.clientWidth + 1)).map(e => e.outerHTML.slice(0, 80))`, &wide)
					if len(wide) != 0 {
						t.Errorf("AC8: %s at %d, scripts %t, is wider than the screen: %q", path, width, scripts, wide)
					}
					c.Wait("document.documentElement.scrollWidth <= innerWidth && getComputedStyle(document.body).backgroundColor === '" + ground + "'")
					c.Wait("[...document.querySelectorAll('pre code, .terminal span')].every(e => e.checkVisibility({opacityProperty: true}) && e.textContent)")
					c.Wait("document.getAnimations().length === 0")
					if shots != "" && scripts {
						c.Shoot(filepath.Join(shots, cmp.Or(strings.ReplaceAll(path[1:], "/", "-"), "home")+"-"+scheme+"-"+map[int]string{360: "narrow", 1200: "wide"}[width]+".png"))
					}
				}
			}
		}
	}
	c.Look(1200, 900, "light", "no-preference")
	c.Open(server + "/?motion")
	c.Wait("document.querySelectorAll('.terminal pre span').length === document.getAnimations().filter(a => a.animationName === 'said' && a.effect.getTiming().iterations === 1).length")
}

func TestThePublicPagesCanBeFoundAndLinkedAC8(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	b := browsertest.New(t, nil)
	content := func(page *browsertest.Page, name string) string {
		m := regexp.MustCompile(`<meta (?:name|property)="` + name + `" content="([^"]+)">`).FindStringSubmatch(page.Body)
		if m == nil {
			t.Errorf("AC8: %s has no %s", page.URL, name)
			return ""
		}
		return html.UnescapeString(m[1])
	}
	titles := map[string]bool{}
	var canonical []string
	for _, path := range publicPaths {
		page := b.Open(server + path)
		title := regexp.MustCompile(`<title>([^<]+)</title>`).FindStringSubmatch(page.Body)
		if title == nil || content(page, "og:title") != html.UnescapeString(title[1]) || content(page, "og:description") != content(page, "description") {
			t.Errorf("AC8: %s has the title %q and other words for links", path, title)
		} else {
			titles[title[1]] = true
		}
		if picture := b.Open(content(page, "og:image")); picture.Status != http.StatusOK || picture.Header.Get("Content-Type") != "image/png" {
			t.Errorf("AC8: the picture of %s answers %d", path, picture.Status)
		}
		at := content(page, "og:url")
		if !strings.Contains(page.Body, `<link rel="canonical" href="`+at+`">`) {
			t.Errorf("AC8: %s has another canonical address than %s", path, at)
		}
		if !slices.Contains(canonical, at) {
			canonical = append(canonical, at)
		}
		if address := regexp.MustCompile(`mailto:|[\w.+-]+@[\w-]+\.\w+`).FindString(page.Body); address != "" {
			t.Errorf("AC8: %s holds the email %s", path, address)
		}
	}
	if len(titles) != len(canonical) {
		t.Errorf("AC8: the pages have the titles %v", titles)
	}
	var listed struct {
		Loc []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal([]byte(b.Open(server+"/sitemap.xml").Body), &listed); err != nil || !slices.Equal(listed.Loc, canonical) {
		t.Errorf("AC8: the sitemap lists %q, and the pages are %q: %v", listed.Loc, canonical, err)
	}
	for _, at := range listed.Loc {
		if b.Open(at).Status != http.StatusOK {
			t.Errorf("AC8: %s of the sitemap does not answer", at)
		}
	}
	if robots := b.Open(server + "/robots.txt").Body; !strings.HasPrefix(robots, "User-agent: *\nAllow: /\n") || !strings.Contains(robots, "\nSitemap: "+server+"/sitemap.xml\n") {
		t.Errorf("AC8: robots.txt says\n%s", robots)
	}
}

func TestTheBlogListsItsPostsAndShowsEach(t *testing.T) {
	t.Parallel()
	if postsFault != nil {
		t.Fatal(postsFault)
	}
	_, server := public(t)
	b := browsertest.New(t, nil)
	list := b.Open(server + "/blog")
	_, rest, _ := strings.Cut(list.Body, "<main")
	for _, p := range posts {
		at := -1
		for _, want := range []string{`<a href="/blog/` + p.Slug + `">` + html.EscapeString(p.Title) + "</a>", `<time datetime="` + p.Date + `">` + p.Date + "</time>", "<p>" + html.EscapeString(p.Summary) + "</p>"} {
			if at = strings.Index(rest, want); at < 0 {
				t.Fatalf("the list lacks %q, or has it in another place:\n%s", want, list.Body)
			}
			rest = rest[at+len(want):]
		}
		page := b.Open(server + "/blog/" + p.Slug)
		if page.Status != http.StatusOK || !strings.Contains(page.Body, "<h1>"+html.EscapeString(p.Title)+"</h1>") ||
			!strings.Contains(page.Body, `<time datetime="`+p.Date+`">`) || !regexp.MustCompile(`<div class="md"><\w`).MatchString(page.Body) {
			t.Errorf("the post %s is shown with %d:\n%s", p.Slug, page.Status, page.Body)
		}
	}
	for slug, date := range map[string]string{
		"a-factory-is-a-repository":                   "2026-11-29",
		"moving-satelle-server-under-satelle-factory": "2026-11-29",
		"a-harness-not-an-opinion":                    "2026-10-28",
		"coding-with-opus-through-pi-on-cursor":       "2026-10-28",
		"harness-and-models-on-cursor":                "2026-10-28",
		"reviewers-as-the-backbone":                   "2026-10-28",
	} {
		if page := b.Open(server + "/blog/" + slug); page.Status != http.StatusOK || !strings.Contains(page.Body, `<time datetime="`+date+`">`) {
			t.Errorf("the address /blog/%s of version 1 answers %d without the date %s", slug, page.Status, date)
		}
	}
	if page := b.Open(server + "/blog/nothing"); page.Status != http.StatusNotFound {
		t.Errorf("a post that is not there answers %d", page.Status)
	}
}

func TestTheFeedHoldsEachPost(t *testing.T) {
	t.Parallel()
	_, server := public(t)
	b := browsertest.New(t, nil)
	page := b.Open(server + "/blog/feed.xml")
	type link struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
	}
	var feed struct {
		XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
		Title   string   `xml:"title"`
		ID      string   `xml:"id"`
		Links   []link   `xml:"link"`
		Author  string   `xml:"author>name"`
		Updated string   `xml:"updated"`
		Entries []struct {
			Title   string `xml:"title"`
			ID      string `xml:"id"`
			Link    link   `xml:"link"`
			Updated string `xml:"updated"`
			Summary string `xml:"summary"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal([]byte(page.Body), &feed); err != nil || page.Header.Get("Content-Type") != "application/atom+xml; charset=utf-8" {
		t.Fatalf("the feed is sent as %s: %v\n%s", page.Header.Get("Content-Type"), err, page.Body)
	}
	if feed.Title == "" || feed.ID != server+"/blog" || feed.Author == "" || !slices.Contains(feed.Links, link{"self", server + "/blog/feed.xml"}) || len(feed.Entries) != len(posts) {
		t.Fatalf("the feed of %d posts is\n%s", len(posts), page.Body)
	}
	for i, p := range posts {
		at, e := server+"/blog/"+p.Slug, feed.Entries[i]
		if e.Title != p.Title || e.Summary != p.Summary || e.ID != at || e.Link.Href != at || e.Updated != p.Date+"T00:00:00Z" {
			t.Errorf("the entry of %s is %+v", p.Slug, e)
		}
		if b.Open(e.Link.Href).Status != http.StatusOK {
			t.Errorf("the feed leads to %s, which does not answer", e.Link.Href)
		}
	}
	if feed.Updated != posts[0].Date+"T00:00:00Z" {
		t.Errorf("the feed says that it changed at %s", feed.Updated)
	}
	for _, path := range append([]string{"/blog"}, postPaths()...) {
		if !regexp.MustCompile(`<link rel="alternate" type="application/atom\+xml"[^>]* href="` + regexp.QuoteMeta(server+"/blog/feed.xml") + `">`).MatchString(b.Open(server + path).Body) {
			t.Errorf("%s does not name the feed", path)
		}
	}
}
