package pages_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

var subjectIn = regexp.MustCompile(`^\{.*?"Subject":"([^"]*)"`)

func subjects(sent *cloudtest.Sent) (all []string) {
	for _, row := range sent.Take() {
		for _, column := range row {
			if m := subjectIn.FindSubmatch(column); m != nil {
				all = append(all, string(m[1]))
			}
		}
	}
	return all
}

func storiesIn(subjects []string) (stories, atOnce int) {
	first, last := map[string]int{}, map[string]int{}
	for i, of := range subjects {
		if !strings.HasPrefix(of, "sto_") {
			continue
		}
		if _, seen := first[of]; !seen {
			first[of] = i
		}
		last[of] = i
	}
	for _, at := range first {
		open := 0
		for of := range first {
			if first[of] <= at && at <= last[of] {
				open++
			}
		}
		atOnce = max(atOnce, open)
	}
	return len(first), atOnce
}

func printing(t *testing.T, n int) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
		set.Groups = []engine.Group{{Name: "Fold", Steps: []string{"pile"}}}
		set.Workflows["leaf"] = engine.Workflow{Name: "leaf", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "printed"}, "printed": {End: true}}}
		set.Rules.Rule = []engine.Rule{{Category: "leaf", Workflow: "leaf"}}
	})
	time.Sleep(50 * time.Hour)
	var ids []string
	for i := range n {
		ids = append(ids, fmt.Sprintf("sto_%02d", i))
		w.create(ids[i], engine.Created{Title: "Leaf", Category: "leaf"})
	}
	time.Sleep(time.Hour)
	var folds []engine.Action
	for _, id := range ids {
		folds = append(folds, w.start(id))
	}
	time.Sleep(time.Hour)
	for _, fold := range folds {
		w.finish(fold, engine.Passed, "", machine)
	}
	for _, id := range ids {
		w.start(id)
	}
	return w
}

func (w *world) watched() *cloudtest.Sent {
	w.t.Helper()
	w.must(w.source.settled(w.t.Context()))
	w.t.Cleanup(func() { time.Sleep(time.Hour) })
	address, sent := cloudtest.Rows(w.t, database.Server)
	w.source.reopens(w.t, address)
	return sent
}

func TestAPageOfFiguresLeavesOutUnfilledStoriesAndSaysThatTheyAreStillBeingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := printing(t, 28)
		sent := w.watched()
		const status, period = home + "status", performance + "?days=1"
		const repository = performance + "/repository-Scriptorium?days=1"
		paths := []string{plants, status, period, repository}
		load := func(body string) string { return words(between(body, "<h2>Load</h2>", "</section>")) }
		throughput := func(body string) string {
			for _, m := range aFigure.FindAllStringSubmatch(body, -1) {
				if m[1] == "Throughput" {
					return words(m[2])
				}
			}
			return ""
		}
		says := func(body, path string) string {
			switch path {
			case plants:
				return load(body)
			case period:
				return throughput(body)
			case repository:
				return regexp.MustCompile(`Finished \d+`).FindString(words(body))
			}
			return ""
		}
		whole := map[string]string{}
		for _, path := range paths {
			whole[path] = ofTheFilling.ReplaceAllString(w.page(path), "")
		}
		for path, want := range map[string]string{plants: "Now 24 h Average Max Fold 0 ", period: "28 ↑ better, was 0", repository: "Finished 28"} {
			if got := says(whole[path], path); !strings.HasPrefix(got, want) || path == plants && !strings.HasSuffix(got, " 28") {
				t.Fatalf("filled, %s says %q", path, got)
			}
		}
		w.newestLack(24)
		subjects(sent)
		for _, path := range paths {
			body := w.page(path)
			if stories, _ := storiesIn(subjects(sent)); stories != 0 {
				t.Errorf("%s reads the events of %d stories", path, stories)
			}
			if said := strings.Contains(words(body), stillRead); said == (path == status) {
				t.Errorf("%s says that stories are still being read: %v", path, said)
			}
			got := says(body, path)
			if ok := map[string]bool{plants: strings.HasSuffix(got, " 4 "+stillRead), status: true, period: got == "4", repository: got == "Finished 4"}[path]; !ok {
				t.Errorf("%s says %q of the four stories that are filled", path, got)
			}
		}
		w.must(w.source.settled(t.Context()))
		for _, path := range paths {
			if got := ofTheFilling.ReplaceAllString(w.page(path), ""); got != whole[path] || strings.Contains(got, stillRead) {
				t.Errorf("after the filling %s says\n%s", path, apart(whole[path], got))
			}
		}
	})
}

