package pages_test

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

var aField = regexp.MustCompile(`(?s)<dt[^>]*>([^<]*)</dt><dd[^>]*>(.*?)</dd>`)

func fieldsOf(detail string) map[string]string {
	all := map[string]string{}
	for _, m := range aField.FindAllStringSubmatch(detail, -1) {
		all[html.UnescapeString(m[1])] = m[2]
	}
	return all
}

func (w *world) showsField(what, detail, label, want string) {
	w.t.Helper()
	if got := words(fieldsOf(detail)[label]); got != want {
		w.t.Errorf("%s: %s is %q, and not %q", what, label, got, want)
	}
}

func (w *world) chosen(c *browsertest.Chromium, base, path, scheme string, width int) {
	w.t.Helper()
	c.Look(width, 900, scheme, "reduce")
	c.Open(base + path)
	c.Wait(fmt.Sprintf("location.pathname + location.search === %q && document.readyState === 'complete' && document.querySelector('tr.row, .item-title')", path))
	c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
}

func originOf(c *browsertest.Chromium) (base string) {
	c.Run("location.origin", &base)
	hide(c)
	return base
}

func wordy(t *testing.T, change func(*engine.Set)) *world {
	t.Helper()
	const long = " which goes on for as long as it may go on, and then for a while longer, so that no screen is wide enough to hold it"
	w := laid(t, change)
	raise := func(id string) {
		w.create(id, engine.Created{Title: "A title" + strings.Repeat(long, 3), Category: "a category" + long, Tags: []string{"mood:wet"}})
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
	}
	raise("sto_26a729d0")
	raise("sto_41c29c84")
	w.must(w.book.Move("sto_26a729d0", "attic", "", "no ink"+long, patron))
	w.toInking("sto_41c29c84")
	w.must(w.book.Do(w.next("sto_41c29c84"), machine, "host 4"))
	raise("sto_5ba3c6f0")
	w.toInking("sto_5ba3c6f0")
	w.must(w.book.Do(w.next("sto_5ba3c6f0"), machine, "host 4"))
	_, err := w.book.Tell("sto_5ba3c6f0", "Hold it", keeper)
	w.must(err)
	host := cloud.Host{ID: 4, Machine: "nut-with-a-name-that-is-longer-than-any-column-of-a-list-may-be", Prime: true, Serves: true, Seen: beaten,
		Offer:  offers("2.3.32-a-release-of-a-branch-with-a-long-name", "0123abcd", 15, 15, ""),
		Agents: []cloud.Agent{{Name: "scribe-of-the-northern-abbey-and-its-daughter-houses", Program: "a-quill-from-the-goose-behind-the-barn", Model: "goose-of-the-northern-abbey-large", State: cloud.Working, Checked: beaten}}}
	w.source.hosts = []cloud.Host{host}
	return w
}

