package pages_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const performance = home + "performance"

type timed struct {
	*world
	clock time.Time
}

func (w *timed) at(day, hour int) *timed {
	w.clock = time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC)
	return w
}

func measuring(t *testing.T, first int, change func(set *engine.Set)) *timed {
	t.Helper()
	w := &timed{}
	w.at(first, 0)
	w.world = newWorldAt(t, func() time.Time { return w.clock })
	w.sets(change)
	return w
}

func (w *timed) sets(change func(set *engine.Set)) {
	w.t.Helper()
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		set.Repositories = []string{"abbey", "loft"}
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed", "pressed"}}
		set.Workflows["leaf"] = engine.Workflow{Name: "leaf", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "printed"}, "printed": {End: true}, "binned": {End: true}},
			Routes: []engine.Route{{From: []string{"*"}, To: "binned", By: []string{"patron"}}}}
		set.Rules.Rule = []engine.Rule{{Category: "leaf", Workflow: "leaf"}, {Category: "leak", Workflow: "leaf"}}
		if change != nil {
			change(set)
		}
	})
}

func leaks(set *engine.Set) { set.Rules.Faults = []string{"leak"} }

func (w *timed) leaf(id, category, repository string, day, raised, begun, ended int) {
	w.t.Helper()
	w.at(day, raised).create(id, engine.Created{Title: "Title of " + id, Category: category, Repository: repository})
	a := w.at(day, begun).start(id)
	w.at(day, ended).finish(a, engine.Passed, "", machine)
	w.start(id)
}

func (w *timed) dropped(id, category, repository string, day int) {
	w.t.Helper()
	w.at(day, 0).create(id, engine.Created{Category: category, Repository: repository})
	w.must(w.book.Move(id, "binned", "", "no", patron))
}

var aFigure = regexp.MustCompile(`(?s)<td class="figure" data-label="([^"]+)">(.*?)</td>`)

func (w *timed) figure(path, repository, name string) string {
	w.t.Helper()
	for _, m := range aFigure.FindAllStringSubmatch(w.line(path, "repository-"+repository), -1) {
		if m[1] == name {
			return m[2]
		}
	}
	w.t.Fatalf("%s has no figure %s for %s", path, name, repository)
	return ""
}

var figureNames = []string{"Lead time", "Deploys", "Change failure", "Time to restore", "Throughput", "In work", "Waiting", "Open faults", "Compliance", "Unaided", "Criteria"}

func (w *timed) figures(path, repository string, want ...string) {
	w.t.Helper()
	var got []string
	for _, name := range figureNames {
		text, _, _ := strings.Cut(w.figure(path, repository, name), "<small>")
		got = append(got, words(text))
	}
	w.equal(path+" of "+repository, got, want...)
}

func TestEachRepositoryHasItsOwnFiguresOfThePeriod(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, func(set *engine.Set) {
		set.Repositories = []string{"abbey", "barn", "loft", "quiet"}
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
	})
	w.leaf("sto_two", "leaf", "loft", 14, 0, 1, 3)
	w.leaf("sto_four", "leaf", "loft", 15, 0, 0, 4)
	w.dropped("sto_dropped", "leaf", "loft", 15)
	tried, err := engine.Load("testdata/factory")
	w.must(err)
	tried.Trial = &engine.Trials{Ends: []string{"inking"}}
	w.must(w.book.Try("sto_tried", engine.Created{Repository: "loft", Revision: engine.Revision{ID: "rev"}}, tried, patron))
	w.toInking("sto_tried")
	w.must(w.book.Try("tsk_tried", engine.Created{Repository: "loft", Queue: "monday", Revision: engine.Revision{ID: "rev"}}, tried, patron))
	w.finish(w.toPatron("tsk_tried"), engine.Passed, "", patron)
	w.start("tsk_tried")

	w.at(16, 0)
	carried := []string{"sto_abbey", "sto_quiet", "sto_unnamed", "sto_named"}
	for i, repository := range []string{"abbey", "quiet", "", "Scriptorium"} {
		w.create(carried[i], engine.Created{Repository: repository})
	}
	w.at(16, 2)
	asked := map[string]engine.Action{}
	for _, id := range carried {
		asked[id] = w.toPatron(id)
	}
	w.at(16, 8)
	for _, id := range carried {
		w.finish(asked[id], engine.Passed, "", patron)
		w.start(id)
	}
	for i, id := range carried {
		run := w.offer()
		run.Item = fmt.Sprintf("tsk_%d", i+1)
		w.must(w.book.Do(run, patron, ""))
		w.work(run.Item)
		w.start(run.Item)
		w.start(id)
	}

	w.at(17, 0).create("sto_barn", engine.Created{Category: "leaf", Repository: "barn"})
	barn := w.start("sto_barn")
	w.at(19, 12).finish(barn, engine.Passed, "", machine)
	w.start("sto_barn")
	w.at(20, 12).create("sto_waits", engine.Created{Category: "leaf", Repository: "loft"})

	w.shows(performance, "This page is experimental.", "2026-11-20 12:00 UTC", "Delivery Flow Process Quality")
	w.equal("the rows", entriesOf(w.page(performance)), "repository-abbey", "repository-barn", "repository-loft", "repository-quiet", "repository-Scriptorium")
	w.figures(performance, "abbey", "6.0h", "1", "none", "none", "1", "0", "0", "none", "100%", "none", "none")
	w.figures(performance, "loft", "3.0h", "2", "none", "none", "2", "0", "1", "none", "100%", "none", "none")
	w.figures(performance, "quiet", "6.0h", "1", "none", "none", "1", "0", "0", "none", "100%", "none", "none")
	w.figures(performance, "barn", "2.5d", "1", "none", "none", "1", "0", "0", "none", "100%", "none", "none")
	w.figures(performance, "Scriptorium", "6.0h", "2", "none", "none", "2", "0", "0", "none", "100%", "none", "none")
	w.leaf("sto_one", "leaf", "loft", 20, 13, 13, 14)
	w.figures(performance, "loft", "2.0h", "3", "none", "none", "3", "0", "1", "none", "100%", "none", "none")
	w.figures(performance+"?days=1", "loft", "1.0h", "1", "none", "none", "1", "0", "1", "none", "100%", "none", "none")
}

