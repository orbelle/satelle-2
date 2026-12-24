package pages_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) tiles() map[string]string {
	w.t.Helper()
	all := map[string]string{}
	for _, m := range regexp.MustCompile(`(?s)<li class="panel tile"><h2><a href="[^"]*">(.*?)</a></h2>(.*?)</li>`).FindAllStringSubmatch(w.page("/f/"), -1) {
		all[html.UnescapeString(m[1])] = m[2]
	}
	return all
}

func countsOf(tile string) (counts []string) {
	for _, m := range regexp.MustCompile(`(?s)<div>(.*?)</div>`).FindAllStringSubmatch(tile, -1) {
		counts = append(counts, words(m[1]))
	}
	return counts
}

func dayOf(tile string) string { return words(between(tile, `<p class="day">`, "</p>")) }

func TestATileIsOneLinkToItsFactory(t *testing.T) {
	t.Parallel()
	c, _ := filled(t).chromium("/f/")
	list := ""
	c.Run("document.URL", &list)
	opened := "location.pathname === '" + home + "' && document.querySelector('.mail')"
	for _, target := range []string{".tile .day", ".tile dd", ".tile .stand"} {
		c.Hover(target)
		c.Click(target)
		c.Wait(opened)
		c.Open(list)
		c.Wait("document.querySelector('.tile')")
	}
	var missed []string
	c.Run(`(() => {
		const r = document.querySelector('.tile').getBoundingClientRect(), link = document.querySelector('.tile a'), missed = [];
		for (const x of [r.left + 0.5, r.right - 0.5]) for (const y of [r.top + 0.5, r.bottom - 0.5]) if (document.elementFromPoint(x, y) !== link) missed.push(x + ' ' + y);
		return missed;
	})()`, &missed)
	if len(missed) != 0 {
		t.Errorf("these corners of the tile are no link: %q", missed)
	}
	c.Run("document.querySelector('#refresh button').focus()", nil)
	c.Press("Tab")
	var ring bool
	if c.Run("(s => s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2)(getComputedStyle(document.activeElement, '::after'))", &ring); !ring {
		t.Error("the tile has the keyboard and does not show it")
	}
	c.Press("Enter")
	c.Wait(opened)
}

func TestATileSaysWhetherAMachineServesAndWhenItsLastEventWas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.create("sto_1", engine.Created{Title: "Ode"})
		time.Sleep(3 * time.Hour)
		w.must(w.book.Describe("sto_1", "verse", nil, patron))
		last := time.Now().UTC().Format("2006-01-02T15:04:05Z")
		time.Sleep(20 * time.Minute)
		for what, c := range map[string]struct {
			hosts []cloud.Host
			tone  string
			word  string
		}{
			"no machine":                    {nil, "tone-parked", "no machine"},
			"one that does not serve":       {[]cloud.Host{{ID: 4}}, "tone-parked", "no machine"},
			"one that is gone":              {[]cloud.Host{{ID: 4, Serves: true, Gone: true}}, "tone-parked", "no machine"},
			"one that serves":               {[]cloud.Host{{ID: 4, Serves: true}}, "tone-running", "active"},
			"one that serves, one that not": {[]cloud.Host{{ID: 4}, {ID: 7, Serves: true}}, "tone-running", "active"},
		} {
			w.source.beat(c.hosts...)
			tile := w.tiles()["Scriptorium"]
			if !strings.HasPrefix(words(tile), c.word+" last event ") || !strings.Contains(tile, `class="dot `+c.tone+`"`) || !strings.Contains(tile, `<time data-ago datetime="`+last+`">`) {
				t.Errorf("%s: the tile says\n%s", what, tile)
			}
		}
		time.Sleep(time.Hour)
	})
}

