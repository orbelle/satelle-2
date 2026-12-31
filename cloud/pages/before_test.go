package pages_test

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	over     = "document.querySelector('#main > .before[data-reading]')"
	bare     = "document.querySelector('.bones')"
	keptHere = "Object.keys(localStorage).filter(name => name.startsWith('satelle-page ')).sort().join(' ')"
	fromTime = over + ".querySelector('time:not([data-ago])').dateTime"
	haiku    = "document.querySelector('#s-sto_5 .title')?.textContent"
)

func (d *desk) unmakes() {
	d.w.t.Helper()
	d.change(func() {
		w := d.w
		w.lengthens()
		w.source.held.mu.Lock()
		defer w.source.held.mu.Unlock()
		_, err := w.source.held.conn.Exec(w.t.Context(), "DELETE FROM cloud.states WHERE factory = $1", w.source.held.of["fac_1"])
		w.must(err)
	})
}

func (d *desk) renames() {
	d.w.t.Helper()
	d.w.must(d.w.book.Reword("sto_5", engine.Created{Title: "A haiku with a new name"}, patron))
}

func (d *desk) comes() {
	d.w.t.Helper()
	d.w.makes()
	d.change(func() {})
}

func (d *desk) tab(path string) (back func()) {
	d.w.t.Helper()
	back = d.Tab()
	d.Before(clock)
	d.Look(1600, 1000, "light", "no-preference")
	d.open(path)
	return back
}

func TestAnOpenPageKeepsItsDataWhileTheFactoryIsReadAgain(t *testing.T) {
	t.Parallel()
	for path, row := range map[string]string{listed: "#s-sto_5", membersAt: "#member-bo"} {
		w := filled(t)
		w.source.old = path == listed
		w.source.crew, w.source.rights = staffed(), []string{engine.RightSee, engine.RightManage}
		d := w.desk(path)
		d.Run("window.rows = [...document.querySelectorAll('tr.row')], true", nil)
		d.is(path+" has its data", "document.querySelector('"+row+"') && !"+over)
		d.unmakes()
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("%s: once the factory is read again the page asks for %q", path, got)
		}
		d.is(path+" while the factory is read", over+" && !"+bare+" && rows.length > 1 && [...document.querySelectorAll('tr.row')].every((r, i) => r === rows[i]) && "+readSoFar(0))
	}
}

func TestAPageThatIsOpenedAnewShowsWhatThisBrowserSawLast(t *testing.T) {
	t.Parallel()
	w := before(filled(t))
	d := w.desk(listed)
	d.change(d.renames)
	d.tick(10 * time.Second)
	d.unmakes()
	const seen = over + " && !" + bare + " && " + haiku + " === 'A haiku with a new name' && document.title.startsWith('Stories')"
	d.open(listed)
	d.is("after a reload", seen)
	back := d.tab(listed)
	d.is("in another tab", seen)
	d.open(listed + "?category=verse")
	d.is("at an address that was not seen", bare+" && !"+over+" && !document.querySelector('tr.row')")
	back()
}

func TestTheOverlaySaysHowFarTheFactoryIsReadAndFromWhenTheDataIs(t *testing.T) {
	t.Parallel()
	w := before(filled(t))
	d := w.desk(listed)
	d.tick(10 * time.Second)
	confirmed := ""
	d.Run(bar+".querySelector('time').dateTime", &confirmed)
	d.unmakes()
	d.tick(10 * time.Second)
	says := func(what string, n int) {
		t.Helper()
		d.is(what, over+".innerText.includes('This factory is being read.') && "+readSoFar(n))
		d.is(what, fmt.Sprintf("%s === %q && %s.innerText.includes('from before: from %s UTC, ')", fromTime, confirmed, over, strings.Replace(confirmed[:16], "T", " ", 1)))
		d.is(what, "(age => "+over+".querySelector('[data-ago]').textContent === (age < 60 ? age + 's' : Math.floor(age / 60) + 'm ' + age % 60 + 's'))(Math.max(0, Math.floor((Date.now() - Date.parse('"+confirmed+"')) / 1000)))")
	}
	says("on the open page", 0)
	d.tick(time.Minute)
	d.Click("#refresh button")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	d.is("after a press", bar+".querySelector('.said').textContent === 'This factory is still being read.'")
	says("a minute later", 0)
	w.round()
	w.restart()
	d.tick(10 * time.Second)
	says("once a part was read", 500)
	d.open(listed)
	says("after a reload", 500)
}