func TestOpenStoriesAreWaitingOnlyInTheViewsWhereStoriesWaitToStart(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) {
		set.Repositories = []string{"abbey", "loft"}
		set.Applies = &engine.Applies{Workflow: "note", By: []string{"patron"}, Repository: "abbey"}
		set.Rules.Rule = []engine.Rule{{Category: "note", Workflow: "note"}}
		set.Workflows["note"] = engine.Workflow{Name: "note", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "kept"}, "kept": {End: true}}}
	})
	w.create("sto_before", engine.Created{})
	for _, id := range []string{"sto_start", "sto_runs", "sto_asks", "sto_stopped", "sto_hold", "sto_queue", "sto_waits"} {
		w.raise(id)
	}
	w.toInking("sto_runs")
	w.start("sto_runs")
	w.toPatron("sto_asks")
	w.must(w.book.Move("sto_stopped", "attic", "", "no ink", patron))
	w.must(w.book.Pause("sto_hold", "", time.Time{}, "no paper", keeper))
	w.finish(w.toPatron("sto_queue"), engine.Passed, "", patron)
	w.start("sto_queue")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.must(w.book.Move("sto_waits", "cellar", "", "later", patron))
	w.create("sto_note", engine.Created{Category: "note", Repository: "loft"})
	w.create("sto_other", engine.Created{Category: "note", Repository: "abbey"})
	w.equal("the views", textsOf(filtersOf(w.page(listed))[1:]), "Actions 2", "Running 1", "porch 1", "On hold 1", "idea 1", "pile 2", "rolling 1", "monday 1", "Waiting 1")
	figures := &timed{world: w}
	w.equal("the rows", entriesOf(w.page(performance)), "repository-loft", "repository-Scriptorium")
	for repository, want := range map[string][2]string{"Scriptorium": {"7", "2"}, "loft": {"0", "1"}} {
		if works, waits := figures.figure(performance, repository, "In work"), figures.figure(performance, repository, "Waiting"); works != want[0] || waits != want[1] {
			t.Errorf("%s has %s in work and %s waiting, and not %s and %s", repository, works, waits, want[0], want[1])
		}
	}
}

func faulty(t *testing.T, change func(set *engine.Set)) *timed {
	t.Helper()
	w := measuring(t, 1, change)
	w.leaf("sto_1", "leaf", "loft", 14, 0, 1, 3)
	w.leaf("sto_2", "leak", "loft", 14, 4, 5, 7)
	w.leaf("sto_3", "leak", "loft", 15, 0, 1, 5)
	w.dropped("sto_4", "leak", "loft", 15)
	w.leaf("sto_5", "leaf", "loft", 16, 0, 1, 3)
	w.at(16, 4).create("sto_6", engine.Created{Category: "leak", Repository: "loft"})
	return w
}

func TestFaultsAreCountedByTheCategoriesThatTheFactoryNames(t *testing.T) {
	t.Parallel()
	const needs = "need the key workflows.faults"
	w := faulty(t, leaks)
	w.figures(performance, "loft", "2.0h", "4", "75%", "4.0h", "4", "0", "1", "1", "100%", "none", "none")
	w.figures(performance, "abbey", "none", "0", "none", "none", "0", "0", "0", "0", "none", "none", "none")
	w.hides(performance, needs)
	w.sets(nil)
	w.figures(performance, "loft", "2.0h", "4", "none", "none", "4", "0", "1", "none", "100%", "none", "none")
	w.shows(performance, needs)
	w.has("an opened row", words(w.line(performance+"?open=repository-loft", "repository-loft")), "Finished 4 Faults raised none Complied 4 of 4")
}

func TestAFigureSaysWhetherItIsBetterThanThePeriodBefore(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, nil)
	w.leaf("sto_l1", "leaf", "loft", 7, 0, 0, 2)
	w.leaf("sto_a1", "leaf", "abbey", 8, 0, 0, 5)
	w.leaf("sto_a2", "leaf", "abbey", 9, 0, 0, 5)
	w.leaf("sto_o1", "leaf", "", 9, 6, 6, 9)
	w.leaf("sto_o2", "leaf", "", 14, 0, 0, 3)
	w.leaf("sto_a3", "leaf", "abbey", 15, 0, 0, 1)
	w.leaf("sto_l2", "leaf", "loft", 16, 0, 0, 4)
	w.leaf("sto_l3", "leaf", "loft", 17, 0, 0, 4)
	const good, bad = `<span class="tone-running" aria-hidden="true">`, `<span class="tone-held" aria-hidden="true">`
	for _, c := range []struct{ repository, name, tone, says string }{
		{"loft", "Lead time", bad, "4.0h ↑ worse, was 2.0h"},
		{"loft", "Throughput", good, "2 ↑ better, was 1"},
		{"loft", "Deploys", good, "2 ↑ better, was 1"},
		{"abbey", "Lead time", good, "1.0h ↓ better, was 5.0h"},
		{"abbey", "Throughput", bad, "1 ↓ worse, was 2"},
		{"Scriptorium", "Lead time", `<span aria-hidden="true">`, "3.0h = the same, was 3.0h"},
		{"Scriptorium", "Throughput", `<span aria-hidden="true">`, "1 = the same, was 1"},
	} {
		if made := w.figure(performance, c.repository, c.name); words(made) != c.says || !strings.Contains(made, c.tone) {
			t.Errorf("%s of %s is %s, and not %q with %s", c.name, c.repository, made, c.says, c.tone)
		}
	}
	_, page := w.browse(performance)
	for query, label := range map[string]string{"": "7 days", "?days=1": "1 day", "?days=7": "7 days", "?days=28": "28 days", "?days=5": "7 days"} {
		tabs := between(w.page(performance+query), `<nav class="tabs"`, "</nav>")
		w.equal("the periods", textsOf(linksOf(tabs)), "1 day", "7 days", "28 days")
		if here := regexp.MustCompile(`aria-current="page">([^<]*)<`).FindAllStringSubmatch(tabs, -1); len(here) != 1 || here[0][1] != label {
			t.Errorf("with %q the page marks %v, and not %s", query, here, label)
		}
	}
	for _, l := range linksOf(between(page.Body, `<nav class="tabs"`, "</nav>")) {
		if body := w.page(l.href); !strings.Contains(body, `aria-current="page">`+l.text+"<") {
			t.Errorf("%s does not open %s", l.href, l.text)
		}
	}
	w.figures(performance+"?days=28", "loft", "4.0h", "3", "none", "none", "3", "0", "0", "none", "100%", "none", "none")
	w.hides(performance+"?days=28", " was ")
	w.shows(performance+"?days=28", "The ledger does not reach back")
	w.hides(performance, "The ledger does not reach back")
}

func TestWithoutEndsThatCountThePageNamesTheKeyItNeeds(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, func(set *engine.Set) { set.Depends = engine.Depends{} })
	w.leaf("sto_1", "leaf", "loft", 16, 0, 1, 3)
	w.at(16, 4).create("sto_2", engine.Created{Category: "leaf", Repository: "loft"})
	w.shows(performance, "need the key depends.met_by")
	w.figures(performance, "loft", "none", "none", "none", "none", "none", "0", "1", "none", "none", "none", "none")
	open := w.line(performance+"?open=repository-loft", "repository-loft")
	if !strings.Contains(open, `class="detail"`) || strings.Contains(open, "raised") || strings.Contains(open, "█") {
		t.Errorf("the opened row says %s", words(open))
	}
	if body := newWorld(t).page(performance); !strings.Contains(body, `id="repository-Scriptorium"`) {
		t.Errorf("a factory with no repository has no row:\n%s", body)
	}
}

