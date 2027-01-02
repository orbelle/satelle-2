package pages_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

var (
	shortAge = regexp.MustCompile(` (\d+d \d+h|\d+h \d+m|\d+m \d+s|\d+s)$`)
	sinceAge = regexp.MustCompile(` (for|raised|asked) (\d+d \d+h|\d+h \d+m|\d+m \d+s|\d+s)`)
)

func (w *world) ageless(what, row string) string {
	w.t.Helper()
	text := words(row)
	if !shortAge.MatchString(text) {
		w.t.Errorf("%s: the row does not end with its age: %q", what, text)
	}
	return sinceAge.ReplaceAllString(shortAge.ReplaceAllString(text, ""), " $1")
}

const arranged = `(() => {
	const bad = [], box = e => e.getBoundingClientRect(), edges = [], near = (a, b) => Math.abs(a - b) <= 0.6;
	const ends = e => { const text = document.createRange(); text.selectNodeContents(e); return text.getClientRects(); };
	const seen = (rect, e, row) => {
		let {left, top, right, bottom} = rect;
		for (; e !== row; e = e.parentElement) if (getComputedStyle(e).overflowX !== 'visible') {
			const by = box(e);
			[left, top, right, bottom] = [Math.max(left, by.left), Math.max(top, by.top), Math.min(right, by.right), Math.min(bottom, by.bottom)];
		}
		return {left, top, right, bottom};
	};
	let rows = 0;
	const places = [];
	const tables = [...document.querySelectorAll('table.rows')];
	for (const table of tables) {
		if (table.matches('.figures')) continue;
		if (!table.matches('.listed')) bad.push('a list has the layout ' + table.className);
		const bare = table.matches('.bare');
		const heads = [...table.tHead.querySelectorAll('th')].map(e => e.textContent).join(' ');
		places.push(heads);
		const measured = table.tHead.querySelectorAll('th').length === (bare ? 3 : 4);
		let start;
		if (box(table.tHead).width > 1 || box(table.tHead).height > 1) bad.push('a list has a line of headings');
		for (const row of table.querySelectorAll(':scope > tbody > tr')) {
			const say = what => bad.push((row.id || row.cells[0].textContent) + ' ' + what), cells = [...row.cells], classes = cells.map(e => e.className).join(' ');
			rows++;
			if (classes !== (bare ? '' : 'id ') + (measured ? 'says measure updated' : 'says updated')) { say('has the places ' + classes); continue; }
			const says = cells[bare ? 0 : 1], updated = cells.at(-1), others = cells.filter(e => e.className !== 'measure'), [titled, under] = says.children, first = e => { const by = ends(e)[0]; return by.top + by.height / 2; };
			if (!titled?.matches('.titled') || says.children.length > 2 || under && !under.matches('.under')) say('has another layout: ' + [...says.children].map(e => e.className).join(' '));
			const own = others.map(e => box(e).left).concat([...ends(updated)].at(-1).right);
			own.forEach((x, n) => { const i = bare && n ? n + 1 : n; if (!near(x, edges[i] ??= x)) say('has the edge ' + i + ' at ' + x + ', and another row at ' + edges[i]); });
			if (box(row).right - own.at(-1) > 14) say('has its age ' + (box(row).right - own.at(-1)) + ' pixels before the right edge');
			if (measured) {
				const measure = cells.at(-2), within = box(measure), parts = [...measure.querySelectorAll('span, svg')], left = Math.min(...[...ends(measure.firstElementChild)].map(e => e.left));
				if (!near(left, start ??= left)) say('begins its measure at ' + left + ', and another row at ' + start);
				if (!measure.innerText.trim() || !measure.checkVisibility()) say('shows no measure');
				if (measure.scrollWidth > measure.clientWidth || parts.some(e => { const by = box(e); return by.width < 1 || by.left < within.left - 0.5 || by.right > within.right + 0.5 || by.bottom > within.bottom + 0.5 || e.localName === 'span' && e.scrollWidth > e.clientWidth && getComputedStyle(e).display !== 'inline'; })) say('shows its measure cut: ' + measure.innerText);
			}
			for (const e of others.filter(e => e !== says)) {
				if (Math.abs(first(e) - first(titled.querySelector('.title'))) > 8) say('has ' + e.className + ' on another line than its title');
				if (e.scrollWidth > e.clientWidth) say('shows ' + e.className + ' cut: ' + e.textContent);
			}
			if (under && (box(under).height > 20.5 || box(under).top < box(titled).bottom - 1)) say('has more than one line under its title');
			if (under && box(under).left < box(row).left - 0.5) say('has the line under its title over the left edge');
			const word = row.querySelector('.standing .word');
			if (word && (getComputedStyle(word).borderTopWidth !== '0px' || getComputedStyle(word).backgroundColor !== 'rgba(0, 0, 0, 0)' || getComputedStyle(word).textTransform !== 'none')) say('has its step in a frame');
			const texts = [], walk = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
			while (walk.nextNode()) if (walk.currentNode.data.trim()) for (const rect of ends(walk.currentNode)) {
				const at = seen(rect, walk.currentNode.parentElement, row);
				if (at.right - at.left < 1 || at.bottom - at.top < 1) continue;
				if (at.right > innerWidth + 0.5) say('runs over the edge with ' + walk.currentNode.data);
				for (const other of texts) if (other.of !== walk.currentNode && Math.min(at.right, other.right) - Math.max(at.left, other.left) > 1 && Math.min(at.bottom, other.bottom) - Math.max(at.top, other.top) > 5) say('has ' + walk.currentNode.data + ' over ' + other.of.data);
				texts.push({...at, of: walk.currentNode});
			}
		}
	}
	for (const e of [document.documentElement, ...document.querySelectorAll('.table-scroll')]) if (e.scrollWidth > e.clientWidth && !e.querySelector(':scope > .figures')) bad.push(e.localName + ' is wider than the screen');
	return {Rows: rows, Places: places, Lists: tables.filter(e => e.matches('.listed')).length, Figures: tables.filter(e => e.matches('.figures')).length, Bad: [...new Set(bad)]};
})()`

