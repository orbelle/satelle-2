package pages_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	bypassed = "--disable-features=BackForwardCache"

	slowly = `(() => {
		window.slow = true;
		window.seen = [];
		const frames = async () => { for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame); };
		window.look = async () => {
			await frames();
			const text = e => e ? e.textContent.trim() : '', h1 = document.querySelector('#main h1'), over = document.querySelector('#main > .before'), blank = document.querySelector('.unnamed.bone');
			seen.push({
				Name: document.title, Title: text(h1), Marked: [...document.querySelectorAll('.views [aria-current]')].map(e => e.getAttribute('href')),
				Bones: Boolean(document.querySelector('.bones')?.checkVisibility()), Blank: Boolean(blank?.checkVisibility()),
				Over: over ? over.innerText : '', From: over ? over.querySelector('time').dateTime : '',
				Text: document.querySelector('#main').innerText, Line: text(document.querySelector('.taken')), Top: Math.round(scrollY),
				Usable: [...document.querySelectorAll('.entries :is(form, input, button, textarea, select)')].filter(e => !e.closest('[inert]')).length,
				Typed: document.querySelector('.message textarea')?.value || '',
				Pictures: [...document.querySelectorAll('.entries img')].map(e => e.alt + (e.hasAttribute('src') ? ' with its address' : '')),
				Placed: h1 && h1.firstChild ? await (` + placed + `) : {},
			});
			sessionStorage.setItem('seen', JSON.stringify(seen));
		};
		window.back = async () => {
			const came = new Promise(done => addEventListener('popstate', done, {once: true}));
			history.back();
			await came;
		};
		window.slowly = (steps, last) => document.addEventListener('click', async () => {
			let now = 0;
			seen.length = 0;
			sessionStorage.removeItem('seen');
			await fetch('/arrived');
			for (const step of steps) {
				if (typeof step === 'string') {
					document.querySelector(step).click();
					await fetch('/arrived');
					now = 0;
					continue;
				}
				await tick(step - now);
				now = step;
				await look();
			}
			await last();
		}, {capture: true, once: true});
	})()`

	release = "() => fetch('/release')"
	gone    = "async () => { await back(); await look(); window.ended = true; }"
	hold    = "async () => { window.stop(); window.ended = true; }"
)

type glance struct {
	Name, Title, Over, From, Text, Line, Typed string
	Marked, Pictures                           []string
	Bones, Blank                               bool
	Top, Usable                                int
	Placed                                     map[string]string
}

func (l glance) String() string {
	type plain glance
	l.Text = strings.Join(strings.Fields(l.Text), " ")
	l.Text = l.Text[:min(200, len(l.Text))]
	return fmt.Sprintf("%+v", plain(l))
}

func (l glance) blank() bool { return l.Bones && l.Over == "" }

func (m *mute) goes(path string) {
	m.w.t.Helper()
	m.answers(true)
	m.Run("window.left = true", nil)
	m.Open(m.base + path)
	m.Wait("!window.left && window.tick && document.querySelector('#main h1')")
	m.Run(slowly, nil)
}

func (m *mute) clicks(selector, last string, steps ...any) {
	m.w.t.Helper()
	all, err := json.Marshal(steps)
	m.w.must(err)
	m.Run(fmt.Sprintf("window.stale = true, slowly(%s, %s), true", all, last), nil)
	m.requests()
	m.every()
	m.answers(false)
	seen := false
	if m.Run("document.querySelector("+quoted(selector)+").checkVisibility()", &seen); !seen {
		m.Run("document.querySelector("+quoted(selector)+").click()", nil)
		return
	}
	m.Click(selector)
}

func (m *mute) lands(when string) {
	m.w.t.Helper()
	m.Wait("!window.stale && " + when)
	m.Run(slowly, nil)
}

func (m *mute) looks(n int) (seen []glance) {
	m.w.t.Helper()
	m.Run("JSON.parse(sessionStorage.getItem('seen'))", &seen)
	if len(seen) != n {
		m.w.t.Fatalf("the page was looked at %d times, and not %d: %+v", len(seen), n, seen)
	}
	return seen
}