func TestARepositoryOpensInPlaceAndKeepsThePeriod(t *testing.T) {
	w := faulty(t, leaks)
	for query, parts := range map[string]int{"?days=1": 24, "?days=7": 7, "?days=28": 28} {
		open := w.line(performance+query+"&open=repository-loft", "repository-loft")
		if n := strings.Count(open, `<span class="meter"`); n != parts {
			t.Errorf("%s has %d parts, and not %d", query, n, parts)
		}
	}
	const (
		row  = "#repository-loft"
		says = "[...document.querySelectorAll('" + row + " + tr.detail .slots li')].map(e => e.textContent.replace(/\\s+/g, ' ').trim()).filter(s => !s.includes(' 0 finished, 0 faults'))"
		open = "document.URL.includes('open=repository-loft') && document.URL.includes('days=28') && document.querySelectorAll('" + row + " + tr.detail .slots li').length === 28"
		shut = "document.URL.includes('shut=repository-loft') && document.URL.includes('days=28') && !document.querySelector('tr.detail')"
	)
	c, _ := w.chromium(performance + "?days=28")
	base := originOf(c)
	for _, scripts := range []bool{false, true} {
		c.Scripts(scripts)
		c.Open(base + performance + "?days=28")
		c.Wait("document.readyState === 'complete' && document.URL.endsWith('days=28') && document.querySelector('" + row + "')")
		at := row + " .turn"
		if scripts {
			at = row + " td:last-child"
		}
		c.Click(at)
		c.Wait(open)
		var got []string
		c.Run(says, &got)
		w.equal("the parts", got, "2026-11-13 04:00 UTC 1 finished, 1 fault raised █", "2026-11-14 04:00 UTC 1 finished, 1 fault raised █", "2026-11-15 04:00 UTC 2 finished, 1 fault raised ██")
		total := ""
		c.Run("document.querySelector('"+row+" + tr.detail .fields').textContent", &total)
		if total != "Finished4Faults raised3Complied4 of 4Without a storynothing reached the branch without a storyUnaidednone" {
			t.Errorf("the opened row ends with %q", total)
		}
		c.Click(at)
		c.Wait(shut)
	}
}

func (w *timed) records(operation, id, step string, payload any) {
	w.t.Helper()
	evidence, err := json.Marshal(payload)
	w.must(err)
	w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], ledger.Event{At: w.clock.Format(time.RFC3339Nano), Actor: machine.Name, ActorKind: machine.Kind,
		Operation: operation, Subject: id, Station: step, Evidence: string(evidence)})
}

func (w *timed) jumps(id, to, cause string) {
	w.t.Helper()
	var a engine.Action
	w.must(w.book.Follow())
	w.book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items[id]
		a = engine.Action{Workflow: it.Workflow, Version: it.Version, Onto: it.Version, Step: it.Step, To: to, Cause: cause}
	})
	if cause == engine.CauseRequest {
		a.By = "bo"
	}
	w.records(engine.OpMoved, id, a.Step, a)
}

func (w *timed) stray(id, category, repository string, day int, cause string) {
	w.t.Helper()
	w.at(day, 1).create(id, engine.Created{Title: "Title of " + id, Category: category, Repository: repository})
	w.at(day, 2).jumps(id, "printed", cause)
}

func gated(set *engine.Set) {
	set.Workflows["sheet"] = engine.Workflow{Name: "sheet", Start: "pile", Steps: map[string]engine.Step{"pile": {Gates: [][]string{{"worthy"}}, Pass: "printed"}, "printed": {End: true}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "sheet", Workflow: "sheet"})
}

func TestComplianceIsTheShareOfFinishedStoriesThatKeptToTheirWorkflow(t *testing.T) {
	t.Parallel()
	trial := &engine.Trials{Ends: []string{"pile"}}
	w := measuring(t, 1, func(set *engine.Set) { set.Trial = trial })
	const alert = `<span class="tone-held">`
	share := func(query, repository, says string, alerts bool) {
		t.Helper()
		if made := w.figure(performance+query, repository, "Compliance"); words(made) != says || strings.Contains(made, alert) != alerts {
			t.Errorf("with %q the compliance of %s is %s, and not %q", query, repository, made, says)
		}
	}
	w.leaf("sto_l1", "leaf", "loft", 8, 0, 0, 2)
	w.leaf("sto_a1", "leaf", "abbey", 13, 0, 0, 2)
	w.stray("sto_l2", "leaf", "loft", 14, engine.CausePass)
	w.leaf("sto_l3", "leaf", "loft", 16, 0, 0, 2)
	share("", "loft", "50% ↓ worse, was 100%", true)
	share("", "abbey", "100% was none", false)
	share("", "Scriptorium", "none", false)
	share("?days=1", "loft", "100% was none", false)
	share("?days=28", "loft", "66%", true)

	tried := &engine.Set{Workflows: map[string]engine.Workflow{"leaf": {Name: "leaf", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "printed"}, "printed": {End: true}}}}, Trial: trial, Rules: engine.Rules{Default: "leaf"}}
	w.must(w.book.Try("sto_tried", engine.Created{Repository: "abbey", Revision: engine.Revision{ID: "rev"}}, tried, patron))
	w.jumps("sto_tried", "printed", engine.CausePass)
	w.create("sto_dropped", engine.Created{Category: "leaf", Repository: "abbey"})
	w.jumps("sto_dropped", "binned", engine.CausePass)
	version := ""
	w.book.View(func(applied engine.Applied, _ engine.State) { version = applied.Current })
	w.records(engine.OpCreated, "tsk_1", "rolling", engine.Created{Workflow: "press", Version: version, Queue: "monday", Repository: "abbey"})
	w.jumps("tsk_1", "pressed", engine.CauseRequest)
	share("", "abbey", "100% was none", false)

	for i := range 198 {
		w.leaf(fmt.Sprintf("sto_%d", i), "leaf", "abbey", 16, 3, 3, 4)
	}
	share("", "abbey", "100% was none", false)
	w.stray("sto_a2", "leaf", "abbey", 16, engine.CausePass)
	share("", "abbey", "99% was none", true)
}

func TestTheOpenedRowListsEachStoryThatDidNotComply(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, gated)
	w.leaf("sto_good", "leaf", "loft", 14, 0, 0, 1)
	w.leaf("sto_other", "leaf", "abbey", 14, 0, 0, 1)
	w.stray("sto_gate", "sheet", "loft", 15, engine.CausePass)
	w.stray("sto_road", "leaf", "loft", 16, engine.CauseRequest)
	const path = performance + "?days=28&open=repository-loft"
	w.has("the opened row", words(w.line(path, "repository-loft")), "Complied 1 of 3 Did not comply "+
		"Title of sto_road pile: no route leads to printed for bo Title of sto_gate pile: gate worthy has no pass for revision rev-sto_gate")
	listed := func(body string) []link { return linksOf(between(body, ">Did not comply</dt>", "</ul>")) }
	links := listed(w.page(path))
	w.equal("the links", textsOf(links), "Title of sto_road", "Title of sto_gate")
	for _, l := range links {
		if body := w.page(l.href); !strings.Contains(body, "<h1>"+l.text+"</h1>") {
			t.Errorf("%s does not open %s", l.href, l.text)
		}
	}
	if row := words(w.line(performance+"?days=28&open=repository-abbey", "repository-abbey")); !strings.HasSuffix(row, "Complied 1 of 1 Without a story nothing reached the branch without a story Unaided none") {
		t.Errorf("where all complied the opened row says %s", row)
	}

	for i := range 24 {
		w.stray(fmt.Sprintf("sto_%02d", i), "leaf", "loft", 17, engine.CausePass)
	}
	body := w.page(path)
	if links = listed(body); len(links) != 25 || links[24].text != "Title of sto_road" {
		t.Errorf("the first part lists %q", textsOf(links))
	}
	older := linksOf(between(body, `<nav class="cut" aria-label="More">`, "</nav>"))
	w.equal("the parts", textsOf(older), "Older")
	rest, _, _ := strings.Cut(older[0].href, "#")
	body = w.page(performance + rest)
	w.equal("the rest", textsOf(listed(body)), "Title of sto_gate")
	w.has("the rest keeps the period and the row", words(body), "Complied 1 of 27 Did not comply Title of sto_gate")
	if !strings.Contains(body, `aria-current="page">28 days<`) {
		t.Error("the rest is of another period")
	}
}

