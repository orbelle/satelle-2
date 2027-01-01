package pages_test

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	kept "github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

const clock = `(() => {
	const later = window.setTimeout.bind(window), ask = window.fetch.bind(window);
	let now = Date.now(), last = 0, away = false;
	const timers = new Map(), flights = new Set();
	Date.now = () => now;
	window.setTimeout = (run, wait) => { timers.set(++last, {run, at: now + (wait || 0)}); return last; };
	window.clearTimeout = id => { timers.delete(id); };
	window.fetch = (...of) => { const flight = {at: now}; flights.add(flight); return ask(...of).then(async a => { const text = await a.text(); return {type: a.type, ok: a.ok, status: a.status, text: async () => text}; }).finally(() => flights.delete(flight)); };
	window.flying = after => [...flights].filter(f => f.at > after).length;
	Object.defineProperty(document, 'hidden', {get: () => away});
	window.leave = left => { away = left; document.dispatchEvent(new Event('visibilitychange')); };
	const settled = async () => {
		for (let quiet = 0; quiet < 5 && document.querySelector('#refresh [aria-disabled]') && !window.slow; quiet = flights.size ? 0 : quiet + 1) await new Promise(done => later(done, 20));
	};
	window.addEventListener('mousemove', e => { window.mouse = {screenX: e.screenX, screenY: e.screenY}; }, true);
	window.tick = async wait => {
		const end = now + wait;
		for (;;) {
			const next = [...timers].filter(([, t]) => t.at <= end).sort(([a, s], [b, t]) => s.at - t.at || a - b)[0];
			if (!next) break;
			timers.delete(next[0]);
			now = Math.max(now, next[1].at);
			next[1].run();
			await settled();
		}
		now = end;
	};
	document.addEventListener('DOMContentLoaded', () => {
		window.said = [];
		const told = document.querySelector('#refresh [role=status]');
		new MutationObserver(() => told.textContent && said.push(told.textContent)).observe(told, {childList: true, characterData: true, subtree: true});
	});
})()`

type desk struct {
	*browsertest.Chromium
	w     *world
	base  string
	mu    sync.Mutex
	asked []string
	fault int
	hold  chan struct{}

	holdParts chan struct{}
	broken    string
	before    bool
}

func (w *world) desk(path string) *desk {
	w.t.Helper()
	d := &desk{w: w}
	mux := http.NewServeMux()
	mux.Handle(assets.Prefix, assets.Handler())
	mux.HandleFunc("/f/", func(rw http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		kind := cmp.Or(r.Header.Get(pages.Sections), "page")
		if strings.HasSuffix(r.URL.Path, "/changes") {
			kind = "changes"
		}
		if r.URL.Path == "/f/switch" {
			kind = "list"
		}
		d.asked = append(d.asked, kind)
		handler, fault, hold := w.handler, d.fault, d.hold
		if r.Header.Get(pages.Sections) != "" {
			hold = cmp.Or(d.holdParts, hold)
		}
		if d.broken != "" && strings.Contains(r.Header.Get(pages.Sections), d.broken) {
			fault = http.StatusInternalServerError
		}
		if d.before {
			r.Header.Del(pages.Sections)
			q := r.URL.Query()
			q.Del("content")
			q.Del("menu")
			r.URL.RawQuery = q.Encode()
		}
		d.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}
		switch fault {
		case 0:
			handler.ServeHTTP(rw, r)
		case http.StatusSeeOther:
			http.Redirect(rw, r, "/auth/login", fault)
		default:
			http.Error(rw, "no", fault)
		}
	})
	mux.HandleFunc("/asked", func(rw http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(rw, d.requests())
	})
	mux.HandleFunc("POST /auth/logout", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		fmt.Fprint(rw, "<!doctype html><title>Out</title><p>You are out.</p>")
	})
	ts := httptest.NewServer(mux)
	w.t.Cleanup(ts.Close)
	d.base, d.Chromium = ts.URL, browsertest.NewChromium(w.t)
	d.Before(clock)
	d.Look(1600, 1000, "light", "no-preference")
	d.open(path)
	return d
}

func (d *desk) open(path string) string {
	d.w.t.Helper()
	d.Run("window.left = true", nil)
	d.Open(d.base + path)
	d.Wait("!window.left && window.tick")
	return d.requests()
}

func (d *desk) requests() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	asked := strings.Join(d.asked, " ")
	d.asked = nil
	return asked
}

func (d *desk) serve(fault int, hold chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fault, d.hold = fault, hold
}

func (d *desk) change(do func()) {
	d.w.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	do()
	d.w.restart()
}

func (d *desk) tick(wait time.Duration) string {
	d.w.t.Helper()
	d.Run(fmt.Sprintf("tick(%d)", wait.Milliseconds()), nil)
	return d.requests()
}

func (d *desk) is(what, script string) {
	d.w.t.Helper()
	ok := false
	if d.Run("Boolean("+script+")", &ok); !ok {
		d.w.t.Errorf("%s: it is not so that %s", what, script)
	}
}

func (d *desk) move(selector string) {
	d.w.t.Helper()
	d.Run("window.was = window.mouse", nil)
	d.Hover(selector)
	d.Wait("window.mouse && (!was || mouse.screenX !== was.screenX || mouse.screenY !== was.screenY)")
}

const (
	bar   = "document.querySelector('#refresh')"
	now   = bar + ".querySelector('button')"
	quiet = "!" + now + ".hasAttribute('aria-disabled')"
	arrow = "getComputedStyle(" + now + ".querySelector('svg'))"
	usual = now + ".title === 'Refresh now' && " + now + ".getAttribute('aria-label') === 'Refresh now' && !" + orange
	pause = now + ".title === 'Refresh now, the refresh is paused' && " + now + ".getAttribute('aria-label') === " + now + ".title && " + orange

	orange = "['rgb(194, 65, 12)', 'rgb(224, 133, 95)'].includes(getComputedStyle(" + now + ").color)"
)

func (w *world) nextSession() {
	site := site
	layout := site.Layout
	site.Layout = func(r *http.Request) assets.Layout {
		l := layout(r)
		l.Account.Form = "token of the next session"
		return l
	}
	w.serve(site)
}

func TestEveryPageOfAFactoryHasTheBarAC1(t *testing.T) {
	t.Parallel()
	w := filled(t)
	act := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_3", To: "inking", For: 1, Made: time.Now()}
	w.source.acts = []cloud.Act{act}
	d := w.desk(home)
	for _, path := range []string{"/f/", home, home + "needs", filter("start/idea"), home + "machines", home + "agents", home + "status", listed, untouched, "/f/fac_1/acts/" + act.ID} {
		for _, width := range []int{1600, 390} {
			d.Look(width, 1000, "light", "no-preference")
			d.open(path)
			at := fmt.Sprintf("AC1: %s at %d pixels", path, width)
			d.is(at, `(() => {
				const main = document.querySelector('#main'), pad = parseFloat(getComputedStyle(main).paddingRight), right = main.getBoundingClientRect().right - pad;
				const bar = document.querySelector('#refresh').getBoundingClientRect(), title = document.querySelector('#main h1').getBoundingClientRect();
				const parts = [...document.querySelectorAll('#refresh > span:first-child, #refresh button')].map(e => e.getBoundingClientRect());
				return Math.abs(bar.right - right) < 2 && bar.top <= title.top + 1 && parts.length === 2 && Math.abs(parts[0].top + parts[0].bottom - parts[1].top - parts[1].bottom) < 4 && parts[0].right < parts[1].left && parts[1].left - parts[0].right < 20 && parts.every(r => r.width > 10 && r.height > 10 && r.right <= innerWidth) && parts[1].right > right - 2;
			})()`)
			d.is(at, "document.documentElement.scrollWidth <= innerWidth && "+bar+".querySelector('a').hidden")
			d.tick(3 * time.Second)
			d.is(at, bar+".innerText.trim() === 'Shown 3s ago'")
		}
	}
}