func TestATileShowsTheNumbersOfTheViewsOfItsFactory(t *testing.T) {
	t.Parallel()
	ditties := func(limit *engine.Waiting) *world {
		w := newWorld(t)
		change := func(limit *engine.Waiting) {
			w.apply(func(set *engine.Set) {
				set.Waiting = limit
				set.Rules.Rule = []engine.Rule{{Category: "ditty", Workflow: "ditty"}}
				set.Workflows["ditty"] = engine.Workflow{Name: "ditty", Start: "aside", Steps: map[string]engine.Step{"aside": {Command: "hum", Pass: "kept"}, "kept": {End: true}}}
			})
		}
		change(nil)
		w.create("sto_0", engine.Created{Category: "ditty"})
		for i := range 3 {
			w.create(fmt.Sprintf("sto_%d", i+1), engine.Created{})
		}
		if limit != nil {
			change(limit)
		}
		return w
	}
	limbo := threefold(t)
	limbo.create("sto_1", engine.Created{})
	limbo.create("sto_2", engine.Created{})
	limbo.toLimbo("sto_2")
	task := filled(t)
	task.must(task.book.Move("sto_5", "binned", "", "no", patron))
	task.must(task.book.Do(task.offer(), patron, ""))
	broom := func(gone bool) *world {
		w := newWorld(t)
		w.source.beat(cloud.Host{ID: 4, Machine: "nuc", Serves: true}, cloud.Host{ID: 7, Machine: "box", Gone: gone})
		w.apply(func(set *engine.Set) {
			set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
			set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"}}
		})
		w.ends(w.starts("dust", "host 7", "host 4", "host 7")[0], engine.Failed, "", "the broom broke")
		return w
	}
	for what, c := range map[string]struct {
		w    *world
		want []string
	}{
		"one start view with a limit":           {layout(t), []string{"Actions 3", "Issues 0", "Running 1", "idea 1"}},
		"one start view":                        {limbo, []string{"Actions 1", "Issues 0", "Running 0", "idea 1"}},
		"two start views":                       {ditties(nil), []string{"Actions 0", "Issues 0", "Running 0", "Waiting to start 4"}},
		"two start views with a limit":          {ditties(&engine.Waiting{Min: 2, Max: 2, Last: 1, Window: 1}), []string{"Actions 0", "Issues 0", "Running 0", "Waiting to start 4"}},
		"a task alone at its start":             {task, []string{"Actions 2", "Issues 0", "Running 1"}},
		"no story":                              {newWorld(t), []string{"Actions 0", "Issues 0", "Running 0"}},
		"a run that failed on a machine":        {broom(false), []string{"Actions 1", "Issues 1", "Running 0"}},
		"a run that failed on one that is gone": {broom(true), []string{"Actions 0", "Issues 1", "Running 0"}},
	} {
		got := countsOf(c.w.tiles()["Scriptorium"])
		c.w.equal(what, got, c.want...)
		issues := "Issues 0"
		if first := headsOf(c.w.page(home))[0]; strings.HasPrefix(first, "Issues ") {
			issues = first
		}
		c.w.equal(what+": the page of the factory", got[:3], words(between(c.w.page(home+"needs"), "<h1>", "</h1>")), issues, filterOf(c.w.page(filter("running"))))
		if len(got) == 4 && strings.HasPrefix(got[3], "idea ") {
			c.w.equal(what+": the view of its start", got[3:], filterOf(c.w.page(filter("start/idea"))))
		}
	}
}

func TestATileCountsWhatEndedAsMetInTheLastDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		met := func(steps ...string) {
			w.apply(func(set *engine.Set) {
				if set.People = map[string][]string{"ann": {"patron"}}; steps != nil {
					set.Depends = engine.Depends{Tag: "after", MetBy: steps}
				}
			})
		}
		met("printed")
		w.source.beat(cloud.Host{ID: 4, Serves: true}, cloud.Host{ID: 7, Serves: true}, cloud.Host{ID: 9})
		says := func(what, want string) {
			t.Helper()
			if got := dayOf(w.tiles()["Scriptorium"]); got != want {
				t.Errorf("%s: the tile says %q, and not %q", what, got, want)
			}
		}
		says("nothing ended", "0 done in 24 hours, 2 machines")
		w.must(w.book.Move("sto_5", "binned", "", "no", patron))
		says("a story that was cancelled", "0 done in 24 hours, 2 machines")
		w.must(w.book.Do(w.offer(), patron, ""))
		w.work("tsk_1")
		w.start("tsk_1")
		w.start("sto_4")
		w.shows("/f/fac_1/stories/sto_4", "step :printed")
		says("a story that was printed, and its task", "1 done in 24 hours, 2 machines")
		w.source.beat(cloud.Host{ID: 4, Serves: true})
		says("one machine", "1 done in 24 hours, 1 machine")
		met()
		says("a factory that does not say what counts", "2 ended in 24 hours, 1 machine")
		time.Sleep(23 * time.Hour)
		says("within the day", "2 ended in 24 hours, 1 machine")
		time.Sleep(2 * time.Hour)
		says("after the day", "0 ended in 24 hours, 1 machine")
		time.Sleep(time.Hour)
	})
}

