package pages_test

import (
	"context"
	"encoding/json"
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

	"github.com/orbelle/satelle/v2/cloud"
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
		if read := ofTheOldRows(asked); len(read) != 0 {
			t.Errorf("the list with %q reads the old rows:\n%v", c.query, read)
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

func TestActiveTheMenuAndTheFactoriesAreReadFromTheLiveRowsAlone(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_5", To: "binned", Made: time.Now()}}
	w.must(w.source.settled(t.Context()))
	w.page(home)
	w.create("sto_6", engine.Created{Title: "Elegy", Tags: []string{"mood:wet"}})
	w.must(w.source.settled(t.Context()))
	reads := func(path string, says ...string) {
		t.Helper()
		w.source.held.items.asked()
		rec := w.get(path, "Cookie", "satelle-sent="+idOf(1))
		if read := ofTheOldRows(w.source.held.items.asked()); len(read) != 0 {
			t.Errorf("%s reads the old rows:\n%v", path, read)
		}
		w.has(path, words(rec.Body.String()), says...)
	}
	menu := []string{"Actions 2", "Stories 6", "mood:wet 2"}
	reads(home, append(menu, "sto_2 Sonnet of dust inking ● scribe @ desk ", "Untouched haiku (sto_5): move to binned waits")...)
	reads(listed, menu...)
	reads("/f/", "Actions 2", "Running 1", "Next 1", "Backlog 2")
	reads("/f/switch?of=fac_1&at=", "2 actions wait")
	for _, change := range []string{
		"UPDATE cloud.states SET menu = 'damaged', numbers = 'damaged' WHERE factory = $1",
		"UPDATE cloud.state_rows SET body = 'damaged' WHERE factory = $1",
	} {
		_, err := w.source.held.conn.Exec(t.Context(), change, w.source.held.of["fac_1"])
		w.must(err)
	}
	for _, path := range []string{home + "workflows", home + "agents", home + "status", listed + "/sto_1"} {
		w.has(path, words(w.page(path)), menu...)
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
	const before = 8
	w := laid(t, crowding)
	w.crowds(0, 100)
	w.create("sto_bare", engine.Created{Title: "Bare", Category: "single"})
	for query, rows := range map[string]int{"category=joint": 100, "category=single": 1} {
		if n := w.statements(listed + "?" + query); n != before {
			t.Errorf("the list with %q takes %d statements, and took %d", query, n, before)
		}
		body := w.page(listed + "?" + query)
		if all := entriesOf(body); len(all) != rows || strings.Contains(body, "shown in short") {
			t.Errorf("the list with %q has %d rows, and not %d in full", query, len(all), rows)
		}
	}
}

func (w *world) empties() {
	w.t.Helper()
	for _, table := range []string{"live_events", "live_items", "live_revisions", "live_schedules", "live_sets", "live"} {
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

func (w *world) event(operation, subject, station string, evidence any) (e ledger.Event) {
	w.t.Helper()
	text, err := json.Marshal(evidence)
	w.must(err)
	return ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: operation, Subject: subject, Station: station, Evidence: string(text)}
}

func (w *world) adds(events ...ledger.Event) {
	for _, e := range events {
		w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], e)
	}
}

func (w *world) changesWhileFilled(events ...ledger.Event) {
	w.t.Helper()
	ctx, parts := w.t.Context(), 0
	w.empties()
	w.source.filling = func() {
		if parts++; parts != 2 {
			return
		}
		w.adds(events...)
		for behind := true; behind; {
			all, err := w.source.Behind(ctx, "", "")
			w.must(err)
			_, err = w.source.held.pages.Round(ctx, onlyStates{w.source}, false)
			w.must(err)
			w.must(w.source.held.conn.QueryRow(ctx, "SELECT sequence < $2 FROM cloud.states WHERE factory = $1", all[0].Factory, int64(all[0].Head)).Scan(&behind))
		}
	}
	w.must(w.source.settled(ctx))
	if parts < 3 {
		w.t.Errorf("the stories were filled in %d parts", parts)
	}
	changed := w.liveRows()
	w.source.filling = nil
	w.empties()
	w.must(w.source.settled(ctx))
	was := strings.Split(changed, "\n")
	for i, row := range strings.Split(w.liveRows(), "\n") {
		if i >= len(was) || was[i] != row {
			w.t.Errorf("a row that was filled while stories changed is not as one that is filled with nothing new:\n%s\n%s", was[min(i, len(was)-1)], row)
		}
	}
}

func TestAStoryThatChangesWhileTheOthersAreFilledIsFilledAgain(t *testing.T) {
	t.Parallel()
	w := storiesOf(t, 150, 150)
	var events []ledger.Event
	for _, id := range []string{"sto_299", "sto_298", "sto_150", "sto_0"} {
		events = append(events, w.event(engine.OpTagged, id, "", map[string][]string{"Added": {"mood:dry"}}))
	}
	ended := w.source.events["fac_1"][2]
	events[1].Operation, events[1].Evidence = ended.Operation, ended.Evidence
	w.changesWhileFilled(events...)
}

func TestAStoryThatAnEventOfAnotherChangesWhileTheyAreFilledIsFilledAgain(t *testing.T) {
	t.Parallel()
	const open, other, ended = "sto_250", "sto_251", 250
	w := storiesOf(t, 3, ended)
	applied := w.source.events["fac_1"][0]
	var tried map[string]any
	w.must(json.Unmarshal([]byte(applied.Evidence), &tried))
	version := tried["Version"].(string)
	tried["Set"].(map[string]any)["Requests"] = engine.Requests{Taken: "shelf"}
	taking, err := json.Marshal(tried)
	w.must(err)
	events := w.source.events["fac_1"]
	events[0].Evidence, w.source.events["fac_1"] = string(taking), nil
	w.adds(events...)
	touched := map[string]string{}
	touch := func(how string) string {
		id := fmt.Sprintf("sto_%d", ended-1-len(touched))
		touched[id] = how
		return id
	}
	story := func(c engine.Created) engine.Created {
		c.Workflow, c.Version, c.Title = "essay", version, "Another"
		return c
	}
	carrying := func(id string) engine.Created {
		return engine.Created{Workflow: "press", Version: version, Queue: "monday", Carries: []engine.Carried{{Item: id}}}
	}
	givenBack, letGo := touch("a task gives it back"), touch("the task that carries it ends")
	w.adds(w.event(engine.OpCreated, "tsk_1", "rolling", carrying(givenBack)), w.event(engine.OpCreated, "tsk_2", "rolling", carrying(letGo)))
	w.must(w.source.settled(t.Context()))
	_, before, err := engine.Fold(w.source.events["fac_1"])
	w.must(err)

	tried["Workflow"], tried["Title"], tried["From"] = "essay", "A trial", touch("a trial comes from it")
	done := func(r engine.Report) engine.Result {
		r.Verdict = engine.Passed
		return engine.Result{Visit: 1, Attempt: 1, Report: r}
	}
	w.changesWhileFilled(
		w.event(engine.OpFinished, "tsk_1", "rolling", done(engine.Report{Back: []engine.Back{{Item: givenBack, Reason: "a blot"}}})),
		w.event(engine.OpEnded, "tsk_2", "rolling", engine.Action{Reason: "over"}),
		w.event(engine.OpTried, "try_1", "idea", tried),
		w.event(engine.OpCreated, "sto_900", "idea", story(engine.Created{From: touch("a story comes from it")})),
		w.event(engine.OpCreated, "sto_901", "idea", story(engine.Created{Takes: &engine.Takes{Requests: []string{touch("a story takes it up")}}})),
		w.event(engine.OpCreated, "tsk_3", "rolling", carrying(touch("a new task carries it"))),
		w.event(engine.OpStarted, open, "idea", engine.Action{Kind: engine.KindCommand, Attempt: 1, Worker: "host 4", Passes: []string{touch("another is started before it")}}),
		w.event(engine.OpFinished, open, "idea", done(engine.Report{Stories: &engine.Given{Open: []string{touch("a step names it as its story")}}})),
		w.event(engine.OpFinished, other, "idea", done(engine.Report{Along: []engine.Along{{Item: touch("a step takes it along")}}})),
	)
	_, whole, err := engine.Fold(w.source.events["fac_1"])
	w.must(err)
	type of struct {
		Carrier    string
		Stories    []string
		From       []string
		PassedOver int
		Queued     bool
	}
	in := func(state engine.State, id string) of {
		it := state.Items[id]
		return of{it.Task, it.Stories, it.From, it.PassedOver, it.Queued != nil}
	}
	for id, how := range touched {
		var got of
		w.must(w.source.held.conn.QueryRow(t.Context(), `SELECT carrier, ARRAY(SELECT jsonb_array_elements_text(coalesce(nullif(state->'Stories', 'null'), '[]'))), ARRAY(SELECT jsonb_array_elements_text(coalesce(nullif(state->'From', 'null'), '[]'))), coalesce((state->>'PassedOver')::integer, 0), state->>'Queued' IS NOT NULL
			FROM cloud.live_items WHERE factory = $1 AND id = $2`, w.source.held.of["fac_1"], id).Scan(&got.Carrier, &got.Stories, &got.From, &got.PassedOver, &got.Queued))
		want := in(whole, id)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("when %s, the row of an ended story says %+v, and the whole ledger %+v", how, got, want)
		}
		if fmt.Sprint(in(before, id)) == fmt.Sprint(want) {
			t.Errorf("when %s, an ended story does not change", how)
		}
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
		for _, path := range []string{home, listed + "/sto_9", "/f/", home + "workflows"} {
			rec := httptest.NewRecorder()
			w.handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "GET", path, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s answers %d:\n%s", when, path, rec.Code, rec.Body)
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
		for _, path := range []string{home, home + "status", home + "workflows", "/f/", "/f/switch?of=fac_1&at="} {
			all = append(all, ofTheFilling.ReplaceAllString(w.page(path), ""))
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
	w.has("before the live rows are filled", words(partly[5]), "Stories 150", "mood:wet 150")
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
	after := lists()
	_, err := w.source.held.conn.Exec(t.Context(), "UPDATE cloud.live SET turned = NULL, turned_to = NULL WHERE factory = $1", w.source.held.of["fac_1"])
	w.must(err)
	w.source.held.items.asked()
	lacking := lists()
	if read := ofTheOldRows(w.source.held.items.asked()); len(read) == 0 {
		t.Error("while the rows of the release before lack what the menu needs, the old rows are not read")
	}
	for i, want := range filled {
		for when, got := range map[string]string{"with nothing filled": before[i], "half filled": partly[i], "filled again": after[i], "filled by the release before": lacking[i]} {
			if got != want {
				t.Errorf("page %d is not the same %s:\n%s\n%s", i, when, got, want)
			}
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
	if a, err = w.answers().Releases(t.Context(), "fac_1", 1, 1, 1); err != nil || !strings.Contains(a.Behind, "no ink") || strings.Contains(a.Behind, "blot") {
		t.Errorf("the queues and their tasks from the live rows say that they are behind so: %q %v", a.Behind, err)
	}
	for _, statement := range []string{"SELECT v, count(*)", "SELECT count(*), count(*) FILTER", "SELECT v, n, id,"} {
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

func TestWhatTheRowsOfTheReleaseBeforeLackIsFilledWithoutAReplay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	limit := lacking()
	limit.Kind = engine.KindLimit
	becomes := func() (limited uint64) {
		w.finds(lacking("sto_1"))
		w.finds(limit)
		return uint64(len(w.source.events["fac_1"]))
	}
	first := becomes()
	w.must(w.source.settled(t.Context()))
	row := w.rowAt(noQuill)
	w.clears("ann", row)
	factory := w.source.held.of["fac_1"]
	exec := func(do string, args ...any) {
		t.Helper()
		_, err := w.source.held.conn.Exec(t.Context(), do, append([]any{factory}, args...)...)
		w.must(err)
	}
	turned := func() (to int64, of map[uint64]uint64) {
		t.Helper()
		w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT turned_to, turned FROM cloud.live WHERE factory = $1", factory).Scan(&to, &of))
		return to, of
	}
	written := func() (at string) {
		t.Helper()
		w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT string_agg(xmin::text || ' ' || ctid::text, ',' ORDER BY id) FROM cloud.live_items WHERE factory = $1", factory).Scan(&at))
		return at
	}
	fills := func(when string, at uint64) {
		t.Helper()
		items, folded := written(), w.source.read
		w.must(w.source.settled(t.Context()))
		to, of := turned()
		if want := map[uint64]uint64{w.numberOf(noQuill): at}; to != int64(len(w.source.events["fac_1"])) || !maps.Equal(of, want) {
			t.Errorf("%s the rows say up to event %d of %d that kinds changed at %v and not at %v", when, to, len(w.source.events["fac_1"]), of, want)
		}
		if now := written(); now != items {
			t.Errorf("%s the filling wrote rows of items: %s and before %s", when, now, items)
		}
		if w.source.read != folded {
			t.Errorf("%s the filling worked %d events in", when, w.source.read-folded)
		}
	}
	exec("UPDATE cloud.live SET turned = NULL, turned_to = NULL WHERE factory = $1")
	fills("after the release before filled them", first)
	w.sees("after the filling", false, row, "ann")

	to, of := turned()
	again := becomes()
	w.must(w.source.settled(t.Context()))
	exec("UPDATE cloud.live SET turned = $2, turned_to = $3 WHERE factory = $1", of, to)
	w.sees("once it became a limit again, and before the rows say so", true, row, "ann")
	fills("after the release before stored events", again)
	w.sees("once the rows say so", true, row, "ann")
}

type unnaming struct {
	*source
	asked chan struct{}
}

func (u unnaming) Unname(context.Context) error {
	u.asked <- struct{}{}
	return nil
}

func TestTheServerTakesTheNamesOfFilesOfTheReleaseBeforeAwayWhenItStarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx, stop := context.WithCancel(t.Context())
	of, ended := unnaming{w.source, make(chan struct{}, 1)}, make(chan struct{})
	go func() {
		defer close(ended)
		w.source.held.pages.Run(ctx, of, func(error) {})
	}()
	select {
	case <-of.asked:
	case <-time.After(testutil.Patience):
		t.Error("it did not begin with them")
	}
	stop()
	<-ended
}