func (w *timed) past(commit, repository string, made, day int) uint64 {
	w.t.Helper()
	w.at(day, 12)
	w.must(w.book.Strayed([]engine.Past{{Repository: repository, Branch: "main", Commit: commit, Author: "Mal", At: time.Date(2026, 11, made, 9, 30, 0, 0, time.UTC), Subject: "Mend " + commit}}, machine))
	events := w.source.events["fac_1"]
	return events[len(events)-1].Sequence
}

func (w *timed) complies(query, repository, says string, alerts bool) {
	w.t.Helper()
	if made := w.figure(performance+query, repository, "Compliance"); words(made) != says || strings.Contains(made, `<span class="tone-held">`) != alerts {
		w.t.Errorf("with %q the compliance of %s is %s, and not %q", query, repository, made, says)
	}
}

func TestACommitWithoutAStoryLowersComplianceInThePeriodInWhichItReachedTheBranch(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, nil)
	w.leaf("sto_before", "leaf", "loft", 9, 0, 0, 2)
	w.leaf("sto_now", "leaf", "loft", 17, 0, 0, 2)
	w.leaf("sto_other", "leaf", "abbey", 17, 0, 0, 2)
	w.complies("", "loft", "100% = the same, was 100%", false)
	w.past("made-before", "loft", 9, 18)
	w.complies("", "loft", "50% ↓ worse, was 100%", true)
	w.complies("", "abbey", "100% was none", false)
	w.complies("", "Scriptorium", "none", false)
	if made := words(w.figure(performance, "loft", "Throughput")); made != "1 = the same, was 1" {
		t.Errorf("a commit without a story changes the throughput to %s", made)
	}
	w.past("of-the-factory", "", 18, 18)
	w.complies("", "Scriptorium", "0% was none", true)

	w = measuring(t, 1, nil)
	w.leaf("sto_before", "leaf", "loft", 9, 0, 0, 2)
	w.past("reached-before", "loft", 8, 10)
	w.leaf("sto_now", "leaf", "loft", 18, 0, 0, 2)
	w.complies("", "loft", "100% ↑ better, was 50%", false)
}

func TestTheOpenedRowListsWhatReachedTheBranchWithoutAStory(t *testing.T) {
	t.Parallel()
	const (
		none = "Without a story nothing reached the branch without a story"
		path = performance + "?days=28&open=repository-loft"
	)
	w := measuring(t, 1, nil)
	w.leaf("sto_good", "leaf", "loft", 14, 0, 0, 1)
	w.past("0123456789abcdef", "loft", 16, 17)
	w.past("fedcba9876543210", "loft", 15, 18)
	w.has("the opened row", words(w.line(path, "repository-loft")), "Complied 1 of 3 Without a story "+
		"Mend fedcba9876543210 commit fedcba987654 by Mal at 2026-11-15 09:30 UTC Mend 0123456789abcdef commit 0123456789ab by Mal at 2026-11-16 09:30 UTC")
	w.has("a repository with none", words(w.line(performance+"?days=28&open=repository-abbey", "repository-abbey")), none)
	w.has("a period with none", words(w.line(performance+"?days=1&open=repository-abbey", "repository-abbey")), none)

	for i := range 26 {
		w.stray(fmt.Sprintf("sto_%02d", i), "leaf", "loft", 19, engine.CausePass)
		w.past(fmt.Sprintf("later-%02d", i), "loft", 19, 19)
	}
	older := func(body, label string) string {
		t.Helper()
		links := linksOf(between(between(body, ">"+label+"</dt>", "</dd>"), `<nav class="cut" aria-label="More">`, "</nav>"))
		i := slices.IndexFunc(links, func(l link) bool { return l.text == "Older" })
		if i < 0 {
			t.Fatalf("%s leads to nothing older: %q", label, textsOf(links))
		}
		to, _, _ := strings.Cut(links[i].href, "#")
		return w.page(performance + to)
	}
	rest := older(older(w.page(path), "Did not comply"), "Without a story")
	w.has("the rest", words(rest), "Complied 1 of 55 Did not comply Title of sto_25 pile:",
		"Without a story Mend later-00 commit later-00 by Mal at 2026-11-19 09:30 UTC Mend fedcba9876543210")
	if !strings.Contains(rest, `aria-current="page">28 days<`) {
		t.Error("the rest is of another period")
	}

	w = measuring(t, 1, func(set *engine.Set) { set.Depends = engine.Depends{} })
	w.past("unmeasured", "loft", 16, 17)
	w.complies("", "loft", "none", false)
	w.has("without ends that count", words(w.line(path, "repository-loft")), "Finished none Without a story Mend unmeasured")
}

func TestAnExplainedCommitIsListedWithItsReasonAndNoLongerLowersCompliance(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, nil)
	const path = performance + "?days=28&open=repository-"
	w.leaf("sto_good", "leaf", "loft", 14, 0, 0, 1)
	given, meant := w.past("given", "loft", 15, 16), w.past("meant", "loft", 15, 17)
	only := w.past("only", "abbey", 15, 17)
	w.complies("?days=28", "loft", "33%", true)
	w.must(w.book.SawPast(given, patron))
	w.complies("?days=28", "loft", "33%", true)
	w.must(w.book.Explain(given, "sto_good", "pushed by hand", patron))
	w.complies("?days=28", "loft", "50%", true)
	w.must(w.book.Explain(meant, "sto_good", "a slip", patron))
	w.must(w.book.Explain(meant, "", "the site was down", patron))
	w.complies("?days=28", "loft", "100%", false)
	open := words(w.line(path+"loft", "repository-loft"))
	w.has("the opened row", open, "Complied 1 of 1 Without a story "+
		"Mend meant commit meant by Mal at 2026-11-15 09:30 UTC; was meant: the site was down "+
		"Mend given commit given by Mal at 2026-11-15 09:30 UTC; belongs to sto_good: pushed by hand")
	if strings.Contains(open, "a slip") {
		t.Errorf("the reason that was replaced is still there: %s", open)
	}
	w.complies("?days=28", "abbey", "0%", true)
	w.must(w.book.Explain(only, "", "a trial of the bell", patron))
	w.complies("?days=28", "abbey", "none", false)
	w.has("with explained commits only", words(w.line(path+"abbey", "repository-abbey")), "Complied 0 of 0 Without a story Mend only", "was meant: a trial of the bell")
}

