package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func chromium(t *testing.T, s *cloudtest.Stage, server, to string) *browsertest.Chromium {
	t.Helper()
	c := browsertest.NewChromium(t)
	c.Look(1200, 900, "light", "reduce")
	s.Issuer.SignIn(oidctest.Identity{Subject: cloudtest.Ann.Subject, Email: cloudtest.Ann.Email, EmailVerified: true})
	c.Open(server + "/auth/login?" + url.Values{"to": {to}}.Encode())
	c.Wait("location.pathname === '" + to + "' && document.querySelector('.account')")
	return c
}

func TestTheMarkLeadsHomeAC2(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	joined(t, signedIn(t, server, hub, b), "north")
	for _, path := range []string{"/f/", "/f/north/", "/settings", "/device", "/nothing", "/f/nothing/"} {
		page := b.Open(server + path)
		if strings.Contains(page.Body, "Start page") || !strings.Contains(page.Body, `<a class="brand" href="/" aria-label="satelle, home">`) {
			t.Errorf("AC2: the mark of %s does not lead home:\n%s", path, page.Body)
		}
		if fault := strings.Contains(path, "nothing"); fault != strings.Contains(page.Body, `<p><a href="/">Home</a></p>`) {
			t.Errorf("AC2: the way home on %s:\n%s", path, page.Body)
		}
	}

	c := chromium(t, s, server, "/f/north/")
	const hint = "(s => s.content === '\"Home\"' && s.visibility === 'visible')(getComputedStyle(document.querySelector('.brand'), '::after'))"
	c.Wait("!" + hint)
	c.Hover(".brand")
	c.Wait(hint)
	c.Hover("main")
	c.Wait("!" + hint)
	c.Press("Tab")
	c.Press("Tab")
	c.Wait("document.activeElement.className === 'brand' && " + hint)
	c.Click(".brand")
	c.Wait("location.pathname === '/' && document.querySelector('.hero h1') && document.querySelector('.account')")
}

func TestTheMenuHoldsThePersonAC4(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	joined(t, signedIn(t, server, hub, b), "north")
	const icon = `<svg [^>]*aria-hidden="true"[^>]*>.*?</svg>`
	menu := regexp.MustCompile(`(?s)</nav>\s*<button type="button" class="account" popovertarget="account" aria-label="Account of ann">A</button>\s*<div id="account" class="account-panel" popover>\s*` +
		`<p class="account-name">ann</p>\s*<p class="account-email">ann@example\.com</p>\s*<hr>\s*<a href="/settings">` + icon + `Settings</a>\s*<a href="/clients">` + icon + `Connected AI clients</a>\s*<form [^>]*>.*?` + icon + `Log out</button></form>\s*</div>\s*</div></header>`)
	for _, path := range []string{"/f/", "/f/north/", "/settings", "/nothing"} {
		page := b.Open(server + path)
		if !menu.MatchString(page.Body) || strings.Contains(page.Body, "Signed in as") || strings.Contains(page.Body, "Sign out") {
			t.Errorf("AC4: the menu of %s:\n%s", path, page.Body)
		}
	}

	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	if page := browsertest.New(t, nil).Open(server + "/"); strings.Contains(page.Body, "@example.com") {
		t.Errorf("AC4: one who is not signed in sees an email:\n%s", page.Body)
	}
	bobServer := s.StartServer(bob, hub).URL
	bobs := s.SignIn(bobServer, bob)
	for _, path := range []string{"/f/", "/settings", "/nothing"} {
		page := bobs.Open(bobServer + path)
		if !strings.Contains(page.Body, `<p class="account-email">bob@example.com</p>`) || strings.Contains(page.Body, "ann@example.com") {
			t.Errorf("AC4: %s shows bob another email than that of bob:\n%s", path, page.Body)
		}
	}
	if strings.Contains(s.Log.String(), "@example.com") {
		t.Errorf("AC4: an email is in the log:\n%s", s.Log.String())
	}
	conn, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var events, named int
	if err := conn.QueryRow(t.Context(), "SELECT count(*), count(*) FILTER (WHERE e::text LIKE '%@example.com%') FROM cloud.events e").Scan(&events, &named); err != nil || events == 0 || named != 0 {
		t.Errorf("AC4: of %d events %d hold an email: %v", events, named, err)
	}
}