func TestTheDataUnderTheOverlayIsReadAndItsLinksWork(t *testing.T) {
	t.Parallel()
	w := before(lengthy(t))
	desks := map[int]*desk{360: w.desk(home), 1440: w.desk(home)}
	const tops = "[...document.querySelectorAll('#main h1, .find input, .views a, tr.row')].map(e => e.getBoundingClientRect().top).join()"
	for width, d := range desks {
		d.Look(width, 700, "light", "reduce")
		d.open(listed)
		d.Run("window.tops = "+tops+", true", nil)
	}
	desks[360].unmakes()
	veiled := strings.NewReplacer("over.forEach(fill);", "over.forEach(fill); fill(veil);", "fill(getComputedStyle(e).color);", "fill(getComputedStyle(e).color); fill(veil);",
		"const bad = [];", "const bad = [], veil = getComputedStyle(document.querySelector('.before'), '::before').backgroundColor;").
		Replace(fmt.Sprintf(browsertest.Unreadable, "#main > :not(.before) *"))
	for width, d := range desks {
		d.tick(10 * time.Second)
		at := fmt.Sprintf("at %d pixels", width)
		d.is(at+" nothing moves when the overlay comes", over+" && tops === "+tops)
		for _, scheme := range []string{"light", "dark"} {
			d.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			var bad []string
			if d.Run(veiled, &bad); len(bad) != 0 {
				t.Errorf("%s, %s: these are below 4.5:1 under the overlay: %q", at, scheme, bad)
			}
			if d.Run(fmt.Sprintf(browsertest.Unreadable, ".before *"), &bad); len(bad) != 0 {
				t.Errorf("%s, %s: these are below 4.5:1 on the card: %q", at, scheme, bad)
			}
		}
		d.is(at+" the card fits", over+".scrollWidth <= innerWidth && document.documentElement.scrollWidth <= innerWidth")
		d.Run("scrollTo({top: document.documentElement.scrollHeight, behavior: 'instant'})", nil)
		d.is(at+" the last row comes above the card", "scrollY > 0 && [...document.querySelectorAll('tr.row')].at(-1).getBoundingClientRect().bottom <= "+over+".getBoundingClientRect().top")
		d.Run("scrollTo({top: 0, behavior: 'instant'})", nil)
		d.is(at+" a row below the card takes the click", "(r => document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2).closest('tr.row'))("+over+".getBoundingClientRect())")
		d.Click("#s-sto_14 .title")
		d.Wait("location.pathname.includes('/sto_14/') && window.tick && document.querySelector('[data-reading]')")
	}
}