func (m *mute) now() glance {
	m.w.t.Helper()
	m.Run("seen.length = 0, look()", nil)
	return m.looks(1)[0]
}

func entry(path string) string { return fmt.Sprintf(".views a[href=%q]", path) }

func TestASlowViewShowsItsLayoutAfterASecondAndStaysInPlace(t *testing.T) {
	t.Parallel()
	w := hub(t, nil)
	w.makes()
	w.restart()
	views := viewsOf(w.page(home))
	if len(views) < 12 {
		t.Fatalf("the menu has %d views", len(views))
	}
	for _, width := range []int{360, 1440} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			t.Parallel()
			m := w.mute(width)
			for _, view := range views {
				from, stays := home, "Active"
				if view.href == home {
					from, stays = home+"machines", "Machines"
				}
				m.goes(from)
				m.Run("localStorage.clear()", nil)
				m.clicks(entry(view.href), release, 900, 1100)
				m.lands("document.querySelector('#main h1') && document.querySelector('.taken').textContent === ''")
				seen := m.looks(2)
				before, slow, after := seen[0], seen[1], glance{}
				after = m.now()
				if before.Title == "" || !strings.HasPrefix(before.Title, stays) || before.Bones || before.Over != "" || before.Line != waits {
					t.Errorf("%s: before a second is over the page is not the one before: %+v", view.href, before)
				}
				if !slow.blank() || slow.Blank || slow.Line != waits || !slices.Equal(slow.Marked, []string{view.href}) {
					t.Errorf("%s: after a second the page is not the skeleton of the view: %+v", view.href, slow)
				}
				if after.Bones || after.Over != "" || slow.Name != after.Name || slow.Marked[0] != after.Marked[0] || len(slow.Placed) == 0 || width == 1440 && len(slow.Placed) < 14 || !maps.Equal(slow.Placed, after.Placed) {
					t.Errorf("%s: the slow view %q has %v, and the answer %q %v", view.href, slow.Name, slow.Placed, after.Name, after.Placed)
				}
				delete(before.Placed, "title")
				delete(slow.Placed, "title")
				if width == 1440 && !maps.Equal(before.Placed, slow.Placed) {
					t.Errorf("%s: the search and the menu are at %v, and then at %v", view.href, before.Placed, slow.Placed)
				}
			}
		})
	}
}

func TestASlowViewShowsWhatThisBrowserShowedThereLast(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.crew = staffed()
	m := w.mute(1200)
	m.goes(listed)
	var left int64
	m.Run("JSON.parse(localStorage.getItem('satelle-page "+listed+"').split('\\n')[0]).left", &left)
	from := time.UnixMilli(left).UTC().Format("2006-01-02T15:04:05Z")

	m.goes(home)
	m.clicks(entry(listed), release, 1100, "#s-sto_5 .title", 1100)
	m.lands("document.querySelector('.item-title')?.textContent === 'Untouched haiku' && document.querySelector('.message textarea')")
	seen := m.looks(2)
	if kept := seen[0]; kept.Bones || kept.Title != "Stories" || kept.Name != "Stories · Scriptorium" || !slices.Equal(kept.Marked, []string{listed}) ||
		!strings.Contains(kept.Text, "Untouched haiku") || kept.From != from || !strings.Contains(kept.Over, "The server has not sent this page yet.") || kept.Usable != 0 {
		t.Errorf("a list that was seen at %s is shown as %+v", from, kept)
	}
	if next := seen[1]; !next.blank() || !next.Blank {
		t.Errorf("a link in the data from before leads to %+v", next)
	}

	m.goes(membersAt)
	m.goes(home)
	m.clicks(entry(membersAt), release, 1100)
	m.lands("document.querySelector('#member-bo')")
	if members := m.looks(1)[0]; !members.blank() || members.Title != "Members" {
		t.Errorf("a page that is never kept is shown as %+v", members)
	}

	w.nextSession()
	m.goes(home)
	m.clicks(entry(listed), release, 1100)
	m.lands("document.querySelector('#s-sto_5')")
	if other := m.looks(1)[0]; !other.blank() || strings.Contains(other.Text, "haiku") {
		t.Errorf("after another sign-in the list is shown as %+v", other)
	}
}

