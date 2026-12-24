package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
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

type aim struct{ key, title, tag, share, numbers, bar string }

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
		all = append(all, aim{m[1], words(between(m[2], `aria-expanded="false">`, "</button>")), words(between(m[2], `<span class="quiet">`, "</span>")), cellOf("share"), cellOf("numbers"), strings.Join(parts, ", ")})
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
	views := textsOf(viewsOf(w.page(epics)))
	w.equal("the end of the menu", views[len(views)-5:], "Epics 3", "Performance", "Machines 1", "Agents 1", "Members")
	if title := words(between(w.page(epics), "<h1>", "</h1>")); title != "Epics 3" {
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
		aim{"epic-web", "Web pages", "aim:web", "66%", "2 done, 1 open", "done: 2, not started: 1"},
		aim{"epic-plain", "plain", "aim:plain", "0%", "0 done, 1 open", "not started: 1"},
		aim{"epic-all", "A first aim", "aim:all", "100%", "1 done, 0 open", "done: 1"})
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
		{"epic-platform", "platform", "aim:platform", "0%", "0 done, 3 open", "not started: 3"},
		{"epic-platform/vault", "platform/vault", "aim:platform/vault", "0%", "0 done, 2 open", "not started: 2"},
		{"epic-web", "web", "aim:web", "0%", "0 done, 1 open", "not started: 1"},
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
	want[2] = aim{"epic-web", "web", "aim:web", "0%", "0 done, 2 open", "waits for a release: 1, not started: 1"}
	w.tells("with a task", want...)
}

func TestStoriesWithoutAnEpicAreCountedInTheLastRow(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:web")
	w.printed("sto_1")
	web := aim{"epic-web", "web", "aim:web", "100%", "1 done, 0 open", "done: 1"}
	w.tells("when each story has an epic", web)
	w.raise("sto_2", "mood")
	w.raise("sto_3", "aim:")
	w.tells("with two that have none", web, aim{"no-epic", "No epic", "", "0%", "0 done, 2 open", "not started: 2"})
	w.equal("what No epic opens to", inner(w.page(epics+"?open=no-epic")), "sto_2", "sto_3")
}

func inner(body string) (all []string) {
	for _, m := range regexp.MustCompile(`<tr class="row" id="in-[^"]*:([^":]+)">`).FindAllStringSubmatch(body, -1) {
		all = append(all, m[1])
	}
	return all
}

func TestAnEpicOpensInPlaceWithItsOpenStories(t *testing.T) {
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
	const vault = `[id="epic-platform/vault"]`
	turned := func(row string, open bool) string {
		return fmt.Sprintf(`document.querySelector('%s .turn')?.ariaExpanded === '%t'`, row, open)
	}
	c.Wait(turned(vault, false) + " && !document.querySelector('.detail')")
	c.Click(vault + " .turn")
	c.Wait(turned(vault, true) + " && document.querySelectorAll('.placed .row').length === 25")
	address := ""
	c.Run("location.pathname + location.search", &address)
	w.equal("the open stories", inner(w.page(address)), ids[1:26]...)
	w.has("a line", words(between(w.page(address), `id="in-platform/vault:sto_01">`, "</tr>")), "sto_01 idea Title of sto_01")
	c.Click(".detail .cut a")
	c.Wait(turned(vault, true) + " && document.querySelectorAll('.placed .row').length === 5")
	const story = `[id="in-platform/vault:sto_27"]`
	c.Click(story + " .turn")
	c.Wait(turned(story, true) + " && " + turned(vault, true) + ` && document.querySelector('.detail .detail a.open-story[href$="stories/sto_27"]')`)
	c.Click(story + " .turn")
	c.Wait(turned(story, false) + " && " + turned(vault, true) + " && !document.querySelector('.detail .detail')")
	c.Click(vault + " .turn")
	c.Wait(turned(vault, false) + " && !document.querySelector('.detail')")
}

func TestTheTagOfAStoryLeadsToItsEpic(t *testing.T) {
	t.Parallel()
	w := aimed(t, nil)
	w.raise("sto_1", "aim:platform/vault", "mood:wet")
	w.raise("sto_2", "aim:dropped")
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	at := func(id, tag string) *url.URL {
		t.Helper()
		b, page := w.browse(listed + "/" + id)
		link, ok := page.Link(tag)
		if !ok {
			t.Fatalf("the page of %s has no link %s", id, tag)
		}
		if got := b.Open(page.URL.ResolveReference(link).String()); got.Status != http.StatusOK || !strings.Contains(got.Body, `aria-expanded="true"`) && link.Fragment != "" {
			t.Errorf("%s opens nothing: %d", link, got.Status)
		}
		return link
	}
	if to := at("sto_1", "aim:platform/vault"); to.Path != epics || to.Fragment != "epic-platform/vault" || to.Query().Get("open") != to.Fragment {
		t.Errorf("the tag of an epic leads to %s", to)
	}
	for id, tag := range map[string]string{"sto_1": "mood:wet", "sto_2": "aim:dropped"} {
		if to := at(id, tag); to.Path != listed || to.Query().Get("tag") != tag {
			t.Errorf("the tag %s leads to %s", tag, to)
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
		var tagged bool
		if c.Run("document.querySelector('#epic-web .says .quiet').getBoundingClientRect().height > 10", &tagged); !tagged {
			t.Errorf("at %d pixels the tag of the epic cannot be seen", width)
		}
		c.Run("document.querySelector('#epic-web .turn').focus()", nil)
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
