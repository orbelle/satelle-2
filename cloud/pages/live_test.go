package pages_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func storiesOf(t *testing.T, open, ended int) *world {
	t.Helper()
	w := newWorld(t)
	applied := len(w.source.events["fac_1"])
	w.create("sto_1", engine.Created{Title: "Ode NUMBER", Text: "It pours.", Category: "verse", Tags: []string{"mood:wet"}})
	born := len(w.source.events["fac_1"])
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	all := w.source.events["fac_1"]
	var events []ledger.Event
	began := time.Now().Add(-time.Duration(ended+3*24*60) * time.Minute)
	for _, e := range all[:applied] {
		e.At = began.UTC().Format(time.RFC3339Nano)
		events = ledger.Append(events, e)
	}
	add := func(n int, life []ledger.Event) {
		for _, e := range life {
			e.At = began.Add(time.Duration(n) * time.Minute).UTC().Format(time.RFC3339Nano)
			e.Subject, e.Evidence = fmt.Sprintf("sto_%d", n), strings.Replace(e.Evidence, "NUMBER", fmt.Sprintf("n%d.", n), 1)
			events = ledger.Append(events, e)
		}
	}
	for n := range ended {
		add(n, all[applied:])
	}
	for n := range open {
		add(ended+n, all[applied:born])
	}
	w.source.events["fac_1"] = events
	w.must(w.source.settled(t.Context()))
	w.must(w.source.settled(t.Context()))
	return w
}

func ofTheOldRows(statements []string) map[string]int {
	read := map[string]int{}
	for _, s := range statements {
		if strings.Contains(s, "cloud.state") {
			read[s]++
		}
	}
	return read
}

func TestTheListOfStoriesIsReadFromTheLiveRowsAlone(t *testing.T) {
	t.Parallel()
	const some = 250
	w := storiesOf(t, some, some)
	events := w.source.events["fac_1"]
	tagged := events[len(events)-1]
	tagged.Operation, tagged.Subject, tagged.Evidence = engine.OpTagged, "sto_0", `{"Added":["mood:dry"]}`
	w.source.events["fac_1"] = ledger.Append(events, tagged)
	w.must(w.source.settled(t.Context()))
	w.page(listed)
	for _, change := range []string{
		"DELETE FROM cloud.state_items WHERE factory = $1 AND NOT held",
		"DELETE FROM cloud.live_items WHERE factory = $1 AND id BETWEEN 'sto_260' AND 'sto_269'",
		"UPDATE cloud.live_items SET category = 'prose', title = 'Tale of ' || id, words = 'tale of ' || id WHERE factory = $1 AND id BETWEEN 'sto_300' AND 'sto_319'",
	} {
		_, err := w.source.held.conn.Exec(t.Context(), change, w.source.held.of["fac_1"])
		w.must(err)
	}
	w.page(home + "workflows")
	w.source.held.items.asked()
	w.page(home + "workflows")
	menu := ofTheOldRows(w.source.held.items.asked())
	last := func(from, n int) (all []string) {
		for i := range n {
			all = append(all, fmt.Sprintf("sto_%d", from-i))
		}
		return all
	}
	for _, c := range []struct {
		query, all string
		first      []string
	}{
		{"", "All 240", nil},
		{"ended=1", "All 490", nil},
		{"ended=1&page=4", "All 490", last(some-1-60, 100)},
		{"ended=1&page=5", "All 490", last(some-1-160, 90)},
		{"ended=1&q=n7.", "All 1", []string{"sto_7"}},
		{"ended=1&step=binned", "All 250", last(some-1, 100)},
		{"ended=1&tag=mood:dry", "All 1", []string{"sto_0"}},
		{"q=n499.", "All 1", []string{"sto_499"}},
		{"q=pours&page=3", "All 220", nil},
		{"q=tale", "All 20", nil},
		{"q=n310.", "All 0", []string{}},
		{"category=prose", "All 20", nil},
		{"category=verse", "All 220", nil},
	} {
		w.source.held.items.asked()
		body := w.page(listed + "?" + c.query)
		asked := w.source.held.items.asked()
		if read := ofTheOldRows(asked); !maps.Equal(read, menu) {
			t.Errorf("the list with %q reads of the old rows other than the menu of any page:\n%v\nand not\n%v", c.query, read, menu)
		}
		got := entriesOf(body)
		if c.first != nil && !slices.Equal(got, c.first) || c.first == nil && len(got) == 0 || len(got) > 100 {
			t.Errorf("the list with %q shows %d stories: %q", c.query, len(got), got)
		}
		if text := words(body); !strings.Contains(text, c.all) {
			t.Errorf("the list with %q does not say %q:\n%s", c.query, c.all, text)
		}
	}
}