func TestARowIsTwoLinesOrAtMostThreeAtEveryWidth(t *testing.T) {
	w := wordy(t, crowding)
	ballad := strings.Repeat("A ballad on the length of titles. ", 36)[:1200]
	w.create("sto_ballad", engine.Created{Title: ballad, Category: "joint", Tags: tenTags})
	for range 3 {
		w.start("sto_ballad")
	}
	w.create("sto_short", engine.Created{Title: "Ode", Tags: tenTags})
	c, _ := w.chromium(home)
	base := originOf(c)
	const looked = `(() => {
		const all = [], at = e => e.getBoundingClientRect(), long = e => e.scrollWidth > e.clientWidth, first = (e, title) => Math.abs(at(e).top + parseFloat(getComputedStyle(e).paddingTop) - at(title).top) < 8;
		for (const row of document.querySelectorAll('tr.row')) {
			const bad = [], title = row.querySelector('a.title'), under = row.querySelector('.under'), box = under && at(under), lines = Math.round(at(title).height / parseFloat(getComputedStyle(title).lineHeight));
			if (lines > 2) bad.push('its title has ' + lines + ' lines');
			if (at(row).height > (lines > 1 ? 82 : 60)) bad.push('it is ' + at(row).height + ' pixels high with ' + lines + ' lines of title');
			for (const cell of row.querySelectorAll('.id, .updated')) if (!first(cell, title) || at(cell).bottom > at(row).bottom || long(cell)) bad.push(cell.className + ' is not whole beside the first line of the title');
			for (const part of under?.firstElementChild.children ?? []) {
				if (at(part).top < box.bottom - 0.5 && (at(part).bottom > box.bottom + 0.5 || at(part).right > box.right + 0.5)) bad.push('half of ' + part.textContent + ' is seen');
			}
			for (const part of row.querySelectorAll('.standing > *, .standing .one > :first-child, .standing .one > .works + *')) {
				if (at(part).width < 5 || at(part).bottom > box.bottom + 0.5 || at(part).right > box.right + 0.5) bad.push(part.textContent + ' is not seen');
				if (part.matches('.standing > :first-child') && long(part)) bad.push(part.textContent + ' is cut');
			}
			const names = [...row.querySelectorAll('.standing .one > .works + *')].filter(e => !long(e) && at(e).right <= box.right + 0.5).map(e => e.textContent);
			all.push({ID: row.id, Names: names.join(' '), Tags: [...row.querySelectorAll('.under .chip')].filter(e => !e.closest('.standing') && at(e).width > 0 && at(e).bottom <= box.bottom + 0.5).map(e => e.textContent.trim().replace(/^tag:/, '')), Bad: bad});
		}
		const scroll = document.querySelector('table.rows').parentElement;
		return {Rows: all, Page: document.documentElement.scrollWidth <= innerWidth, Table: scroll.scrollWidth <= scroll.clientWidth};
	})()`
	calm := w.source.hosts
	troubled := calm[0]
	scribe := troubled.Agents[0]
	scribe.State, scribe.Reason, scribe.Until = cloud.AtLimit, "enough of it, "+strings.Repeat("and more ", 20), time.Date(2126, 12, 28, 20, 38, 0, 0, time.UTC)
	troubled.Agents = []cloud.Agent{scribe}
	troubled.Offer = offers("2.3.32", "0123abcd", 5, 12, `,"lacks":{"tool a-quill-from-the-goose-behind-the-barn":"it is away and nobody knows when it comes back to this machine"},"room":{"items":3,"since":"2026-12-24T11:02:00Z","full":[4]}`)
	replaced := calm[0]
	absent, spare := replaced.Agents[0], replaced.Agents[0]
	absent.State, absent.Reason, absent.Fallback, spare.Name = cloud.Failing, cloud.NotInstalled("agy"), "spare", "spare"
	replaced.Agents = []cloud.Agent{absent, spare}
	long := lacking("sto_41c29c84")
	long.Title, long.Follows = "tool a-quill-from-the-goose-behind-the-barn: missing "+strings.Repeat("and more ", 20), strings.Repeat("No machine can do it. ", 20)
	w.finds(long, spent(), away())
	troubles := []string{w.rowAt(noQuill), w.rowAt(atLimit), w.rowAt(noServe)}
	slices.Sort(troubles)
	for _, width := range []int{360, 400, 819, 820, 1440} {
		for _, path := range []string{home, filter("running"), filter("stopped"), listed, plants, home + "agents", standing} {
			switch w.source.hosts = calm; path {
			case home, standing:
				w.source.hosts = []cloud.Host{troubled}
			case home + "agents":
				w.source.hosts = []cloud.Host{replaced}
			}
			w.chosen(c, base, path, "light", width)
			var seen []string
			var at struct {
				Rows []struct {
					ID, Names string
					Tags, Bad []string
				}
				Page, Table bool
			}
			c.Run(looked, &at)
			if !at.Page || !at.Table || len(at.Rows) == 0 {
				t.Errorf("at %d pixels %s fits the page %t and the list %t with %d rows", width, path, at.Page, at.Table, len(at.Rows))
			}
			for _, r := range at.Rows {
				if strings.HasPrefix(r.ID, "trouble-") {
					seen = append(seen, r.ID)
				}
				if len(r.Bad) != 0 {
					t.Errorf("at %d pixels %s of %s: %q", width, r.ID, path, r.Bad)
				}
				if r.ID == "s-sto_ballad" && r.Names != "metre rhyme sense" {
					t.Errorf("at %d pixels %s of %s shows whole the names %q", width, r.ID, path, r.Names)
				}
				if r.ID == "s-sto_short" && (len(r.Tags) == 0 || len(r.Tags) == len(tenTags) && width == 360 || !slices.Equal(r.Tags, tenTags[:min(len(r.Tags), len(tenTags))])) {
					t.Errorf("at %d pixels %s of %s shows the tags %q, and not the first ones", width, r.ID, path, r.Tags)
				}
			}
			if slices.Sort(seen); path == home && !slices.Equal(seen, troubles) {
				t.Errorf("at %d pixels Active has the blockers and limits %q", width, seen)
			}
		}
	}
	w.source.hosts = calm
	w.shows(listed+"/sto_ballad", append(slices.Clone(tenTags), strings.TrimSpace(ballad), "metre", "rhyme", "sense", "desk")...)
	w.showsField("the view of a machine", w.page(plants+"/machine-4"), "Alias", "m4")
	w.chosen(c, base, w.itemOf(filter("running"), "sto_41c29c84"), "light", 400)
	for _, want := range []string{"sto_41c29c84", "scribe", "a category which goes on"} {
		var there bool
		c.Run(fmt.Sprintf("document.querySelector('.entries').innerText.includes(%q) && document.querySelector('.entries').clientWidth > 320 && [...document.querySelectorAll('.where .chip')].every(e => e.clientHeight < 24) && document.documentElement.scrollWidth <= innerWidth", want), &there)
		if !there {
			t.Errorf("at 400 pixels the view of the item does not show %q, or is too wide", want)
		}
	}
}

const titles = `(() => {
	const all = [...document.querySelectorAll('.rows .whole > *')], bad = [], cut = [], box = e => e.getBoundingClientRect();
	for (const title of all) {
		const whole = title.parentElement, held = whole.parentElement, cell = held.parentElement, style = getComputedStyle(cell), say = what => bad.push(title.textContent + ' ' + what);
		if (title.nextSibling || whole.nextSibling || held.nextSibling && !held.nextSibling.matches?.('.under')) say('has something behind it');
		if (Math.abs(box(whole).right - (box(cell).right - parseFloat(style.paddingRight))) > 1) say('has not the whole width');
		const lines = box(title).height / parseFloat(getComputedStyle(title).lineHeight), long = title.scrollWidth > title.clientWidth || title.scrollHeight > title.clientHeight + 1;
		if (lines > 2.1) say('has ' + lines + ' lines');
		if (!long) continue;
		cut.push(title);
		if (box(whole).width - box(title).width > 24) say('is cut before the end of its column');
		if (getComputedStyle(title).webkitLineClamp !== '2' || getComputedStyle(title).overflowY !== 'hidden' || lines < 1.9) say('is cut without dots after ' + lines + ' lines');
	}
	for (const [i, title] of [cut[0], cut.at(-1)].entries()) if (title) title.dataset.long = (title.dataset.long ?? '') + i;
	window.tops = [...document.querySelectorAll('.rows tbody')].map(row => box(row).top + scrollY);
	return {All: all.length, Cut: cut.length, Bad: bad, Shorn: cut.map(title => title.closest('tr').id).filter(id => /_(sixty|more)$/.test(id)).join(' ')};
})()`