func listing(t *testing.T) *world {
	t.Helper()
	w := layout(t)
	w.create("sto_ends", engine.Created{Title: "Ends"})
	w.work("sto_ends")
	w.must(w.book.Move("sto_ends", "binned", "", "no", patron))
	w.asks("sto_26a729d0", errand)
	lacks := working(5, "nut")
	lacks.Offer = offers("2.3.32", "0123abcd", 6, 6, `,"lacks":{"tool quill":"it is not installed"}`)
	limit := working(4, "home")
	limit.Agents = limited("", time.Now().Add(time.Hour))
	w.source.beat(limit, lacks)
	long := lacking("sto_waits")
	long.Title = strings.Repeat("tool quill is missing ", 30)
	w.finds(away(), spent(), long)
	w.clears("ann", w.rowAt(atLimit))
	return w
}

var measures = map[string]string{plants: "Load", standing: "Load", epics: "Progress", tasks: "Last run"}

func headed(path string, list int) string {
	heads := "Title Updated"
	if measure := measures[path]; list == 0 && measure != "" {
		heads = "Title " + measure + " Updated"
	}
	if path == standing && list == 1 || slices.Contains([]string{workflows, tasks, home + "agents", membersAt, epics}, path) {
		return heads
	}
	return "ID " + heads
}