func TestAPageOfTheListTakesAsManyStatementsHoweverManyStoriesThereAre(t *testing.T) {
	t.Parallel()
	took := map[string]int{}
	for _, stories := range []int{2000, 20000} {
		w := storiesOf(t, 60, stories-60)
		for _, query := range []string{"", "ended=1", "ended=1&page=3", "ended=1&q=" + url.QueryEscape("mood:wet"), "ended=1&step=binned", "ended=1&item=s-sto_9"} {
			w.source.held.items.asked()
			w.page(listed + "?" + query)
			n := len(w.source.held.items.asked())
			if was := took[query]; was != 0 && was != n {
				t.Errorf("the list with %q takes %d statements with %d stories, and %d with a tenth", query, n, stories, was)
			}
			took[query] = n
		}
	}
	t.Logf("%v", took)
}

func (w *world) empties() {
	w.t.Helper()
	for _, table := range []string{"live_items", "live_revisions", "live_schedules", "live_sets", "live"} {
		_, err := w.source.held.conn.Exec(w.t.Context(), "DELETE FROM cloud."+table+" WHERE factory = $1", w.source.held.of["fac_1"])
		w.must(err)
	}
}

func (w *world) liveRows() (all string) {
	w.t.Helper()
	w.must(w.source.held.conn.QueryRow(w.t.Context(), `SELECT (SELECT (to_jsonb(l) - '{filled,at}'::text[])::text FROM cloud.live l WHERE factory = $1) || E'\n' ||
		(SELECT string_agg((to_jsonb(i) - 'event')::text, E'\n' ORDER BY place) FROM cloud.live_items i WHERE factory = $1)`, w.source.held.of["fac_1"]).Scan(&all))
	return all
}

func TestAStoryThatChangesWhileTheOthersAreFilledIsFilledAgain(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 150, 150)
	w.empties()
	parts := 0
	w.source.filling = func() {
		if parts++; parts != 2 {
			return
		}
		for i, id := range []string{"sto_299", "sto_298", "sto_150", "sto_0"} {
			e := ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: engine.OpTagged, Subject: id, Evidence: `{"Added":["mood:dry"]}`}
			if i == 1 {
				ended := w.source.events["fac_1"][2]
				e.Operation, e.Evidence = ended.Operation, ended.Evidence
			}
			w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], e)
		}
		for behind := true; behind; {
			all, err := w.source.Behind(t.Context(), "", "")
			w.must(err)
			_, err = w.source.held.pages.Round(t.Context(), onlyStates{w.source}, false)
			w.must(err)
			err = w.source.held.conn.QueryRow(t.Context(), "SELECT sequence < $2 FROM cloud.states WHERE factory = $1", all[0].Factory, int64(all[0].Head)).Scan(&behind)
			w.must(err)
		}
	}
	w.must(w.source.settled(t.Context()))
	if parts < 4 {
		t.Errorf("the stories were filled in %d parts", parts)
	}
	changed := w.liveRows()
	w.source.filling = nil
	w.empties()
	w.must(w.source.settled(t.Context()))
	if still := w.liveRows(); changed != still {
		t.Errorf("rows that were filled while stories changed are\n%s\nand those that were filled with nothing new\n%s", changed, still)
	}
}

func TestEachPageAndAWholeFillingEndWithOneConnection(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 60, 190)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.Patience)
	defer cancel()
	const others = 5
	for range others {
		o, err := w.source.held.server.StateOf(ctx, w.source.held.of["fac_1"], "")
		w.must(err)
		defer o.Close()
	}
	opens := func(when string) {
		for _, query := range []string{"", "?ended=1&page=2", "?ended=1&q=n7", "?ended=1&item=s-sto_9", "?tag=mood:wet"} {
			rec := httptest.NewRecorder()
			w.handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "GET", listed+query, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("%s the list with %q answers %d:\n%s", when, query, rec.Code, rec.Body)
			}
		}
		if _, err := w.answers().Stories(ctx, "fac_1", pages.Filter{Ended: true}, 1); err != nil {
			t.Errorf("%s the stories of an AI client: %v", when, err)
		}
		if _, err := w.answers().Releases(ctx, "fac_1", 1, 1, 1); err != nil {
			t.Errorf("%s the releases of an AI client: %v", when, err)
		}
	}
	w.empties()
	_, err := w.source.held.pages.Round(ctx, w.source, false)
	w.must(err)
	opens("with filled rows")
	tagged := w.source.events["fac_1"][len(w.source.events["fac_1"])-1]
	tagged.Operation, tagged.Subject, tagged.Evidence = engine.OpTagged, "sto_0", `{"Added":["mood:dry"]}`
	w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], tagged)
	opens("with an event that the release before stored")

	w.empties()
	var wait sync.WaitGroup
	wait.Go(func() {
		_, err := w.source.held.pages.Round(ctx, w.source, true)
		if err != nil {
			t.Errorf("a filling beside 20 lists: %v", err)
		}
	})
	for range 20 {
		wait.Go(func() {
			rec := httptest.NewRecorder()
			w.handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "GET", listed+"?ended=1", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("one of 20 lists at once answers %d:\n%s", rec.Code, rec.Body)
			}
		})
	}
	wait.Wait()
}

