package web_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func opened(t *testing.T, b *browsertest.Browser, address, kind string) *browsertest.Page {
	t.Helper()
	page := b.Open(address)
	row := regexp.MustCompile(`href="(\?open=` + kind + `-[^"#]+)#`).FindStringSubmatch(page.Body)
	if row == nil {
		t.Fatalf("%s has no row of a %s that opens:\n%s", address, kind, page.Body)
	}
	return b.Open(address + html.UnescapeString(row[1]))
}

func dealing(t *testing.T) *club {
	t.Helper()
	c := newMailClub(t)
	maker{t: t, server: c.server, browser: c.ann, at: c.at}.key("ci", "")
	connected(t, c.Stage, c.server, c.ann)
	lets := c.ann.Click(opened(t, c.ann, c.server+"/clients", "client"), "let it change north")
	if done := c.ann.Submit(lets, "/clients/change", url.Values{"decision": {"allow"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the client may not change north: %d\n%s", done.Status, done.Body)
	}
	c.founded("south")
	c.switchesOn()
	if status := c.Mail.Delivers(t, c.server, c.toNorth(posttest.Mail{From: "Eve <eve@example.org>", Subject: "A lamp", DMARC: "pass"})); status != http.StatusNoContent {
		t.Fatalf("the hook answers %d", status)
	}
	cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.stopped (factory, address, why, at) SELECT id, 'gone@example.org', 'bounced, no such box', now() FROM cloud.factories WHERE name = 'north'")
	return c
}

func TestNoRowOfYourKeysClientsOrMailHoldsAButtonThatChangesSomething(t *testing.T) {
	t.Parallel()
	c := dealing(t)
	row := regexp.MustCompile(`(?s)<(?:tr|li)\b.*?</(?:tr|li)>`)
	for _, l := range []struct {
		path, kind string
		offers     [][2]string
	}{
		{"/settings", "key", [][2]string{{"The machines that it signed in stop.", "Revoke"}}},
		{"/clients", "client", [][2]string{{"changes nothing in north.", "End its changes to north"}, {"It changes nothing in south:", "let it change south"}, {"It reads and changes nothing from then on.", "End"}}},
		{mailPage, "held", [][2]string{{"It becomes a request in your name", "Let in"}, {"Its words are deleted.", "Drop"}}},
		{mailPage, "stopped", [][2]string{{"Mail goes to this address again", "Send again"}}},
	} {
		_, closed, _ := strings.Cut(c.ann.Open(c.server+l.path).Body, "<main")
		if !strings.Contains(closed, `<tr id="`+l.kind+`-`) {
			t.Errorf("%s has no row of a %s:\n%s", l.path, l.kind, closed)
		}
		for _, line := range row.FindAllString(closed, -1) {
			if regexp.MustCompile(`<(form|button|input|select|textarea)\b`).MatchString(line) {
				t.Errorf("a row of %s can change something: %s", l.path, line)
			}
		}
		page := opened(t, c.ann, c.server+l.path, l.kind)
		_, detail, _ := strings.Cut(page.Body, `<tr class="detail">`)
		detail, _, _ = strings.Cut(detail, "</tr>")
		for _, o := range l.offers {
			if says, button := strings.Index(detail, o[0]), strings.Index(detail, ">"+o[1]+"</"); says < 0 || button < says {
				t.Errorf("the opened %s has not %q after what follows from it: %s", l.kind, o[1], detail)
			}
		}
		if shut := c.ann.Open(c.server + l.path + "?"); strings.Contains(shut.Body, `<tr class="detail">`) || !strings.Contains(page.Body, `<a href="?#`+l.kind+`-`) {
			t.Errorf("the opened %s cannot be closed", l.kind)
		}
	}
}

func TestAKeyAClientAndAMailAreDealtWithByKeyboardWithoutScripts(t *testing.T) {
	t.Parallel()
	c := dealing(t)
	b := chromium(t, c.Stage, c.server, "/settings")
	b.Scripts(false)
	unreadable := fmt.Sprintf(browsertest.Unreadable, ".grid-table *")
	reach := func(selector string) {
		t.Helper()
		quoted, _ := json.Marshal(selector)
		for range 60 {
			b.Press("Tab")
			var at struct{ There, Seen bool }
			b.Run(`(e => ({There: e.matches(`+string(quoted)+`), Seen: getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2}))(document.activeElement)`, &at)
			if at.There {
				if !at.Seen {
					t.Errorf("%s has the keyboard and does not show it", selector)
				}
				return
			}
		}
		t.Fatalf("the keyboard does not reach %s", selector)
	}
	for _, on := range []struct{ path, kind, button string }{
		{"/settings", "key", "button[name=key]"},
		{"/clients", "client", "button[value=deny]"},
		{"/clients", "client", "button[name=client]"},
		{mailPage, "held", "button[value=drop]"},
		{mailPage, "stopped", "button[value=resume]"},
	} {
		b.Look(360, 800, "light", "reduce")
		b.Open(c.server + on.path)
		row := "tr[id^=" + on.kind + "-]"
		b.Wait("location.pathname === '" + on.path + "' && !location.search && document.readyState === 'complete' && document.querySelector('" + row + "')")
		reach(row + " a")
		b.Press("Enter")
		b.Wait("document.readyState === 'complete' && document.querySelector('" + row + " + tr.detail " + on.button + "')")
		for _, scheme := range []string{"light", "dark"} {
			b.Look(360, 800, scheme, "reduce")
			b.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
			var bad []string
			if b.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("the opened %s, %s: these are below 4.5:1: %q", on.kind, scheme, bad)
			}
			var over int
			if b.Run("document.documentElement.scrollWidth - innerWidth", &over); over > 0 {
				t.Errorf("the opened %s, %s: the page scrolls sideways by %d", on.kind, scheme, over)
			}
			if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
				b.Shoot(filepath.Join(dir, on.kind+"-"+scheme+".png"))
			}
		}
		reach("tr.detail " + on.button)
		b.Press("Enter")
		gone := "!document.querySelector('" + row + "')"
		if on.button == "button[value=deny]" {
			gone = "document.querySelector('" + row + " [data-label=\"May change\"]')?.textContent === 'no factory'"
		}
		b.Wait("document.readyState === 'complete' && location.pathname === '" + on.path + "' && !location.search && " + gone)
	}
}