func TestEveryGroupOfEveryPageHasIDTitleAndUpdatedAtTheSameEdges(t *testing.T) {
	t.Parallel()
	answers := newWorld(t)
	answers.source.beat(working(4, "nut"))
	answers.asks("sto_1", choosing)
	answers.asks("sto_2", errand)
	answers.post(answers.reply("sto_1", "Choose"), "option", "3")
	short := newWorld(t)
	for i := range 100 {
		short.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat("語", 1200), Tags: tenTags})
	}
	if !strings.Contains(short.page(listed), "it is shown in short") {
		t.Fatal("the list is not shown in short")
	}
	whole := stocked(t, crowding)
	whole.crowds(0, 2)
	whole.source.slack.Channels = append(whole.source.slack.Channels, cloud.SlackChannel{ID: "C0WMWMWMWMW", Name: "wide"})
	wide := strings.Repeat("wide-and-whole", 14)
	whole.source.sessions.Sessions = []cloud.Session{{Machine: wide, Person: wide, SessionRecord: cloud.SessionRecord{ID: wide, Program: wide, Started: beaten, Last: beaten, Ended: beaten, Until: beaten,
		Named: []string{wide, "sto_1"}, Changes: []cloud.SessionChange{{Kind: wide, Count: 1 << 40, Last: beaten}}, Log: wide, Fingerprint: wide}}}
	for _, on := range []string{"host 4", "host 5"} {
		whole.ends(whole.starts("dust", on, "host 4", "host 5")[0], engine.Failed, "", "the broom broke")
	}
	own := wished(t)
	own.source.rights, own.source.person = []string{"follow"}, "ann"
	type holds struct{ lists, rows int }
	pages := map[string]holds{home: {3, 8}, needs: {1, 5}, home + "inbox": {1, 1}, wanted: {1, 1}, listed: {4, 11}, epics: {1, 2}, epics + "/epic-web": {1, 3}, workflows: {1, 3}, tasks: {1, 2},
		tasks + "/workflow-sweeping": {1, 2}, plants: {1, 2}, home + "agents": {1, 2}, standing: {2, 4}, membersAt: {1, 5}, home + "slack": {1, 2}, home + "sessions": {}, performance: {}}
	for _, l := range viewsOf(whole.page(home)) {
		path, _, _ := strings.Cut(l.href, "?")
		if _, known := pages[path]; !known {
			t.Errorf("the page %s of the menu is not looked at", l.href)
		}
	}
	for name, of := range map[string]struct {
		w     *world
		paths map[string]holds
	}{
		"with a row of each state":   {listing(t), map[string]holds{home: {3, 9}, home + "?cleared=1": {3, 10}, needs: {1, 6}, listed + "?ended=1": {5, 9}, filter("queues/monday"): {1, 2}}},
		"with an answer":             {answers, map[string]holds{needs: {1, 2}}},
		"with requests":              {wished(t), map[string]holds{asked + "?ended=1": {2, 4}}},
		"for whoever only follows":   {own, map[string]holds{home: {1, 4}}},
		"with a list shown in short": {short, map[string]holds{listed: {1, 100}}},
		"on every page of the menu":  {whole, pages},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := of.w.chromium(home)
			base := originOf(c)
			c.Scripts(false)
			for path, least := range of.paths {
				for _, width := range []int{360, 820, 1440} {
					for _, scheme := range []string{"light", "dark"} {
						of.w.chosen(c, base, path, scheme, width)
						at := fmt.Sprintf("%s at %d pixels, %s", path, width, scheme)
						var seen struct {
							Rows, Lists, Figures int
							Places, Bad          []string
						}
						if c.Run(arranged, &seen); seen.Rows < least.rows || seen.Lists < least.lists || len(seen.Bad) != 0 {
							t.Errorf("%s has %d rows in %d lists, and %+v are expected, and %s", at, seen.Rows, seen.Lists, least, strings.Join(seen.Bad, "; "))
						}
						for i, places := range seen.Places {
							if want := headed(path, i); places != want {
								t.Errorf("%s: list %d has the places %q, and not %q", at, i, places, want)
							}
						}
						if want := map[bool]int{true: 1}[path == performance]; seen.Figures != want || path == performance && seen.Lists != 0 {
							t.Errorf("%s has %d tables of figures and %d lists", at, seen.Figures, seen.Lists)
						}
						var bad []string
						if c.Run(fmt.Sprintf(browsertest.Unreadable, ".rows *"), &bad); len(bad) != 0 {
							t.Errorf("%s: these are below 4.5:1: %s", at, strings.Join(bad, ", "))
						}
					}
				}
			}
		})
	}

	figures := settable(t)
	c, _ := figures.chromium(plants)
	figures.chosen(c, originOf(c), performance, "light", 1440)
	var shown bool
	if c.Run(`(all => all.length > 0 && all.every(e => e.checkVisibility() && e.getBoundingClientRect().height > 10))([...document.querySelectorAll('.figures th')])`, &shown); !shown {
		t.Errorf("%s has lost the headings of its figures", performance)
	}
}

func TestLoadProgressAndTheLastRunAreSeenWholeInOneColumn(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	large := working(6, "barn")
	large.Offer = offers("2.3.32", "0123abcd", 40, 40, "")
	w.source.beat(append(w.source.hosts, large)...)
	for i := range 120 {
		w.create(fmt.Sprintf("sto_wide%03d", i), engine.Created{Title: "Wide", Tags: []string{"aim:wide"}})
	}
	w.ends(w.starts("dust", "host 4", "host 4", "host 5")[0], engine.Passed, engine.FoundNothing, "")
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	for path, shown := range map[string]string{plants: "0 / 40", standing: "0 / 40", epics: "0 done, 120 open", tasks: "found nothing to do"} {
		if !strings.Contains(words(w.page(path)), shown) {
			t.Errorf("%s does not say %q", path, shown)
		}
		for _, width := range []int{360, 820, 1440} {
			for _, scheme := range []string{"light", "dark"} {
				w.chosen(c, base, path, scheme, width)
				at := fmt.Sprintf("%s at %d pixels, %s", path, width, scheme)
				var seen struct{ Places, Bad []string }
				if c.Run(arranged, &seen); len(seen.Places) == 0 || seen.Places[0] != headed(path, 0) || len(seen.Bad) != 0 {
					t.Errorf("%s has the places %q, and %s", at, seen.Places, strings.Join(seen.Bad, "; "))
				}
				var bad []string
				if c.Run(fmt.Sprintf(browsertest.Unreadable, ".rows *"), &bad); len(bad) != 0 {
					t.Errorf("%s: these are below 4.5:1: %s", at, strings.Join(bad, ", "))
				}
			}
		}
	}
}

