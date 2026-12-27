package pages_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const tasks = home + "tasks"

func swept(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nuc", Prime: true, Serves: true}, {ID: 7, Machine: "box", Serves: true}}
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{
			"audit": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnFactory, Repository: "attic"},
			"dust":  {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"},
		}
	})
	return w
}

func partOf(body, schedule string) string {
	return between(body, `<section class="panel" id="schedule-`+schedule+`">`, `<section class="panel"`)
}

func TestAScheduleListsEachRunThatEndedTheNewestFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := swept(t)
		run := func(name, on string, v engine.Verdict, answer, reason string) string {
			id := w.starts(name, on, "host 4", "host 7")[0]
			time.Sleep(10 * time.Minute)
			w.ends(id, v, answer, reason)
			time.Sleep(50 * time.Minute)
			return id
		}
		idle := run("dust", "host 4", engine.Passed, engine.FoundNothing, "no dust")
		fails := run("dust", "host 7", engine.Failed, "", "the broom broke")
		done := run("dust", "host 4", engine.Passed, "", "")
		audits := run("audit", "", engine.Passed, engine.FoundNothing, "")
		goes := w.starts("dust", "host 7", "host 4", "host 7")[0]
		lists := func(name string, want ...string) {
			t.Helper()
			var got []string
			for _, row := range aRow.FindAllString(partOf(w.page(tasks+"/workflow-sweeping"), name), -1) {
				got = append(got, words(row))
			}
			w.equal("the runs of "+name, got, want...)
		}
		lists("dust",
			done+" 2000-01-01 02:00 UTC 2000-01-01 02:10 UTC passed the step passed nuc",
			fails+" 2000-01-01 01:00 UTC 2000-01-01 01:10 UTC failed the broom broke box",
			idle+" 2000-01-01 00:00 UTC 2000-01-01 00:10 UTC found nothing to do no dust nuc")
		lists("audit", audits+" 2000-01-01 03:00 UTC 2000-01-01 03:10 UTC found nothing to do — —")
		w.has("the part of dust", words(partOf(w.page(tasks+"/workflow-sweeping"), "dust")), "box "+goes+" goes since 2000-01-01 04:00 UTC")
		for _, id := range []string{done, fails, idle} {
			w.has("the link of a run", w.viewed(tasks+"/workflow-sweeping", "s-"+id), id)
		}
		time.Sleep(time.Hour)
	})
}

func TestTheOlderRunsOfAScheduleAreReachedAndARunLeadsBackToItsPlace(t *testing.T) {
	t.Parallel()
	w := swept(t)
	runs := map[string][]string{}
	for range 27 {
		for name, on := range map[string]string{"audit": "", "dust": "host 4"} {
			id := w.starts(name, on, "host 4")[0]
			w.ends(id, engine.Passed, engine.FoundNothing, "")
			runs[name] = append([]string{id}, runs[name]...)
		}
	}
	b, page := w.browse(tasks)
	lists := func(what string, page *browsertest.Page, audits, dusts []string) {
		t.Helper()
		w.equal(what+", audit", entriesOf(partOf(page.Body, "audit")), audits...)
		w.equal(what+", dust", entriesOf(partOf(page.Body, "dust")), dusts...)
	}
	turn := func(page *browsertest.Page, name, text string) *browsertest.Page {
		t.Helper()
		for _, l := range linksOf(partOf(page.Body, name)) {
			if l.text == text {
				to, err := page.URL.Parse(l.href)
				w.must(err)
				return b.Open(to.String())
			}
		}
		t.Fatalf("the list of %s has no %s", name, text)
		return nil
	}
	audit, dust := runs["audit"], runs["dust"]
	newest := b.Click(page, "sweeping")
	lists("the newest runs", newest, audit[:25], dust[:25])
	older := turn(newest, "dust", "Older")
	lists("the older runs of dust", older, audit[:25], dust[25:])
	both := turn(older, "audit", "Older")
	lists("the older runs of both", both, audit[25:], dust[25:])
	lists("the way to the newer ones of dust", turn(both, "dust", "Newer"), audit[25:], dust[:25])
	for _, id := range []string{audit[26], dust[26]} {
		first := b.Click(both, id)
		if at := first.URL.Path; at != listed+"/"+id {
			t.Errorf("the first run leads to %s", at)
		}
		back := b.Click(first, "←")
		if lists("the way back of "+id, back, audit[25:], dust[25:]); back.URL.Path != tasks+"/workflow-sweeping" {
			t.Errorf("the first run leads back to %s", back.URL)
		}
	}
	lists("the place of a run that no page names", b.Open(newest.URL.String()+"&at="+dust[26]), audit[:25], dust[25:])
}

func TestAnOlderLinkToAScheduleOrATaskLeadsToTheTask(t *testing.T) {
	t.Parallel()
	w := swept(t)
	const view, schedules = tasks + "/workflow-sweeping", home + "schedules"
	for old, want := range map[string]string{
		schedules:                    tasks,
		schedules + "/schedule-dust": view,
		schedules + "/schedule-dust?in=schedules&page=2": view,
		schedules + "?open=schedule-dust":                view,
		schedules + "/schedule-gone":                     tasks,
		plants + "/schedule-dust":                        view,
		plants + "/schedule-dust?in=machines":            view,
		plants + "?open=schedule-dust":                   view,
		workflows + "/workflow-sweeping":                 view,
		workflows + "/workflow-sweeping?in=workflows":    view,
		workflows + "?open=workflow-sweeping":            view,
		tasks + "/workflow-essay":                        workflows + "/workflow-essay",
	} {
		to := old
		for range 3 {
			got := w.get(to)
			if got.Code != http.StatusFound {
				break
			}
			to = got.Header().Get("Location")
		}
		if to != want {
			t.Errorf("%s leads to %q, and not to %s", old, to, want)
		}
	}
	w.shows(view, "Once for each machine")
	if code := w.get(schedules + "/machine-4").Code; code != http.StatusNotFound {
		t.Errorf("an address under schedules that names none answers %d", code)
	}
}