const wholly = `(() => {
	const title = document.querySelector('[data-long*="%s"]'), text = document.createRange(), bad = [];
	text.selectNodeContents(title);
	for (const line of text.getClientRects()) for (const x of [line.left + 2, line.right - 2]) {
		if (line.width > 4 && !title.contains(document.elementFromPoint(x, line.top + line.height / 2))) bad.push('a line at ' + Math.round(line.top) + ' is not seen');
	}
	if (title.scrollWidth > title.clientWidth || title.scrollHeight > title.clientHeight + 1) bad.push('it is still cut');
	if (document.documentElement.scrollWidth > innerWidth) bad.push('the page is wider than the screen');
	document.querySelectorAll('.rows tbody').forEach((row, i) => { if (Math.abs(row.getBoundingClientRect().top + scrollY - tops[i]) > 0.5) bad.push('row ' + i + ' has moved'); });
	return bad;
})()`

func TestATitleHasTheWholeWidthAndShowsWholeToThePointerAndTheKeyboard(t *testing.T) {
	const phrase = "A title which goes on for as long as it may go on, and then for a while longer, so that no column of a list is wide enough to hold it, and not even two lines of a narrow screen are"
	const long = phrase + ". " + phrase
	main := wordy(t, nil)
	main.create("sto_sixty", engine.Created{Title: "The mill grinds the corn of the abbey until the last light g"})
	main.create("sto_more", engine.Created{Title: phrase[:150]})
	troubled := main.source.hosts[0]
	troubled.Machine = strings.Repeat("nut-behind-the-barn-", 16) + "of-the-abbey"
	troubled.Offer = offers("2.3.32", "0123abcd", 5, 12, `,"lacks":{"tool `+strings.Repeat("quill of the goose ", 16)+`":"it is away"}`)
	main.source.hosts = []cloud.Host{troubled}
	aims := aimed(t, map[string]string{"web": long, "ink": long + " again"})
	aims.raise("sto_1", "aim:web")
	aims.raise("sto_2", "aim:ink")
	wishes := wished(t)
	wishes.pleads("ask_5", long, "", engine.Origin{Source: "slack"})
	short := newWorld(t)
	for i := range 100 {
		short.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat(long+" ", 20)})
	}
	if !strings.Contains(short.page(listed), "it is shown in short") {
		t.Fatal("the list is not shown in short")
	}
	for _, of := range []struct {
		w     *world
		paths []string
	}{{main, []string{home, needs, listed, home + "status", home + "machines"}}, {aims, []string{epics}}, {wishes, []string{asked}}, {short, []string{listed}}} {
		c, _ := of.w.chromium(home)
		base := originOf(c)
		c.Scripts(false)
		for _, path := range of.paths {
			for _, width := range []int{360, 820, 1440} {
				scheme := map[int]string{360: "light", 820: "dark", 1440: "light"}[width]
				at := fmt.Sprintf("%s at %d pixels", path, width)
				c.Look(width, 1600, scheme, "reduce")
				c.Open(base + path)
				c.Wait(fmt.Sprintf("location.pathname === %q && document.readyState === 'complete' && document.querySelector('.rows .whole')", path))
				c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
				var seen struct {
					All, Cut int
					Bad      []string
					Shorn    string
				}
				if c.Run(titles, &seen); seen.All == 0 || seen.Cut == 0 || len(seen.Bad) != 0 {
					t.Fatalf("%s: of %d titles %d are cut, and %q", at, seen.All, seen.Cut, seen.Bad)
				}
				if of.w == main && path == listed && seen.Shorn != map[int]string{360: "s-sto_sixty s-sto_more", 820: "s-sto_more"}[width] {
					t.Errorf("%s: of the titles of 60 and of 150 characters these are cut: %q", at, seen.Shorn)
				}
				for i, which := range []string{"0", "1"} {
					title := `[data-long*="` + which + `"]`
					shows := func(how string) {
						t.Helper()
						var bad []string
						if c.Run(fmt.Sprintf(wholly, which), &bad); len(bad) != 0 {
							t.Errorf("%s, title %d %s: %q", at, i, how, bad)
						}
						if c.Run(unreadable, &bad); len(bad) != 0 {
							t.Errorf("%s, title %d %s: these are below 4.5:1: %q", at, i, how, bad)
						}
					}
					c.Hover(title)
					c.Run("document.querySelector('"+title+"').scrollIntoView({block: 'nearest', behavior: 'instant'})", nil)
					shows("pointed at")
					c.Hover(".site-header")
					c.Run(`(() => { const title = document.querySelector('`+title+`'), all = [...document.querySelectorAll('a[href], button, [tabindex="0"], input, summary')].filter(e => e.checkVisibility() && e.type !== 'hidden');
						all[all.indexOf(title) - 1].focus(); })()`, nil)
					c.Press("Tab")
					var reached bool
					if c.Run(`(e => { e.scrollIntoView({block: 'center', behavior: 'instant'}); return document.activeElement === e; })(document.querySelector('`+title+`'))`, &reached); !reached {
						t.Errorf("%s: Tab does not reach title %d", at, i)
					}
					shows("reached by keyboard")
					c.Run("document.activeElement.blur()", nil)
				}
			}
		}
	}
}