func TestTheButtonAsksOnceAndSaysSoOnceAC2(t *testing.T) {
	t.Parallel()
	d := filled(t).desk(home)
	d.is("AC2: the button is an arrow with a name", usual+" && "+now+".textContent === '' && "+now+".querySelector('svg')")
	hold := make(chan struct{})
	d.serve(0, hold)
	for range 3 {
		d.Click("#refresh button")
	}
	d.is("AC2: while the page asks", now+".getAttribute('aria-disabled') === 'true' && document.activeElement === "+now)
	d.is("AC2: the arrow turns", arrow+".animationName === 'turning'")
	d.Look(1600, 1000, "light", "reduce")
	d.is("AC2: the arrow stands still for who wants no motion", arrow+".animationName === 'none'")
	d.Look(1600, 1000, "light", "no-preference")
	d.serve(0, nil)
	close(hold)
	d.Run("tick(999)", nil)
	d.Click("#refresh button")
	d.is("AC2: one second after a press", now+".hasAttribute('aria-disabled') && said.length === 0")
	d.Run("tick(1)", nil)
	d.Wait(quiet)
	if got := d.requests(); got != "changes" {
		t.Errorf("AC2: four presses close together ask for %q", got)
	}
	d.is("AC2: a screen reader is told once", "said.join() === 'The page is up to date.' && document.activeElement === "+now)
	d.is("AC2: the arrow turns while the page asks only", arrow+".animationName === 'none'")
	d.Run("[...document.querySelectorAll('.views a')].at(-1).focus()", nil)
	d.Press("Tab")
	d.is("AC2: the keyboard reaches the button", "document.activeElement === "+now)
	d.Press("Enter")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	d.is("AC2: the next press is told too", "said.length === 2")
	if got := d.requests(); got != "changes" {
		t.Errorf("AC2: the next press asks for %q", got)
	}
}

func TestOnlyWhatChangedIsReplacedAC3(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.beat(w.source.hosts...)
	w.create("sto_8", engine.Created{Title: "Tanka"})
	d := w.desk(home + "status")
	const watched = `(() => {
		window.rows = new Map([...document.querySelectorAll('tr.row')].map(r => [r.id, r]));
		window.touched = new Set();
		new MutationObserver(all => all.forEach(m => { const e = m.target.nodeType === 1 ? m.target : m.target.parentElement;
			if (e && m.attributeName !== 'data-version' && !e.closest('#refresh, time, [data-seen]')) touched.add(e.closest('tr.row')?.id || e.closest('section')?.innerText || e.outerHTML); })).observe(document.querySelector('#main'), {childList: true, characterData: true, attributes: true, subtree: true});
	})()`
	d.Run(watched, nil)
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("AC3: with nothing new the page asks for %q", got)
	}
	seen := time.Now().Add(-time.Second).UTC().Truncate(time.Second)
	d.change(func() {
		hosts := slices.Clone(w.source.hosts)
		hosts[0].Seen = seen
		w.source.beat(hosts...)
	})
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("AC3: after a beat the page asks for %q", got)
	}
	d.is("AC3: the machine was seen", fmt.Sprintf("[...document.querySelectorAll('[data-seen=\"4\"]')].map(e => (e.matches('time') ? e : e.querySelector('time')).dateTime).join() === '%s'", seen.Format("2006-01-02T15:04:05Z")))
	d.is("AC3: nothing was replaced or said", "touched.size === 0 && said.length === 0")

	d.open(home + "machines")
	d.change(func() {
		hosts := slices.Clone(w.source.hosts)
		hosts[1].Offer = offers("2.3.32", "0123abcd", 1, 2, "")
		w.source.beat(hosts...)
	})
	if got := d.tick(10 * time.Second); got != "changes content,menu" {
		t.Errorf("once a machine takes less, which makes new versions of the machines and the menu, the page Machines asks for %q", got)
	}

	d.open(filter("start/idea"))
	d.Run(watched, nil)
	d.change(func() {
		w.must(w.book.Reword("sto_5", engine.Created{Title: "A haiku with a new name"}, patron))
	})
	if got := d.tick(10 * time.Second); got != "changes content,menu" {
		t.Errorf("AC3: after an event the page asks for %q", got)
	}
	d.is("AC3: the new title is shown", "document.querySelector('#s-sto_5 .title').textContent === 'A haiku with a new name'")
	d.is("AC3: every row is the one it was", "[...document.querySelectorAll('tr.row')].every(r => rows.get(r.id) === r) && document.querySelectorAll('tr.row').length === rows.size")
	var touched []string
	if d.Run("[...touched]", &touched); !slices.Equal(touched, []string{"s-sto_5"}) {
		t.Errorf("AC3: these were touched: %q", touched)
	}
	d.is("AC3: it is said once", "said.join() === 'New data is shown.'")
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("AC3: once the page is new it asks for %q", got)
	}
}

func TestStatusFollowsItsMachinesAndAgentsWithoutAReload(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	scribe := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}
	critic := cloud.Agent{Name: "critic", Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}
	first, second, third := working(4, "home"), working(5, "nut"), working(7, "attic")
	beat := func() {
		first.Agents = []cloud.Agent{critic, scribe}
		w.source.beat(first, second, third)
	}
	beat()
	d := w.desk(home + "status")
	places := []string{"#main h1", "#refresh span"}
	follows := func(when string, change func(), so string) {
		t.Helper()
		d.move(places[0])
		slices.Reverse(places)
		d.change(func() { change(); beat() })
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("%s: the page asks for %q", when, got)
		}
		d.is(when, so)
		if got := d.tick(10 * time.Second); got != "changes" {
			t.Errorf("%s: once the page is new it asks for %q", when, got)
		}
	}
	const top = "[...document.querySelectorAll('tr.row')].map(e => e.id).join(' ')"
	says := func(key, text string) string {
		return fmt.Sprintf("document.querySelector('#%s').innerText.toLowerCase().includes(%q)", key, text)
	}
	d.is("at first", top+" === 'machine-4 machine-5 machine-7 agent-critic agent-scribe'")
	d.change(func() { second.Seen = time.Now().Add(-time.Second); beat() })
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("after a beat the page asks for %q", got)
	}
	d.open(home + "machines/machine-5")
	follows("once a machine takes less", func() { second.Offer = offers("2.3.32", "0123abcd", 5, 12, "") }, "document.querySelector('.entries').innerText.includes('takes 5 of 12')")
	d.open(home + "status")
	follows("once a machine is gone", func() { third.Gone = true }, top+".startsWith('machine-7 machine-4 machine-5 ') && "+says("machine-7", "no answer"))
	follows("once an agent is at its limit", func() { scribe.State, scribe.Until = cloud.AtLimit, time.Now().Add(time.Hour) },
		top+".endsWith(' agent-scribe agent-critic') && "+says("agent-scribe", "until:"))
	d.open(home + "status")
	follows("once another is switched off", func() { second.Offer = offers("2.3.32", "0123abcd", 5, 12, `,"stops":true`) },
		says("machine-5", "switched off"))
}