func helping(set *engine.Set) {
	leaf := set.Workflows["leaf"]
	leaf.Stuck = "damp"
	leaf.Steps["pile"] = engine.Step{Command: "fold", Pass: "printed", Fail: "dry"}
	leaf.Steps["dry"] = engine.Step{Command: "air", Pass: "printed"}
	leaf.Steps["damp"] = engine.Step{Park: true}
	leaf.Routes = append(leaf.Routes, engine.Route{From: []string{"damp"}, To: engine.Prior})
	set.Workflows["leaf"] = leaf
}

func marked(set *engine.Set) {
	helping(set)
	set.Rules.Help = []string{"damp"}
}

func (w *timed) goes(id, repository string, day int, moves ...string) {
	w.t.Helper()
	w.at(day, 1).create(id, engine.Created{Title: "Title of " + id, Category: "leaf", Repository: repository})
	w.moves(id, day, 2, moves...)
}

func (w *timed) moves(id string, day, hour int, moves ...string) {
	w.t.Helper()
	for i := 0; i < len(moves); i += 2 {
		w.at(day, hour+i/2).jumps(id, moves[i], moves[i+1])
	}
}

func (w *timed) helped(id, repository string, day int) {
	w.t.Helper()
	w.goes(id, repository, day, "damp", engine.CauseStuck, "pile", engine.CauseRequest, "printed", engine.CausePass)
}

func aided(t *testing.T) *timed {
	t.Helper()
	w := faulty(t, func(set *engine.Set) {
		leaks(set)
		marked(set)
	})
	w.helped("sto_9", "loft", 16)
	return w
}

func TestAFinishedStoryIsUnaidedWhenItNeverWasAtAStepWhereStoriesWaitForHelp(t *testing.T) {
	t.Parallel()
	trial := &engine.Trials{Ends: []string{"pile", "dry"}}
	w := measuring(t, 1, func(set *engine.Set) {
		helping(set)
		set.Trial = trial
	})
	const path = performance + "?open=repository-loft"
	w.leaf("sto_never", "leaf", "loft", 14, 0, 0, 1)
	w.helped("sto_there", "loft", 14)
	w.helped("sto_again", "loft", 15)
	w.moves("sto_again", 15, 6, "pile", engine.CauseRequest, "printed", engine.CausePass)
	w.goes("sto_passed", "loft", 15, "dry", engine.CauseFail, "printed", engine.CauseSkip)
	w.goes("sto_dropped", "loft", 15, "damp", engine.CauseStuck, "binned", engine.CauseRequest)
	w.goes("sto_open", "loft", 15, "damp", engine.CauseStuck)
	tried, err := engine.Load("testdata/factory")
	w.must(err)
	tried.Trial = trial
	tried.Workflows["leaf"] = engine.Workflow{Name: "leaf", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "printed"}, "printed": {End: true}, "binned": {End: true}}}
	helping(tried)
	tried.Rules = engine.Rules{Default: "leaf"}
	w.must(w.book.Try("sto_tried", engine.Created{Repository: "loft", Revision: engine.Revision{ID: "rev"}}, tried, patron))
	w.moves("sto_tried", 15, 10, "damp", engine.CauseStuck, "printed", engine.CauseRequest)
	if made := words(w.figure(performance, "loft", "Unaided")); made != "none" {
		t.Errorf("before the key is applied the figure is %s", made)
	}

	w.sets(func(set *engine.Set) {
		helping(set)
		set.Rules.Help = []string{"damp", "dry"}
	})
	if made := words(w.figure(performance, "loft", "Unaided")); made != "50% was none" {
		t.Errorf("2 of 4 are unaided, and the figure is %s", made)
	}
	body := w.page(path)
	w.has("the opened row", words(body), "Unaided 2 of 4 Had help")
	w.equal("the stories that had help", textsOf(linksOf(between(body, ">Had help</dt>", "</ul>"))), "Title of sto_again", "Title of sto_there")

	w.helped("sto_one", "abbey", 16)
	for i := range 199 {
		w.stray(fmt.Sprintf("sto_%d", i), "leaf", "abbey", 16, engine.CausePass)
	}
	if made := words(w.figure(performance, "abbey", "Unaided")); made != "99% was none" {
		t.Errorf("199 of 200 are unaided, and the figure is %s", made)
	}
}

func TestTheShareOfUnaidedStoriesIsComparedWithoutSayingGoodOrBad(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, marked)
	w.leaf("sto_a1", "leaf", "abbey", 8, 0, 0, 1)
	w.helped("sto_a2", "abbey", 8)
	w.leaf("sto_l1", "leaf", "loft", 8, 5, 5, 6)
	w.helped("sto_o1", "", 8)
	w.leaf("sto_a3", "leaf", "abbey", 16, 0, 0, 1)
	w.leaf("sto_l2", "leaf", "loft", 16, 1, 1, 2)
	w.helped("sto_l3", "loft", 16)
	w.helped("sto_o2", "", 16)
	for repository, says := range map[string]string{"abbey": "100% ↑ higher, was 50%", "loft": "50% ↓ lower, was 100%", "Scriptorium": "0% = the same, was 0%"} {
		if made := w.figure(performance, repository, "Unaided"); words(made) != says || strings.Contains(made, "tone-") {
			t.Errorf("the figure of %s is %s, and not %q without a colour", repository, made, says)
		}
	}
	w.shows(performance, "asking for help is not a fault")
}