func TestTheBarsOfAllEpicsAreWideAndAlikeWhateverTheirTitleAndNumbers(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	w.create("sto_long", engine.Created{Title: "Long", Tags: []string{"aim:" + strings.Repeat("a-title-that-goes-on-", 20)}})
	for i := range 120 {
		w.create(fmt.Sprintf("sto_wide%03d", i), engine.Created{Title: "Wide", Tags: []string{"aim:wide"}})
	}
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	const measured = `(() => {
		const bad = [], box = e => e.getBoundingClientRect(), near = (a, b) => Math.abs(a - b) <= 0.6, rows = [...document.querySelectorAll('tr.row')];
		const list = box(document.querySelector('.table-scroll')).width, first = box(rows[0].querySelector('.bar'));
		for (const row of rows) {
			const bar = box(row.querySelector('.bar')), title = row.querySelector('.title'), at = box(title), says = what => bad.push(row.id + ' ' + what);
			if (!near(bar.left, first.left) || !near(bar.width, first.width)) says('has a bar at ' + bar.left + ' of ' + bar.width + ', and the first one is at ' + first.left + ' of ' + first.width);
			if (at.right > bar.left && at.bottom > bar.top) says('has its title over its bar');
			if (title.scrollHeight > title.clientHeight + 1 && getComputedStyle(title).webkitLineClamp !== '2') says('has its title cut without a sign');
			for (const e of row.querySelectorAll('.share, .numbers')) if (e.scrollWidth > e.clientWidth && getComputedStyle(e).display !== 'inline' || box(e).right > box(row).right || box(e).top < bar.bottom - 1 && box(e).left < bar.right) says('shows ' + e.textContent + ' cut or over its bar');
		}
		if (document.documentElement.scrollWidth > innerWidth) bad.push('the page is wider than the screen');
		return {Rows: rows.length, Share: first.width / list, Cut: rows.filter(e => { const title = e.querySelector('.title'); return title.scrollHeight > title.clientHeight + 1; }).length, Bad: bad};
	})()`
	for width, least := range map[int]float64{1440: 1.0 / 2, 820: 1.0 / 3, 360: 1.0 / 3} {
		w.chosen(c, base, epics, "light", width)
		var seen struct {
			Rows, Cut int
			Share     float64
			Bad       []string
		}
		if c.Run(measured, &seen); seen.Rows != 4 || seen.Cut != 1 || seen.Share < least || len(seen.Bad) != 0 {
			t.Errorf("at %d pixels %d of %d titles are cut and the bar takes %.2f of the list, and at least %.2f is expected: %s", width, seen.Cut, seen.Rows, seen.Share, least, strings.Join(seen.Bad, "; "))
		}
	}
	for _, path := range []string{plants, tasks} {
		w.chosen(c, base, path, "light", 1440)
		var column float64
		if c.Run(`(e => e.clientWidth - parseFloat(getComputedStyle(e).paddingLeft) - parseFloat(getComputedStyle(e).paddingRight))(document.querySelector('.measure'))`, &column); column < 191 || column > 193 {
			t.Errorf("the column of %s is %.1f pixels wide, and not 192", path, column)
		}
	}
}

const placesOfARow = `(?s)(?:<td class="id">(.*?)</td>)?<td class="says">(.*?</span></div>)(.*?)</td>\s*(?:<td class="measure">(.*?)</td>\s*)?<td class="updated">(.*?)</td>`

var (
	aPlace = regexp.MustCompile(placesOfARow)
	anAge  = regexp.MustCompile(`\b(\d+d \d+h|\d+h \d+m|\d+m \d+s|\d+s)\b`)
	aDate  = regexp.MustCompile(`\b(\d{4}-\d\d-\d\d|\d+ [A-Z][a-z]{2}) \d\d:\d\d UTC`)
)

