package pages_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const epics = home + "epics"

func aimed(t *testing.T, titles map[string]string) *world {
	t.Helper()
	return laid(t, func(set *engine.Set) {
		set.Epics = &engine.Epics{Tag: "aim", Titles: titles}
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
	})
}

func (w *world) begun(id string) {
	w.t.Helper()
	w.toInking(id)
	w.work(id)
}

func (w *world) queued(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
	}
}

func (w *world) printed(ids ...string) {
	w.t.Helper()
	w.queued(ids...)
	task := w.offer()
	task.Item = "tsk_" + ids[0]
	w.must(w.book.Do(task, patron, ""))
	w.work(task.Item)
	w.start(task.Item)
	for _, id := range ids {
		w.start(id)
	}
}

type aim struct{ key, title, share, numbers, bar string }

var aimRow = regexp.MustCompile(`(?s)<tr class="row" id="(epic-[^"]*|no-epic)">(.*?)</tr>`)

var barPart = regexp.MustCompile(`<g class="part-[a-z]+" tabindex="0" role="img" aria-label="([^"]*)">`)

func (w *world) aims() (all []aim) {
	w.t.Helper()
	for _, m := range aimRow.FindAllStringSubmatch(w.page(epics), -1) {
		var parts []string
		for _, p := range barPart.FindAllStringSubmatch(m[2], -1) {
			parts = append(parts, p[1])
		}
		cellOf := func(class string) string { return words(between(m[2], `<td class="`+class+`">`, "</td>")) }
		all = append(all, aim{m[1], words("<a" + between(m[2], `<a class="title"`, "</a>")), cellOf("share"), cellOf("numbers"), strings.Join(parts, ", ")})
	}
	return all
}

func (w *world) tells(what string, want ...aim) {
	w.t.Helper()
	if got := w.aims(); !slices.Equal(got, want) {
		w.t.Errorf("%s:\n%q\nand not\n%q", what, got, want)
	}
}

func TestAFactoryThatNamesNoEpicsHasNoSuchView(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:web")
	w.shows(epics, "Epics 1")
	w.apply(func(*engine.Set) {})
	if code := w.get(epics).Code; code != http.StatusNotFound {
		t.Errorf("without the table the view answers %d", code)
	}
	w.hides(home, "Epics")
}

func TestTheMenuCountsTheEpicsWithAnOpenStory(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.source.hosts = layout(t).source.hosts
	for id, tag := range map[string]string{"sto_1": "aim:over", "sto_2": "aim:web", "sto_3": "aim:web", "sto_4": "aim:vault/door", "sto_5": "mood"} {
		w.raise(id, tag)
	}
	w.printed("sto_1")
	body := w.page(epics)
	menu := between(body, `<nav class="views"`, "</nav>")
	top := linksOf(between(menu, "<ul>", "</ul>"))
	w.equal("the end of the top group", textsOf(top[len(top)-2:]), "Stories 4", "Epics 3")
	w.equal("the address of Epics", []string{top[len(top)-1].href}, epics)
	w.equal("the marked item", markedOf(body), epics)
	w.equal("the operations", textsOf(linksOf(between(menu, "<h2>Operations</h2>", "</ul>"))), "Performance 1", "Workflows 1", "Tasks 1", "Machines 1", "Agents 1", "Members")
	w.equal("the repositories", textsOf(repositoriesOf(body)), "Scriptorium 4")
	if title := words(between(body, "<h1>", "</h1>")); title != "Epics 3" {
		t.Errorf("the page is called %q", title)
	}
}

func TestAnEpicShowsHowMuchOfItIsDone(t *testing.T) {
	t.Parallel()
	w := aimed(t, map[string]string{"web": "Web pages", "all": "A first aim", "idle": "An aim with no story"})
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.raise(id, "aim:web")
	}
	w.raise("sto_4", "aim:all")
	w.raise("sto_5", "aim:plain")
	w.printed("sto_1", "sto_2", "sto_4")
	w.tells("the epics",
		aim{"epic-web", "Web pages", "66%", "2 done, 1 open", "done: 2, not started: 1"},
		aim{"epic-plain", "plain", "0%", "0 done, 1 open", "not started: 1"},
		aim{"epic-all", "A first aim", "100%", "1 done, 0 open", "done: 1"})
	w.has("the opened epic", w.openedAt(epics, "epic-web"), "Tag aim:web")
}