func TestTheNewDataComesByItselfAndLeavesWhatThePersonDid(t *testing.T) {
	t.Parallel()
	t.Run("on a story", func(t *testing.T) {
		t.Parallel()
		w := filled(t)
		w.makes()
		d := w.desk(listed + "/sto_5")
		d.Look(1200, 400, "light", "reduce")
		d.change(d.renames)
		d.unmakes()
		d.open(listed + "/sto_5")
		d.is("after a reload", over+" && document.querySelector('.item-title').textContent === 'Untouched haiku'")
		d.Run(`(() => {
			window.reason = document.querySelector('.message textarea[name=reason]');
			reason.focus({preventScroll: true});
			reason.value = 'because I sa';
			scrollBy({top: reason.getBoundingClientRect().top - 150, behavior: 'instant'});
			window.place = reason.getBoundingClientRect().top;
			window.chosen = document.querySelector('.item-title');
			getSelection().selectAllChildren(chosen);
		})()`, nil)
		const stays = "reason.isConnected && reason.value === 'because I sa' && scrollY > 0 && Math.abs(reason.getBoundingClientRect().top - place) <= 1"
		d.comes()
		d.tick(10 * time.Second)
		d.is("while text is selected", stays+" && String(getSelection()) === 'Untouched haiku' && "+over+".innerText.includes('What is new is shown once no text is selected.')")
		d.Run("getSelection().removeAllRanges()", nil)
		d.Wait("!" + over + " && document.querySelector('.item-title').textContent === 'A haiku with a new name'")
		d.is("once the data has come", stays)
	})
	t.Run("on the requests of whoever follows", func(t *testing.T) {
		t.Parallel()
		w := filled(t)
		w.apply(full)
		w.source.rights = []string{engine.RightFollow, engine.RightAsk}
		w.makes()
		d := w.desk(home)
		d.unmakes()
		d.open(home)
		d.is("after a reload", over+" && document.querySelector('h1').textContent === 'Your requests'")
		d.Run("window.wish = document.querySelector('textarea[name=text]'); wish.focus(); wish.value = 'A shorter o', true", nil)
		d.comes()
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("the requests come with %q", got)
		}
		d.is("once the data has come", "!"+over+" && wish.isConnected && wish.value === 'A shorter o' && document.activeElement === wish")
		if got := d.tick(10 * time.Minute); got != "" {
			t.Errorf("once the requests have come the page asks for %q", got)
		}
	})
}

func TestOnlyTheSameSignInSeesWhatWasKept(t *testing.T) {
	t.Parallel()
	const empty = bare + " && !" + over + " && !document.querySelector('tr.row')"
	t.Run("the next sign-in", func(t *testing.T) {
		t.Parallel()
		w := before(filled(t))
		d := w.desk(listed)
		d.unmakes()
		w.nextSession()
		d.tick(10 * time.Second)
		d.is("on the open page", empty)
		d.is("in the browser", keptHere+" === ''")
	})
	t.Run("the next sign-in opens the page", func(t *testing.T) {
		t.Parallel()
		w := before(filled(t))
		d := w.desk(listed)
		d.is("in the browser", keptHere+" === 'satelle-page "+listed+"'")
		d.unmakes()
		w.nextSession()
		d.open(listed)
		d.is("in a new load", empty+" && "+keptHere+" === ''")
	})
	t.Run("signed out beside another tab", func(t *testing.T) {
		t.Parallel()
		w := filled(t)
		d := w.desk(listed)
		back := d.tab(home)
		d.is("before", keptHere+".includes('"+listed+"') && "+keptHere+".includes('"+home+"')")
		d.signsOut()
		d.is("after signing out", keptHere+" === ''")
		back()
		d.change(d.renames)
		d.tick(10 * time.Second)
		d.Run("window.left = true; location.reload()", nil)
		d.Wait("!window.left && window.tick")
		d.is("the other tab keeps none again", keptHere+" === ''")
	})
	t.Run("whoever only follows now", func(t *testing.T) {
		t.Parallel()
		w := before(filled(t))
		d := w.desk(home)
		d.unmakes()
		w.source.rights = []string{engine.RightFollow}
		d.open(home)
		d.is("in a new load", empty+" && document.querySelector('h1').textContent === 'Your requests'")
	})
}