func inPlaces(row string) string {
	m := aPlace.FindStringSubmatch(row)
	if m == nil {
		return row
	}
	var all []string
	for i, text := range m[1:] {
		if i == 0 && !strings.Contains(row, `<td class="id">`) || i == 3 && text == "" {
			continue
		}
		all = append(all, aDate.ReplaceAllString(anAge.ReplaceAllString(words(text), "AGE"), "DATE"))
	}
	return strings.Join(all, " | ")
}

func TestTheLineUnderTheTitleSaysForEachKindWhatBelongsToIt(t *testing.T) {
	t.Parallel()
	w := stocked(t, crowding)
	w.crowds(0, 1)
	run := w.starts("dust", "host 4", "host 4", "host 5")[0]
	w.ends(run, engine.Failed, "", "the broom broke")
	w.create("sto_gone", engine.Created{Title: "Gone", Tags: []string{"mood:wet"}})
	w.must(w.book.Move("sto_gone", "binned", "", "no", patron))
	w.raise("sto_fault")
	w.toLimbo("sto_fault")
	home4 := &w.source.hosts[0]
	for i := range home4.Agents {
		home4.Agents[i].Checked = time.Now().Add(-time.Hour)
	}
	w.source.beat(w.source.hosts...)
	const ten = "mood :wet place :mill season :autumn metre :iambic reader :abbey paper :vellum ink :walnut tag :long tag :short aim :web"
	for path, rows := range map[string]map[string]string{
		needs: {
			"trouble-4":    "4 | nut: not serving | limit orchestrator | AGE",
			w.last().ID:    fmt.Sprintf("%d | Which ink (Title of sto_told): 2: Blue | answered ann | AGE", w.last().For),
			"queue-monday": "Queue | queue monday holds 1 and waits to be started by person | waits operator | AGE",
			"s-sto_errand": fmt.Sprintf("%d | Fetch the paper (Title of sto_errand) | do operator | AGE", w.asks("sto_errand", errand)),
			"s-sto_fault":  "sto_fault | Title of sto_fault: the ink ran dry | ! limbo orchestrator | AGE",
		},
		listed + "?ended=1": {
			"s-sto_crowd000": "sto_crowd000 | Verse sto_crowd000 | bench ● metre @ desk , ● rhyme @ desk , ● sense @ desk " + ten + " | AGE",
			"s-sto_waits":    "sto_waits | Title of sto_waits | inking next aim :web | AGE",
			"s-sto_told":     "sto_told | Title of sto_told | porch next answered | AGE",
			"s-sto_gone":     "sto_gone | Gone | binned mood :wet | AGE",
		},
		home + "inbox": {"s-sto_90": "sto_90 | One gate less | unheard operator raised AGE ago | AGE"},
		wanted:         {"s-sto_90": "sto_90 | One gate less | heard operator raised AGE ago | AGE"},
		plants: {
			"machine-4": "m4 | home | version :2.3.32 lead :active check :unchecked type :balanced max :dynamic role :lead workflow :all | ░░░░░░░░░░░░ 0 / 12 | AGE",
			"machine-5": "m5 | nut | version :2.3.32 check :unchecked type :balanced max :dynamic role :worker workflow :all | — | AGE",
		},
		standing: {
			"machine-5":    "m5 | nut | state :not serving version :2.3.32 check :unchecked type :balanced max :dynamic role :worker workflow :all | — | AGE",
			"agent-scribe": "scribe | state :at its limit until :DATE machine :m4 program :quill model :goose | AGE",
		},
		home + "agents": {"agent-scribe": "scribe | state :at its limit until :DATE machine :m4 program :quill model :goose | AGE", "agent-spare": "spare | state :works machine :m4 program :quill model :goose | AGE"},
		membersAt: {
			"member-bo":      "bo | role :reader may :raise requests, see everything of the factory access :bo@example.com | AGE",
			"member-cy":      "cy | role :mute may :nothing access :cy@example.com last :not recorded yet | —",
			"member-monitor": "monitor | role :reader may :raise requests, follow their own requests access :with a key kind :service last :not posted yet | —",
			"invitation-7":   "dee | state :invited role :reader may :raise requests, see everything of the factory access :by link, until DATE mail :not mailed | —",
		},
		epics:                        {"epic-web": "A web of words |  | 0% 0 done, 4 open | AGE"},
		workflows:                    {"workflow-custom": "custom | start :category custom | —"},
		tasks:                        {"workflow-press": "press | start :queue monday | — | —", "workflow-sweeping": "sweeping | start :schedule dust state :waits when :every 6h0m0s due :DATE | failed AGE | —"},
		tasks + "/workflow-sweeping": {"s-" + run: run + " | dust | result :failed began :DATE reason :the broom broke machine :home | AGE"},
		home + "slack":               {"channel-C1": "C1 | #wishes |  | —"},
	} {
		for key, want := range rows {
			if got := inPlaces(w.line(path, key)); got != want {
				t.Errorf("on %s the row %s says %q, and not %q", path, key, got, want)
			}
		}
	}

	own := wished(t)
	_, err := own.book.Tag([]string{"ask_3"}, []string{"mood:wet"}, nil, "", keeper)
	own.must(err)
	own.equal("a request in the inbox", []string{inPlaces(own.line(asked, "s-ask_3"))}, "ask_3 | One more verse | unheard backlog raised AGE ago mood :wet | AGE")
	own.source.rights, own.source.person = []string{"follow"}, "ann"
	own.equal("a request on Your requests", []string{inPlaces(own.line(home, "s-ask_2")), inPlaces(own.line(home, "s-ask_3"))},
		"ask_2 | A wish refused | spurned ended asked AGE ago | AGE", "ask_3 | One more verse | heard asked AGE ago | AGE")
}

