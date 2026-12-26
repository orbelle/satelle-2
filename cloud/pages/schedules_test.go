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
)

const timetables = home + "schedules"

func swept(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nuc", Prime: true, Serves: true}, {ID: 7, Machine: "box", Serves: true}}
	w.apply(func(set *engine.Set) {
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{
			"audit": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnFactory, Repository: "attic"},
			"dust":  {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"},
		}
	})
	return w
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
			for _, row := range aRow.FindAllString(w.page(timetables+"/schedule-"+name), -1) {
				got = append(got, words(row))
			}
			w.equal("the runs of "+name, got, want...)
		}
		lists("dust",
			done+" 2000-01-01 02:00 UTC 2000-01-01 02:10 UTC passed the step passed nuc",
			fails+" 2000-01-01 01:00 UTC 2000-01-01 01:10 UTC failed the broom broke box",
			idle+" 2000-01-01 00:00 UTC 2000-01-01 00:10 UTC found nothing to do no dust nuc")
		lists("audit", audits+" 2000-01-01 03:00 UTC 2000-01-01 03:10 UTC found nothing to do — —")
		w.shows(timetables+"/schedule-dust", "box "+goes+" goes since 2000-01-01 04:00 UTC")
		for _, id := range []string{done, fails, idle} {
			w.has("the link of a run", w.viewed(timetables+"/schedule-dust", "s-"+id), id)
		}
		time.Sleep(time.Hour)
	})
}

func TestTheOlderRunsOfAScheduleAreReachedAndARunLeadsBackToItsPlace(t *testing.T) {
	t.Parallel()
	w := swept(t)
	var runs []string
	for range 27 {
		id := w.starts("audit", "", "host 4")[0]
		w.ends(id, engine.Passed, engine.FoundNothing, "")
		runs = append([]string{id}, runs...)
	}
	b, page := w.browse(timetables)
	newest := b.Click(page, "audit")
	w.equal("the newest runs", entriesOf(newest.Body), runs[:25]...)
	older := b.Click(newest, "Older")
	w.equal("the older runs", entriesOf(older.Body), runs[25:]...)
	w.equal("the way to the newer ones", entriesOf(b.Click(older, "Newer").Body), runs[:25]...)
	first := b.Click(older, runs[26])
	if at := first.URL.Path; at != listed+"/"+runs[26] {
		t.Errorf("the first run leads to %s", at)
	}
	back := b.Click(first, "←")
	if w.equal("the way back of the first run", entriesOf(back.Body), runs[25:]...); back.URL.Path != timetables+"/schedule-audit" {
		t.Errorf("the first run leads back to %s", back.URL)
	}
}

func TestAnOlderLinkToAScheduleUnderMachinesLeadsToItsView(t *testing.T) {
	t.Parallel()
	w := swept(t)
	const view = timetables + "/schedule-dust"
	for _, old := range []string{plants + "/schedule-dust", plants + "/schedule-dust?in=machines", plants + "?open=schedule-dust"} {
		got := w.get(old)
		if to := got.Header().Get("Location"); got.Code != http.StatusFound || to != view {
			t.Errorf("%s answers %d and leads to %q, and not to %s", old, got.Code, to, view)
		}
	}
	w.shows(view, "Once for each machine")
}

func TestTheRunsOfAScheduleAreReadOnEveryScreen(t *testing.T) {
	t.Parallel()
	w := swept(t)
	w.source.hosts[1].Machine = "omarchy-ann-of-the-agents"
	w.ends(w.starts("dust", "host 4", "host 4", "host 7")[0], engine.Passed, engine.FoundNothing, "")
	w.ends(w.starts("dust", "host 7", "host 4", "host 7")[0], engine.Failed, "", "the broom broke at "+strings.Repeat("attic/", 12)+" and nobody has another one "+strings.Repeat("so far ", 20))
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, path := range []string{timetables, timetables + "/schedule-dust"} {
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
				if width == 360 && path != timetables {
					var labels []string
					c.Run(`[...document.querySelectorAll('tr.row')[0].cells].slice(1).map(e => getComputedStyle(e, '::before').content.replaceAll('"', ''))`, &labels)
					if !slices.Equal(labels, []string{"began: ", "ended: ", "result: ", "reason: ", "machine: "}) {
						t.Errorf("%s the values are named %q", at, labels)
					}
				}
			}
		}
	}
}