func TestAChosenFilterStaysThroughARefreshAndIsGoneBackTo(t *testing.T) {
	t.Parallel()
	w := filled(t)
	d := w.desk(listed)
	const marked = "document.querySelector('.tabs [aria-current]').textContent"
	stands := func(show, filter string) string {
		return fmt.Sprintf("(new URLSearchParams(location.search).get('show') || '') === %q && window.tick && document.querySelector('.tabs [aria-current]') && %s === %q", show, marked, filter)
	}
	d.Click(".tabs a[href*='start%2Fidea']")
	d.Wait(stands("start/idea", "idea 1"))
	d.requests()
	for _, c := range []struct {
		what, filter string
		do           func()
	}{
		{"another story comes", "idea 2", func() { w.create("sto_9", engine.Created{Title: "Elegy"}) }},
		{"the last story leaves", "idea 0", func() {
			w.must(w.book.Move("sto_5", "binned", "", "no", patron))
			w.must(w.book.Move("sto_9", "binned", "", "no", patron))
		}},
	} {
		d.change(c.do)
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("%s: the page asks for %q", c.what, got)
		}
		d.is(c.what, stands("start/idea", c.filter))
	}
	d.is("nothing is left to show", "!document.querySelector('tr.row') && document.querySelector('.list .empty').textContent === 'Nothing fits.'")
	d.Click(".tabs a[href*='show=running']")
	d.Wait(stands("running", "Running 1"))
	d.Run("history.back()", nil)
	d.Wait(stands("start/idea", "idea 0"))
}

func TestThePageAsksSeldomAndWaitsLongerForASilentServerAC4(t *testing.T) {
	t.Parallel()
	d := filled(t).desk(home)
	places := []string{"#main h1", "#refresh span"}
	use := func() {
		t.Helper()
		d.move(places[0])
		slices.Reverse(places)
	}
	after := func(what string, wait time.Duration) {
		t.Helper()
		for left := wait - time.Millisecond; left > 0; left -= 30 * time.Second {
			use()
			if early := d.tick(min(left, 30*time.Second)); early != "" {
				t.Errorf("AC4: %s: it asks for %q before %s", what, early, wait)
			}
		}
		if got := d.tick(time.Millisecond); got != "changes" {
			t.Errorf("AC4: %s: after %s it asks for %q", what, wait, got)
		}
	}
	after("the first asking", 10*time.Second)
	after("the next one", 10*time.Second)

	d.Run("leave(true)", nil)
	if got := d.tick(10 * time.Minute); got != "" {
		t.Errorf("AC4: a hidden page asks for %q", got)
	}
	d.Run("leave(false)", nil)
	d.is("AC4: shown again after ten minutes", pause)
	if got := d.tick(time.Minute); got != "" {
		t.Errorf("AC4: a page that is shown again and not used asks for %q", got)
	}
	use()
	if got := d.tick(0); got != "changes" {
		t.Errorf("AC4: a page that is shown again and used asks for %q", got)
	}
	d.tick(4 * time.Second)
	d.Run("leave(true); leave(false)", nil)
	after("shown again after 4 seconds", 6*time.Second)

	d.serve(http.StatusServiceUnavailable, nil)
	after("the first fault", 10*time.Second)
	const line = "document.querySelector('#refresh p')"
	d.is("AC4: the page says so", "!"+line+".hidden && "+line+".textContent === 'The server does not answer. This page goes on when it can.' && said.length === 1")
	for _, wait := range []int{20, 40, 80} {
		after("a silent server", time.Duration(wait)*time.Second)
	}
	d.tick(11 * time.Second)
	d.Run("leave(true); leave(false)", nil)
	after("shown again while the server is silent", 149*time.Second)
	for range 2 {
		after("a silent server", 300*time.Second)
	}
	if got := d.tick(2 * time.Minute); got != "" {
		t.Errorf("AC7: while it rests and the server is silent the page asks for %q", got)
	}
	d.is("AC7: it rests", pause)
	after("used again while the server is silent", 180*time.Second)
	if got := d.tick(6 * time.Minute); got != "" {
		t.Errorf("AC7: while it rests for longer than it waits the page asks for %q", got)
	}
	use()
	if got := d.tick(0); got != "changes" {
		t.Errorf("AC7: used again after it waited long enough the page asks for %q", got)
	}
	d.is("AC4: it is said once", "said.length === 1 && "+quiet)
	d.serve(http.StatusSeeOther, nil)
	after("a sign-in that has ended", 300*time.Second)
	d.is("AC4: the page says so", line+".textContent.startsWith('You are signed out.')")
	d.serve(0, nil)
	after("the server is back", 300*time.Second)
	d.is("AC4: the fault is gone", line+".hidden")
	after("as before", 10*time.Second)

	hold := make(chan struct{})
	defer close(hold)
	d.serve(0, hold)
	d.Run("window.slow = true", nil)
	use()
	d.tick(10 * time.Second)
	d.is("AC4: it waits for the answer", now+".hasAttribute('aria-disabled')")
	for _, wait := range []time.Duration{20 * time.Second, 40 * time.Second} {
		use()
		d.tick(20 * time.Second)
		d.Wait(quiet + " && !" + line + ".hidden")
		use()
		d.tick(wait - time.Millisecond)
		d.is(fmt.Sprintf("AC4: less than %s after a server that hangs", wait), quiet)
		d.tick(time.Millisecond)
		d.is(fmt.Sprintf("AC4: %s after a server that hangs", wait), now+".hasAttribute('aria-disabled')")
	}
}

func TestABeatLeavesTheTimeThatIsSelectedAC5(t *testing.T) {
	t.Parallel()
	w := busy(t)
	hosts := slices.Clone(w.source.hosts)
	hosts[0].Seen = time.Now().Add(-20 * time.Minute)
	w.source.beat(hosts...)
	d := w.desk(home + "status")
	for place, path := range map[string]string{"span[data-seen=\"4\"] time": home + "machines/machine-4", "time[data-seen=\"4\"]": home + "status"} {
		d.open(path)
		d.Run(fmt.Sprintf("(() => { window.time = document.querySelector('%s'); window.text = time.textContent; getSelection().selectAllChildren(time); window.chosen = String(getSelection()); })()", place), nil)
		seen := w.source.hosts[0].Seen.Add(5 * time.Minute).UTC().Truncate(time.Second)
		d.change(func() {
			hosts := slices.Clone(w.source.hosts)
			hosts[0].Seen = seen
			w.source.beat(hosts...)
		})
		if got := d.tick(10 * time.Second); got != "changes" {
			t.Errorf("AC5: after a beat the page asks for %q", got)
		}
		d.is("AC5: a time that is selected: "+place, "chosen && String(getSelection()) === chosen && time.textContent === text")
		d.is("AC5: the beat came: "+place, fmt.Sprintf("time.dateTime === '%s'", seen.Format("2006-01-02T15:04:05Z")))
		d.Run("getSelection().removeAllRanges()", nil)
		d.tick(10 * time.Second)
		d.is("AC5: once it is not selected: "+place, "time.textContent !== text")
	}
}

