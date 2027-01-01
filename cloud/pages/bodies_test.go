package pages_test

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

var subjectIn = regexp.MustCompile(`^\{.*?"Subject":"([^"]*)"`)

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
			for _, row := range sent.Take() {
				for _, column := range row {
					if m := subjectIn.FindSubmatch(column); m != nil {
						found[string(m[1])]++
					}
				}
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
