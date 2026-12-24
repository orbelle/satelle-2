package pages_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	ode    = "sto_10b042ea"
	ballad = "sto_2fcd0e1a"
	sonnet = "sto_3ab0c1d2"

	clipboard = `(() => {
		window.copied = [];
		navigator.clipboard.writeText = text => { copied.push(text); return window.refuses ? Promise.reject(new Error('no')) : Promise.resolve(); };
	})()`
	speaker = "document.querySelector('body > .said[role=status]')"
	silent  = "!document.querySelector('[data-copied]') && " + speaker + ".textContent === ''"
)

func (w *world) copier(path string) *desk {
	w.t.Helper()
	d := w.desk(path)
	d.Before(clipboard)
	d.open(path)
	return d
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

func one(selector string) string { return "document.querySelector(" + quoted(selector) + ")" }

func claims(selector string) string {
	return fmt.Sprintf("getComputedStyle(%s, '::after').content === '\"Copied\"'", one(selector))
}

func (d *desk) copies(what, selector, id string) {
	d.w.t.Helper()
	d.Run("copied = []; window.address = document.URL", nil)
	d.Click(selector)
	d.Wait("copied.length")
	d.Wait(speaker + ".textContent === " + quoted("Copied "+id))
	d.is(what, fmt.Sprintf("copied.length === 1 && copied[0] === %s && document.URL === address && %s.textContent === %[1]s && %s", quoted(id), one(selector), claims(selector)))
	d.Run("tick(1500)", nil)
	d.is(what+", a moment later", silent)
}

func inkOf(w *world) (action uint64) {
	w.t.Helper()
	w.create(ballad, engine.Created{Title: "Ballad"})
	w.create(ode, engine.Created{Title: "Ode", Text: "It follows " + ballad + " in time."})
	asks := errand
	asks.Reason = "The mill has only the paper of " + ballad + "."
	action, err := w.book.Ask(ode, asks, keeper)
	w.must(err)
	return action
}

func TestAClickOnAnIDInAListCopiesItAndLeavesTheRowAsItIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(4, "nuc"))
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.Epics = &engine.Epics{Tag: "aim"}
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	})
	w.create("sto_1", engine.Created{Title: "Ode", Tags: []string{"aim:web"}})
	action := w.asks("sto_2", errand)
	w.asks("sto_3", choosing)
	reply := w.reader().answers("sto_3", "2")
	w.pleads("ask_1", "A wish", "", engine.Origin{})
	w.create("sto_4", engine.Created{Title: "Ballad"})
	w.queued("sto_4")
	w.must(w.book.Do(w.offer(), patron, ""))
	d := w.copier(home)
	for _, c := range []struct{ path, key, id string }{
		{home, "s-sto_2", fmt.Sprint(action)},
		{needs, "s-sto_2", fmt.Sprint(action)},
		{needs, reply.ID, fmt.Sprint(reply.For)},
		{listed, "s-sto_1", "sto_1"},
		{listed + "?kind=task", "s-tsk_1", "tsk_1"},
		{asked, "s-ask_1", "ask_1"},
		{epics + "?open=epic-web", "in-web:sto_1", "sto_1"},
	} {
		what := c.path + " " + c.key
		d.open(c.path)
		row := fmt.Sprintf("[id=%q]", c.key)
		id := row + " .id [data-id]"
		d.copies(what+" while it is closed", id, c.id)
		d.is(what+" stays closed", "!"+one(row+" + tr.detail")+" && "+one(row+" .turn")+".ariaExpanded === 'false'")
		d.Click(row + " td:last-child")
		d.Wait(one(row+" + tr.detail") + " && " + quiet)
		d.copies(what+" while it is open", id, c.id)
		d.is(what+" stays open", one(row+" + tr.detail")+" && "+one(row+" .turn")+".ariaExpanded === 'true'")
	}
}