func TestARefreshLeavesWhatThePersonDoesAC5(t *testing.T) {
	t.Parallel()
	w := filled(t)
	for i := range 20 {
		w.create(fmt.Sprintf("sto_1%02d", i), engine.Created{Title: fmt.Sprintf("Verse %d", i), Category: "verse"})
	}
	w.apply(func(set *engine.Set) {
		set.People, set.Depends = map[string][]string{"ann": {"patron"}}, engine.Depends{Tag: "after", MetBy: []string{"printed"}}
	})
	d := w.desk(listed + "?category=verse&ended=1")
	d.Look(1600, 600, "light", "reduce")
	refreshed := func(what, now string) {
		t.Helper()
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("AC5: %s: the page asks for %q", what, got)
		}
		d.is("AC5: "+what, now)
	}
	d.Run(`(() => {
		window.search = document.querySelector('input[name=q]');
		search.focus();
		search.value = 'half a wo';
		search.setSelectionRange(4, 4);
		window.row = document.querySelector('#s-sto_104');
		scrollBy({top: row.getBoundingClientRect().top - 200, behavior: 'instant'});
		window.place = row.getBoundingClientRect().top;
	})()`, nil)
	d.change(func() {
		w.create("sto_999", engine.Created{Title: "The newest", Category: "verse"})
		w.toPatron("sto_999")
	})
	refreshed("a row comes in above", "document.querySelector('#s-sto_999').getBoundingClientRect().bottom < 0 && scrollY > 0")
	d.is("AC5: the place on the page", "Math.abs(row.getBoundingClientRect().top - place) < 1 && row.isConnected")
	d.is("AC5: what is being typed", "document.activeElement === search && search.isConnected && search.value === 'half a wo' && search.selectionStart === 4")
	d.is("AC5: the filter", "document.querySelector('.picked .kv-category') && !document.querySelector('#s-sto_2')")

	const order = "[...document.querySelectorAll('tr.row')].map(r => r.id).join()"
	d.Run("window.turn = document.querySelector('#s-sto_104 .title'); turn.focus(); window.row = document.querySelector('#s-sto_106'); window.place = row.getBoundingClientRect().top; window.order = "+order, nil)
	d.change(func() { w.create("sto_996", engine.Created{Title: "A reply", Tags: []string{"after:sto_104"}}) })
	refreshed("the rows change their order", order+" !== window.order && document.activeElement === turn && turn.isConnected && Math.abs(row.getBoundingClientRect().top - place) < 1")
	want := ""
	d.Run("(async () => { const page = new DOMParser().parseFromString(await (await fetch(document.URL, {headers: {'Satelle-Sections': 'whole'}})).text(), 'text/html'); return [...page.querySelectorAll('tr.row')].map(r => r.id).join(); })()", &want)
	d.is("AC5: the rows are in the order of the server", order+" === '"+want+"'")
	d.requests()

	d.Run("getSelection().selectAllChildren(document.querySelector('#s-sto_104 .id'))", nil)
	d.change(func() { w.create("sto_998", engine.Created{Title: "Newer still", Category: "verse"}) })
	refreshed("a text is selected", "String(getSelection()).includes('sto_104') && !document.querySelector('#s-sto_998')")
	d.is("AC5: the age is that of what is shown", bar+".innerText.includes('Shown 10s ago')")
	d.Run("getSelection().removeAllRanges()", nil)
	d.Wait("document.querySelector('#s-sto_998') && " + bar + ".innerText.includes('Shown 0s ago')")

	d.open("/f/fac_1/stories/sto_5")
	d.Run(`(() => {
		window.details = document.querySelector('details');
		details.open = true;
		window.reason = document.querySelector('.message textarea[name=reason]');
		reason.value = 'because I sa';
		reason.focus();
		window.form = reason.form;
	})()`, nil)
	d.change(func() { w.toInking("sto_5") })
	w.nextSession()
	refreshed("the story moves on", "document.querySelector('tr[aria-current=\"step\"] td').textContent === 'inking'")
	d.is("AC5: a reason that is being typed", "form.isConnected && reason.isConnected && reason.value === 'because I sa' && document.activeElement === reason")
	d.is("AC5: a form with text can still be sent", "[...document.querySelectorAll('input[name=form]')].every(i => i.value === 'token of the next session')")
	d.is("AC5: what was opened stays open", "details.isConnected && details.open")

	d.open(listed + "/sto_110")
	d.Run("(() => { window.form = document.querySelector('.write'); form.querySelector('[name=title]').value = 'An idea'; form.text.value = 'It goes'; window.seed = form.seed.value; })()", nil)
	d.change(func() { w.create("sto_997", engine.Created{Title: "Another", Category: "brand new"}) })
	refreshed("a story is being written", "form.isConnected && form.querySelector('[name=title]').value === 'An idea' && form.text.value === 'It goes' && form.seed.value === seed && !form.querySelector('option[value=\"brand new\"]')")
}

func TestThePageRestsWhileNobodyIsAtIt(t *testing.T) {
	t.Parallel()
	w := filled(t)
	for i := range 20 {
		w.create(fmt.Sprintf("sto_1%02d", i), engine.Created{Title: fmt.Sprintf("Verse %d", i), Category: "verse"})
	}
	d := w.desk(home)
	d.Look(1600, 600, "light", "reduce")
	d.Run("localStorage.setItem('satelle-refresh', 'off')", nil)
	d.open(listed + "?category=verse")
	asks := func(what string, wait time.Duration, want string) {
		t.Helper()
		if got := d.tick(wait); got != want {
			t.Errorf("%s: within %s the page asks for %q, and not %q", what, wait, got, want)
		}
	}
	rests := func(what string, left time.Duration, want string) {
		t.Helper()
		asks(what, left-time.Millisecond, want)
		d.is(what+": just before the minute is over", usual)
		asks(what, time.Millisecond, "")
		d.is(what+": once the minute is over", pause)
		for range 10 {
			asks(what+": while it rests", time.Minute, "")
		}
	}
	const frames = "new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))"
	touch := func() { d.Run("document.body.dispatchEvent(new Event('touchstart', {bubbles: true}))", nil) }

	for range 5 {
		asks("AC3: a page that was opened", 10*time.Second-time.Millisecond, "")
		asks("AC3: a page that was opened", time.Millisecond, "changes")
	}
	rests("AC4: a page that was only opened", 10*time.Second, "")
	d.is("AC5: the age counts on", bar+".innerText.trim() === 'Shown 10m 10s ago'")
	for scheme, colour := range map[string]string{"light": "rgb(194, 65, 12)", "dark": "rgb(224, 133, 95)"} {
		d.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		d.is("AC5: the button in the look "+scheme, "getComputedStyle("+now+").color === '"+colour+"'")
	}

	const minute = "changes changes changes changes changes"
	for _, sign := range []struct {
		what string
		give func()
	}{
		{"the mouse moves", func() { d.move("#main h1") }},
		{"a click", func() { d.Click("#main h1") }},
		{"a key", func() { d.Press("Escape") }},
		{"a scroll", func() { d.Run("scrollBy({top: 40, behavior: 'instant'})", nil) }},
		{"a touch", touch},
	} {
		sign.give()
		d.Wait(usual)
		asks("AC6: "+sign.what, 0, "changes")
		rests("AC4: "+sign.what, time.Minute, minute)
	}

	d.Run("scrollBy({top: document.querySelector('#s-sto_104').getBoundingClientRect().top - 200, behavior: 'instant'}); "+frames, nil)
	d.Wait(usual)
	asks("AC6: a scroll to a row", 0, "changes")
	d.Run("window.place = scrollY", nil)
	d.change(func() {
		w.create("sto_999", engine.Created{Title: "The newest", Category: "verse"})
		w.toPatron("sto_999")
	})
	asks("AC3: a row comes in above", 10*time.Second, "changes content,menu")
	d.Run(frames, nil)
	d.is("AC4: the page scrolled by itself", "scrollY > place")
	d.Run("document.body.dispatchEvent(new MouseEvent('mousemove', {bubbles: true, ...mouse}))", nil)
	rests("AC4: the page moves under a mouse that is still", 50*time.Second, "changes changes changes changes")

	touch()
	asks("AC6: a touch", 5*time.Second, "changes")
	touch()
	asks("AC4: used again after 5 seconds", time.Minute, minute+" changes")
	d.is("AC4: a minute after the last sign", pause)
	touch()
	d.is("AC6: used again 5 seconds after the last asking", usual)
	asks("AC6: what is shown is younger than 10 seconds", 5*time.Second-time.Millisecond, "")
	asks("AC6: what is shown is 10 seconds old", time.Millisecond, "changes")
	rests("AC4: after that", 55*time.Second, minute)

	d.Run(now+".focus({preventScroll: true})", nil)
	d.Press("Enter")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	d.is("AC6: a press ends the pause", usual)
	if got := d.requests(); got != "changes" {
		t.Errorf("AC6: a press while the page rests asks for %q", got)
	}
}