func TestARefusedPageLeavesTheScreenAndTheBrowser(t *testing.T) {
	t.Parallel()
	const line = "document.querySelector('#refresh p').innerText"
	for path, rights := range map[string][]string{listed: nil, home: {engine.RightFollow}} {
		for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
			t.Run(fmt.Sprintf("%d of %s", status, cmp.Or(strings.TrimPrefix(path, home), "own")), func(t *testing.T) {
				t.Parallel()
				w := before(filled(t))
				w.source.rights = rights
				w.makes()
				d := w.desk(path)
				d.unmakes()
				d.open(path)
				d.is("at first", over)
				d.serve(http.StatusServiceUnavailable, nil)
				d.tick(10 * time.Second)
				d.is("while the server is silent", over+" && "+keptHere+" !== ''")
				d.serve(status, nil)
				d.tick(20 * time.Second)
				d.is("once it refuses", "!"+over+" && "+keptHere+" === '' && document.querySelector('#main').innerText.replace('Refresh', '').trim().endsWith("+line+") && "+line+".startsWith('The server refuses this page, or it is not there.')")
				d.is("once it refuses", "!document.querySelector('#main :is(h1, tr, .views)') && !document.title.includes('Scriptorium')")
				d.serve(0, nil)
				d.comes()
				d.move("#refresh button")
				d.tick(40 * time.Second)
				d.is("once it answers again", "document.querySelector('#main h1') && !document.querySelector('[data-reading]') && !document.querySelector('#main').innerText.includes('refuses')")
			})
		}
	}
}

func TestAPageWithAKeyOrAnInvitationIsNotKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew, w.source.slack, w.source.github = staffed(), &cloud.SlackLink{}, &cloud.GitHubLink{}
	d := w.desk(listed)
	for _, path := range []string{membersAt, home + "slack", home + "github"} {
		d.open(path)
		d.is(path, "document.querySelector('#main h1')")
	}
	d.open(membersAt)
	d.Run("document.querySelector('.invite [name=address]').value = 'eve@example.com'; document.querySelector('.invite [name=name]').value = 'eve'; document.querySelector('.invite [name=role][value=mute]').checked = true", nil)
	d.Click(".invite button")
	d.Wait("document.querySelector('#link')?.innerText.includes('/invitation/')")
	secret := ""
	d.Run("document.querySelector('#link').innerText", &secret)
	d.open(home + "stories")
	d.is("only the stories are kept", keptHere+" === 'satelle-page "+listed+"'")
	d.is("only the stories are kept for the way back", "Object.keys(sessionStorage).filter(name => name.startsWith('satelle-list ')).join() === 'satelle-list "+listed+"?'")
	d.is("the invitation is not kept", fmt.Sprintf("![...Object.values(localStorage), ...Object.values(sessionStorage)].some(text => text.includes('/invitation/') || text.includes(%q))", strings.TrimSpace(secret)))
}

func TestWhatIsKeptHasALimitAndThePageWorksWithoutTheStorage(t *testing.T) {
	t.Parallel()
	const lays = `(size => { for (const [i, name] of ['oldest', 'older', 'old'].entries())
		localStorage.setItem('satelle-page /f/' + name, JSON.stringify({form: 'token', left: i + 1, kind: 'stories', title: name}) + '\n' + 'x'.repeat(size)); })`
	const names = "Object.keys(localStorage).filter(name => name.startsWith('satelle-page ')).map(name => name.slice(14)).sort().join(' ')"
	t.Run("the limit", func(t *testing.T) {
		t.Parallel()
		d := filled(t).desk("/f/")
		d.Run(lays+"(665000)", nil)
		d.open(listed)
		d.is("the oldest goes", names+" === '"+strings.TrimPrefix(listed, "/")+" f/old f/older'")
	})
	t.Run("a full storage", func(t *testing.T) {
		t.Parallel()
		d := filled(t).desk("/f/")
		d.Run(lays+"(10)", nil)
		d.Before(`(() => { const set = Storage.prototype.setItem; Storage.prototype.setItem = function (name, value) {
			if (name.startsWith('satelle-page ') && Object.keys(this).filter(n => n !== name && n.startsWith('satelle-page ')).length > 1) throw new DOMException('full', 'QuotaExceededError');
			set.call(this, name, value); }; })()`)
		d.open(listed)
		d.is("the oldest make room", names+" === '"+strings.TrimPrefix(listed, "/")+" f/old'")
	})
	t.Run("no storage", func(t *testing.T) {
		t.Parallel()
		w := before(filled(t))
		d := w.desk(listed)
		d.Before("Object.defineProperty(window, 'localStorage', {get() { throw new DOMException('no', 'SecurityError'); }})")
		d.open(listed)
		d.change(d.renames)
		d.tick(10 * time.Second)
		d.is("the page refreshes", haiku+" === 'A haiku with a new name'")
		d.unmakes()
		d.tick(10 * time.Second)
		d.is("the open page keeps its data", over+" && "+haiku)
		d.open(listed)
		d.is("a new load has none", bare+" && !"+over)
		d.comes()
		d.tick(10 * time.Second)
		d.is("the data comes", "!document.querySelector('[data-reading]') && "+haiku)
	})
}