func TestTheOverviewIsTheSameBeforeAndAfterTheFillingAndReadsNoHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := printing(t, 24)
		w.create("sto_open", engine.Created{Title: "A leaf to fold", Category: "leaf"})
		sent := w.watched()
		overview := func() string {
			t.Helper()
			a, err := w.handler.(*pages.Pages).Overview(t.Context(), "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
			w.must(err)
			if o := a.Data.(pages.OverviewAnswer); len(o.Groups.Items) != 1 || o.Groups.Items[0].Items != 1 {
				t.Errorf("the groups are %+v", o.Groups)
			}
			data, err := json.Marshal(a)
			w.must(err)
			return string(data)
		}
		w.lacks()
		subjects(sent)
		before := overview()
		if read := slices.DeleteFunc(subjects(sent), func(of string) bool { return !strings.HasPrefix(of, "sto_") || of == "sto_open" }); len(read) != 0 {
			t.Errorf("the overview reads events of %v, which have ended", read)
		}
		w.must(w.source.settled(t.Context()))
		if after := overview(); after != before {
			t.Errorf("the overview changes with the filling:\n%s", apart(before, after))
		}
	})
}

func TestThePageOfAStoryReadsNoTextAndNoRevisionOfAnotherOpenStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 5 {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, engine.Created{Title: "Ode", Text: "the words of " + id + " end"})
		w.must(w.book.Revise(id, engine.Revision{ID: fmt.Sprintf("rev-%d", i), Base: "base", Change: fmt.Sprintf("change-%d", i), Paths: []string{"the path of " + id + " end"}, Files: []engine.FileChange{{To: "the path of " + id + " end", Patch: "+the patch of " + id + " end"}}}, patron))
	}
	w.must(w.source.settled(t.Context()))
	address, sent := cloudtest.Rows(t, database.Server)
	w.source.reopens(t, address)
	w.page(listed)
	sent.Take()
	for i := range 5 {
		id := fmt.Sprintf("sto_%d", i)
		w.page(listed + "/" + id)
		rows := sent.Take()
		for j := range 5 {
			of := fmt.Sprintf("sto_%d", j)
			for _, what := range []string{"the words of ", "the patch of ", "the path of "} {
				came := false
				for _, row := range rows {
					for _, column := range row {
						came = came || bytes.Contains(column, []byte(what+of+" end"))
					}
				}
				if came != (of == id) {
					t.Errorf("the page of %s reads %s%s: %v", id, what, of, came)
				}
			}
		}
	}
}

func TestAPageReadsTheNamesOfFilesOnlyOfStoriesWhoseGatesGoByThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		worthy := set.Gates["worthy"]
		worthy.When.Paths = []string{"nave/**"}
		set.Gates["worthy"] = worthy
		set.Workflows["leaf"] = engine.Workflow{Name: "leaf", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "printed"}, "printed": {End: true}}}
		set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "leaf", Workflow: "leaf"})
	})
	files := map[string]string{"sto_leaf": "nave/leaf", "sto_nave": "nave/arch", "sto_yard": "yard/gate"}
	for _, id := range slices.Sorted(maps.Keys(files)) {
		w.create(id, engine.Created{Title: "Ode", Category: map[bool]string{true: "leaf"}[id == "sto_leaf"]})
		w.must(w.book.Revise(id, engine.Revision{ID: "rev-2", Base: "base", Change: "change", Paths: []string{files[id]}, Files: []engine.FileChange{{Patch: "+"}}}, patron))
	}
	w.must(w.source.settled(t.Context()))
	address, sent := cloudtest.Rows(t, database.Server)
	w.source.reopens(t, address)
	for _, when := range []string{"just after a start", "later"} {
		sent.Take()
		w.page(anew(listed))
		rows := fmt.Sprintf("%s", sent.Take())
		for id, file := range files {
			if came := strings.Contains(rows, file); came != (id != "sto_leaf") {
				t.Errorf("%s the page reads the name of the file of %s: %v", when, id, came)
			}
		}
		for id, want := range map[string]bool{"sto_nave": true, "sto_yard": false} {
			if got := strings.Contains(words(w.viewed(listed, id)), "waits for gate worthy"); got != want {
				t.Errorf("%s %s waits for the gate that goes by files: %v\n%s", when, id, got, words(w.viewed(listed, id)))
			}
		}
	}
}

