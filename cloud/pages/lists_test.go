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

var shortAge = regexp.MustCompile(` (\d+d \d+h|\d+h \d+m|\d+m \d+s|\d+s)$`)

func (w *world) ageless(what, row string) string {
	w.t.Helper()
	text := words(row)
	if !shortAge.MatchString(text) {
		w.t.Errorf("%s: the row does not end with its age: %q", what, text)
	}
	return shortAge.ReplaceAllString(text, "")
}

const arranged = `(() => {
	const bad = [], box = e => e.getBoundingClientRect(), wide = innerWidth >= 820, edges = {}, named = '.figures, .seen, .remotes, .crew, .people, .schedules, .epics, .channels';
	const near = (a, b) => Math.abs(a - b) <= 0.6, ends = e => { const text = document.createRange(); text.selectNodeContents(e); return box(text); };
	let rows = 0;
	for (const table of document.querySelectorAll('table.rows')) {
		if (table.matches(named)) continue;
		const inner = table.closest('.opened') ? 'inner' : 'outer', heads = [...table.tHead.querySelectorAll('th')].map(e => e.textContent).join(' ');
		if (heads !== 'ID State Who Title Age') bad.push('a list has the places ' + heads);
		if (box(table.tHead).width > 1 || box(table.tHead).height > 1) bad.push('a list has a line of headings');
		for (const row of table.querySelectorAll(':scope > tbody > tr:not(.detail)')) {
			const say = what => bad.push((row.id || row.cells[0].textContent) + ' ' + what), cells = [...row.cells], classes = cells.map(e => e.className).join(' ');
			rows++;
			if (classes !== 'id stage who says updated') { say('has the places ' + classes); continue; }
			const [id, state, who, title, age] = cells, line = e => box(e).top + box(e).height / 2;
			const own = edges[inner] ??= cells.map(e => box(e).left).concat(ends(age).right);
			cells.map(e => box(e).left).concat(ends(age).right).forEach((x, i) => { if (!near(x, own[i])) say('has the edge ' + i + ' at ' + x + ', and another row at ' + own[i]); });
			if (box(row).right - ends(age).right > 14) say('has its age ' + (box(row).right - ends(age).right) + ' pixels before the right edge');
			for (const e of [state, who, age]) if (Math.abs(line(e) - line(id)) > 8) say('has ' + e.className + ' on another line than its ID');
			if (wide && Math.abs(line(title) - line(id)) > 8) say('has its title on another line');
			if (!wide && (box(title).top < Math.max(...[id, state, who, age].map(e => box(e).bottom)) - 1 || box(row).width - box(title).width > 9)) say('has no line of its own for its title');
			const word = state.querySelector('.word');
			if (word && (getComputedStyle(word).borderTopWidth !== '0px' || getComputedStyle(word).backgroundColor !== 'rgba(0, 0, 0, 0)' || getComputedStyle(word).textTransform !== 'none')) say('has its state in a frame');
			for (const e of [id, state, age]) if (e.scrollWidth > e.clientWidth) say('shows ' + e.className + ' cut: ' + e.textContent);
		}
	}
	for (const e of [document.documentElement, ...document.querySelectorAll('.table-scroll')]) if (e.scrollWidth > e.clientWidth) bad.push(e.localName + ' is wider than the screen');
	return {Rows: rows, Bad: [...new Set(bad)]};
})()`

func listing(t *testing.T) *world {
	t.Helper()
	w := layout(t)
	w.create("sto_ends", engine.Created{Title: "Ends"})
	w.work("sto_ends")
	w.must(w.book.Move("sto_ends", "binned", "", "no", patron))
	w.asks("sto_26a729d0", errand)
	lacks := working(5, "nuc")
	lacks.Offer = offers("2.3.32", "0123abcd", 6, 6, `,"lacks":{"tool quill":"it is not installed"}`)
	limit := working(4, "home")
	limit.Agents = limited("", time.Now().Add(time.Hour))
	w.source.beat(limit, lacks)
	w.source.issues = []troubled{{cloud.Issue{ID: "iss_0a1b2c3d", Kind: "away", Place: "shed", Words: "no answer", Began: beaten, Ended: time.Now()}, nil},
		{cloud.Issue{ID: "iss_0a1b2c3e", Kind: "room", Place: "home, nuc", Words: strings.Repeat("short of room ", 30), Began: beaten, Ended: time.Now()}, nil}}
	return w
}