const unread = 6500

func unreadWorld(t *testing.T) (w *world, trouble uint64) {
	t.Helper()
	w = swept(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	trouble, err := w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_1", Wrong: "The shop is closed", Mends: "another shop"}, 0, keeper)
	w.must(err)
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.lengthens()
	return w, trouble
}

func (w *world) lengthens() {
	events := w.source.events["fac_1"]
	for len(events) < unread {
		events = ledger.Append(events, events[len(events)-1])
	}
	w.source.events["fac_1"], w.source.unfilled = events, true
}

func (w *world) asItIs(path string) string {
	w.t.Helper()
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%s answers %d: %s", path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

type filling struct {
	parts chan struct{}
	goes  chan struct{}
	ends  chan error
	stop  context.CancelFunc
}

func (w *world) round() {
	w.t.Helper()
	if w.fills == nil {
		factory, err := w.source.holds("fac_1")
		w.must(err)
		ctx, stop := context.WithCancel(context.Background())
		f := &filling{parts: make(chan struct{}), goes: make(chan struct{}), ends: make(chan error, 1), stop: stop}
		go func() {
			f.ends <- w.source.held.server.Fill(ctx, kept.Unfilled{Factory: factory}, func() {
				select {
				case f.parts <- struct{}{}:
				case <-ctx.Done():
				}
				select {
				case <-f.goes:
				case <-ctx.Done():
				}
			})
			close(f.parts)
		}()
		w.fills = f
		w.t.Cleanup(func() {
			stop()
			for range f.parts {
			}
		})
	} else {
		w.fills.goes <- struct{}{}
	}
	<-w.fills.parts
}

func (w *world) makes() {
	w.t.Helper()
	if f := w.fills; f != nil {
		close(f.goes)
		for range f.parts {
		}
		w.must(<-f.ends)
		w.fills = nil
	}
	w.source.unfilled = false
	w.must(w.source.settled(w.t.Context()))
}

func readSoFar(n int) string {
	return fmt.Sprintf("document.querySelector('#main')?.innerText.includes('So far %d of the %d events')", n, unread)
}

func TestThePageOfAFactoryThatIsReadCountsUpUntilThePageComes(t *testing.T) {
	t.Parallel()
	w, trouble := unreadWorld(t)
	const task, dust = tasks + "/workflow-sweeping", "document.querySelector('#schedule-dust')"
	waits := []struct {
		asked, comes, shows string
		*desk
	}{
		{asked: listed, comes: listed, shows: "document.querySelector('#s-sto_1')"},
		{asked: plants + "/schedule-dust", comes: task, shows: dust},
		{asked: home + "schedules/schedule-dust", comes: task, shows: dust},
		{asked: workflows + "/workflow-sweeping", comes: task, shows: dust},
		{asked: fmt.Sprintf("%s?q=%d", listed, trouble), comes: fmt.Sprintf("%s/%d", needs, trouble), shows: "document.querySelector('#main').innerText.includes('The shop is closed')"},
		{asked: listed + "?q=99999", comes: listed, shows: "document.querySelector('.list .empty')"},
	}
	for i := range waits {
		waits[i].desk = w.desk(waits[i].asked)
		if got := waits[i].open(waits[i].asked); got != "page" {
			t.Errorf("%s asks for %q when it is opened", waits[i].asked, got)
		}
		waits[i].is(waits[i].asked+" at first", readSoFar(0))
	}
	waits[0].is("a page that is left before it has come is not kept for the way back", "!Object.keys(sessionStorage).some(name => name.startsWith('satelle-list '))")
	w.round()
	w.restart()
	for _, d := range waits {
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("%s: once a part was read the page asks for %q", d.asked, got)
		}
		d.is(d.asked+" after a part was read", readSoFar(500))
		if got := d.tick(2 * time.Minute); got != strings.TrimSpace(strings.Repeat("changes ", 12)) {
			t.Errorf("%s: in two minutes without use the page asks for %q", d.asked, got)
		}
	}
	w.round()
	w.restart()
	for _, d := range waits {
		d.tick(10 * time.Second)
		d.is(d.asked+" after another part was read", readSoFar(1000))
	}
	w.makes()
	w.restart()
	for _, d := range waits {
		d.Run("void tick(10000)", nil)
		d.Wait(fmt.Sprintf("location.pathname === %q && !document.querySelector('[data-reading]') && %s", d.comes, d.shows))
		d.is(d.asked+" once the page has come", "!document.body.innerText.includes('signed out')")
	}
	list := waits[0]
	list.requests()
	if got := list.tick(10 * time.Minute); got != "" {
		t.Errorf("once the page has come and nobody uses it, it asks for %q", got)
	}
}

func TestAPageOfAFactoryThatIsNotFilledComesByItself(t *testing.T) {
	t.Parallel()
	for _, o := range []struct {
		rights      []string
		path, comes string
	}{
		{[]string{engine.RightSee}, home, "document.querySelector('#s-sto_1')"},
		{[]string{engine.RightFollow}, home, "document.querySelector('#main').innerText.includes('Ode to rain')"},
		{[]string{engine.RightSee, engine.RightManage}, home + "github", "document.querySelector('#main').innerText.includes('Choose an installation at GitHub')"},
	} {
		w := filled(t)
		w.page(home)
		w.source.rights, w.source.github = o.rights, &cloud.GitHubLink{}
		w.empties()
		w.restart()
		d := w.desk(o.path)
		d.is(fmt.Sprintf("%s with the rights %q met a factory that is not filled", o.path, o.rights), "document.querySelector('[data-reading]')")
		w.makes()
		w.restart()
		d.Run("void tick(10000)", nil)
		d.Wait("!document.querySelector('[data-reading]') && " + o.comes)
	}
}

func TestWithoutScriptsThePageThatIsReadLoadsItselfAgain(t *testing.T) {
	t.Parallel()
	w, _ := unreadWorld(t)
	for right, menu := range map[string]int{engine.RightSee: 1, engine.RightFollow: 0} {
		w.source.rights = []string{right}
		body := w.asItIs(home)
		if !strings.Contains(body, again) || !strings.Contains(words(body), fmt.Sprintf("So far 0 of the %d events", unread)) || strings.Count(body, `<nav class="views"`) != menu {
			t.Errorf("with the right %s and without scripts the page is\n%s", right, body)
		}
	}
}

func TestWithoutScriptsRefreshIsALinkAC7(t *testing.T) {
	t.Parallel()
	w := filled(t)
	b, page := w.browse(listed + "?category=verse")
	for _, want := range []string{"<span hidden>Shown <time></time> ago</span>\n<a href=\"\">Refresh</a><button type=\"button\" hidden "} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC7: without scripts the page lacks %s", want)
		}
	}
	w.must(w.book.Reword("sto_5", engine.Created{Title: "A verse", Category: "verse"}, patron))
	again := b.Click(page, "Refresh")
	if again.URL.String() != page.URL.String() || again.Status != http.StatusOK || strings.Contains(page.Body, ">A verse</a>") || !strings.Contains(again.Body, ">A verse</a>") {
		t.Errorf("AC7: the link leads from %s to %s with %d", page.URL, again.URL, again.Status)
	}
}