func TestASlowStoryOfAListHasAPlaceholderForItsTitle(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	act := withPicture(w)
	w.beside("fac_2", "Bindery")
	m := w.mute(1200)
	const other = "#factories a[href^='/f/fac_2/']"
	for _, c := range []struct{ what, from, link, title string }{
		{"a story", listed, "#s-sto_1 .title", ""},
		{"a filter", listed, ".tabs a[href*='show=']", "Stories"},
		{"another factory", listed, other, "as before"},
		{"a picture", home + "acts/" + act, "a:has(img)", "as before"},
	} {
		m.goes(c.from)
		m.Run("localStorage.clear()", nil)
		before := m.now()
		if c.link == other {
			m.Click(".site-header .factory")
			m.Wait("document.querySelector('#factories').matches(':popover-open')")
		}
		m.clicks(c.link, hold, 1100)
		m.Wait("window.ended")
		switch seen := m.looks(1)[0]; {
		case c.title == "as before":
			if seen.Bones || seen.Over != "" || seen.Title != before.Title || seen.Name != before.Name || seen.Line != waits {
				t.Errorf("a slow link to %s changes the page to %+v", c.what, seen)
			}
		case c.title == "":
			if !seen.blank() || !seen.Blank || seen.Title != "" || len(seen.Marked) != 0 || seen.Name != "Scriptorium" {
				t.Errorf("a slow link to %s shows %+v", c.what, seen)
			}
		default:
			if !seen.blank() || seen.Blank || seen.Title != c.title || !slices.Equal(seen.Marked, []string{listed}) {
				t.Errorf("a slow link to %s shows %+v", c.what, seen)
			}
		}
	}
}

func withPicture(w *world) (act string) {
	w.t.Helper()
	w.asks("sto_1", choosing)
	w.keeps()
	files := []ledger.Attachment{came("the door.png", "image/png", 3<<10)}
	n := w.called("sto_1")
	a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: files}
	w.must(w.book.ReplyWith(n, "1", a.Reason, files, as(a)))
	a.Event = uint64(len(w.source.events["fac_1"]))
	w.source.acts = []cloud.Act{a}
	return a.ID
}

func (m *mute) every() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	each := m.each
	m.each = nil
	return each
}

func TestASlowViewIsAskedForOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	picture := home + "acts/" + withPicture(w) + "/attachments/1"
	m := w.mute(1200)
	const story = "#s-sto_1 .title"
	asked := func(what, selector, then string) glance {
		t.Helper()
		m.clicks(selector, "async () => { document.querySelector('.entries img')?.scrollIntoView(); await look(); await tick(15000); await look(); await fetch('/release'); }", 1100)
		m.Wait("!window.stale && " + then)
		seen := m.looks(3)
		if seen[0].Title == "Active" || !seen[0].Bones && seen[0].Over == "" {
			t.Errorf("%s: the slow view is not seen: %+v", what, seen[0])
		}
		return seen[2]
	}
	m.goes(home)
	asked("a view that was not seen", entry(listed), "document.querySelector('#s-sto_1')")
	w.equal("a view that was not seen asks for", m.whileSilent, "GET "+listed)

	m.goes(home)
	asked("a view that was seen", entry(listed), "document.querySelector('#s-sto_1')")
	w.equal("a view that was seen asks for", m.whileSilent, "GET "+listed)

	const shows = "document.querySelector('.item-title') && document.querySelector('.entries img')"
	at := ""
	m.goes(listed)
	m.Run("document.querySelector('"+story+"').getAttribute('href')", &at)
	m.goes(at)
	m.Run("document.querySelector('.entries img').scrollIntoView()", nil)
	m.asksFor(picture)
	m.goes(listed)
	kept := asked("a story with a picture", story, shows)
	w.equal("a story with a picture asks for", m.whileSilent, "GET "+at)
	if kept.Over == "" || !slices.Equal(slices.Compact(kept.Pictures), []string{"the door.png"}) || !strings.Contains(kept.Text, "the door.png") {
		t.Errorf("under the overlay the picture is shown as %q in %+v", kept.Pictures, kept)
	}
	m.Run("document.querySelector('.entries img').scrollIntoView()", nil)
	m.asksFor(picture)
}