func TestTheOpenedRowListsTheNewestStoriesThatHadHelpAndWhoMovedThem(t *testing.T) {
	t.Parallel()
	notes := func(start string) func(set *engine.Set) {
		return func(set *engine.Set) {
			marked(set)
			set.Workflows["note"] = engine.Workflow{Name: "note", Start: start, Steps: map[string]engine.Step{start: {Command: "fold", Pass: "sorting"}, "sorting": {Command: "sort", Pass: "dry"}, "dry": {Command: "air", Pass: "printed"}, "printed": {End: true}}}
			if start == "sorting" {
				set.Workflows["note"].Steps[start] = engine.Step{Command: "sort", Pass: "dry"}
			} else {
				set.Rules.Help = []string{"damp", "sorting"}
			}
			set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "note", Workflow: "note"})
		}
	}
	w := measuring(t, 1, notes("sorting"))
	version := ""
	w.book.View(func(applied engine.Applied, _ engine.State) { version = applied.Current })
	adopted := func(id string, day int, by string) {
		t.Helper()
		w.goes(id, "loft", day, "dry", engine.CauseFail)
		w.at(day, 3).records(engine.OpAdopted, id, "dry", engine.Action{Workflow: "leaf", Version: version, Onto: version, Step: "dry", To: "damp", By: by})
		w.moves(id, day, 4, "dry", engine.CauseRequest, "printed", engine.CausePass)
	}
	w.goes("sto_stuck", "loft", 10, "damp", engine.CauseStuck, "pile", engine.CauseRequest, "damp", engine.CauseStuck, "pile", engine.CauseRequest, "printed", engine.CausePass)
	w.goes("sto_asked", "loft", 11, "damp", engine.CauseRequest, "pile", engine.CauseRequest, "printed", engine.CausePass)
	adopted("sto_adopted", 12, "bo")
	adopted("sto_led", 13, "")
	w.at(14, 1).create("sto_reworded", engine.Created{Title: "Title of sto_reworded", Category: "note", Repository: "loft"})
	w.moves("sto_reworded", 14, 2, "dry", engine.CausePass)
	w.at(14, 3).records(engine.OpReworded, "sto_reworded", "sorting", engine.Created{Title: "Title of sto_reworded", Category: "note", Repository: "loft", Workflow: "note", Version: version})
	w.moves("sto_reworded", 14, 4, "dry", engine.CausePass, "printed", engine.CausePass)
	w.goes("sto_twice", "loft", 15, "damp", engine.CauseStuck, "dry", engine.CauseRequest, "damp", engine.CauseRequest, "dry", engine.CauseRequest, "printed", engine.CausePass)
	w.leaf("sto_alone", "leaf", "Scriptorium", 15, 0, 0, 1)
	w.sets(notes("heap"))

	opened := func(repository string) string {
		t.Helper()
		return w.line(performance+"?days=28&open=repository-"+repository, "repository-"+repository)
	}
	list := func(repository string) string {
		t.Helper()
		return between(opened(repository), ">Had help</dt>", "</ul>")
	}
	w.has("the opened row", words(opened("loft")), "Unaided 0 of 6 Had help "+
		"Title of sto_twice pile to damp, moved by Satelle; dry to damp, moved by hand "+
		"Title of sto_reworded began at sorting; dry to sorting, moved by hand "+
		"Title of sto_led dry to damp, moved by Satelle "+
		"Title of sto_adopted dry to damp, moved by hand "+
		"Title of sto_asked pile to damp, moved by hand "+
		"Title of sto_stuck pile to damp, moved by Satelle")
	links := linksOf(list("loft"))
	if len(links) != 6 {
		t.Errorf("the list has the links %q", textsOf(links))
	}
	for _, l := range links {
		if body := w.page(l.href); !strings.Contains(body, "<h1>"+l.text+"</h1>") {
			t.Errorf("%s does not open %s", l.href, l.text)
		}
	}
	if row := words(opened("Scriptorium")); !strings.HasSuffix(row, "Unaided 1 of 1") {
		t.Errorf("where none had help the opened row says %s", row)
	}

	var newest []string
	for i := range 12 {
		id := fmt.Sprintf("sto_%02d", i)
		w.helped(id, "abbey", 16+i/6)
		newest = append(newest, "Title of "+id)
		if i == 9 {
			if made := list("abbey"); len(linksOf(made)) != 10 || strings.Contains(made, "more") {
				t.Errorf("ten stories that had help are listed as %s", words(made))
			}
		}
	}
	made := list("abbey")
	w.equal("the newest ten", textsOf(linksOf(made)), append(slices.Clone(newest[6:]), newest[:4]...)...)
	if !strings.HasSuffix(words(made), "and 2 more") {
		t.Errorf("the list of twelve ends with %s", words(made))
	}
}

func TestWithoutAStepForHelpThePageNamesTheKeyItNeeds(t *testing.T) {
	t.Parallel()
	const needs = "needs the key workflows.help"
	w := measuring(t, 1, helping)
	w.helped("sto_1", "loft", 16)
	w.shows(performance, needs)
	if made := words(w.figure(performance, "loft", "Unaided")); made != "none" {
		t.Errorf("without the key the figure is %s", made)
	}
	if row := words(w.line(performance+"?open=repository-loft", "repository-loft")); !strings.HasSuffix(row, "Unaided none") {
		t.Errorf("without the key the opened row says %s", row)
	}
	w.sets(marked)
	w.hides(performance, needs)
}

func TestTheMenuCountsTheRepositoriesThatPerformanceShows(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, nil)
	counts := func(w *world, want int) {
		t.Helper()
		body := w.page(performance)
		if menu, rows := textsOf(viewsOf(body)), entriesOf(body); !slices.Contains(menu, fmt.Sprintf("Performance %d", want)) || len(rows) != want {
			t.Errorf("the menu says %q beside the rows %q, and not %d", menu, rows, want)
		}
	}
	counts(w.world, 3)
	w.sets(func(set *engine.Set) { set.Repositories = append(set.Repositories, "barn") })
	counts(w.world, 4)
	counts(newWorld(t), 1)
}

func TestTheFactorysOwnRepositoryHasOneNameInTheMenuTheFilterAndPerformance(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, func(set *engine.Set) { set.Own = []string{"abbey"} })
	w.leaf("sto_abbey", "leaf", "abbey", 14, 0, 1, 3)
	w.leaf("sto_named", "leaf", "Scriptorium", 15, 0, 1, 3)
	w.leaf("sto_loft", "leaf", "loft", 16, 0, 1, 3)
	w.at(16, 4).create("sto_open", engine.Created{Category: "leaf", Repository: "abbey"})
	body := w.page(performance)
	w.equal("the menu", textsOf(repositoriesOf(body)), "loft 0", "Scriptorium 1")
	w.equal("the rows of Performance", entriesOf(body), "repository-loft", "repository-Scriptorium")
	w.has("the number beside Performance", strings.Join(textsOf(viewsOf(body)), "\n"), "Performance 2")
	w.has("the stories that ended", words(w.figure(performance, "Scriptorium", "Throughput")), "2 ↑ better, was 0")
	hrefOf(t, w.page(listed+"?repository=abbey"), "repository:Scriptorium")
	w.has("the opened row of a story", strings.ReplaceAll(w.openedAt(listed, "s-sto_open"), " :", ":"), "repository:Scriptorium")
}

func TestTheFiguresFitBesideTheMenuAndScrollInTheirFrameOnANarrowScreen(t *testing.T) {
	c, _ := aided(t).chromium(performance + "?open=repository-loft")
	hide(c)
	type fit struct {
		Sideways, Scrolls bool
		Cut               []string
	}
	measure := func() (got fit) {
		c.Run(`(() => {
			const frame = document.querySelector('.table-scroll'), cut = e => {
				const walk = document.createTreeWalker(e, NodeFilter.SHOW_TEXT), right = e.getBoundingClientRect().right;
				while (walk.nextNode()) {
					const text = document.createRange();
					text.selectNodeContents(walk.currentNode);
					if (!walk.currentNode.parentElement.closest('i') && text.getBoundingClientRect().right > right + 1) return true;
				}
				return false;
			};
			return {Sideways: document.documentElement.scrollWidth > innerWidth, Scrolls: frame.scrollWidth > frame.clientWidth,
				Cut: [...document.querySelectorAll('.figures th, .figures .figure')].filter(cut).map(e => e.textContent)};
		})()`, &got)
		return got
	}
	for _, width := range []int{400, 820, 1280, 1440} {
		for _, scheme := range []string{"light", "dark"} {
			c.Look(width, 900, scheme, "reduce")
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
			at := fmt.Sprintf("at %d pixels, %s,", width, scheme)
			got := measure()
			if got.Sideways || len(got.Cut) != 0 {
				t.Errorf("%s the page scrolls sideways: %t, and cuts %q", at, got.Sideways, got.Cut)
			}
			if width != 820 && got.Scrolls != (width == 400) {
				t.Errorf("%s the frame of the table scrolls: %t", at, got.Scrolls)
			}
			if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
				c.Shoot(filepath.Join(dir, fmt.Sprintf("performance-%d-%s.png", width, scheme)))
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1: %s", at, strings.Join(bad, ", "))
			}
		}
	}
}