func TestActionsAndIssuesStandOutWithNumberAndName(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.source.factories = append(w.source.factories, pages.Factory{ID: "fac_2", Name: "Bindery"})
	limbo := threefold(t)
	limbo.create("sto_1", engine.Created{})
	limbo.toLimbo("sto_1")
	w.source.events["fac_2"] = limbo.source.events["fac_1"]
	silent := working(5, "nuc")
	silent.Serves = false
	harmless := working(4, "home")
	harmless.Agents = limited("spare", time.Now().Add(time.Hour))
	c, _ := w.chromium("/f/")
	list := ""
	c.Run("document.URL", &list)
	for issues, hosts := range map[string][]cloud.Host{"Issues 1 waits": {working(4, "home"), silent}, "Issues 1 plain": {harmless}, "Issues 0 plain": {working(4, "home")}} {
		w.source.beat(hosts...)
		c.Open(list)
		c.Wait("document.querySelectorAll('.tile').length === 2")
		for _, scheme := range []string{"light", "dark"} {
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			var got []string
			c.Run(`(() => {
				const colour = name => { const e = document.createElement('i'); e.style.color = 'var(' + name + ')'; document.body.append(e); const c = getComputedStyle(e).color; e.remove(); return c; };
				const names = {[colour('--state-waiting')]: 'waits', [colour('--state-held')]: 'held'};
				return [...document.querySelectorAll('.tile dl div')].map(e => {
					const label = e.querySelector('dt'), size = e.querySelector('dd');
					const seen = [label, size].every(p => p.getBoundingClientRect().height > 10 && getComputedStyle(p).visibility === 'visible');
					return label.textContent + ' ' + size.textContent + ' ' + (names[getComputedStyle(size).color] || 'plain') + (seen ? '' : ' unseen');
				});
			})()`, &got)
			w.equal(scheme, got, "Actions 3 waits", issues, "Running 1 plain", "idea 1 plain", "Actions 1 plain", issues, "Running 0 plain")
		}
	}
}

func TestATileCountsTheIssuesThatTheMemberSees(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, silent := working(4, "home"), working(5, "nuc")
	first.Agents, silent.Serves = limited("spare", time.Now().Add(time.Hour)), false
	w.source.beat(first, silent)
	says := func(when string, want map[string]string) {
		t.Helper()
		for person, issues := range want {
			if tile := w.pageOf(person, "/f/"); !strings.Contains(tile, "<dt>Issues</dt> <dd"+issues+"</dd>") {
				t.Errorf("%s: the tile of %s does not hold %q: %s", when, person, issues, tile)
			}
		}
	}
	const two, one, zero = ` class="tone-waiting">2`, `>1`, `>0`
	says("at first", map[string]string{"ann": two, "bo": two})
	w.clears("ann", "issue-away-5")
	says("once ann cleared what slows the work", map[string]string{"ann": one, "bo": two})
	w.clears("ann", "issue-limit-scribe")
	says("once ann cleared both", map[string]string{"ann": zero, "bo": two})
}