func TestAStepHasTheColourOfItsNameAndIsRedOnlyWhereAFaultStoppedIt(t *testing.T) {
	w := layout(t)
	w.source.hosts[0].Offer = offers("2.3.32", "0123abcd", 6, 6, "")
	w.create("sto_ends", engine.Created{Title: "Ends"})
	w.work("sto_ends")
	w.must(w.book.Move("sto_ends", "binned", "", "no", patron))
	w.raise("sto_fault")
	w.toInking("sto_fault")
	w.finish(w.start("sto_fault"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_fault")
	w.raise("sto_there")
	w.must(w.book.Do(w.next("sto_there"), machine, "host 4"))
	c, _ := w.chromium(home)
	base := originOf(c)
	type label struct {
		In, ID, Name, Colour, Text, Title string
		Red, Framed, Grey                 bool
	}
	const looked = `(() => {
		const as = (e, chip, colour) => { const probe = document.createElement('span'); probe.style.color = colour; if (chip) probe.style.setProperty('--kv', 'var(--state-held)'); probe.className = chip ? 'chip' : ''; e.after(probe); const found = getComputedStyle(probe).color; probe.remove(); return found; };
		return [...document.querySelectorAll('main .at-step')].map(e => {
			const s = getComputedStyle(e), word = e.classList.contains('word'), row = e.closest('tr.row'), text = e.textContent, since = row && row.querySelector('.since');
			const red = word ? as(e, false, 'color-mix(in srgb, var(--state-held) 62%, var(--ink))') : as(e, true, '');
			const grey = [as(e, false, 'var(--muted)'), since && getComputedStyle(since).color];
			return {In: row ? 'list' : e.closest('.where') ? (text.startsWith('next:') ? 'next' : 'where') : e.closest('.way') ? 'way' : e.closest('td[data-label=Step]') ? 'ledger' : 'other',
				ID: row ? row.id.slice(2) : location.pathname.split('/').pop(), Name: text.replace(/^(step|next):/, '').replace(/^! /, ''), Colour: s.color, Text: text, Title: e.title,
				Red: s.color === red, Framed: word && (s.borderTopWidth !== '0px' || s.textTransform !== 'none' || s.backgroundColor !== 'rgba(0, 0, 0, 0)'), Grey: grey.includes(s.color)};
		}); })()`
	fault, nut := "sto_fault", w.itemOf(home+"machines", "machine-4")
	for _, scheme := range []string{"light", "dark"} {
		colours, places := map[string]string{}, map[string]bool{}
		for path, holds := range map[string][]string{
			home:                          {fault, "sto_stopped", "sto_runs", "sto_waits"},
			home + "needs":                {fault, "sto_stopped"},
			listed + "?ended=1":           {fault, "sto_before", "sto_start", "sto_runs", "sto_stopped", "sto_hold", "sto_queue", "sto_waits", "sto_ends"},
			listed + "?step=limbo":        {fault},
			listed + "?step=inking":       {"sto_runs", "sto_waits"},
			listed + "/" + fault:          {fault},
			listed + "/sto_stopped":       {"sto_stopped"},
			w.itemOf(listed, "sto_runs"):  {"sto_runs"},
			w.itemOf(listed, "sto_start"): {"sto_start"},
			nut:                           {"machine-4"},
		} {
			c.Look(1440, 900, scheme, "reduce")
			c.Open(base + path)
			c.Wait(fmt.Sprintf("location.pathname + location.search === %q && document.readyState === 'complete' && document.querySelector('.at-step')", path))
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
			var got []label
			c.Run(looked, &got)
			for _, id := range holds {
				if path != nut && !slices.ContainsFunc(got, func(l label) bool { return l.ID == id }) {
					t.Errorf("%s: %s shows no step of %s", scheme, path, id)
				}
			}
			for _, l := range got {
				if path == nut {
					l.In = "machine"
				}
				places[l.In] = true
				stopped := l.Name == "limbo" && (l.In == "list" || l.In == "where")
				red, title := stopped && path != home && path != needs, ""
				if stopped {
					title = "stopped by a fault"
				}
				if l.Red != red || l.Framed || l.Grey || l.Title != title || strings.Contains(l.Text, "! ") != stopped {
					t.Errorf("%s: on %s the step %q of %s is wrong, and red has to be %t and its title %q: %+v", scheme, path, l.Text, l.ID, red, title, l)
				}
				if red {
					continue
				}
				if was := colours[l.Name]; was != "" && was != l.Colour {
					t.Errorf("%s: on %s the step %s of %s has the colour %s, and elsewhere %s", scheme, path, l.Name, l.ID, l.Colour, was)
				}
				colours[l.Name] = l.Colour
			}
		}
		for _, place := range []string{"list", "where", "next", "way", "ledger", "machine"} {
			if !places[place] {
				t.Errorf("%s: no step was seen in the %s", scheme, place)
			}
		}
		w.chosen(c, base, home+"machines", scheme, 1440)
		var one bool
		c.Run(`(() => { const lights = [...document.querySelectorAll('.row .meter span')], probe = document.createElement('i'); document.body.append(probe); probe.style.color = 'var(--state-running)';
			return lights.length === 2 && lights.every(e => getComputedStyle(e).color === getComputedStyle(probe).color); })()`, &one)
		if !one {
			t.Errorf("%s: the lights of a machine have more than one colour", scheme)
		}
	}
}

func whoIn(row string) string {
	return strings.ReplaceAll(words(between(row, `<span class="who">`, "</span> </span>")), " @ ", "@")
}

func cueIn(row string) string {
	return words(between(row, `<span class="cue">`, "</span>"))
}

func TestWhoSaysInEveryListHowAnItemStands(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.create("sto_ends", engine.Created{Title: "Ends"})
	w.work("sto_ends")
	w.must(w.book.Move("sto_ends", "binned", "", "no", patron))
	w.raise("sto_told")
	_, err := w.book.Tell("sto_told", "Hold it", keeper)
	w.must(err)
	want := map[string]string{"sto_before": "backlog", "sto_start": "backlog", "sto_runs": "● scribe@desk", "sto_asks": "operator", "sto_stopped": "orchestrator", "sto_hold": "on hold",
		"sto_queue": "next", "sto_waits": "next", "sto_ends": "", "sto_told": "orchestrator"}
	seen := map[string]int{}
	for _, path := range []string{home, home + "needs", listed + "?ended=1", filter("running"), filter("hold"), filter("before/porch"), filter("start/idea"), filter("queues/monday"), filter("waiting")} {
		for key, row := range rowsOf(w.page(path)) {
			id, item := strings.CutPrefix(key, "s-")
			if !item {
				continue
			}
			if seen[id]++; whoIn(row) != want[id] {
				t.Errorf("on %s Who of %s says %q, and not %q", path, id, whoIn(row), want[id])
			}
			if works := strings.Contains(row, `<span class="works" role="img" aria-label="works on it now"`); works != (id == "sto_runs") {
				t.Errorf("on %s the row of %s says that somebody works on it: %t", path, id, works)
			}
			if amber := strings.Contains(row, `class="name tone-waiting"`); amber != (want[id] == "operator") {
				t.Errorf("on %s Who of %s is in amber: %t", path, id, amber)
			}
		}
	}
	for id := range want {
		if seen[id] < 1 {
			t.Errorf("%s is in no list", id)
		}
	}

	w = pressed(t)
	for id, who := range map[string]string{"sto_queued": "next", "sto_runs": "next", "sto_later": "backlog"} {
		if row := w.line(epics+"/epic-web", "s-"+id); whoIn(row) != who {
			t.Errorf("in its epic Who of %s says %q, and not %q", id, whoIn(row), who)
		}
	}
	w = wished(t)
	w.must(w.book.Pause("ask_4", "", time.Time{}, "later", keeper))
	body := w.page(asked + "?ended=1")
	for id, who := range map[string]string{"ask_1": "next", "ask_2": "", "ask_4": "on hold"} {
		if got := whoIn(w.rowOf(body, id)); got != who {
			t.Errorf("in the inbox Who of %s says %q, and not %q", id, got, who)
		}
	}
}

func TestNoRowOfAnItemARequestABlockerOrALimitHasADot(t *testing.T) {
	t.Parallel()
	check := func(w *world, paths ...string) {
		t.Helper()
		for _, path := range paths {
			body := w.page(path)
			rows, tables := rowsOf(body), regexp.MustCompile(`(?s)<thead>.*?</thead>`).FindAllString(body, -1)
			if len(rows) == 0 {
				t.Errorf("%s has no row", path)
			}
			for key, row := range rows {
				if strings.Contains(row, `class="dot`) {
					t.Errorf("on %s the row %s has a dot: %s", path, key, row)
				}
			}
			for _, head := range tables {
				if strings.Contains(head, "<tr><td>") {
					t.Errorf("%s begins with a column without a heading: %s", path, head)
				}
			}
		}
	}
	w := layout(t)
	w.create("sto_ends", engine.Created{Title: "Ends"})
	w.work("sto_ends")
	w.must(w.book.Move("sto_ends", "binned", "", "no", patron))
	check(w, home, listed+"?ended=1", filter("running"), filter("hold"), filter("before/porch"), filter("start/idea"), filter("queues/monday"), filter("waiting"))
	w.finds(spent(), lacking("sto_waits"))
	w.line(home, w.rowAt(noQuill))
	check(w, home, needs)
	for _, path := range []string{home + "status", "/f/"} {
		if !strings.Contains(w.page(path), `class="dot tone-`) {
			t.Errorf("%s has lost its dot", path)
		}
	}
	check(pressed(t), epics+"/epic-web")
	check(wished(t), asked)

	w = newWorld(t)
	w.source.beat(working(4, "nut"))
	w.asks("sto_1", choosing)
	w.post(w.reply("sto_1", "Choose"), "option", "3")
	if body := w.page(home + "needs"); !strings.Contains(words(body), "answered") {
		t.Errorf("Actions has no answered row: %s", words(body))
	}
	check(w, home+"needs")
}

func TestAnOpenedRowNamesWhatRunsAndWhyItWaitsInFull(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	check := func(when, id, label, want string) {
		t.Helper()
		detail := w.unfolded("?ended=1", id)
		for _, name := range []string{"Runs now", "Why it waits"} {
			if name == label {
				w.showsField(when+" "+id, detail, name, want)
			} else if got, there := fieldsOf(detail)[name]; there {
				t.Errorf("%s the opened row of %s has %s: %s", when, id, name, got)
			}
		}
		if closed := words(w.row("?ended=1", id)); want != "" && strings.Contains(closed, " "+want+" ") {
			t.Errorf("%s the closed row of %s is %q", when, id, closed)
		}
	}
	const runs, waits = "Runs now", "Why it waits"
	for _, id := range []string{"sto_command", "sto_agent", "sto_step", "sto_aside", "sto_hold", "sto_due"} {
		w.raise(id)
	}
	w.start("sto_command")
	check("with a gate that is a command", "sto_command", runs, "gate worthy: weigh")
	w.toInking("sto_step")
	check("before the work of a step", "sto_step", waits, "waits for a machine: step inking")
	w.start("sto_step")
	check("with the work of a step", "sto_step", runs, "step inking")
	w.toInking("sto_agent")
	w.work("sto_agent")
	w.start("sto_agent")
	check("with a gate of an agent", "sto_agent", runs, "gate critic")
	w.must(w.book.Move("sto_aside", "attic", "", "the ink v2.1 ran dry. Buy more.\nThen go on.", patron))
	if row := words(w.rowOf(w.page(listed), "sto_aside")); !strings.Contains(row, "Title of sto_aside: the ink v2.1 ran dry. attic orchestrator ") {
		t.Errorf("with a reason of three sentences the row of sto_aside is %q", row)
	}
	check("set aside", "sto_aside", waits, "set aside from idea: the ink v2.1 ran dry. Buy more. Then go on.")
	w.must(w.book.Pause("sto_hold", "", time.Time{}, "no paper! None at all.", keeper))
	check("on hold", "sto_hold", waits, "on hold until it is taken off: no paper! None at all.")
	w.create("sto_held", engine.Created{Title: "Held"})
	check("before the place", "sto_held", waits, "waits for gate wall, then for a move to idea by patron")

	check("with no machine known", "sto_due", waits, "gate worthy has no result that stands for this revision")
	nut := cloud.Host{ID: 4, Machine: "nut", Serves: true, Seen: beaten}
	w.source.hosts = []cloud.Host{nut}
	check("with no prime", "sto_due", waits, "is due, and no machine leads now")
	nut.Prime, nut.Offer = true, offertest.Of(`{"items":2,"waits":{"sto_due":"no machine has a scale. One is on its way."}}`)
	w.source.hosts = []cloud.Host{nut}
	check("with what the prime says", "sto_due", waits, "no machine has a scale. One is on its way.")
	check("with what the prime says of another", "sto_step", runs, "step inking")
	w.must(w.book.Move("sto_due", "binned", "", "no", patron))
	check("at its end", "sto_due", "", "")
}

var itsPlace = regexp.MustCompile(`(?s)<div class="where">(.*?)</div>`)

func (w *world) stepped(when, id, want string) {
	w.t.Helper()
	m := itsPlace.FindStringSubmatch(w.page(listed + "/" + id))
	if m == nil {
		w.t.Fatalf("%s the row of %s does not say where it stands", when, id)
	}
	got := strings.ReplaceAll(words(m[1]), " :", ":")
	if got != want {
		w.t.Errorf("%s the row of %s says %q, and not %q", when, id, got, want)
	}
}

func TestAnOpenedEntryNamesItsStepItsPlaceAndTheNextOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		essay := set.Workflows["essay"]
		inking := essay.Steps["inking"]
		inking.When = engine.When{Tag: "ink"}
		essay.Steps["inking"] = inking
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"inking"}, To: "idea"})
		set.Workflows["essay"] = essay
	})
	w.create("sto_1", engine.Created{Title: "Ode", Tags: []string{"ink"}})
	w.stepped("at first", "sto_1", "step:idea 1 of 4 next:inking")
	w.toInking("sto_1")
	w.stepped("one step on", "sto_1", "step:inking 2 of 4 next:shelf")
	work := w.start("sto_1")
	w.stepped("at work", "sto_1", "step:inking 2 of 4 next:shelf")
	w.finish(work, engine.Passed, "", machine)
	w.finish(w.start("sto_1"), engine.Failed, "it does not scan", machine)
	w.start("sto_1")
	w.stepped("set aside", "sto_1", "step:! limbo")
	w.must(w.book.Move("sto_1", "inking", "", "there is ink", patron))
	w.must(w.book.Move("sto_1", "idea", "", "from the start", patron))
	w.stepped("sent back", "sto_1", "step:idea 1 of 4 next:inking")
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.toInking("sto_2")
	w.start("sto_2")
	w.stepped("past a step that was skipped", "sto_2", "step:shelf 3 of 4 next:printed")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.work("tsk_1")
	w.start("tsk_1")
	w.start("sto_2")
	w.stepped("at its end", "sto_2", "step:printed 4 of 4")
}