func TestTheBarTellsWhereEachStoryOfAnEpicStands(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	raise := func(id string) { w.raise(id, "aim:web", "aim:"+id) }
	for _, id := range []string{"sto_done", "sto_carried", "sto_queued", "sto_runs", "sto_parked", "sto_held", "sto_judged", "sto_later"} {
		raise(id)
	}
	w.printed("sto_done")
	w.queued("sto_carried")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.queued("sto_queued")
	w.begun("sto_runs")
	w.begun("sto_parked")
	w.must(w.book.Move("sto_parked", "attic", "", "no ink", patron))
	w.begun("sto_held")
	w.must(w.book.Pause("sto_held", "", time.Time{}, "no paper", keeper))
	w.finish(w.start("sto_judged"), engine.Failed, "too short", machine)
	w.must(w.book.Pause("sto_later", "", time.Time{}, "next year", keeper))
	w.create("sto_porch", engine.Created{Tags: []string{"aim:web", "aim:sto_porch"}})
	bars := map[string]string{}
	for _, a := range w.aims() {
		bars[a.key] = a.bar
	}
	for id, want := range map[string]string{
		"web": "done: 1, waits for a release: 2, in work: 3, not started: 3", "sto_done": "done: 1", "sto_carried": "waits for a release: 1", "sto_queued": "waits for a release: 1",
		"sto_runs": "in work: 1", "sto_parked": "in work: 1", "sto_held": "in work: 1", "sto_judged": "not started: 1", "sto_later": "not started: 1", "sto_porch": "not started: 1",
	} {
		if got := bars["epic-"+id]; got != want {
			t.Errorf("the bar of %s says %q, and not %q", id, got, want)
		}
	}
	if legend := words(between(w.page(epics), `<ul class="legend"`, "</ul>")); !strings.HasSuffix(legend, "done waits for a release in work not started") {
		t.Errorf("the legend says %q", legend)
	}
	for i := range 40 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Tags: []string{"aim:wide"}})
	}
	w.raise("sto_small", "aim:wide")
	w.begun("sto_small")
	row := between(w.page(epics), `id="epic-wide">`, "</tr>")
	if !strings.Contains(row, `<rect x="0.00%" y="14" width="3.60%"`) || !strings.Contains(row, `<rect x="4.00%" y="14" width="95.60%"`) {
		t.Errorf("the part of 1 of 41 cannot be pointed at: %s", row)
	}
}

func TestAnEpicCountsWhatIsBelowItAndLeavesOutWhatIsNoStoryOfIt(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:platform/vault", "aim:platform")
	w.raise("sto_2", "aim:platform/vault")
	w.raise("sto_3", "aim:platform")
	w.raise("sto_4", "aim:web")
	want := []aim{
		{"epic-platform", "platform", "0%", "0 done, 3 open", "not started: 3"},
		{"epic-platform/vault", "platform/vault", "0%", "0 done, 2 open", "not started: 2"},
		{"epic-web", "web", "0%", "0 done, 1 open", "not started: 1"},
	}
	w.tells("the epics", want...)
	if body := w.page(epics); !strings.Contains(between(body, `id="epic-platform/vault">`, "</td>"), `class="says deep-1"`) || strings.Count(body, "deep-") != 1 {
		t.Error("the epic below another is not the one that is indented")
	}
	w.raise("sto_5", "aim:platform/vault")
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.Source, set.Trial = strings.Repeat("b", 40), &engine.Trials{Ends: []string{"inking"}}
	w.must(w.book.Try("sto_6", engine.Created{Tags: []string{"aim:web"}, Revision: engine.Revision{ID: "rev-6"}}, set, patron))
	w.tells("with a story that was dropped and a trial", want...)
	w.raise("sto_7", "aim:web")
	w.queued("sto_7")
	w.must(w.book.Do(w.offer(), patron, ""))
	want[2] = aim{"epic-web", "web", "0%", "0 done, 2 open", "waits for a release: 1, not started: 1"}
	w.tells("with a task", want...)
}

func TestStoriesWithoutAnEpicAreCountedInTheLastRow(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:web")
	w.printed("sto_1")
	web := aim{"epic-web", "web", "100%", "1 done, 0 open", "done: 1"}
	w.tells("when each story has an epic", web)
	w.raise("sto_2", "mood")
	w.raise("sto_3", "aim:")
	w.tells("with two that have none", web, aim{"no-epic", "No epic", "0%", "0 done, 2 open", "not started: 2"})
	w.equal("what No epic opens to", inner(w.page(epics+"/no-epic")), "sto_2", "sto_3")
}

func inner(body string) (all []string) {
	for _, m := range regexp.MustCompile(`<tr class="row" id="s-([^"]+)">`).FindAllStringSubmatch(body, -1) {
		all = append(all, m[1])
	}
	return all
}