func TestAnIconBesideEachFigureExplainsItToAPointerTheKeyboardAndATouch(t *testing.T) {
	w := faulty(t, func(set *engine.Set) {
		leaks(set)
		marked(set)
		checkedBy("gates.reader")(set)
	})
	w.helped("sto_9", "loft", 16)
	c, _ := w.chromium(performance)
	base := originOf(c)
	const seen = `(() => [...document.querySelectorAll('.figures .tells')].filter(e => e.checkVisibility()).map(e => {
		const r = e.getBoundingClientRect(), whole = r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight &&
			[[r.left + 6, r.top + 6], [r.right - 6, r.top + 6], [r.left + 6, r.bottom - 6], [r.right - 6, r.bottom - 6]].every(([x, y]) => document.elementFromPoint(x, y) === e);
		return e.id + (whole ? '' : ' is cut');
	}).join())()`
	for _, scripts := range []bool{true, false} {
		c.Scripts(scripts)
		for _, width := range []int{400, 1280} {
			c.Look(width, 900, "light", "reduce")
			c.Open(base + performance)
			c.Wait("document.querySelector('.figures .how')")
			at := fmt.Sprintf("at %d pixels, scripts %t,", width, scripts)
			sees := func(want string) {
				t.Helper()
				c.Wait(fmt.Sprintf("%s === %q", seen, want))
			}
			var heads []struct {
				Name, Label, How string
				Beside           bool
			}
			c.Run(`[...document.querySelectorAll('.figures thead tr:last-child th')].slice(1).map(e => {
				const icon = e.querySelector('button'), name = document.createRange(), box = icon.getBoundingClientRect();
				name.selectNodeContents(e.firstChild);
				const last = [...name.getClientRects()].at(-1), middle = box.top + box.height / 2;
				return {Name: e.firstChild.data.trim(), Label: icon.getAttribute('aria-label'), How: document.getElementById(icon.getAttribute('aria-describedby')).textContent.trim(),
					Beside: middle > last.top && middle < last.bottom && box.left >= last.right && box.left < last.right + 10};
			})`, &heads)
			var names []string
			for _, h := range heads {
				names = append(names, h.Name)
				if !strings.Contains(h.Label, h.Name) || h.How == "" || !h.Beside {
					t.Errorf("%s the icon of a heading is %+v", at, h)
				}
			}
			w.equal("the headings", names, figureNames...)
			for _, n := range []int{0, len(figureNames) - 1} {
				id := fmt.Sprintf("how-%d", n)
				icon := "[popovertarget=" + id + "]"
				sees("")
				c.Hover(icon)
				sees(id)
				c.Hover("h1")
				sees("")
				c.Tap(icon)
				sees(id)
				c.Hover("h1")
				sees(id)
				c.Tap("h1")
				sees("")
			}
			c.Run("document.querySelector('.table-scroll').focus()", nil)
			for n := range figureNames {
				c.Press("Tab")
				sees(fmt.Sprintf("how-%d", n))
			}
		}
	}
}

func checkedBy(by string) func(set *engine.Set) {
	return func(set *engine.Set) {
		set.Gates["reader"] = engine.Gate{Review: "read", Agents: []string{"grumbler"}, Criteria: true}
		set.Gates["rival"] = set.Gates["reader"]
		set.Workflows["poem"] = engine.Workflow{Name: "poem", Start: "proof", Steps: map[string]engine.Step{"proof": {Gates: [][]string{{"reader", "rival"}}, Pass: "printed", Fail: "printed"}, "printed": {End: true}, "binned": {End: true}},
			Routes: []engine.Route{{From: []string{"*"}, To: "binned", By: []string{"patron"}}}}
		set.Workflows["audit"] = engine.Workflow{Name: "audit", Start: "pick", Steps: map[string]engine.Step{"pick": {Command: "pick", Pass: "look"}, "look": {Agent: "grumbler", Skill: "look", Criteria: true, Pass: "reread", Fail: "reread"},
			"reread": {Gates: [][]string{{"reader"}}, Pass: "heard", Fail: "heard"}, "heard": {End: true}}}
		set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "poem", Workflow: "poem"})
		set.Schedules = map[string]engine.Schedule{"audit": {Workflow: "audit", Every: engine.Duration(1000 * time.Hour), On: engine.OnFactory, Repository: "abbey"}}
		set.Trial = &engine.Trials{Ends: []string{"proof"}}
		set.Criteria = &engine.Criteria{Match: `(?m)^- (V\d+):`}
		if by != "" {
			set.Criteria.Check = &engine.Independent{By: by, Of: `(?m)^Checks (sto_\w+)$`, Bug: "unmet"}
		}
	}
}

func verses(n int) (text string) {
	for i := range n {
		text += fmt.Sprintf("- V%d: It scans.\n", i+1)
	}
	return text
}

func (w *timed) rules(a engine.Action, found ...engine.Ruling) {
	w.t.Helper()
	r := a.Answer(engine.Passed, "read")
	r.Session, r.Family = "ses-"+a.Gate, "bards"
	for i, verdict := range found {
		r.Criteria = append(r.Criteria, engine.Criterion{Name: a.Criteria[i], Verdict: verdict, Shown: fmt.Sprintf("<b>%s</b> is %s", a.Criteria[i], verdict)})
	}
	w.must(w.book.Finish(r, machine))
}

func (w *timed) proofs(id string, found map[string][]engine.Ruling) {
	w.t.Helper()
	for range found {
		a := w.start(id)
		w.rules(a, found[a.Gate]...)
	}
}

func (w *timed) read(id, repository string, day int, found map[string][]engine.Ruling) {
	w.t.Helper()
	w.at(day, 1).create(id, engine.Created{Title: "Title of " + id, Category: "poem", Repository: repository, Text: verses(len(found["reader"]))})
	w.proofs(id, found)
}

func (w *timed) poem(id, repository string, day int, reader, rival []engine.Ruling) {
	w.t.Helper()
	w.read(id, repository, day, map[string][]engine.Ruling{"reader": reader, "rival": rival})
	w.start(id)
}

func (w *timed) audits(id string, day int, look, reread []engine.Ruling) {
	w.t.Helper()
	w.at(day, 5)
	run := w.starts("audit", "", "host 4")[0]
	r := w.start(run).Answer(engine.Passed, "")
	r.Wording = &engine.Wording{Title: "Audit", Text: "Checks " + id + "\n" + verses(len(look))}
	r.After = &engine.Revision{ID: "rev-" + run}
	w.must(w.book.Finish(r, machine))
	w.start(run)
	w.rules(w.start(run), look...)
	w.start(run)
	w.rules(w.start(run), reread...)
	w.start(run)
}

const met, notMet, cannotTell = engine.Met, engine.NotMet, engine.CannotTell

func rulings(all ...engine.Ruling) []engine.Ruling { return all }