func (m *mute) asksFor(path string) {
	m.w.t.Helper()
	for end := time.Now().Add(30 * time.Second); !slices.ContainsFunc(m.every(), func(one string) bool { return strings.HasPrefix(one, "GET "+path) }); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			m.w.t.Fatalf("the page never asks for %s", path)
		}
	}
}

func TestARefusalTakesThePlaceOfTheSlowView(t *testing.T) {
	t.Parallel()
	w := filled(t)
	m := w.mute(1200)
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		for _, kept := range []bool{true, false} {
			m.fault = 0
			m.goes(listed)
			if m.goes(home); !kept {
				m.Run("localStorage.clear()", nil)
			}
			m.fault = status
			m.clicks(entry(listed), release, 1100)
			m.Wait("!window.stale && document.body.innerText.trim() === " + quoted(refusal))
			if slow := m.looks(1)[0]; slow.Title != "Stories" || (slow.Over != "") != kept || slow.Bones == kept {
				t.Errorf("before the %d the view is shown as %+v, and was kept: %t", status, slow, kept)
			}
		}
	}
}

func TestBackFromASlowViewLeadsToThePageBefore(t *testing.T) {
	t.Parallel()
	const words = "because I sa"
	story, last := listed+"/sto_5", home+"workflows"
	for name, switches := range map[string][]string{"as it is": nil, "without its page cache": {bypassed}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := filled(t)
			m := w.mute(1200, switches...)
			m.Look(1200, 300, "light", "reduce")
			m.goes(listed)
			m.goes(story)
			m.Run("document.querySelector('.message textarea').focus({preventScroll: true})", nil)
			m.Type(words)
			for _, at := range []int{1100, 500} {
				m.Run("window.ended = false", nil)
				m.clicks(entry(last), gone, 0, at)
				m.Wait("window.ended")
				seen := m.looks(3)
				before, slow, after := seen[0], seen[1], seen[2]
				if at > 1000 && (slow.Title != "Workflows" || slow.Top != 0) || before.Top == 0 || before.Typed != words {
					t.Errorf("the page %+v becomes %+v after %d ms", before, slow, at)
				}
				if after.Line != "" || after.Typed != words || after.Top != before.Top || after.Name != before.Name || after.Title != before.Title || !slices.Equal(after.Marked, before.Marked) || after.Bones || after.Over != "" {
					t.Errorf("going back after %d ms leads to %+v, and it was %+v", at, after, before)
				}
				m.Run("fetch('/release').then(() => new Promise(requestAnimationFrame)).then(() => true)", nil)
				if late := m.now(); late.Title != before.Title || late.Typed != words {
					t.Errorf("the answer that comes after going back changes the page to %+v", late)
				}
				m.every()
				m.Run("tick(11000)", nil)
				m.asksFor(home + "changes")
			}
			m.clicks(entry(last), release, 1100)
			m.lands("location.pathname === " + quoted(last))
			if slow := m.looks(1)[0]; slow.Title != "Workflows" {
				t.Errorf("the slow view is not seen: %+v", slow)
			}
			m.Run("window.stale = true", nil)
			m.Click(entry(home + "tasks"))
			for _, press := range []struct{ way, path string }{{"", home + "tasks"}, {"back", last}, {"back", story}, {"back", listed}, {"forward", story}, {"forward", last}, {"forward", home + "tasks"}} {
				if press.way != "" {
					m.Run("void setTimeout(() => history."+press.way+"())", nil)
					m.Run("void tick(0)", nil)
				}
				m.Wait("location.pathname === " + quoted(press.path) + " && document.querySelector('#main h1') && document.querySelector('.taken').textContent === ''")
				if at := m.standing(); at.Bones || at.Over != "" || press.path == story && press.way == "back" && (at.Typed != words || at.Top == 0) {
					t.Errorf("%s to %s shows %+v", press.way, press.path, at)
				}
			}
		})
	}
}

func (m *mute) standing() glance {
	m.w.t.Helper()
	m.Run(slowly, nil)
	return m.now()
}