func TestAC9AReasonStaysWithItsEntryWhenThePageRefreshes(t *testing.T) {
	t.Parallel()
	w := filled(t)
	_, err := w.book.Ask("sto_3", errand, keeper)
	w.must(err)
	d := w.desk(w.itemOf(needs, "sto_3"))
	d.Run("(() => { window.reason = document.querySelector('.reply textarea[name=reason]'); reason.value = 'because I sa'; reason.focus(); })()", nil)
	const kept = "reason.isConnected && reason.value === 'because I sa' && document.activeElement === reason && document.querySelector('.item-title').textContent === 'Fetch the paper'"
	refreshed := func(what, count string, do func()) {
		t.Helper()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("AC9: %s: the page asks for %q", what, got)
		}
		d.is("AC9: "+what, kept)
		d.is("AC3: "+what, "document.querySelector('.views a[href$=\"/needs\"] .count').textContent === '"+count+"'")
	}
	refreshed("the entry above it leaves", "2", func() { w.must(w.book.Move("sto_1", "binned", "", "no", patron)) })
	refreshed("another entry comes", "3", func() {
		w.create("sto_9", engine.Created{Title: "Elegy"})
		w.toPatron("sto_9")
	})
	refreshed("the entry itself leaves", "2", func() { w.must(w.book.Move("sto_3", "binned", "", "no", patron)) })
}

func TestTheNumbersOfActiveFollowARefresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toInking("sto_1")
	d := w.desk(home)
	d.Run("window.stays = true", nil)
	shows := func(when, numbers, label, lists string) {
		t.Helper()
		d.is(when, "window.stays && document.querySelector('.views a .count').textContent === '"+numbers+"'")
		d.is(when, "document.querySelector('.views a .count').getAttribute('aria-label') === '"+label+"'")
		d.is(when, "[...document.querySelectorAll('.group')].map(e => [e.querySelector('h2').innerText, ...[...e.querySelectorAll('tr.row')].map(r => r.id)].join(' ')).join(', ') === '"+lists+"'")
	}
	shows("at first", "0 / 0 / 1", "for the operator: 0, running: 0, next: 1", "Actions 0, Running 0, Next 1 s-sto_1")
	for _, s := range []struct {
		when, numbers, label, lists string
		do                          func()
	}{
		{"once a machine works on it", "0 / 1 / 0", "for the operator: 0, running: 1, next: 0", "Actions 0, Running 1 s-sto_1, Next 0", func() { w.start("sto_1") }},
		{"once it asks", "1 / 0 / 0", "for the operator: 1, running: 0, next: 0", "Actions 1 s-sto_1, Running 0, Next 0", func() {
			_, err := w.book.Ask("sto_1", errand, keeper)
			w.must(err)
		}},
	} {
		d.change(s.do)
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("%s the page asks for %q", s.when, got)
		}
		shows(s.when, s.numbers, s.label, s.lists)
	}
}

func TestTheListOfFactoriesIsFetchedOnlyWhenATileChanged(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.beside("fac_2", "Bindery")
	scribe := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: time.Now()}
	nut := cloud.Host{ID: 4, Machine: "nut", Serves: true, Seen: time.Now(), Agents: []cloud.Agent{scribe}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")}
	w.source.beat(nut)
	d := w.desk("/f/")
	d.is("the first list", "document.querySelectorAll('.tile').length === 2")
	d.Run("window.tiles = [...document.querySelectorAll('.tile')]; window.counts = [...tiles[1].querySelectorAll('dl div')]", nil)
	const same = "[...document.querySelectorAll('.tile')].filter(e => tiles.includes(e)).length === 2 && [...tiles[1].querySelectorAll('dl div')].every((e, i) => e === counts[i])"
	places := []string{"#main h1", "#refresh span"}
	asks := func(what, want string) {
		t.Helper()
		d.move(places[0])
		places[0], places[1] = places[1], places[0]
		if got := d.tick(10 * time.Second); got != want {
			t.Errorf("%s: the list asks for %q, and not %q", what, got, want)
		}
	}
	asks("nothing new", "changes")
	d.change(func() {
		beat := nut
		beat.Seen = nut.Seen.Add(15 * time.Second)
		beat.Offer = offers("2.3.32", "0123abcd", 6, 2, "")
		checked := scribe
		checked.Checked = scribe.Checked.Add(15 * time.Second)
		beat.Agents = []cloud.Agent{checked}
		w.source.beat(beat)
	})
	asks("a beat with a new check of an agent", "changes")
	d.change(func() { w.must(w.book.Move("sto_1", "binned", "", "no", patron)) })
	asks("an event", "changes page")
	d.is("an event", same+" && tiles[0].querySelector('dd').textContent === '1' && tiles[0].querySelector('[data-ends]').textContent === '1' && said.join() === 'New data is shown.'")
	d.change(func() {
		away := nut
		away.Gone = true
		w.source.beat(away)
	})
	asks("a machine that is gone while none is prime", "changes page")
	d.is("a machine that is gone while none is prime", same+" && tiles.map(e => e.querySelector('dl').innerText.replace(/\\s+/g, ' ').match(/Actions \\d+/)[0]).join() === 'Actions 2,Actions 1' && tiles.every(e => e.querySelector('dl div .tone-waiting'))")
	d.change(func() {
		w.source.beat(cloud.Host{ID: 4, Machine: "nut", Seen: nut.Seen})
	})
	asks("a machine that serves no more", "changes page")
	d.is("a machine that serves no more", same+" && tiles.every(e => e.innerText.includes('no machine'))")
	d.change(func() {
		w.beside("fac_3", "Archive")
		w.source.factories = append(w.source.factories[2:], w.source.factories[:2]...)
	})
	asks("a factory that joins", "changes page")
	d.is("a factory that joins", same+" && document.querySelector('.tile h2').textContent === 'Archive'")
	asks("after all that", "changes")

	d.tick(50 * time.Second)
	d.is("a minute unused", pause)
	if got := d.tick(10 * time.Minute); got != "" {
		t.Errorf("while it rests the list asks for %q", got)
	}
	d.move(places[0])
	d.Wait(usual)
	if got := d.tick(0); got != "changes" {
		t.Errorf("used again the list asks for %q", got)
	}
	d.Click("#refresh button")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	if got := d.requests(); got != "page" {
		t.Errorf("a press asks for %q", got)
	}
}