func TestCriteriaIsTheShareThatTheNamedCheckFoundMetOfThoseItCouldTell(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, checkedBy(""))
	share := func(what, repository, says string) {
		t.Helper()
		if made := words(w.figure(performance, repository, "Criteria")); made != says {
			t.Errorf("%s: the criteria of %s are %q, and not %q", what, repository, made, says)
		}
	}
	w.poem("sto_old", "loft", 7, rulings(met, notMet), rulings(met, met))
	w.poem("sto_new", "loft", 15, rulings(met, cannotTell), rulings(met, notMet))
	share("no check is named", "loft", "none")
	w.sets(checkedBy("gates.rival"))
	share("the rival is named", "loft", "50% ↓ worse, was 100%")
	w.sets(checkedBy("gates.reader"))
	share("the reader is named", "loft", "100% ↑ better, was 50%")
	w.audits("sto_new", 15, rulings(notMet, notMet), rulings(met, notMet))
	share("a task checked the story again", "loft", "50% = the same, was 50%")
	w.sets(checkedBy("steps.look"))
	share("a step is named", "loft", "0% was none")

	w.sets(checkedBy("gates.reader"))
	share("nothing was checked", "abbey", "none")
	w.poem("sto_blank", "abbey", 16, rulings(cannotTell, cannotTell), rulings(met, met))
	share("nothing could be told", "abbey", "none")
	good := map[string][]engine.Ruling{"reader": rulings(met), "rival": rulings(met)}
	w.read("sto_open", "abbey", 16, good)
	w.read("sto_dropped", "abbey", 16, good)
	w.must(w.book.Move("sto_dropped", "binned", "", "no", patron))
	w.audits("sto_nowhere", 16, rulings(met), rulings(met))
	tried := &engine.Set{Workflows: map[string]engine.Workflow{}, Gates: map[string]engine.Gate{}, Rules: engine.Rules{Default: "poem"}}
	checkedBy("gates.reader")(tried)
	proof := tried.Workflows["poem"].Steps["proof"]
	proof.Fail = "proof"
	tried.Workflows["poem"].Steps["proof"] = proof
	w.must(w.book.Try("sto_tried", engine.Created{Repository: "abbey", Text: "Checks sto_blank\n" + verses(1), Revision: engine.Revision{ID: "rev"}}, tried, patron))
	w.proofs("sto_tried", good)
	share("no finished story was found met", "abbey", "none")
	many := slices.Repeat(rulings(met), 199)
	w.poem("sto_long", "abbey", 17, append(many, notMet), append(many, met))
	share("one of 200 is not met", "abbey", "99% was none")
}

func TestTheOpenedRowAndTheExplanationSayHowMuchWasChecked(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, checkedBy(""))
	w.poem("sto_l1", "loft", 14, rulings(met, notMet, cannotTell), rulings(met, met, met))
	w.leaf("sto_l2", "leaf", "loft", 14, 2, 2, 3)
	w.leaf("sto_l3", "leaf", "loft", 16, 0, 0, 1)
	w.poem("sto_a1", "abbey", 16, rulings(met, met), rulings(met, met))
	const needs = "Criteria needs the key criteria.check"
	says := func(query, repository, row, how string) {
		t.Helper()
		body := w.page(performance + query + "&open=repository-" + repository)
		w.has("the opened row of "+repository, words(rowsOf(body)["repository-"+repository]), "Checked "+row)
		w.has("the explanation", words(between(body, fmt.Sprintf(`id="how-%d"`, len(figureNames)-1), "</span>")), how)
	}
	w.shows(performance, needs)
	if row := words(w.line(performance+"?open=repository-loft", "repository-loft")); strings.Contains(row, "Checked") {
		t.Errorf("without a check the opened row says %s", row)
	}
	w.sets(checkedBy("gates.reader"))
	w.hides(performance, needs)
	const all = "Stories checked: 2, finished: 4. Criteria checked: 5, could not be told: 1."
	says("?days=7", "loft", "Stories checked: 1, finished: 3. Criteria checked: 3, could not be told: 1.", all)
	says("?days=7", "abbey", "Stories checked: 1, finished: 1. Criteria checked: 2, could not be told: 0.", all)
	says("?days=1", "loft", "Stories checked: 0, finished: 1. Criteria checked: 0, could not be told: 0.", "Stories checked: 1, finished: 2. Criteria checked: 2, could not be told: 0.")
}

func TestTheOpenedRowListsEachCriterionThatIsNotMet(t *testing.T) {
	t.Parallel()
	w := measuring(t, 1, checkedBy("gates.reader"))
	fine := rulings(met, met, met)
	w.poem("sto_first", "loft", 14, rulings(met, notMet, cannotTell), fine)
	w.poem("sto_second", "loft", 15, rulings(notMet, notMet, met), fine)
	w.poem("sto_other", "abbey", 15, rulings(notMet), rulings(met))
	w.create("sto_bug", engine.Created{Title: "The metre limps", Category: "leaf", Tags: []string{"unmet:sto_second/V2"}})
	w.create("sto_apart", engine.Created{Title: "Another matter", Category: "leaf", Tags: []string{"unmet:sto_second/V3", "after:sto_first"}})
	const path = performance + "?days=28&open=repository-loft"
	listed := func(body string) string { return between(body, ">Not met</dt>", "</dd>") }
	list := listed(w.page(path))
	if got, want := words(list), "V1: Title of sto_second <b>V1</b> is not met V2: Title of sto_second <b>V2</b> is not met The metre limps V2: Title of sto_first <b>V2</b> is not met"; got != want {
		t.Errorf("the row lists %q, and not %q", got, want)
	}
	if strings.Contains(list, "<b>V1") {
		t.Error("the words of the reviewer are taken as markup")
	}
	links := regexp.MustCompile(`<a [^>]*href="([^"]*)"[^>]*>([^<]*)</a>`).FindAllStringSubmatch(list, -1)
	if len(links) != 4 {
		t.Errorf("the row has the links %q", links)
	}
	for _, l := range links {
		_, title, named := strings.Cut(l[2], ": ")
		if !named {
			title = l[2]
		}
		if body := w.page(l[1]); !strings.Contains(body, "<h1>"+title+"</h1>") {
			t.Errorf("%s does not open %s", l[1], title)
		}
	}

	w.poem("sto_long", "loft", 16, slices.Repeat(rulings(notMet), 24), slices.Repeat(rulings(met), 24))
	for i := range 26 {
		w.stray(fmt.Sprintf("sto_%02d", i), "leaf", "loft", 17, engine.CausePass)
	}
	older := func(body, label string) string {
		t.Helper()
		links := linksOf(between(between(body, ">"+label+"</dt>", "</dd>"), `<nav class="cut" aria-label="More">`, "</nav>"))
		w.equal("the parts of "+label, textsOf(links), "Older")
		rest, _, _ := strings.Cut(links[0].href, "#")
		return w.page(performance + rest)
	}
	strays := between(w.page(path), ">Did not comply</dt>", "<nav")
	body := older(older(w.page(path), "Did not comply"), "Not met")
	w.equal("the rest", textsOf(linksOf(between(listed(body), "<ul", "</ul>"))), "V2: Title of sto_second", "V2: Title of sto_first")
	if rest := between(body, ">Did not comply</dt>", "<nav"); rest == "" || rest == strays {
		t.Error("the rest of what is not met turns the other list back to its first part")
	}
	if !strings.Contains(body, `aria-current="page">28 days<`) {
		t.Error("the rest is of another period")
	}
}