var operations = map[string][]string{plants: {"machine"}, workflows: {"workflow"}, tasks: {"workflow"}, tasks + "/workflow-sweeping": {"s"}, home + "agents": {"agent"},
	membersAt: {"invitation", "member"}, epics: {"epic", "no"}, standing: {"agent", "machine"}}

func operated(t *testing.T) *world {
	t.Helper()
	w := stocked(t)
	w.source.hosts[0].Offer = offers("2.3.32", "0123abcd", 12, 12, `,"tags":["loud","place:mill"]`)
	w.ends(w.starts("dust", "host 4", "host 4", "host 5")[0], engine.Failed, "", "the broom broke")
	return w
}

func TestEveryTextUnderATitleOfOperationsIsATagWithAKeyAndAValue(t *testing.T) {
	t.Parallel()
	w := operated(t)
	whole := regexp.MustCompile(`<(?:span|a) class="chip [^>]*><b>[^<]+</b>:[^<]+</(?:span|a)>`)
	for path, want := range operations {
		var kinds []string
		for key, row := range rowsOf(w.page(path)) {
			kind, _, _ := strings.Cut(key, "-")
			kinds = append(kinds, kind)
			_, under, has := strings.Cut(row, `<div class="under">`)
			if under, _, _ = strings.Cut(under, "</td>"); has == (path == epics) {
				t.Errorf("on %s the row %s has a line under its title: %t", path, key, has)
			}
			if bare := words(whole.ReplaceAllString(under, "")); has && !whole.MatchString(under) || bare != "" {
				t.Errorf("on %s under the title of %s stands %q without a key: %s", path, key, bare, words(under))
			}
		}
		slices.Sort(kinds)
		w.equal("the kinds of rows on "+path, slices.Compact(kinds), want...)
	}
}