func TestAnIDInAnOpenedPartOrOnThePageOfAStoryIsCopiedAndALinkToAStoryStaysALink(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	action := fmt.Sprint(inkOf(w))
	w.create(sonnet, engine.Created{Title: "Sonnet", Tags: []string{"depends-on:" + ballad}})
	w.create("sto_4", engine.Created{})
	w.queued("sto_4")
	w.must(w.book.Do(w.offer(), patron, ""))
	d := w.copier(home)
	of := func(id string) string { return fmt.Sprintf(" [data-id=%q]", id) }
	for _, page := range []struct {
		path   string
		copies [][2]string
	}{
		{opens(needs, ode), [][2]string{{".tags .chip", ode}, {".action .quiet", action}, {".action .text", ballad}}},
		{opens(listed+"?q=sonnet", sonnet), [][2]string{{".fields dd >", sonnet}, {".fields .chip", ballad}}},
		{listed + "/" + sonnet, [][2]string{{".fields .chip", ballad}}},
		{listed + "/" + ode, [][2]string{{".fields dd >", ode}, {".md", ballad}, {"#ledger", action}}},
	} {
		d.open(page.path)
		for _, c := range page.copies {
			d.copies(page.path+" "+c[0], c[0]+of(c[1]), c[1])
		}
	}
	for _, c := range []struct{ path, link, leads string }{
		{opens(needs, ode), ".tags .chip a", listed + "/" + ode},
		{opens(needs, ode), ".open-story", listed + "/" + ode},
		{listed + "/tsk_1", ".fields dd > a[href$='/sto_4']", listed + "/sto_4"},
		{opens(listed+"?q=sonnet", sonnet), fmt.Sprintf(".fields .chip button[value=%q]", "depends-on:"+ballad), listed},
	} {
		d.open(c.path)
		d.Click(c.link)
		d.Wait(fmt.Sprintf("document.URL !== %q && location.pathname === %q && window.copied", d.base+c.path, c.leads))
		d.is(c.path+" "+c.link, "copied.length === 0")
	}
	d.is("the topic of a tag filters by the whole tag", "new URLSearchParams(location.search).get('tag') === "+quoted("depends-on:"+ballad))
}

func TestACopiedIDSaysSoForAMomentWithoutMovingItsRow(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.asks("sto_6", errand)
	d := w.copier(home)
	const boxes = `JSON.stringify([...document.querySelectorAll('tr.row, tr.row td, tr.row td *')].filter(e => !e.closest('time')).map(e => e.getBoundingClientRect()).map(r => [r.x, r.y + scrollY, r.width, r.height]))`
	for path, keys := range map[string][2]string{listed: {"s-sto_5", "s-sto_2"}, needs: {"s-sto_6", "s-sto_3"}} {
		d.open(path)
		first, second := "#"+keys[0]+" .id [data-id]", "#"+keys[1]+" .id [data-id]"
		d.Run("window.boxes = "+boxes+"; window.high = document.documentElement.scrollHeight", nil)
		still := func(when string) {
			t.Helper()
			d.is(path+" "+when+" nothing has moved", boxes+" === window.boxes && document.documentElement.scrollHeight === high")
		}
		d.Click(first)
		d.Wait(claims(first))
		still("while the first says it")
		d.Run("tick(1000)", nil)
		d.is(path+" after a second", claims(first))
		d.Click(second)
		d.Wait(claims(second))
		d.is(path+" once the second is copied", "document.querySelectorAll('[data-copied]').length === 1")
		still("while the second says it")
		d.Run("tick(1400)", nil)
		d.is(path+" when the time of the first is over", claims(second))
		d.Run("tick(100)", nil)
		d.is(path+" when the time of the second is over", silent)
		still("afterwards")
	}
}