func TestALongReasonIsWholeInTheOpenedRow(t *testing.T) {
	w := laid(t, nil)
	w.raise("sto_long")
	reason := "The ink ran dry. " + strings.Repeat("WITH MANY WIDE WORDS ", 40) + "to the end"
	w.must(w.book.Move("sto_long", "attic", "", reason, patron))
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, width := range []int{400, 1440} {
		w.chosen(c, base, w.itemOf(filter("stopped"), "sto_long"), "light", width)
		var got string
		c.Run(`(() => { const why = [...document.querySelectorAll('.fields dt')].find(e => e.textContent === 'Why it waits').nextElementSibling, text = document.createRange(), box = why.getBoundingClientRect();
			text.selectNodeContents(why);
			return [...text.getClientRects()].every(r => r.bottom <= box.bottom + 1 && r.right <= box.right + 1) ? why.textContent : 'it is cut'; })()`, &got)
		if got != "set aside from idea: "+reason {
			t.Errorf("at %d pixels the reason is %q", width, got)
		}
	}
}

func TestAnOpenedEntryNamesWhatItWaitsForNext(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	next := func(when, id, want string) string {
		t.Helper()
		detail := w.unfolded("", id)
		w.showsField(when, detail, "Next", want)
		return detail
	}
	for _, id := range []string{"sto_met", "sto_open", "sto_gone"} {
		w.raise(id)
	}
	w.finish(w.toPatron("sto_met"), engine.Passed, "", patron)
	w.start("sto_met")
	next("in a queue", "sto_met", "waits for queue monday")
	w.must(w.book.Do(w.offer(), patron, ""))
	next("carried by a task", "sto_met", "waits for tsk_1, which carries it")
	w.work("tsk_1")
	w.start("tsk_1")
	w.start("sto_met")
	w.must(w.book.Move("sto_gone", "binned", "", "no", patron))
	w.raise("sto_waits", "after:sto_met", "after:sto_open", "after:sto_gone", "after:sto_nowhere")
	detail := next("with four items it waits for", "sto_waits", "waits for sto_open, which is at idea Title of sto_open step :idea Title of sto_gone step :binned sto_nowhere is not in the ledger")
	w.equal("the items it waits for lead to their pages", hrefs(linksOf(fieldsOf(detail)["Next"])), listed+"/sto_open", listed+"/sto_gone")
	if !strings.Contains(detail, `href="/f/fac_1/stories?step=binned&amp;ended=1"><b>step</b>:binned</a>`) {
		t.Errorf("the step of an item that ended does not lead to it: %s", fieldsOf(detail)["Next"])
	}
	next("with a gate", "sto_open", "waits for gate worthy")
	w.toInking("sto_open")
	next("with the work of a step", "sto_open", "waits for the work of the step, then for gate critic, then for gate patron, which asks patron")
	w = laid(t, func(set *engine.Set) { set.Depends = engine.Depends{} })
	w.raise("sto_later", "after:sto_open")
	next("with no such tag in the factory", "sto_later", "waits for gate worthy")
}