func TestTheListStaysAsItWasUntilItsLiveRowsAreFilled(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 150, 150)
	lists := func() (all []string) {
		for _, query := range []string{"", "ended=1", "ended=1&page=3", "ended=1&q=n7", "tag=mood:wet"} {
			all = append(all, ofTheFilling.ReplaceAllString(w.page(listed+"?"+query), ""))
		}
		return all
	}
	rows := func() (some int, filled bool) {
		t.Helper()
		w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM cloud.live_items WHERE factory = $1), coalesce((SELECT filled IS NOT NULL FROM cloud.live WHERE factory = $1), false)", w.source.held.of["fac_1"]).Scan(&some, &filled))
		return some, filled
	}
	filled := lists()
	w.empties()
	w.source.unfilled = true
	before := lists()
	w.source.breaks = errors.New("the program ended")
	if _, err := w.source.held.pages.Round(t.Context(), w.source, false); !errors.Is(err, w.source.breaks) {
		t.Fatalf("the filling ended with %v", err)
	}
	if some, all := rows(); some != 100 || all {
		t.Fatalf("after its first part the filling wrote %d stories, and is at its end: %t", some, all)
	}
	partly := lists()
	w.source.breaks, w.source.read = nil, 0
	w.source.held.items.asked()
	w.must(w.source.settled(t.Context()))
	read := w.source.held.items.events
	if some, all := rows(); some != 300 || !all {
		t.Errorf("a filling that began again wrote %d stories, and is at its end: %t", some, all)
	}
	if w.source.read != 0 {
		t.Errorf("the filling worked %d events of the ledger in", w.source.read)
	}
	if all := len(w.source.events["fac_1"]); read == 0 || read > all/10 {
		t.Errorf("the filling read %d rows of a ledger of %d events, in which no story has a revision", read, all)
	}
	w.source.unfilled = false
	for i, after := range lists() {
		if before[i] != partly[i] || partly[i] != filled[i] || filled[i] != after {
			t.Errorf("list %d changes with the filling:\n%s\n%s\n%s\n%s", i, before[i], partly[i], filled[i], after)
		}
	}
}

func TestAnAIClientIsAnsweredFromTheLiveRowsAsTheListIs(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 3, 3)
	w.page(listed)
	late, client := w.source.events["fac_1"][1], w.answers()
	late.Subject = "sto_8"
	w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], late)
	if a, err := client.Stories(t.Context(), "fac_1", pages.Filter{}, 1); err != nil || a.Behind != "" || len(a.Data.(pages.StoriesAnswer).Items) != 4 {
		t.Errorf("after an event that the release before stored the answer is %+v %v", a, err)
	}
	last := len(w.source.events["fac_1"])
	born := w.source.events["fac_1"][1]
	born.Subject = "sto_9"
	w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], born)
	id := w.source.held.of["fac_1"]
	_, err := w.source.held.conn.Exec(t.Context(), "UPDATE cloud.states SET stopped = $2, fault = 'a blot' WHERE factory = $1", id, last+1)
	w.must(err)
	_, err = w.source.held.conn.Exec(t.Context(), "UPDATE cloud.live_items SET stopped = 2, fault = 'no ink', program = '' WHERE factory = $1 AND id = 'sto_3'", id)
	w.must(err)
	asks := func() (pages.Answer, error) {
		return w.answers().Stories(t.Context(), "fac_1", pages.Filter{}, 1)
	}
	a, err := asks()
	w.must(err)
	if !strings.Contains(a.Behind, "since event 2") || !strings.Contains(a.Behind, "no ink") || strings.Contains(a.Behind, "blot") {
		t.Errorf("the answer from the live rows says that it is behind so: %q", a.Behind)
	}
	now := map[string]string{}
	for _, r := range a.Data.(pages.StoriesAnswer).Items {
		now[r.Story] = r.Now
	}
	if len(now) != 5 || now["sto_9"] == "" || now["sto_9"] != now["sto_4"] {
		t.Errorf("the story that only the live rows have does not say what goes on with it, as the others do: %q", now)
	}
	if a, err = w.answers().Releases(t.Context(), "fac_1", 1, 1, 1); err != nil || !strings.Contains(a.Behind, "no ink") || !strings.Contains(a.Behind, "blot") {
		t.Errorf("an answer from both says that it is behind so: %q %v", a.Behind, err)
	}
	for _, statement := range []string{"SELECT v, count(*)", "SELECT count(*), count(*) FILTER", "SELECT v, n, id FROM"} {
		w.source.held.items.refuses = statement
		if a, err := asks(); err == nil {
			t.Errorf("without what %q reads the answer is %+v", statement, a)
		}
		if rec := w.get(listed); rec.Code != http.StatusInternalServerError {
			t.Errorf("without what %q reads the list answers %d", statement, rec.Code)
		}
	}
}

func TestAListWhoseLiveRowsCannotBeReadAnswersWithTheFault(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 3, 3)
	w.page(listed)
	_, err := w.source.held.conn.Exec(t.Context(), `UPDATE cloud.live_items SET state = '{"Visit": "none"}' WHERE factory = $1`, w.source.held.of["fac_1"])
	w.must(err)
	for _, path := range []string{listed, listed + "?ended=1", listed + "?view=backlog"} {
		if rec := w.get(path); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s answers %d:\n%s", path, rec.Code, rec.Body)
		}
	}
}