func TestAPageWorksOutOnlyTheUnfilledRowThatItShowsAndTheFillingReadsOnlyTheEventsOfThose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.must(w.source.settled(t.Context()))
		whole := map[string]string{}
		paths := []string{listed + "/sto_1", listed + "/sto_2"}
		menu := map[string]map[string]int{}
		t.Cleanup(func() { time.Sleep(time.Hour) })
		address, sent := cloudtest.Rows(t, database.Server)
		about := func() map[string]int {
			found := map[string]int{}
			for _, of := range subjects(sent) {
				found[of]++
			}
			return found
		}
		w.source.reopens(t, address)
		w.page(listed)
		about()
		for _, path := range paths {
			whole[path] = ofTheFilling.ReplaceAllString(w.page(path), "")
			menu[path] = about()
		}
		factory := w.source.held.of["fac_1"]
		_, err := w.source.held.conn.Exec(t.Context(), "UPDATE cloud.live_items SET (tale, visited, stood, checked, breached, talks, written_by) = (NULL, NULL, NULL, NULL, NULL, NULL, 45) WHERE factory = $1 AND id IN ('sto_1', 'sto_2')", factory)
		w.must(err)
		w.source.rises()
		replayed := func() (at string) {
			t.Helper()
			w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT filled::text || coalesce((SELECT began::text FROM cloud.replays WHERE factory = $1), '') FROM cloud.live WHERE factory = $1", factory).Scan(&at))
			return at
		}
		for i, path := range paths {
			if got := ofTheFilling.ReplaceAllString(w.page(path), ""); got != whole[path] {
				t.Errorf("before its row is filled %s says\n%s", path, apart(whole[path], got))
			}
			if read, own, other := about(), fmt.Sprintf("sto_%d", i+1), fmt.Sprintf("sto_%d", 2-i); read[own] == 0 || read[other] != menu[path][other] {
				t.Errorf("before the rows are filled %s reads events of %v, and after it of %v", path, read, menu[path])
			}
		}
		before := replayed()
		w.must(w.source.settled(t.Context()))
		read, events, sets := about(), map[string]int{}, []string{""}
		for _, e := range w.source.events["fac_1"] {
			if events[e.Subject]++; e.Operation == engine.OpApplied {
				sets = append(sets, e.Subject)
			}
		}
		for _, id := range []string{"sto_1", "sto_2"} {
			if read[id] != events[id] {
				t.Errorf("the filling reads %d events of %s, which has %d", read[id], id, events[id])
			}
			delete(read, id)
		}
		maps.DeleteFunc(read, func(of string, _ int) bool { return slices.Contains(sets, of) })
		if len(read) != 0 {
			t.Errorf("the filling reads events of %v, whose rows lack nothing", read)
		}
		if now := replayed(); now != before {
			t.Errorf("the filling was a replay: %s and before %s", now, before)
		}
		var lacking int
		if w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT count(*) FROM cloud.live_items WHERE factory = $1 AND (tale IS NULL OR written_by < 46)", factory).Scan(&lacking)); lacking != 0 {
			t.Errorf("%d rows are not filled", lacking)
		}
	})
}