func TestAKeyHasOneColourOnEveryPageOfOperations(t *testing.T) {
	t.Parallel()
	w := operated(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	type colours struct{ Text, Ground string }
	for _, scheme := range []string{"light", "dark"} {
		of, on := map[string]colours{}, map[string][]string{}
		for path := range operations {
			w.chosen(c, base, path, scheme, 1440)
			var tags []struct {
				Key string
				colours
			}
			c.Run(`[...document.querySelectorAll('tr.row .under .chip')].map(e => ({Key: e.matches('[class*=tone-]') ? e.className : e.querySelector('b').innerText, Text: getComputedStyle(e).color, Ground: getComputedStyle(e).backgroundColor}))`, &tags)
			for _, tag := range tags {
				if known, ok := of[tag.Key]; ok && known != tag.colours {
					t.Errorf("%s, %s: %s has the colours %v, and elsewhere %v", path, scheme, tag.Key, tag.colours, known)
				}
				of[tag.Key] = tag.colours
				if !slices.Contains(on[tag.Key], path) {
					on[tag.Key] = append(on[tag.Key], path)
				}
			}
			c.Hover("tr.row .says")
			c.Wait("document.querySelector('tr.row').matches(':hover')")
			var bad []string
			if c.Run(fmt.Sprintf(browsertest.Unreadable, ".rows *"), &bad); len(bad) != 0 {
				t.Errorf("%s, %s, with the pointer on a row: these are below 4.5:1: %s", path, scheme, strings.Join(bad, ", "))
			}
		}
		for _, key := range []string{"machine", "role", "start"} {
			if len(on[key]) < 2 {
				t.Errorf("%s: the key %s is only on %q", scheme, key, on[key])
			}
		}
	}
}

func TestUpdatedShowsTheLastEventAlsoWhenTheStoryDoesNotMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := stocked(t)
		w.create("sto_other", engine.Created{Title: "Other", Tags: []string{"aim:web"}})
		time.Sleep(3 * time.Hour)
		w.must(w.book.Reword("sto_waits", engine.Created{Title: "Another title", Tags: []string{"aim:web"}}, keeper))
		time.Sleep(5 * time.Minute)
		says := func(when, path, key, since, updated string) {
			t.Helper()
			row := w.line(path, key)
			if got := words(between(row, `<td class="updated">`, "</td>")); got != updated {
				t.Errorf("%s %s shows %s updated %q, and not %q", when, path, key, got, updated)
			}
			from := `<div class="under">`
			if path == epics {
				from = `<td class="measure">`
			}
			if line := words(between(row, from, "</td>")); !strings.Contains(line, since) {
				t.Errorf("%s %s says %q of %s, and not %q", when, path, line, key, since)
			}
		}
		for _, path := range []string{home, listed, epics + "/epic-web"} {
			says("after a new title", path, "s-sto_waits", "inking next aim :web", "5m 0s")
		}
		says("without an event", epics+"/epic-web", "s-sto_other", "porch backlog aim :web", "3h 5m")
		says("after a new title of one story", epics, "epic-web", "0 done, 4 open", "5m 0s")
		w.must(w.book.Take([]string{"sto_90"}, "sto_93", engine.Created{Title: "A lighter desk", Reason: "a good idea"}, patron))
		time.Sleep(2 * time.Minute)
		says("once a story took it up", listed+"?ended=1", "s-sto_90", "granted", "2m 0s")
		says("once a story took it up", home+"inbox?ended=1", "s-sto_90", "raised 3h 7m ago", "2m 0s")
		w.must(w.book.Move("sto_other", "binned", "", "no", patron))
		time.Sleep(time.Minute)
		says("once another story of it ended", epics, "epic-web", "0 done, 3 open", "8m 0s")
		_, err := w.book.Tag([]string{"sto_other"}, []string{"mood:wet"}, nil, "", keeper)
		w.must(err)
		time.Sleep(30 * time.Second)
		says("after a new tag of a story that ended", listed+"?ended=1", "s-sto_other", "binned aim :web mood :wet", "30s")
		says("after a new tag of a story that ended", epics, "epic-web", "0 done, 3 open", "8m 30s")

		w = wished(t)
		time.Sleep(3 * time.Hour)
		_, err = w.book.Tag([]string{"ask_3"}, []string{"mood:wet"}, nil, "", keeper)
		w.must(err)
		time.Sleep(5 * time.Minute)
		says("after a new tag", listed, "s-ask_3", "heard backlog mood :wet", "5m 0s")
		says("after a new tag", asked, "s-ask_3", "raised 3h 5m ago", "5m 0s")
		says("without an event", asked, "s-ask_4", "raised 3h 5m ago", "3h 5m")
		w.must(w.book.Move("ask_4", "spurned", "", "no", patron))
		time.Sleep(2 * time.Minute)
		w.source.rights, w.source.person = []string{"follow"}, "ann"
		says("after a new tag, for whoever only follows,", home, "s-ask_3", "asked 3h 7m ago", "3h 7m")
		says("after a move, for whoever only follows,", home, "s-ask_4", "asked 3h 7m ago", "2m 0s")

		w = newWorld(t)
		w.asks("sto_1", choosing)
		time.Sleep(3 * time.Hour)
		now := time.Now()
		w.source.beat(working(4, "home"), working(5, "nut"), working(6, "shed"))
		for i, checked := range []time.Duration{2 * time.Hour, time.Hour, 3 * time.Hour} {
			w.source.hosts[i].Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: now.Add(-checked)}}
		}
		w.post(w.reply("sto_1", "Choose"), "option", "2")
		time.Sleep(5 * time.Minute)
		says("after the answer", needs, w.last().ID, "answered ann", "5m 0s")
		for _, path := range []string{home + "agents", standing} {
			says("with three machines", path, "agent-scribe", "machine :m4 machine :m5 machine :m6", "1h 5m")
		}
		time.Sleep(time.Hour)
	})
}