func TestAnIDThatTheBrowserDoesNotCopyIsSelectedAndNothingSaysThatItWasCopied(t *testing.T) {
	t.Parallel()
	d := filled(t).copier(listed)
	const id = "#s-sto_5 .id [data-id]"
	for name, before := range map[string]string{
		"the browser refuses":     "window.refuses = true",
		"there is no clipboard":   "Object.defineProperty(navigator, 'clipboard', {value: undefined})",
		"the clipboard is broken": "navigator.clipboard.writeText = () => { throw new Error('no'); }",
	} {
		d.open(listed)
		d.Click("#s-sto_2 .id [data-id]")
		d.Wait(claims("#s-sto_2 .id [data-id]"))
		d.Run(before, nil)
		d.Click(id)
		d.Wait("String(getSelection()) === 'sto_5'")
		d.is(name, "!document.querySelector('[data-copied]') && "+speaker+".textContent === 'Not copied. sto_5 is selected.'")
		d.is(name+" the row", "!document.querySelector('tr.detail')")
	}
}

func TestAnIDIsReachedAndCopiedByKeyboardAndSaysWhatItDoes(t *testing.T) {
	t.Parallel()
	d := filled(t).copier(listed)
	d.Look(1600, 300, "light", "no-preference")
	d.Run("window.heard = []; new MutationObserver(() => "+speaker+".textContent && heard.push("+speaker+".textContent)).observe("+speaker+", {childList: true}); document.querySelector('#main').focus()", nil)
	const at = "document.activeElement"
	id := ""
	for range 60 {
		d.Press("Tab")
		if d.Run(at+".closest('.id') ? "+at+".getAttribute('data-id') : ''", &id); id != "" {
			break
		}
	}
	if id == "" {
		t.Fatal("the keyboard reaches no ID")
	}
	d.is("the ID has the keyboard and shows it", "(s => s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2)(getComputedStyle("+at+"))")
	d.is("what a screen reader is told", fmt.Sprintf("%s.getAttribute('role') === 'button' && %[1]s.getAttribute('aria-label') === %[2]q && %[1]s.title === %[2]q", at, "Copy "+id))
	d.is("the page can scroll", "document.documentElement.scrollHeight > innerHeight + 100")
	d.Run("window.height = scrollY", nil)
	for n, key := range []string{"Enter", "Space"} {
		d.Press(key)
		d.Wait(fmt.Sprintf("heard.length === %d", n+1))
		d.Run(at+".dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', repeat: true, bubbles: true, cancelable: true}))", nil)
		d.is(key, fmt.Sprintf("copied.length === %d && copied.every(c => c === %[2]q) && heard.every(h => h === %[3]q) && scrollY === height && !document.querySelector('tr.detail')", n+1, id, "Copied "+id))
		d.Run("tick(1500)", nil)
		d.is(key+", a moment later", silent)
	}
	d.is("the words for a screen reader are not seen", speaker+".getBoundingClientRect().width <= 1")
	other := "#s-sto_5 .id [data-id]"
	d.Run("window.back = getComputedStyle("+one(other)+").backgroundColor", nil)
	d.Hover(other)
	d.Wait("getComputedStyle(" + one(other) + ").backgroundColor !== back")
	d.is("the pointer", "getComputedStyle("+one(other)+").cursor === 'copy'")
}