func TestThePageIsLaidOutOnceASecondHoweverManyAgesItCounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 20 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Category: "verse"})
	}
	d := w.desk(listed)
	var before, after []string
	const ages = "[...document.querySelectorAll('time[data-ago][datetime]')].map(e => e.textContent)"
	d.tick(time.Second)
	d.Run(ages, &before)
	laid := d.Layouts()
	d.tick(time.Second)
	laid = d.Layouts() - laid
	d.Run(ages, &after)
	gone := 0
	for i := range before {
		if before[i] != after[i] {
			gone++
		}
	}
	if gone < 20 || laid >= gone/2 {
		t.Errorf("in a second %d ages go on, and the page is laid out %d times", gone, laid)
	}
}

func TestTheCountOfTheLastDayGoesDownWithoutAnAnswerOfTheServer(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	d := w.desk("/f/")
	const ended = "document.querySelector('.day').textContent"
	d.tick(23 * time.Hour)
	d.is("before a day is over", ended+" === '1 ended in 24 hours, 0 machines'")
	d.tick(time.Hour + time.Minute)
	d.is("a day later", ended+" === '0 ended in 24 hours, 0 machines'")
	if got := d.requests(); got != "" {
		t.Errorf("while the page rests it asks for %q", got)
	}
}

func TestARefreshKeepsThePlaceAndWhatIsTypedInAnItem(t *testing.T) {
	t.Parallel()
	w := lengthy(t)
	d := w.desk(w.itemOf(needs, "sto_14"))
	d.Look(700, 300, "light", "no-preference")
	d.Run(`(() => {
		window.note = document.querySelector('.reply textarea');
		note.value = 'half of a no';
		note.focus();
		note.setSelectionRange(4, 4);
		scrollBy({top: note.getBoundingClientRect().top - 100, behavior: 'instant'});
		window.place = note.getBoundingClientRect().top;
	})()`, nil)
	const kept = "scrollY > 0 && note.isConnected && Math.abs(note.getBoundingClientRect().top - place) <= 1 && note.value === 'half of a no' && document.activeElement === note && note.selectionStart === 4"
	refreshed := func(what, so string, do func()) {
		t.Helper()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("%s: the page asks for %q", what, got)
		}
		d.is(what, so+" && "+kept)
	}
	const count = `document.querySelector('.views a[href$="/needs"] .count').textContent`
	d.Run("window.before = Number("+count+")", nil)
	refreshed("another action left the list", "Number("+count+") === before - 1", func() { w.must(w.book.Move("sto_13", "binned", "", "no", patron)) })
}

func TestTheRefreshAndARowKeepTheRepository(t *testing.T) {
	t.Parallel()
	w := housed(t)
	d := w.desk(listed + "?repository=loft")
	const stays = "new URL(document.URL).searchParams.get('repository') === 'loft' && document.querySelector('h1').textContent === 'Stories of loft' && document.querySelector('.views [aria-current]').innerText.startsWith('loft')"
	d.is("at first", stays)
	d.change(func() {
		w.create("sto_new", engine.Created{Title: "A new one", Repository: "loft"})
		w.create("sto_other", engine.Created{Title: "Another", Repository: "abbey"})
	})
	if got := d.tick(10 * time.Second); got != "changes content,menu" {
		t.Errorf("after ten seconds the page asks for %q", got)
	}
	d.is("after the refresh", stays)
	d.is("after the refresh", "document.querySelector('#s-sto_new') && !document.querySelector('#s-sto_other')")
	d.is("after the refresh", "document.querySelector('.views [aria-current] .count').textContent === '4'")
	d.Click("#s-sto_ode td:last-child")
	d.Wait("!document.querySelector('tr.row') && document.querySelector('.back') && window.tick")
	d.Click(".back")
	d.Wait("document.querySelector('#s-sto_ode') && window.tick")
	d.is("back from an item", stays)
}

func TestANewRequestCanBeTickedAfterARefreshAndATickStays(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(ruled)
	w.wishes("sto_90", "One gate less", "The critic is slow.", "cy")
	d := w.desk(wanted)
	comes := func(id string) {
		t.Helper()
		d.change(func() { w.wishes(id, "Another wish", "Soon.", "bo") })
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("once %s was raised the page asks for %q", id, got)
		}
		d.is("the list has "+id, "document.querySelector('#s-"+id+"')")
	}
	comes("sto_91")
	d.is("the new request can be ticked", "document.querySelector('#take [value=sto_91]')")
	d.Click("#take [value=sto_90]")
	d.is("it is ticked", "document.querySelector('#take [value=sto_90]').checked")
	d.Run("document.activeElement.blur()", nil)
	d.requests()
	comes("sto_92")
	d.is("the tick stays", "document.querySelector('#take [value=sto_90]').checked && !document.querySelector('#take [value=sto_91]').checked")
}

const (
	inList  = "document.querySelectorAll('tr.row').length >= 30 && !document.querySelector('.item-title') && location.pathname === '" + listed + "' && new URLSearchParams(location.search).get('tag') === 'aim:14'"
	inItem  = "document.querySelector('.item-title')?.textContent === 'Fetch the paper' && !document.querySelector('tr.row')"
	unheard = "!document.querySelector('#refresh p').hidden && document.querySelector('#refresh p').textContent === 'The server does not answer. This page goes on when it can.'"

	watchful = "new MutationObserver(() => document.querySelector('tr.row') && sessionStorage.setItem('early', 'yes')).observe(document.documentElement, {childList: true, subtree: true})"
)

func (d *desk) opensFromTheMiddle() {
	d.w.t.Helper()
	d.Before(recorded)
	d.Look(1200, 500, "light", "no-preference")
	d.open(listed + "?tag=aim:14")
	d.Run("document.querySelector('#s-sto_14').scrollIntoView({block: 'center', behavior: 'instant'}); scrollBy({top: 37, behavior: 'instant'})", nil)
	d.opensRow()
}

func (d *desk) opensRow() {
	d.w.t.Helper()
	d.Click("#s-sto_14 .title")
	d.Wait(inItem + " && window.tick && document.readyState === 'complete'")
	d.requests()
}

func (d *desk) signsOut() {
	d.w.t.Helper()
	d.Click("button.account")
	d.Click("#account form button")
	d.Wait("document.title === 'Out'")
}

func (d *desk) silence() (answer func()) {
	hold := make(chan struct{})
	d.serve(0, hold)
	answer = sync.OnceFunc(func() {
		d.serve(0, nil)
		close(hold)
	})
	d.w.t.Cleanup(answer)
	return answer
}

func (d *desk) asksForAPage(what string) {
	d.w.t.Helper()
	for end := time.Now().Add(30 * time.Second); !strings.Contains(d.requests(), "page"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			d.w.t.Fatalf("%s: the server is not asked for the page", what)
		}
	}
}