func TestLogOutIsAGuardedFormAC6(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	b := s.SignIn(server, cloudtest.Ann)
	stolen := s.SignIn(server, cloudtest.Ann).Open(server + "/settings").Field("form")
	page := b.Open(server + "/settings")
	if !regexp.MustCompile(`(?s)<form method="post" action="/auth/logout"><input type="hidden" name="form" value="[^"]+"><button type="submit">.{1,300}Log out</button></form>`).MatchString(page.Body) || strings.Contains(page.Body, `href="/auth/logout"`) {
		t.Errorf("AC6: Log out is not a form:\n%s", page.Body)
	}
	for name, form := range map[string]url.Values{"nothing": {}, "the word of another session": {"form": {stolen}}} {
		if got := b.Post(page, "/auth/logout", form); got.Status != http.StatusForbidden {
			t.Errorf("AC6: Log out with %s answers %d", name, got.Status)
		}
	}
	if got := b.Open(server + "/settings"); got.Status != http.StatusOK {
		t.Errorf("AC6: the session did not live on: %d", got.Status)
	}

	c := chromium(t, s, server, "/settings")
	c.Click(".account")
	c.Wait("document.querySelector('#account').matches(':popover-open')")
	c.Click("#account button")
	c.Wait("location.pathname === '/' && document.querySelector('.hero h1')")

	session := b.Cookie(server, "satelle-session")
	b.Submit(page, "/auth/logout", nil)
	b.SetCookie(server, session)
	if got := b.Open(server + "/settings"); got.Status != http.StatusSeeOther {
		t.Errorf("AC6: the session goes on after Log out: %d", got.Status)
	}
}

func TestTheMenuOpensAndShutsAC7(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	for _, path := range []string{"/", "/nothing"} {
		page := browsertest.New(t, nil).Open(server + path)
		header, _, _ := strings.Cut(page.Body, "</header>")
		if !strings.Contains(header, `<a href="/auth/login">Sign in</a>`) || strings.Contains(header, "popover") {
			t.Errorf("AC7: the header of %s for one who is not signed in:\n%s", path, header)
		}
	}
	c := chromium(t, s, server, "/settings")
	const (
		open = "document.querySelector('#account').matches(':popover-open') && document.querySelector('#account a').checkVisibility()"
		shut = "!document.querySelector('#account').matches(':popover-open') && !document.querySelector('#account a').checkVisibility()"
	)
	for _, scripts := range []bool{true, false} {
		c.Scripts(scripts)
		c.Open(server + "/nothing")
		c.Wait("location.pathname === '/nothing' && document.querySelector('[data-theme-toggle]').hidden === " + map[bool]string{true: "false", false: "true"}[scripts])
		c.Wait(shut)
		c.Click(".account")
		c.Wait(open)
		c.Click(".account")
		c.Wait(shut)
		c.Click(".account")
		c.Wait(open)
		c.Click("h1")
		c.Wait(shut)
		c.Run("document.querySelector('.account').focus()", nil)
		c.Press("Enter")
		c.Wait(open)
		c.Press("Enter")
		c.Wait(shut)
		c.Press("Enter")
		c.Wait(open)
		c.Press("Tab")
		c.Wait("document.activeElement.textContent === 'Settings'")
		c.Press("Tab")
		c.Wait("document.activeElement.textContent === 'Connected AI clients'")
		c.Press("Tab")
		c.Wait("document.activeElement.textContent === 'Log out'")
		c.Press("Escape")
		c.Wait(shut)
		c.Click(".account")
		c.Wait(open)
		c.Click("#account a")
		c.Wait("location.pathname === '/settings'")
	}
}