func TestEveryListOfItemsHasTheSameFivePlacesAtTheSameEdges(t *testing.T) {
	answers := newWorld(t)
	answers.source.beat(working(4, "nuc"))
	answers.asks("sto_1", choosing)
	answers.asks("sto_2", errand)
	answers.post(answers.reply("sto_1", "Choose"), "option", "3")
	process := filled(t)
	process.apply(ruled)
	process.wishes("sto_90", "One gate less", "The critic is slow.", "cy")
	process.wishes("sto_91", "A softer pen", "It scratches.", "bo")
	short := newWorld(t)
	for i := range 100 {
		short.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: strings.Repeat("語", 1200)})
	}
	if !strings.Contains(short.page(listed), "it is shown in short") {
		t.Fatal("the list is not shown in short")
	}
	for _, of := range []struct {
		w     *world
		paths map[string]int
	}{
		{listing(t), map[string]int{home: 7, home + "needs": 3, listed + "?ended=1": 9, filter("queues/monday"): 2, listed + "/sto_26a729d0": 1, home + "issues": 2}},
		{answers, map[string]int{home + "needs": 2}},
		{process, map[string]int{wanted: 2}},
		{wished(t), map[string]int{asked + "?ended=1": 4}},
		{pressed(t), map[string]int{epics + "?open=epic-web": 3}},
		{short, map[string]int{listed: 100}},
	} {
		c, _ := of.w.chromium(home)
		base := originOf(c)
		c.Scripts(false)
		for path, least := range of.paths {
			for _, width := range []int{360, 820, 1440} {
				for _, scheme := range []string{"light", "dark"} {
					of.w.chosen(c, base, path, scheme, width)
					at := fmt.Sprintf("%s at %d pixels, %s", path, width, scheme)
					var seen struct {
						Rows int
						Bad  []string
					}
					if c.Run(arranged, &seen); seen.Rows < least || len(seen.Bad) != 0 {
						t.Errorf("%s has %d rows, and %d are expected, and %s", at, seen.Rows, least, strings.Join(seen.Bad, "; "))
					}
					var bad []string
					if c.Run(fmt.Sprintf(browsertest.Unreadable, ".placed *"), &bad); len(bad) != 0 {
						t.Errorf("%s: these are below 4.5:1: %s", at, strings.Join(bad, ", "))
					}
				}
			}
		}
	}

	figures := settable(t)
	c, _ := figures.chromium(plants)
	base := originOf(c)
	for path, tables := range map[string]string{plants: ".seen .remotes", performance: ".figures"} {
		figures.chosen(c, base, path, "light", 1440)
		for _, table := range strings.Fields(tables) {
			var shown bool
			c.Run(fmt.Sprintf(`(all => all.length > 0 && all.every(e => e.checkVisibility() && e.getBoundingClientRect().height > 10))([...document.querySelectorAll('%s th')])`, table), &shown)
			if !shown {
				t.Errorf("%s has lost the headings of %s", path, table)
			}
		}
	}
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
		limit, silent := working(4, "home"), working(5, "nuc")
		limit.Agents = limited("", time.Now().Add(48*time.Hour))
		silent.Gone, silent.Seen = true, time.Now().Add(-9*time.Hour)
		w.source.beat(limit, silent)
		w.raise("sto_first")
		w.raise("sto_second")
		w.queued("sto_first")
		time.Sleep(time.Hour)
		w.queued("sto_second")
		w.asks("sto_asks", errand)
		w.source.issues = append(w.source.issues, troubled{cloud.Issue{ID: "iss_0a1b2c3d", Kind: "away", Place: "shed", Words: "no answer", Began: time.Now().Add(-26 * time.Hour), Ended: time.Now()}, nil})
		began := map[string]string{"issue-limit-scribe": "3h 0m", "issue-away-5": "3h 0m"}
		w.page(home)
		time.Sleep(3 * time.Hour)
		at(w, home, began)
		at(w, home, map[string]string{"s-sto_asks": "3h 0m", "queue-monday": "4h 0m"})
		at(w, home+"needs", map[string]string{"s-sto_asks": "3h 0m", "queue-monday": "4h 0m"})
		at(w, filter("queues/monday"), map[string]string{"queue-monday": "4h 0m", "s-sto_first": "4h 0m", "s-sto_second": "3h 0m"})
		at(w, home+"issues", map[string]string{"iss_0a1b2c3d": "1d 5h"})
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
	w := layout(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, width := range []int{360, 1440} {
		w.chosen(c, base, filter("running"), "light", width)
		var heads []string
		cells := 0
		for _, n := range c.Heard() {
			switch n.Role {
			case "columnheader":
				heads = append(heads, n.Name)
			case "cell", "gridcell":
				cells++
			}
		}
		if !slices.Equal(heads, []string{"ID", "State", "Who", "Title", "Age"}) || cells != 5 {
			t.Errorf("at %d pixels a list of one row is heard with the headings %q and %d cells", width, heads, cells)
		}
	}
}