func TestAFactoryThatCannotBeReadLeavesTheOtherTiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.source.factories = append(w.source.factories, pages.Factory{ID: "fac_2", Name: "Bindery"})
		w.source.closed = "fac_1"
		all := w.tiles()
		if got := words(all["Scriptorium"]); got != "its ledger cannot be read now" {
			t.Errorf("the tile of a ledger that cannot be read says %q", got)
		}
		w.equal("the other tile", countsOf(all["Bindery"]), "Actions 0", "Issues 0", "Running 0")
		body := w.page("/f/")
		ask, mark := between(body, `data-ask="`, `"`), between(body, `data-mark="`, `"`)
		if !strings.Contains(body, `<a href="`+home+`">Scriptorium</a>`) {
			t.Error("the tile of a ledger that cannot be read leads nowhere")
		}
		asked := func() bool {
			t.Helper()
			rec := w.get(ask)
			var said struct{ Mark string }
			if err := json.Unmarshal(rec.Body.Bytes(), &said); err != nil || rec.Code != http.StatusOK || said.Mark == "" {
				t.Fatalf("an asking answers %d %s", rec.Code, rec.Body)
			}
			return said.Mark != mark
		}
		w.source.closed = ""
		read, fetched := w.source.calls, false
		for range 7 {
			time.Sleep(10 * time.Second)
			if fetched = asked(); fetched {
				break
			}
		}
		if !fetched || w.source.calls != read {
			t.Fatalf("in 70 seconds the page is told to fetch itself: %t, and the ledgers were read %d times for it", fetched, w.source.calls-read)
		}
		w.equal("the tile, once its ledger can be read", countsOf(w.tiles()["Scriptorium"]), "Actions 3", "Issues 0", "Running 1", "idea 1")
		body = w.page("/f/")
		ask, mark = between(body, `data-ask="`, `"`), between(body, `data-mark="`, `"`)
		time.Sleep(5 * time.Minute)
		if asked() {
			t.Error("with every ledger read the page is told to fetch itself, though nothing changed")
		}
		time.Sleep(time.Hour)
	})
}

func TestTheTilesStandBesideEachOtherWhereThereIsRoom(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.source.factories = append(w.source.factories, pages.Factory{ID: "fac_2", Name: strings.Repeat("Bindery", 20)}, pages.Factory{ID: "fac_3", Name: "Broken"})
	c, _ := w.chromium("/f/")
	for _, width := range []int{1600, 390} {
		for _, scheme := range []string{"light", "dark"} {
			c.Look(width, 1000, scheme, "reduce")
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			at := fmt.Sprintf("at %d pixels, %s", width, scheme)
			var got struct {
				Tops, Lefts []int
				Sideways    bool
				Look        []string
			}
			c.Run(`(() => {
				const tiles = [...document.querySelectorAll('.tile')], boxes = tiles.map(e => e.getBoundingClientRect());
				const probe = document.createElement('section');
				probe.className = 'panel';
				document.querySelector('main').append(probe);
				const names = ['backgroundColor', 'borderTopColor', 'borderTopWidth', 'borderTopStyle', 'borderTopLeftRadius', 'paddingLeft'];
				const look = names.filter(n => tiles.some(e => getComputedStyle(e)[n] !== getComputedStyle(probe)[n]));
				probe.remove();
				return {Tops: boxes.map(b => Math.round(b.top)), Lefts: boxes.map(b => Math.round(b.left)), Sideways: document.documentElement.scrollWidth > innerWidth || tiles.some(e => e.scrollWidth > e.clientWidth + 2), Look: look};
			})()`, &got)
			beside, below := got.Tops, got.Lefts
			if width == 390 {
				beside, below = below, beside
			}
			if len(slices.Compact(slices.Clone(beside))) != 1 || len(slices.Compact(slices.Clone(below))) != 3 || !slices.IsSorted(below) {
				t.Errorf("%s the tiles stand at %+v", at, got)
			}
			if got.Sideways || len(got.Look) != 0 {
				t.Errorf("%s the page scrolls sideways: %t, and the tiles differ from a panel in %q", at, got.Sideways, got.Look)
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1: %s", at, strings.Join(bad, ", "))
			}
		}
	}
}