func hrefs(all []link) (to []string) {
	for _, l := range all {
		to = append(to, l.href)
	}
	return to
}

func TestAnOpenedEntryShowsItsRepositoryTagsAndWhatItHoldsBack(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	w.create("sto_first", engine.Created{Title: "First", Repository: "abbey", Tags: []string{"mood:wet", "after:sto_met", "long"}})
	w.raise("sto_second", "after:sto_first")
	w.raise("sto_third", "after:sto_second")
	first := w.unfolded("", "sto_first")
	w.showsField("the first", first, "Tags", "repository :abbey workflow :essay mood :wet after :sto_met tag :long")
	w.showsField("the first", first, "Holds back", "2")
	third := w.unfolded("", "sto_third")
	w.showsField("the last", third, "Tags", "workflow :essay after : sto_second")
	if _, there := fieldsOf(third)["Holds back"]; there {
		t.Errorf("the last holds others back: %s", words(third))
	}
	w.asks("sto_asks", errand)
	w.must(w.book.Describe("sto_asks", "verse", nil, patron))
	w.showsField("an open action", w.unfoldedAt(needs, "sto_asks"), "Category", "verse")
	w = laid(t, func(set *engine.Set) { set.Depends = engine.Depends{} })
	w.raise("sto_first")
	w.raise("sto_second", "after:sto_first")
	w.showsField("with no such tag in the factory", w.unfolded("", "sto_second"), "Tags", "workflow :essay after : sto_first")
	if _, there := fieldsOf(w.unfolded("", "sto_first"))["Holds back"]; there {
		t.Error("with no such tag in the factory an entry holds others back")
	}
}