func TestTheRowOfATaskSaysHowItsSchedulesStandTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.apply(func(set *engine.Set) {
			set.Workflows["sweeping"], set.Schedules = simple("sweeping"), map[string]engine.Schedule{}
			for name, every := range map[string]time.Duration{"audit": 6 * time.Hour, "dust": 4 * time.Hour, "wax": 6 * time.Hour} {
				set.Schedules[name] = engine.Schedule{Workflow: "sweeping", Every: engine.Duration(every), On: engine.OnFactory, Repository: "attic"}
			}
		})
		ann := engine.Client("ann", "ann")
		const times = " every 6h0m0s; every 4h0m0s "
		says := func(when, key, want string) {
			t.Helper()
			if got := words(w.line(tasks, key)); got != want {
				t.Errorf("%s the row says %q, and not %q", when, got, want)
			}
		}
		const by = "sweeping schedule audit; schedule dust; schedule wax"
		says("at first", "workflow-sweeping", by+" waits"+times+"2000-01-01 04:00 UTC")
		says("with only a queue", "workflow-press", "press queue monday — — —")
		w.must(w.book.HoldSchedule("dust", "the broom is away", ann))
		says("with one on hold", "workflow-sweeping", by+" waits"+times+"2000-01-01 06:00 UTC")
		goes := w.starts("audit", "", "host 4")[0]
		says("with one on hold and one that runs", "workflow-sweeping", by+" runs"+times+"2000-01-01 06:00 UTC")
		for _, name := range []string{"audit", "wax"} {
			w.must(w.book.HoldSchedule(name, "the broom is away", ann))
		}
		says("with all on hold while a run goes", "workflow-sweeping", by+" on hold"+times+"—")
		w.ends(goes, engine.Passed, "", "")
		for _, name := range []string{"audit", "dust", "wax"} {
			w.must(w.book.UnholdSchedule(name, ann))
		}
		time.Sleep(5 * time.Hour)
		says("past the time of one", "workflow-sweeping", by+" waits"+times+"is due")
		time.Sleep(time.Hour)
	})
}

func TestTheRunsOfAScheduleAreReadOnEveryScreen(t *testing.T) {
	t.Parallel()
	w := swept(t)
	w.source.hosts[1].Machine = "omarchy-ann-of-the-agents"
	w.ends(w.starts("dust", "host 4", "host 4", "host 7")[0], engine.Passed, engine.FoundNothing, "")
	w.ends(w.starts("dust", "host 7", "host 4", "host 7")[0], engine.Failed, "", "the broom broke at "+strings.Repeat("attic/", 12)+" and nobody has another one "+strings.Repeat("so far ", 20))
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, path := range []string{tasks, tasks + "/workflow-sweeping"} {
		for _, width := range []int{360, 819, 820, 1440} {
			for _, scheme := range []string{"light", "dark"} {
				w.chosen(c, base, path, scheme, width)
				at := fmt.Sprintf("%s at %d pixels, %s:", path, width, scheme)
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s these are below 4.5:1: %q", at, bad)
				}
				var seen struct {
					Rows              int
					Wide, Cut, Narrow []string
				}
				c.Run(`(() => {
					const whole = e => e.checkVisibility() && e.scrollWidth <= e.clientWidth && e.scrollHeight <= e.clientHeight + 1 && e.getBoundingClientRect().right <= innerWidth;
					return {Rows: document.querySelectorAll('tr.row').length,
						Wide: [document.documentElement, ...document.querySelectorAll('.table-scroll, .panel')].filter(e => e.scrollWidth > e.clientWidth).map(e => e.localName + '.' + e.className),
						Narrow: [...document.querySelectorAll('tr.row .reason')].filter(e => e.getBoundingClientRect().width < 160).map(e => e.innerText),
						Cut: [...document.querySelectorAll('tr.row td, tr.row .title, tr.row .badge')].filter(e => !whole(e)).map(e => e.className + ' ' + e.innerText)};
				})()`, &seen)
				if seen.Rows != 2 || len(seen.Wide)+len(seen.Cut)+len(seen.Narrow) != 0 {
					t.Errorf("%s the page shows %+v", at, seen)
				}
				if width == 360 {
					want := []string{"began: ", "ended: ", "result: ", "reason: ", "machine: "}
					if path == tasks {
						want = []string{"started by: ", "state: ", "when: ", "next: "}
					}
					var labels []string
					c.Run(`[...document.querySelectorAll('tr.row')[0].cells].slice(1).map(e => getComputedStyle(e, '::before').content.replaceAll('"', ''))`, &labels)
					if !slices.Equal(labels, want) {
						t.Errorf("%s the values are named %q", at, labels)
					}
				}
			}
		}
	}
}