func TestARefreshLeavesTheMessageOfACopiedIDAndCopiesNothing(t *testing.T) {
	t.Parallel()
	w := filled(t)
	inkOf(w)
	d := w.copier(listed)
	id := "#s-sto_5 .id [data-id]"
	for name, c := range map[string]struct {
		change func()
		so     string
	}{
		"its row has a new title":      {func() { w.must(w.book.Reword("sto_5", engine.Created{Title: "A haiku with a new name"}, patron)) }, "document.querySelector('#s-sto_5 .turn').textContent === 'A haiku with a new name' && node.isConnected"},
		"the row goes to another list": {func() { w.toInking("sto_5") }, "!node.isConnected"},
	} {
		d.open(listed)
		d.Run("tick(9000)", nil)
		d.Click(id)
		d.Wait(claims(id))
		d.Run("window.node = "+one(id), nil)
		d.change(c.change)
		if got := d.tick(time.Second); got != "changes page" {
			t.Fatalf("%s: the page asks for %q", name, got)
		}
		d.is(name, c.so+" && "+claims(id)+" && document.querySelectorAll('[data-copied]').length === 1")
		d.Run("tick(400)", nil)
		d.is(name+", before the moment is over", claims(id))
		d.Run("tick(100)", nil)
		d.is(name+", when the moment is over", silent+" && copied.join() === 'sto_5'")
	}

	d.open(listed + "/" + ode)
	d.Run(`window.touched = []; new MutationObserver(all => all.forEach(m => { const e = m.target.nodeType === 1 ? m.target : m.target.parentElement;
		if (!e.closest('#refresh, time, input[type=hidden]')) touched.push(e.outerHTML); })).observe(document.querySelector('#main'), {childList: true, characterData: true, attributes: true, subtree: true})`, nil)
	d.is("the page has IDs in its sentences", "document.querySelector('.md .copies') && document.querySelector('#ledger .copies')")
	d.Click("#refresh button")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	var touched []string
	if d.Run("touched", &touched); len(touched) != 0 {
		t.Errorf("a refresh with nothing new changes %q", touched)
	}
}

func TestAnIDIsPlainTextWithoutScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	action := fmt.Sprint(inkOf(w))
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	c.Open(base + opens(needs, ode))
	c.Wait("location.pathname === '" + needs + "'")
	for _, id := range [][2]string{{".id", action}, {".tags .chip", ode}, {".action .quiet", action}} {
		var is struct {
			Text, Selected, Selects, Cursor string
			Plain                           bool
		}
		c.Run(fmt.Sprintf(`(e => { getSelection().selectAllChildren(e); const s = getComputedStyle(e);
			return {Text: e.textContent, Selected: String(getSelection()), Selects: s.userSelect, Cursor: s.cursor, Plain: !e.closest('a, button') && !e.hasAttribute('role') && !e.title && !e.hasAttribute('tabindex')}; })(%s)`, one(id[0]+" [data-id]")), &is)
		if is.Text != id[1] || is.Selected != id[1] || is.Selects == "none" || is.Cursor == "copy" || !is.Plain {
			t.Errorf("without scripts the ID in %s is %+v, and not the plain text %s", id[0], is, id[1])
		}
	}
}

func TestAnIDIsCopiedByATouchAt360PixelsInBothThemes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	action := fmt.Sprint(inkOf(w))
	d := w.copier(home)
	const slides = "JSON.stringify([...document.querySelectorAll('html, .panel, .table-scroll')].map(e => [e.scrollWidth, e.scrollHeight]))"
	readable := strings.Replace(unreadable, "'.site-header *", "'.copies, .site-header *", 1)
	for _, scheme := range []string{"light", "dark"} {
		d.Look(360, 740, scheme, "reduce")
		for _, c := range []struct{ path, selector, id string }{
			{opens(needs, ode), ".tags .chip [data-id]", ode},
			{opens(needs, ode), ".action .quiet [data-id]", action},
			{listed + "/" + ode, ".fields dd > [data-id]", ode},
			{listed + "/" + ode, ".md [data-id]", ballad},
		} {
			what := scheme + " " + c.path + " " + c.selector
			d.open(c.path)
			d.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); window.wide = "+slides, nil)
			d.Tap(c.selector)
			d.Wait(claims(c.selector))
			d.is(what, "copied.join() === "+quoted(c.id)+" && document.documentElement.scrollWidth <= 360 && "+slides+" === wide")
			var bad []string
			d.Run(fmt.Sprintf(`(() => { const s = getComputedStyle(%s, '::after'), told = document.createElement('p');
				told.className = 'copies'; told.textContent = 'the message'; told.style.color = s.color; told.style.background = s.backgroundColor; document.body.append(told); })()`, one(c.selector)), nil)
			if d.Run(readable, &bad); len(bad) != 0 {
				t.Errorf("%s: these are below 4.5:1: %s", what, strings.Join(bad, ", "))
			}
		}
	}
}