func TestAMessageIsSentFromAnEntryOpenedInTheSearch(t *testing.T) {
	w := filled(t)
	c, _ := w.chromium(listed + "?category=verse")
	c.Click("#s-sto_3 .title")
	c.Wait("document.querySelector('.item-title') && document.querySelector('.open-story')")
	c.Click(".open-story")
	c.Wait("document.querySelector('.message textarea')")
	c.Run("document.querySelector('.message textarea').value = 'there is ink'", nil)
	c.Click(".message button")
	c.Wait("location.pathname + location.hash === '" + listed + "/sto_3#messages' && document.querySelector('article.message')?.textContent.includes('there is ink')")
	if len(w.source.acts) != 1 || w.last().What != cloud.ActTell || w.last().About != "sto_3" || w.last().Reason != "there is ink" {
		t.Errorf("the search sent %+v", w.source.acts)
	}
}

func TestAMachineShowsALightForEachPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 3 {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, engine.Created{Title: id})
		if i < 2 {
			w.must(w.book.Do(w.next(id), machine, "host 4"))
		}
	}
	w.must(w.book.Do(w.next("sto_2"), machine, "host 5"))
	host := func(id int64, places int) cloud.Host {
		return cloud.Host{ID: id, Machine: fmt.Sprintf("m%d", id), Serves: true, Seen: beaten, Offer: offers("2.3.32", "0123abcd", places, places, "")}
	}
	silent := cloud.Host{ID: 5, Machine: "m5", Serves: true, Seen: beaten, Offer: offertest.Of(`{"items":2}`)}
	const on, off = "█", "░"
	for _, c := range []struct {
		host cloud.Host
		want string
	}{
		{host(6, 6), strings.Repeat(off, 6) + " 0 / 6"},
		{host(4, 6), on + on + " " + strings.Repeat(off, 4) + " 2 / 6"},
		{host(4, 1), on + " 2 / 1"},
		{host(4, 15), on + on + " " + strings.Repeat(off, 13) + " 2 / 15"},
		{host(4, 40), on + " " + strings.Repeat(off, 14) + " 2 / 40"},
		{silent, ""},
	} {
		w.source.hosts = []cloud.Host{c.host}
		row := w.line(home+"machines", fmt.Sprintf("machine-%d", c.host.ID))
		if got := placesIn(row); got != c.want {
			t.Errorf("a machine with %s shows %q, and not %q", offertest.Text(c.host.Offer), got, c.want)
		}
	}
}

func TestATaskSaysHowManyItCarriesAndListsThemOpened(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.Max = 0
		set.Queues["monday"] = monday
	})
	for i := range 30 {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{Title: "Verse " + id})
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
	}
	w.must(w.book.Do(w.offer(), patron, ""))
	if got := words(fieldsOf(w.unfolded("", "tsk_1"))["Carries"]); !strings.HasPrefix(got, "30 Verse ") {
		t.Errorf("the opened row says that it carries %q", got)
	}
	b, page := w.browse(listed + "/tsk_1")
	var carried []string
	for {
		detail := fieldsOf(viewIn(page.Body))["Carries"]
		for _, l := range linksOf(detail) {
			if id, ok := strings.CutPrefix(l.href, listed+"/"); ok && l.text == "Verse "+id {
				carried = append(carried, id)
			}
		}
		next := regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindStringSubmatch(detail)
		if next == nil {
			break
		}
		to, err := page.URL.Parse(html.UnescapeString(next[1]))
		w.must(err)
		page = b.Open(to.String())
	}
	if slices.Sort(carried); len(slices.Compact(carried)) != 30 {
		t.Errorf("the opened row lists %q", carried)
	}
}