func TestAnEpicOpensWithItsOpenStories(t *testing.T) {
	t.Parallel()
	w := aimed(t, map[string]string{"platform/vault": "The vault"})
	var ids []string
	for i := range 31 {
		id := fmt.Sprintf("sto_%02d", i)
		w.raise(id, "aim:platform/vault")
		ids = append(ids, id)
	}
	w.printed("sto_00")
	c, _ := w.chromium(epics)
	base := originOf(c)
	c.Scripts(false)
	c.Look(1440, 900, "light", "reduce")
	c.Open(base + epics)
	shows := func(n int) string {
		return fmt.Sprintf("document.readyState === 'complete' && document.querySelector('.item-title')?.textContent === 'The vault' && document.querySelectorAll('.placed .row').length === %d", n)
	}
	const vault = `[id="epic-platform/vault"]`
	c.Wait("document.querySelector('" + vault + "') && !document.querySelector('.item-title')")
	c.Click(vault + " .title")
	c.Wait(shows(25))
	address := ""
	c.Run("location.pathname + location.search", &address)
	w.equal("the open stories", inner(w.page(address)), ids[1:26]...)
	w.has("a line", words(w.line(address, "s-sto_01")), "sto_01 idea backlog Title of sto_01")
	c.Click(".entries .cut a")
	c.Wait(shows(5))
	c.Click("#s-sto_27 .title")
	c.Wait("document.readyState === 'complete' && location.pathname === '" + listed + "/sto_27'")
	c.Click(".back")
	c.Wait(shows(5) + " && document.querySelector('#s-sto_27')")
	c.Click(".back")
	c.Wait("document.querySelector('" + vault + "') && !document.querySelector('.item-title')")
}

func TestTheTagOfAnEpicOpensItsStories(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:platform/vault", "mood:wet")
	w.raise("sto_2", "aim:dropped")
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	for id, tag := range map[string]string{"sto_1": "aim:platform/vault", "sto_2": "aim:dropped"} {
		b, page := w.browse(listed + "/" + id)
		link, ok := page.Link(tag)
		if !ok {
			t.Fatalf("the page of %s has no link %s", id, tag)
		}
		if got := b.Open(page.URL.ResolveReference(link).String()); link.Path != listed || !slices.Equal(ids(got.Body), []string{id}) {
			t.Errorf("%s leads to %s, with the stories %q", tag, link, ids(got.Body))
		}
	}
}

func TestAPartOfABarSaysItsNameAndNumberToPointerAndKeyboard(t *testing.T) {
	t.Parallel()
	w := pressed(t)
	c, _ := w.chromium(epics)
	base := originOf(c)
	const said = `[...document.querySelectorAll('.bar text')].filter(e => getComputedStyle(e).visibility === 'visible').map(e => {
		const r = e.getBoundingClientRect(), bar = e.closest('td').getBoundingClientRect();
		return r.width > 0 && r.left >= bar.left && r.right <= bar.right && r.bottom <= bar.bottom ? e.textContent : e.textContent + ' is cut'; })`
	parts := []string{"done: 1", "waits for a release: 1", "in work: 1", "not started: 1"}
	for _, width := range []int{1440, 400} {
		w.chosen(c, base, epics, "light", width)
		var sideways bool
		if c.Run("document.documentElement.scrollWidth > innerWidth", &sideways); sideways {
			t.Errorf("at %d pixels the page scrolls sideways", width)
		}
		c.Run("document.querySelector('#epic-web .title').focus()", nil)
		for _, want := range parts {
			c.Press("Tab")
			var got []string
			if c.Run(said, &got); !slices.Equal(got, []string{want}) {
				t.Errorf("at %d pixels the keyboard is told %q, and not %q", width, got, want)
			}
			role := ""
			if c.Run("(e => e.getAttribute('role') + ' ' + e.getAttribute('aria-label'))(document.activeElement)", &role); role != "img "+want {
				t.Errorf("at %d pixels a screen reader is told %q", width, role)
			}
		}
		for i, want := range parts {
			c.Hover(fmt.Sprintf("#epic-web .bar g:nth-of-type(%d) rect", i+1))
			var got []string
			if c.Run(said, &got); !slices.Equal(got, []string{want}) {
				t.Errorf("at %d pixels the pointer is told %q, and not %q", width, got, want)
			}
		}
	}
}

func pressed(t *testing.T) *world {
	t.Helper()
	w := aimed(t, map[string]string{"web": "Web pages"})
	for _, id := range []string{"sto_done", "sto_queued", "sto_runs", "sto_later"} {
		w.raise(id, "aim:web")
	}
	w.printed("sto_done")
	w.queued("sto_queued")
	w.begun("sto_runs")
	return w
}