func TestEveryListSaysInOneShortFormSinceWhenAnItemIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := func(w *world, path string, want map[string]string) {
			t.Helper()
			rows := rowsOf(w.page(path))
			for key, age := range want {
				if got := words(between(rows[key], `<td class="updated">`, "</td>")); got != age {
					t.Errorf("on %s the age of %s is %q, and not %q", path, key, got, age)
				}
			}
		}
		w := laid(t, nil)
		limit, silent := working(4, "home"), working(5, "nut")
		limit.Agents = limited("", time.Now().Add(48*time.Hour))
		silent.Gone, silent.Seen = true, time.Now().Add(-9*time.Hour)
		w.source.beat(limit, silent)
		w.finds(away(), spent())
		w.raise("sto_first")
		w.raise("sto_second")
		w.queued("sto_first")
		time.Sleep(time.Hour)
		w.queued("sto_second")
		w.asks("sto_asks", errand)
		time.Sleep(3 * time.Hour)
		at(w, home, map[string]string{w.rowAt(noServe): "4h 0m", w.rowAt(atLimit): "4h 0m"})
		at(w, home, map[string]string{"s-sto_asks": "3h 0m", "queue-monday": "4h 0m"})
		at(w, home+"needs", map[string]string{"s-sto_asks": "3h 0m", "queue-monday": "4h 0m"})
		at(w, filter("queues/monday"), map[string]string{"queue-monday": "4h 0m", "s-sto_first": "4h 0m", "s-sto_second": "3h 0m"})
		w.must(w.book.Do(w.offer(), patron, ""))
		time.Sleep(12 * time.Minute)
		at(w, listed+"?kind=task", map[string]string{"s-tsk_1": "12m 0s"})

		w = newWorld(t)
		w.apply(wishing)
		w.pleads("ask_1", "Two wishes", "", engine.Origin{})
		time.Sleep(5*time.Minute + 7*time.Second)
		at(w, asked, map[string]string{"s-ask_1": "5m 7s"})
		time.Sleep(time.Hour)
	})
}

func TestAReloadBringsTheAgesUpToTheMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.create("sto_1", engine.Created{Title: "Ode"})
		time.Sleep(3*time.Minute + 5*time.Second)
		first := w.get(listed)
		if age := " 3m 5s"; !strings.Contains(words(rowsOf(first.Body.String())["s-sto_1"]), age) {
			t.Errorf("after three minutes the row says %q", words(rowsOf(first.Body.String())["s-sto_1"]))
		}
		tag := first.Header().Get("ETag")
		time.Sleep(20 * time.Second)
		if again := w.get(listed, "If-None-Match", tag); again.Code != http.StatusNotModified {
			t.Errorf("in the same minute an unchanged list answers %d", again.Code)
		}
		time.Sleep(2 * time.Minute)
		later := w.get(listed, "If-None-Match", tag)
		if row := words(rowsOf(later.Body.String())["s-sto_1"]); later.Code != http.StatusOK || !strings.HasSuffix(row, " 5m 25s") {
			t.Errorf("two minutes later the list answers %d with %q", later.Code, row)
		}
		time.Sleep(time.Hour)
	})
}

func TestAScreenReaderHearsWhatEachPlaceOfAListIs(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	for path, want := range map[string]struct {
		heads []string
		cells int
		works bool
	}{
		filter("running"): {[]string{"ID", "Title", "Updated"}, 3, true},
		plants:            {[]string{"ID", "Title", "Load", "Updated"}, 8, false},
		epics:             {[]string{"Title", "Progress", "Updated"}, 6, false},
		tasks:             {[]string{"Title", "Last run", "Updated"}, 6, false},
		home + "agents":   {[]string{"Title", "Updated"}, 4, false},
	} {
		for _, width := range []int{360, 1440} {
			w.chosen(c, base, path, "light", width)
			var heads []string
			cells, works := 0, false
			for _, n := range c.Heard() {
				switch n.Role {
				case "columnheader":
					heads = append(heads, n.Name)
				case "cell", "gridcell":
					cells++
				case "image", "img":
					works = works || n.Name == "works on it now"
				}
			}
			if !slices.Equal(heads, want.heads) || cells != want.cells || works != want.works {
				t.Errorf("%s at %d pixels is heard with the headings %q and %d cells, and that somebody works on it: %t", path, width, heads, cells, works)
			}
		}
	}
}