func TestALabelAMachineAndAnAgentOpenTheSearch(t *testing.T) {
	w := laid(t, nil)
	for id, what := range map[string]engine.Created{"sto_ode": {Title: "Ode", Category: "verse", Repository: "abbey", Tags: []string{"mood:wet"}}, "sto_elegy": {Title: "Elegy", Category: "verse"}, "sto_tale": {Title: "Tale", Category: "prose", Tags: []string{"mood:wet"}}, "sto_plain": {Title: "Plain", Category: "verse"}} {
		w.create(id, what)
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
	}
	scribe := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "ann-nut", Prime: true, Serves: true, Seen: beaten, Agents: []cloud.Agent{scribe}}, {ID: 7, Machine: "ann-attic", Serves: true, Seen: beaten}}
	for id, worker := range map[string]string{"sto_ode": "host 4", "sto_tale": "host 7"} {
		w.work(id)
		w.must(w.book.Do(w.next(id), machine, "host 4"))
		w.must(w.book.Do(w.next(id), machine, worker))
	}
	w.must(w.book.Do(w.next("sto_elegy"), machine, "host 4"))
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, s := range []struct{ from, click, chosen, finds string }{
		{home, "#s-sto_ode .who a[href*=assignee]", "assignee=scribe", "sto_ode sto_tale"},
		{home, "#s-sto_tale .who a[href*=machine]", "machine=ann-attic", "sto_tale"},
		{home, "#s-sto_ode .under a[href*='mood']", "tag=mood:wet", "sto_ode sto_tale"},
		{listed + "?category=verse", "#s-sto_ode .under [name=tag]", "category=verse tag=mood:wet", "sto_ode"},
		{listed + "?category=verse", "#s-sto_ode .standing [name=step]", "category=verse step=inking", "sto_ode"},
		{home, ".labels a[href*='category=verse']", "category=verse", "sto_elegy sto_ode sto_plain"},
		{listed + "/sto_ode", ".fields a[href*='mood']", "tag=mood:wet", "sto_ode sto_tale"},
		{home + "agents", "#agent-scribe .on a", "machine=ann-nut", "sto_elegy sto_ode"},
		{standing, "#agent-scribe .on a", "machine=ann-nut", "sto_elegy sto_ode"},
		{home + "agents/agent-scribe", ".open-story", "assignee=scribe", "sto_ode sto_tale"},
		{home + "machines/machine-7", ".open-story", "machine=ann-attic", "sto_tale"},
		{listed + "?category=verse", "#s-sto_ode .who [name=machine]", "category=verse machine=ann-nut", "sto_elegy sto_ode"},
		{listed + "?category=verse", "#s-sto_ode .who [name=assignee]", "category=verse assignee=scribe", "sto_ode"},
		{listed + "/sto_ode", ".fields a[href*=category]", "category=verse", "sto_elegy sto_ode sto_plain"},
		{home, "#s-sto_ode .standing .at-step", "step=inking", "sto_ode sto_tale"},
		{listed + "/sto_ode", ".where a[href*=next]", "next=shelf", "sto_ode sto_tale"},
		{listed + "/sto_ode", ".fields a[href*=repository]", "repository=abbey", "sto_ode"},
		{listed + "/sto_ode", ".fields a[href*=workflow]", "workflow=essay", "sto_elegy sto_ode sto_plain sto_tale"},
	} {
		w.chosen(c, base, s.from, "light", 1440)
		c.Click(s.click)
		c.Wait(fmt.Sprintf("location.pathname === %q && location.search !== %q && document.readyState === 'complete' && document.querySelector('.picked .clear')", listed, strings.TrimPrefix(s.from, listed)))
		var got struct{ Chosen, Finds string }
		c.Run(`({Chosen: [...new URLSearchParams(location.search)].filter(([name, value]) => value && name !== 'q').map(pair => pair.join('=')).sort().join(' '),
			Finds: [...document.querySelectorAll('tr.row')].map(row => row.id.slice(2)).sort().join(' ')})`, &got)
		if want := strings.Fields(s.chosen); got.Finds != s.finds || got.Chosen != strings.Join(slices.Sorted(slices.Values(want)), " ") {
			t.Errorf("%s of %s opens the search with %q and finds %q, and not %q and %q", s.click, s.from, got.Chosen, got.Finds, s.chosen, s.finds)
		}
	}
	w.chosen(c, base, home, "light", 1440)
	var gate string
	c.Run("(who => who.textContent.trim() + ' ' + [...who.querySelectorAll('a')].map(a => a.textContent).join(' '))(document.querySelector('#s-sto_elegy .who'))", &gate)
	if gate != "●worthy@m4 m4" {
		t.Errorf("of a gate at work the row has the names and links %q", gate)
	}

	of := stocked(t)
	of.create("sto_other", engine.Created{Title: "Other", Tags: []string{"aim:web"}})
	wishes := wished(t)
	_, err := wishes.book.Tag([]string{"ask_3"}, []string{"aim:web", "long"}, nil, "", keeper)
	wishes.must(err)
	for _, s := range []struct {
		w         *world
		path, key string
		tags      string
	}{{w, home, "s-sto_ode", "mood :wet"}, {w, listed, "s-sto_ode", "mood :wet"}, {of, epics + "/epic-web", "s-sto_other", "aim :web"}, {wishes, asked, "s-ask_3", "aim :web tag :long"}} {
		if got := labelsIn(s.w.line(s.path, s.key)); got != s.tags {
			t.Errorf("on %s the row of %s has the tags %q as chips, and not %q", s.path, s.key, got, s.tags)
		}
	}
}