func TestASignedInPersonHasOneMenuOnEveryPage(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	joined(t, signedIn(t, server, hub, b), "north")
	marked := regexp.MustCompile(`<a [^>]*aria-current="page"[^>]*>([^<]*)</a>`)
	for path, open := range map[string]string{
		"/": "", "/install": "Install", "/docs": "Docs", "/blog": "Blog", postPaths()[0]: "Blog",
		"/f/": "Factories", "/f/north/": "Factories", "/f/north/stories": "Factories",
		"/settings": "", "/clients": "", "/device": "", "/nothing": "",
	} {
		header := headerOf(b.Open(server + path))
		rest := header
		for _, want := range []string{`<a class="brand" href="/"`, `<a href="/f/"`, ">Factories</a>", `<a href="/install"`, ">Install</a>", `<a href="/docs"`, ">Docs</a>",
			`<a href="/blog"`, ">Blog</a>", `aria-label="GitHub"`, "data-theme-toggle", `aria-label="Account of ann"`, "Settings</a>", `<a href="/clients">`, "Connected AI clients</a>", "Log out</button>"} {
			_, after, found := strings.Cut(rest, want)
			if !found {
				t.Errorf("the header of %s lacks %s, or has it in another place:\n%s", path, want, header)
				break
			}
			rest = after
		}
		if strings.Contains(header, "About") || strings.Contains(header, ">Clients<") {
			t.Errorf("the header of %s has a link that is gone:\n%s", path, header)
		}
		var names []string
		for _, m := range marked.FindAllStringSubmatch(header, -1) {
			names = append(names, m[1])
		}
		if got := strings.Join(names, ", "); got != open {
			t.Errorf("the header of %s marks %q as open, and not %q", path, got, open)
		}
	}
	link := regexp.MustCompile(`<a href="([^"]+)"[^>]*>Factories</a>`).FindStringSubmatch(headerOf(b.Open(server + "/docs")))
	if link == nil {
		t.Fatal("the documents do not lead to the factories")
	}
	if list := b.Open(server + link[1]); list.Status != http.StatusOK || !strings.Contains(list.Body, `<a href="/f/north/">north</a>`) {
		t.Errorf("Factories leads to %s, which answers %d:\n%s", link[1], list.Status, list.Body)
	}
}

func TestTheMenuOfASignedInPersonFitsEveryScreen(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	const long = "a-factory-with-a-name-that-is-longer-than-a-narrow-screen-can-show"
	joined(t, signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann)), long)
	c := chromium(t, s, server, "/f/")
	for _, scripts := range []bool{true, false} {
		c.Scripts(scripts)
		for _, width := range []int{360, 1200} {
			for scheme, accent := range map[string]string{"light": "rgb(47, 111, 79)", "dark": "rgb(95, 174, 134)"} {
				c.Look(width, 900, scheme, "reduce")
				for _, path := range []string{"/", "/clients", "/f/" + long + "/", "/f/"} {
					c.Open(server + path)
					c.Wait("location.pathname === '" + path + "' && document.querySelector('.site-footer')")
					c.Run("document.querySelector('.account').focus()", nil)
					c.Press("Enter")
					c.Wait("document.querySelector('#account').matches(':popover-open')")
					var wrong []string
					c.Run(`[...document.querySelectorAll('.site-header a, .site-header button, #account')].filter(e => {
						const r = e.getBoundingClientRect();
						return !e.matches('[data-theme-toggle][hidden]') && (!e.checkVisibility() || r.width === 0 || r.left < 0 || r.right > innerWidth + 1 || r.top < 0 || r.bottom > innerHeight);
					}).map(e => e.outerHTML.slice(0, 80))`, &wrong)
					at := fmt.Sprintf("%s at %d, %s, scripts %t", path, width, scheme, scripts)
					if len(wrong) != 0 {
						t.Errorf("%s: outside the screen or not shown: %q", at, wrong)
					}
					var over int
					if c.Run("document.documentElement.scrollWidth - innerWidth", &over); over > 0 {
						t.Errorf("%s: the page scrolls sideways by %d", at, over)
					}
				}
				c.Wait("getComputedStyle(document.querySelector('.site-header nav a.active')).color === '" + accent + "'")
				c.Press("Tab")
				c.Press("Tab")
				c.Wait("document.activeElement.textContent === 'Connected AI clients'")
				c.Press("Enter")
				c.Wait("location.pathname === '/clients' && document.querySelector('h1').textContent === 'Connected AI clients'")
			}
		}
	}
}