func TestTheArrowShowsTheListAsItWasWhileTheServerHoldsBackEveryAnswer(t *testing.T) {
	t.Parallel()
	d := lengthy(t).desk(home)
	d.opensFromTheMiddle()
	for _, way := range []struct {
		what string
		do   func()
	}{
		{"a click", func() { d.Click(".back") }},
		{"Enter", func() { d.Run("document.querySelector('.back').focus()", nil); d.Press("Enter") }},
	} {
		answer := d.silence()
		way.do()
		d.Wait(inList)
		unmoved(t, d.Chromium, way.what)
		if got := d.requests(); strings.Contains(got, "page") {
			t.Errorf("%s: the list waits for the server, which is asked for %q", way.what, got)
		}
		answer()
		d.opensRow()
	}
}

func TestAListFromBeforeSaysItsAgeAndTakesInWhatIsNewOnceTheServerAnswers(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what   string
		before bool
	}{{"silent before the click", true}, {"silent from the click on", false}} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			w := lengthy(t)
			d := w.desk(home)
			d.opensFromTheMiddle()
			d.Run("history.back()", nil)
			d.Wait(inList + " && window.tick")
			d.tick(10 * time.Second)
			confirmed := ""
			d.Run(bar+".querySelector('time').dateTime", &confirmed)
			d.tick(5 * time.Second)
			d.opensRow()
			var answer func()
			if c.before {
				answer = d.silence()
				d.Run("window.slow = true", nil)
				d.tick(10 * time.Second)
				d.tick(20 * time.Second)
				d.Wait(unheard)
				d.tick(75 * time.Second)
			} else {
				d.tick(105 * time.Second)
				answer = d.silence()
				d.Run("window.slow = true", nil)
			}
			d.Click(".back")
			d.Wait(inList)
			d.is("the age", "(age => age >= 95 && "+bar+".querySelector('time').dateTime === '"+confirmed+"' && "+bar+".innerText.startsWith(`Shown ${Math.floor(age / 60)}m ${age % 60}s ago`))(Math.floor((Date.now() - Date.parse('"+confirmed+"')) / 1000))")
			if c.before {
				d.is("at once", unheard)
			}
			d.tick(20 * time.Second)
			d.Wait(quiet + " && " + unheard)
			d.change(func() { w.create("sto_99", engine.Created{Title: "The newest", Tags: []string{"aim:14"}}) })
			answer()
			d.Run("window.slow = false", nil)
			d.tick(20 * time.Second)
			d.Wait(inList + " && document.querySelector('#s-sto_99') && document.querySelector('#refresh p').hidden && " + bar + ".innerText.includes('Shown 0s ago')")
			unmoved(t, d.Chromium, "after the refresh")
		})
	}
}

func TestAfterTheSignOutTheArrowShowsNoListFromBefore(t *testing.T) {
	t.Parallel()
	for what, leaves := range map[string]func(d *desk){
		"signed out here": func(d *desk) {
			d.signsOut()
			d.Run("history.back()", nil)
			d.Wait(inItem + " && window.tick && document.readyState === 'complete'")
		},
		"signed out in another tab, and the next person too": func(d *desk) {
			back := d.Tab()
			d.Open(d.base + listed)
			d.signsOut()
			d.mu.Lock()
			d.w.nextSession()
			d.mu.Unlock()
			d.Open(d.base + listed)
			d.Wait("document.querySelector('#account input[name=form]').value === 'token of the next session'")
			d.signsOut()
			back()
		},
		"signed out elsewhere": func(d *desk) {
			d.serve(http.StatusSeeOther, nil)
			d.tick(10 * time.Second)
			d.Wait("document.querySelector('#refresh p').textContent.startsWith('You are signed out.')")
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			d := lengthy(t).desk(home)
			d.opensFromTheMiddle()
			leaves(d)
			answer := d.silence()
			d.requests()
			d.Run(watchful, nil)
			d.Click(".back")
			d.asksForAPage(what)
			answer()
			d.Wait(inList + " && window.tick")
			d.is(what+": no list came before the answer", "!sessionStorage.getItem('early')")
		})
	}
}

func TestTheArrowAsksTheServerForAListThatTheTabHasNotShown(t *testing.T) {
	t.Parallel()
	w := lengthy(t)
	d := w.desk(listed + "?tag=aim:01")
	d.Wait("document.querySelectorAll('tr.row').length === 1")
	d.open(w.itemOf(listed+"?tag=aim:14", "sto_14"))
	answer := d.silence()
	d.Run(watchful, nil)
	d.Click(".back")
	d.asksForAPage("the arrow")
	answer()
	d.Wait(inList)
	d.is("no other list came before the answer", "!sessionStorage.getItem('early')")
}

func TestWhatWasTypedInAnItemIsThereAfterTheArrowAndTheBackOfTheBrowser(t *testing.T) {
	t.Parallel()
	d := lengthy(t).desk(home)
	d.opensFromTheMiddle()
	d.Run("(() => { window.note = document.querySelector('.reply textarea'); note.focus(); })()", nil)
	d.Type("half of a no")
	d.silence()
	d.Click(".back")
	d.Wait(inList)
	d.is("the list has no text of the item", "!note.isConnected && ![...document.querySelectorAll('textarea')].some(e => e.value)")
	d.Run("history.back()", nil)
	d.Wait(inItem + " && location.pathname.includes('/sto_14')")
	d.is("the text is there", "note.isConnected && note.value === 'half of a no'")
	d.Run("history.forward()", nil)
	d.Wait(inList)
	unmoved(t, d.Chromium, "forward to the list")
}

func TestTheArrowTakesThePlaceOfAnEarlierClickThatStillWaits(t *testing.T) {
	t.Parallel()
	d := lengthy(t).desk(home)
	d.opensFromTheMiddle()
	answer := d.silence()
	const line = "document.querySelector('.taken').textContent"
	d.Run(`document.querySelector('.views a[href$="/needs"]').addEventListener('click', async () => {
		while (!(await (await fetch('/asked')).text()).includes('page'));
		window.before = `+line+`;
		document.querySelector('.back').click();
	})`, nil)
	d.Click(`.views a[href$="/needs"]`)
	d.Wait(inList)
	d.is("the link waited, and nothing waits any more", "before === '"+waits+"' && "+line+" === ''")
	answer()
	d.Wait(quiet)
	d.tick(20 * time.Second)
	d.Wait(quiet)
	d.is("the list stays", inList+" && "+line+" === ''")
}

func TestTheBrowserLoadsAListAtItsPlaceThatWasShownBeforeAReload(t *testing.T) {
	t.Parallel()
	d := lengthy(t).desk(home)
	d.opensFromTheMiddle()
	d.Click(".back")
	d.Wait(inList + " && " + quiet)
	d.Run("history.back()", nil)
	d.Wait(inItem + " && " + quiet)
	d.Run("window.left = true; location.reload()", nil)
	d.Wait("!window.left && window.tick && document.readyState === 'complete' && " + inItem)
	d.requests()
	d.Run("window.left = true; history.forward()", nil)
	d.Wait("!window.left && window.tick && document.readyState === 'complete' && " + inList)
	if got := d.requests(); !strings.Contains(got, "page") {
		t.Errorf("the list was shown after %q, and not loaded", got)
	}
	unmoved(t, d.Chromium, "forward after a reload")
}