func TestTheOverlayAsksForNoMoreThanTheSkeleton(t *testing.T) {
	t.Parallel()
	for path, rights := range map[string][]string{listed: nil, home: {engine.RightFollow}} {
		w := before(filled(t))
		w.source.rights = rights
		before := w.desk(path)
		before.unmakes()
		first := w.desk(path)
		var asked [2][]string
		for i, d := range []*desk{before, first} {
			asked[i] = append(asked[i], d.open(path))
		}
		before.is(path+" was seen", over)
		first.is(path+" was not seen", bare+" && !"+over)
		each := func(wait time.Duration, then string) {
			t.Helper()
			for i, d := range []*desk{before, first} {
				if then != "" {
					d.Run(fmt.Sprintf("void tick(%d)", wait.Milliseconds()), nil)
					d.Wait("window.tick && (!" + bar + " || " + quiet + ") && " + then)
					asked[i] = append(asked[i], d.requests())
					continue
				}
				asked[i] = append(asked[i], d.tick(wait))
			}
		}
		each(10*time.Second, "")
		for range 12 {
			each(10*time.Second, "")
		}
		w.round()
		w.restart()
		each(10*time.Second, readSoFar(500))
		w.makes()
		w.restart()
		each(10*time.Second, "!document.querySelector('[data-reading]')")
		if !slices.Equal(asked[0], asked[1]) || asked[0][len(asked[0])-1] != "changes page" {
			t.Errorf("%s asks for %q under the overlay, and for %q without it", path, asked[0], asked[1])
		}
	}
}

func TestAScreenReaderIsToldOnceThatTheDataIsFromBefore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what, path string
		rights     []string
		anew       bool
	}{{"an open page", listed, nil, false}, {"a page that is loaded", listed, nil, true}, {"the requests of whoever follows", home, []string{engine.RightFollow}, true}} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			w := before(filled(t))
			w.source.rights = c.rights
			d := w.desk(c.path)
			d.Before(`document.addEventListener('DOMContentLoaded', () => { window.heard = [];
				new MutationObserver(all => all.forEach(m => { const e = m.target.nodeType === 1 ? m.target : m.target.parentElement;
					if (e?.closest('[role=status], [aria-live]') && e.textContent) heard.push(e.textContent); })).observe(document.body, {childList: true, characterData: true, subtree: true}); })`)
			d.open(c.path)
			d.unmakes()
			if c.anew {
				d.open(c.path)
			}
			d.tick(10 * time.Second)
			for range 2 {
				w.round()
				w.restart()
				d.tick(10 * time.Second)
			}
			d.is(c.what, over+" && "+readSoFar(1000)+" && heard.join() === 'The data shown is from before. New data is being read.'")
			d.comes()
			d.tick(10 * time.Second)
			d.is(c.what+" once the data has come", "!"+over+" && ![...document.querySelectorAll('[role=status]')].some(e => e.textContent.includes('from before'))")
		})
	}
}
