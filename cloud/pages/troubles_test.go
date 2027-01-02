package pages_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func working(id int64, name string) cloud.Host {
	return cloud.Host{ID: id, Machine: name, Prime: id == 4, Serves: true, Seen: time.Now(), Offer: offers("2.3.32", "0123abcd", 12, 12, "")}
}

func limited(fallback string, at time.Time) []cloud.Agent {
	crew := []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: fallback, State: cloud.AtLimit, Until: at}}
	if fallback != "" {
		crew = append(crew, cloud.Agent{Name: fallback, Program: "quill", Model: "goose", State: cloud.Working})
	}
	return crew
}

const (
	noServe  = "away-5"
	atLimit  = "limit-scribe quill goose"
	noQuill  = "lacks-tool quill"
	shortage = "room"
)

func away() engine.Trouble {
	return engine.Trouble{Key: noServe, Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: "nut: not serving", Follows: "Takes no work, it goes on at home", Reason: "its serve does not run", Machines: []string{"nut (host 5)"}}
}

func spent() engine.Trouble {
	return engine.Trouble{Key: atLimit, Kind: engine.KindLimit, For: engine.ForNobody, Title: "scribe: at its limit", Follows: "The fallback spare takes over", Reason: "enough for this week", Until: time.Now().UTC().Add(time.Hour), Machines: []string{"home (host 4)"}}
}

func lacking(items ...string) engine.Trouble {
	return engine.Trouble{Key: noQuill, Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Follows: "No machine can do the work that needs it", Reason: "home: it is not installed", Machines: []string{"home (host 4)"}, Items: items}
}

func (w *world) finds(found ...engine.Trouble) {
	w.t.Helper()
	w.must(w.book.Troubled(found, func(engine.Trouble) bool { return false }, machine))
}

func (w *world) numberOf(key string) (number uint64) {
	w.t.Helper()
	w.book.View(func(_ engine.Applied, state engine.State) {
		for _, t := range state.Troubles {
			if t.Key == key {
				number = t.ID
			}
		}
	})
	if number == 0 {
		w.t.Fatalf("the ledger has no open %s", key)
	}
	return number
}

func inBar(body string) string { return between(body, `<input type="search" name="q" value="`, `"`) }

func (w *world) rowAt(key string) string { return troubleRow(w.numberOf(key)) }

func (w *world) pageOf(person, path string) string {
	w.t.Helper()
	rec := w.get(path, "Person", person)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%s of %s answers %d: %s", path, person, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func (w *world) clears(person, row string) (left string) {
	w.t.Helper()
	view := w.viewAs(person, home, row)
	action, event := html.UnescapeString(between(view, `<form class="filters" method="post" action="`, `"`)), between(view, `name="event" value="`, `"`)
	if event == "" || !strings.Contains(view, ">Clear</button>") {
		w.t.Fatalf("%s cannot clear %s: %s", person, row, view)
	}
	r := httptest.NewRequest("POST", action, strings.NewReader(url.Values{"event": {event}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), personKey{}, person)))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != atNow {
		w.t.Fatalf("the clear of %s is answered %d %s: %s", row, rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	return w.pageOf(person, atNow)
}

func (w *world) sees(when string, want bool, row string, people ...string) {
	w.t.Helper()
	for _, person := range people {
		for _, path := range []string{home, needs} {
			if got := slices.Contains(entriesOf(w.pageOf(person, path)), row); got != want {
				w.t.Errorf("%s: %s sees %s on %s: %t", when, person, row, path, got)
			}
		}
	}
}

func TestBlockersAndLimitsStandAmongTheActionsWithTheirNumberAndForWhomTheyAre(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.source.beat(working(4, "home"), working(5, "nut"))
	w.finds(away(), spent(), lacking("sto_waits"))
	want := map[string]string{noServe: "nut: not serving limit orchestrator", atLimit: "scribe: at its limit limit nobody", noQuill: "tool quill: missing blocker orchestrator"}
	for _, path := range []string{home, needs} {
		body := w.page(path)
		for key, says := range want {
			if got := w.ageless(path, rowsOf(body)[w.rowAt(key)]); got != fmt.Sprint(w.numberOf(key), " ", says) {
				t.Errorf("on %s the row of %s says %q, and not %q", path, key, got, says)
			}
		}
		if text := words(body); strings.Contains(text, "Issues") {
			t.Errorf("%s has Issues still: %s", path, text)
		}
	}
	w.equal("the groups of Active", headsOf(w.page(home)), "Actions 6", "Running 1", "Next 2")
	w.shows(needs, "Actions 6")
	view := w.viewed(home, w.rowAt(noQuill))
	for label, says := range map[string]string{"ID": fmt.Sprint(w.numberOf(noQuill)), "Kind": "blocker", "Who": "orchestrator", "What follows": "No machine can do the work that needs it", "Why": "home: it is not installed", "Raised by": "satelle", "Machines": "home", "Stories": "Title of sto_waits"} {
		w.showsField("the opened blocker", view, label, says)
	}
	w.equal("it leads to", hrefs(linksOf(between(view, "<dl", "</dl>"))), home+"machines/machine-4", listed+"/sto_waits")
}

func TestWhatNeedsTheOperatorStandsFirstAndAloneHasTheColourOfAnAlert(t *testing.T) {
	t.Parallel()
	w := layout(t)
	granted := engine.Trouble{Key: "lacks-secret ONE", Kind: engine.KindBlocker, For: engine.ForPerson, Title: "secret ONE: missing", Follows: "No machine can do it", Items: []string{"sto_waits"}}
	w.finds(away(), spent(), lacking("sto_waits"), granted)
	for _, path := range []string{home, needs} {
		body := w.page(path)
		if path == home {
			body = groupOf(body, "Actions")
		}
		rows, keys := rowsOf(body), entriesOf(body)
		var kinds []string
		for _, key := range keys {
			row := rows[key]
			if row == "" {
				row = rows["s-"+key]
			}
			who, kind := whoIn(row), "another"
			for _, of := range []string{"blocker", "limit"} {
				if strings.Contains(between(row, `<span class="standing">`, "</span> "), of) {
					kind = of
				}
			}
			if who == "operator" {
				kind = who
			}
			kinds = append(kinds, kind)
			alarms := regexp.MustCompile(`tone-(waiting|held|bad)|class="[^"]*\bbad\b`).FindAllString(row, -1)
			if want := map[bool]int{true: 1}[who == "operator"]; len(alarms) != want {
				t.Errorf("on %s the row %s of %s has the colours %q", path, key, who, alarms)
			}
		}
		w.equal("the order on "+path, kinds, "operator", "operator", "operator", "blocker", "another", "limit", "limit")
	}
}

func TestAClearedLimitStaysAwayForThatMemberUntilItEndsOrBecomesABlocker(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	limit := lacking()
	limit.Kind = engine.KindLimit
	w.finds(limit)
	row := w.rowAt(noQuill)
	w.clears("ann", row)
	w.sees("once ann cleared it", false, row, "ann")
	w.sees("once ann cleared it", true, row, "bo")
	limit.Title, limit.Machines = "tool quill: gone", []string{"nut (host 5)"}
	w.finds(limit)
	w.sees("with other words and another machine", false, row, "ann")
	w.restart()
	w.sees("after a restart", false, row, "ann")

	blocks := limit
	blocks.Kind, blocks.Items = engine.KindBlocker, []string{"sto_1"}
	w.finds(blocks)
	w.sees("once it is a blocker", true, row, "ann", "bo")
	w.finds(limit)
	w.sees("once it is a limit again", true, row, "ann", "bo")
	w.has("what it became", words(w.viewed(home, row)), "Since then became a blocker 20", "became a limit 20")

	w.clears("ann", row)
	w.sees("once ann cleared it again", false, row, "ann")
	w.finds()
	w.finds(limit)
	if again := w.rowAt(noQuill); again == row {
		t.Errorf("what began again has the number of the one before: %s", again)
	}
	w.sees("once it ended and began again", true, w.rowAt(noQuill), "ann", "bo")
}

func TestABlockerCannotBeCleared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.finds(lacking("sto_1"))
	number, row := w.numberOf(noQuill), w.rowAt(noQuill)
	if view := w.viewed(home, row); strings.Contains(view, ">Clear<") || strings.Contains(view, "<form") {
		t.Errorf("a blocker can be cleared: %s", view)
	}
	w.post(offered{action: fmt.Sprintf("%s/%d/clear", needs, number), fields: url.Values{"event": {fmt.Sprint(number)}}})
	if w.sees("after a clear that no page offers", true, row, "ann"); len(w.source.cleared) != 0 {
		t.Errorf("the clear of a blocker is kept: %v", w.source.cleared)
	}
}

func TestALimitThatBecameABlockerSinceThePageWasShownIsNotCleared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	limit := lacking()
	limit.Kind = engine.KindLimit
	w.finds(limit)
	row := w.rowAt(noQuill)
	shown := w.form(opens(home, row), "Clear")
	w.finds(lacking("sto_1"))
	const stays = "This action stays: it became a blocker after the page was shown."
	rec := w.post(shown)
	to := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(to, fmt.Sprintf("%s/%d?", needs, w.numberOf(noQuill))) {
		t.Fatalf("the clear is answered %d and leads to %q", rec.Code, to)
	}
	w.has("the view after it", words(viewIn(w.page(to))), stays)
	w.sees("after it", true, row, "ann")
	if view := w.opened(row); strings.Contains(view, stays) {
		t.Errorf("the action that is opened later says so still: %s", view)
	}
}

func TestClearedLimitsCanBeShownAgainWithWhoCanMendThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.finds(away(), spent())
	first, second := w.rowAt(noServe), w.rowAt(atLimit)
	if body := w.page(home); strings.Contains(body, "cleared</a>") {
		t.Errorf("with nothing cleared there is a link to it: %s", body)
	}
	w.clears("ann", first)
	w.clears("ann", second)
	for _, path := range []string{home, needs} {
		body := w.page(path)
		w.equal("with all cleared, the rows of "+path, entriesOf(body))
		if !strings.Contains(body, `<a href="?cleared=1">Show 2 cleared</a>`) {
			t.Fatalf("%s has no link to what was cleared: %s", path, body)
		}
		body = w.page(path + "?cleared=1")
		w.equal("the rows with the cleared", entriesOf(body), first, second)
		if !strings.Contains(body, ">Hide cleared</a>") {
			t.Errorf("%s has no link that hides them again", path)
		}
		for row, who := range map[string]string{first: "orchestrator", second: "nobody"} {
			w.has(row, words(rowsOf(body)[row]), "cleared", who)
			if view := w.viewed(path+"?cleared=1", row); strings.Contains(view, ">Clear</button>") {
				t.Errorf("%s can be cleared again: %s", row, view)
			}
		}
	}
	w.equal("the groups", headsOf(w.page(home+"?cleared=1")), "Actions 0", "Running 0", "Next 0")
	b, start := w.browse(home + "?cleared=1")
	if way := entriesOf(b.Click(b.Open(start.URL.Scheme+"://"+start.URL.Host+leadsOf(start.Body)[0]), "←").Body); !slices.Contains(way, second) {
		t.Errorf("the way back from what was cleared leads to %q", way)
	}
}

func TestAnEndedBlockerIsFoundByItsNumberAndShowsWhatTheLedgerHasOfIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	limit := lacking()
	limit.Kind = engine.KindLimit
	w.finds(limit)
	w.finds(lacking("sto_1"))
	number := w.numberOf(noQuill)
	at := fmt.Sprintf("%s/%d", needs, number)
	w.create("sto_2", engine.Created{Title: fmt.Sprintf("What %d and %d were about", number, number+1000)})
	w.finds()
	w.equal("the actions after it ended", entriesOf(w.page(needs)))
	sought := fmt.Sprintf("%s?q=%d", at, number)
	for _, asked := range []string{fmt.Sprint(number), fmt.Sprintf("%%20%d+", number)} {
		if rec := w.get(listed + "?q=" + asked); rec.Code != http.StatusFound || rec.Header().Get("Location") != sought {
			t.Errorf("a search for %q answers %d and leads to %q", asked, rec.Code, rec.Header().Get("Location"))
		}
	}
	if got := inBar(w.page(sought)); got != fmt.Sprint(number) {
		t.Errorf("after the search for %d the bar holds %q", number, got)
	}
	view := viewIn(w.page(at))
	w.has("the ended blocker", words(view), "This action is over, since 20", "Kind blocker", "home: it is not installed", "Raised by satelle", "Since then became a blocker 20", "Ended 20")
	if strings.Contains(view, "<form") {
		t.Errorf("an ended blocker can be cleared: %s", view)
	}
	w.equal("a search for a number that no action has", ids(w.page(listed+fmt.Sprintf("?q=%d", number+1000))), "sto_2")
	if code := w.get(fmt.Sprintf("%s/%d", needs, number+1000)).Code; code != http.StatusNotFound {
		t.Errorf("a number that no action has answers %d", code)
	}
	for _, path := range []string{home, needs, listed, home + "status", home + "machines", at, "/f/"} {
		for _, l := range linksOf(w.page(path)) {
			if strings.Contains(l.href, "/issues") || strings.Contains(l.text, "ssues") {
				t.Errorf("%s leads to the issues: %+v", path, l)
			}
		}
	}
}

func TestTheAddressOfAnIssueLeadsToTheActionThatItBecame(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.finds(spent())
	w.finds(away())
	open := w.numberOf(noServe)
	ago := time.Now().Add(-time.Hour)
	w.source.issues = []cloud.Issue{
		{ID: "iss_00000001", Key: "issue-away-5", Kind: "away", Place: "nut", Words: "not serving", Level: 1, Began: ago},
		{ID: "iss_00000002", Key: "issue-limit-scribe", Kind: "limit", Place: "home", Words: "at its limit", Began: ago},
		{ID: "iss_00000003", Key: "issue-away-5", Kind: "away", Place: "nut", Words: "it was not serving", Level: 1, Began: ago, Ended: ago.Add(time.Minute), Entries: []cloud.IssueEntry{{At: ago, What: cloud.IssueCleared, Who: "bo"}}},
		{ID: "iss_00000004", Key: "issue-room", Kind: "room", Place: "home", Words: "short of room", Level: 1, Began: ago},
	}
	at := func(id string) string { return home + "issues/" + id }
	for path, action := range map[string]uint64{at("iss_00000001"): open, at("iss_00000002"): open - 1, opens(home, "issue-away-5"): open} {
		body := w.page(path)
		if got := words(fieldsOf(viewIn(body))["ID"]); got != fmt.Sprint(action) {
			t.Errorf("%s leads to the action %q, and not to %d: %s", path, got, action, words(body))
		}
	}
	w.has("one whose action ended", words(viewIn(w.page(at("iss_00000002")))), "scribe: at its limit", "This action is over, since 20")
	w.has("one that ended before", words(viewIn(w.page(at("iss_00000003")))), "nut: it was not serving", "This issue is over, since 20", "ID iss_00000003", "cleared by bo", "slows the work", "Ended 20")
	w.has("one that the ledger does not have", words(viewIn(w.page(at("iss_00000004")))), "home: short of room", "work waits for a place")
	if rec := w.get(home + "issues"); rec.Code != http.StatusFound || rec.Header().Get("Location") != needs {
		t.Errorf("the address of the list of ended issues answers %d and leads to %q", rec.Code, rec.Header().Get("Location"))
	}
	for id, way := range map[string][2]string{
		"iss_00000003": {listed, at("iss_00000003")},
		"iss_00000001": {at("iss_00000001"), fmt.Sprintf("%s/%d", needs, open)},
	} {
		from, to := way[0]+"?q="+id, way[1]+"?q="+id
		if rec := w.get(from); rec.Code != http.StatusFound || rec.Header().Get("Location") != to {
			t.Errorf("%s answers %d and leads to %q, and not to %q", from, rec.Code, rec.Header().Get("Location"), to)
		}
		if got := inBar(w.page(to)); got != id {
			t.Errorf("at %s the bar holds %q", to, got)
		}
	}
	for _, unknown := range []string{"iss_00000009", "issue-away-5"} {
		if code := w.get(at(unknown)).Code; code != http.StatusNotFound {
			t.Errorf("%s answers %d", unknown, code)
		}
	}
}

func TestWhileNoMachineIsPrimeTheListSaysWhichMachinesDoNotAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	calls := func(h cloud.Host) cloud.Host {
		h.Prime, h.Gone, h.Seen = false, true, time.Now().Add(-3*time.Hour-4*time.Minute-10*time.Second)
		return h
	}
	first, second, off := calls(working(4, "home")), calls(working(5, "nut")), calls(working(7, "attic"))
	off.Offer = offers("2.3.32", "0123abcd", 2, 12, `,"stops":true`)
	w.finds(away(), spent())
	w.clears("ann", w.rowAt(noServe))
	w.source.beat(first, second, off)
	for _, path := range []string{home, needs} {
		body := w.page(path)
		w.equal("the rows on "+path, entriesOf(body), "machine-4", "machine-5", w.rowAt(atLimit))
		if got, want := words(rowsOf(body)["machine-5"]), "m5 m5: No machine takes work no answer operator 3h 4m"; got != want {
			t.Errorf("on %s the machine says %q, and not %q", path, got, want)
		}
		w.equal("the number", textsOf(viewsOf(body))[1:2], "Actions 2")
	}
	if got := w.itemOf(home, "machine-5"); !strings.HasPrefix(got, home+"machines/machine-5") {
		t.Errorf("the row of the machine leads to %s", got)
	}
	back := second
	back.Prime, back.Gone = true, false
	w.source.beat(first, back, off)
	w.equal("once a machine is prime", entriesOf(w.page(home)), w.rowAt(atLimit))
}

func TestAFailedRunOfAMachineThatLeftAsksForNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	nut, box := cloud.Host{ID: 4, Machine: "nut", Serves: true}, cloud.Host{ID: 7, Machine: "box", Serves: true}
	w.source.beat(nut, box)
	w.apply(func(set *engine.Set) {
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"}}
	})
	w.ends(w.starts("dust", "host 7", "host 4", "host 7")[0], engine.Failed, "", "the broom broke")
	for _, c := range []struct {
		when  string
		hosts []cloud.Host
		want  string
	}{{"while the machine is listed", []cloud.Host{nut, box}, "Actions 1"}, {"once it has left the list", []cloud.Host{nut}, "Actions 0"}, {"when it is back", []cloud.Host{nut, box}, "Actions 1"}} {
		w.source.beat(c.hosts...)
		if got := words(between(w.page(home+"needs"), "<h1>", "</h1>")); got != c.want {
			t.Errorf("%s the page says %q, and not %q", c.when, got, c.want)
		}
	}
}

func question() engine.Call {
	return engine.Call{Kind: engine.CallDecide, Title: "Which quill", Reason: "Two would do", Options: []engine.Option{{Title: "The grey one", Follows: "It is there tomorrow", Recommended: true}, {Title: "The white one", Follows: "It costs more"}}}
}

func TestALimitThatTheOperatorIsAskedAboutNeedsTheOperatorAlsoWhereItWasCleared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.finds(away())
	number, row := w.numberOf(noServe), w.rowAt(noServe)
	shown := w.form(opens(home, row), "Clear")
	w.clears("ann", row)
	w.must(w.book.AskAbout(number, question(), keeper))
	w.sees("while the operator is asked", true, row, "ann", "bo")
	body := w.page(home)
	w.equal("the number", textsOf(viewsOf(body))[1:2], "Actions 1")
	w.equal("who has it", []string{whoIn(rowsOf(body)[row])}, "operator")
	view := w.viewed(home, row)
	w.has("its view", words(view), "Who operator", "Which quill", "Two would do", "1: The grey one recommended It is there tomorrow", fmt.Sprintf("satelle reply %d 1|2|none|back NOTE", number))
	if strings.Contains(view, ">Clear<") {
		t.Errorf("a question to the operator can be cleared: %s", view)
	}
	w.has("the view after a clear", words(viewIn(w.page(w.post(shown).Header().Get("Location")))), "This action stays: the operator was asked about it after the page was shown.")

	w.must(w.book.Reply(number, "1", "by noon", keeper))
	w.sees("after the answer", false, row, "ann")
	w.sees("after the answer", true, row, "bo")
	w.equal("the number after the answer", textsOf(viewsOf(w.pageOf("bo", home)))[1:2], "Actions 0")
	w.equal("who has it after the answer", []string{whoIn(rowsOf(w.pageOf("bo", home))[row])}, "orchestrator")
	w.must(w.book.Resolve(number, "it is on its way", time.Time{}, keeper))
	w.equal("who has it once it is resolved", []string{whoIn(rowsOf(w.pageOf("bo", home))[row])}, "nobody")
	w.finds()
	w.has("the ended action", words(viewIn(w.page(fmt.Sprintf("%s/%d", needs, number)))), "This action is over, since 20", "put a question to the operator: Which quill", "answered 1: The grey one: by noon", "resolved it: it is on its way")
}

func TestAStandstillThatWasPutOffThreeTimesNeedsTheOperatorAlsoWhereItWasCleared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	still := engine.Still{ID: "sto_1", Step: "backlog", Since: time.Now().UTC().Add(-time.Hour), MovedBy: engine.MovedBy{Says: "nothing moves it"}, Nothing: true}
	stands := engine.Trouble{Key: "still-sto_1", Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: "sto_1: nothing moves it", Follows: "next: satelle unhold sto_1", Items: []string{"sto_1"}, Still: []engine.Still{still}}
	w.finds(stands)
	number, row := w.numberOf(stands.Key), w.rowAt(stands.Key)
	shown := w.form(opens(home, row), "Clear")
	w.clears("ann", row)
	until := time.Now().UTC().Add(time.Hour)
	at := until.Format("2006-01-02 15:04") + " UTC"
	for range 2 {
		w.must(w.book.Resolve(number, "no paper", until, conductor))
	}
	w.sees("while it was put off twice", false, row, "ann")
	view := w.viewOfNumber(number)
	w.showsField("the view", view, "Who", "nobody")
	if says := saysIn(view); !strings.HasSuffix(says, "It was answered that it still waits, and it comes back at "+at+" if it still does then.") {
		t.Errorf("one that is closed until a time says %q", says)
	}
	w.must(w.book.Resolve(number, "no ink", until, conductor))
	w.sees("once it was put off three times", true, row, "ann", "bo")
	w.equal("who has it", []string{whoIn(rowsOf(w.page(home))[row])}, "operator")
	view = w.viewOfNumber(number)
	w.has("its view", words(view), fmt.Sprintf("It was put off 3 times, so the operator moves it, ends it or answers it with satelle action resolve %d --until TIME REASON.", number))
	w.inOrder("what was done", words(fieldsOf(view)["What was done"]), "the orchestrator, "+conductor.Name+" answered that it still waits until "+at+": no paper", "it still waits until "+at+", and it went to the operator: no ink")
	if strings.Contains(view, ">Clear<") {
		t.Errorf("one for the operator can be cleared: %s", view)
	}
	w.has("the view after a clear", words(viewIn(w.page(w.post(shown).Header().Get("Location")))), "This action stays: it went to the operator after the page was shown.")
	w.must(w.book.Resolve(number, "it is ordered", until, keeper))
	w.sees("once the operator answered", false, row, "ann")
}

func TestWhatWasRaisedByHandIsInTheListAndEndsOnThePagesOnceItIsResolved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	number, err := w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_1", Wrong: "The shop is closed\nIt opens on Monday", Mends: "another shop"}, 0, keeper)
	w.must(err)
	row := troubleRow(number)
	w.sees("once it is raised", true, row, "ann", "bo")
	w.has("its view", words(w.viewed(home, row)), "Kind blocker", "Who orchestrator", "The shop is closed", "It opens on Monday", "Raised by "+keeper.Name, "What would mend it another shop", "Stories Ode")
	w.must(w.book.Resolve(number, "found another", time.Time{}, keeper))
	w.sees("once it is resolved", false, row, "ann", "bo")
	w.has("the ended action", words(viewIn(w.page(fmt.Sprintf("%s/%d", needs, number)))), "This action is over, since 20", "resolved it: found another", "Ended 20")
}

func (w *world) viewOfNumber(number uint64) string {
	w.t.Helper()
	return viewIn(w.page(fmt.Sprintf("%s/%d", needs, number)))
}

func saysIn(view string) string { return words(between(view, `<p class="stands">`, "</p>")) }

func TestAnOpenedBlockerBeginsWithWhatIsWrongAndWhatMendsItAboveTheWordsOfTheMachines(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.source.beat(working(4, "home"), working(5, "nut"))
	lack := lacking("sto_1")
	lack.Reason, lack.Machines = "m4: it is not installed; m5: it is not installed", []string{"home (host 4)", "nut (host 5)"}
	w.finds(lack)
	const lost = "The shop is closed. Nobody is there\n  It opens on Monday\n\n  at the earliest"
	number, err := w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_1", Wrong: lost, Mends: "another shop. It may be far"}, 0, keeper)
	w.must(err)
	_, err = w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_2", Wrong: lost, Mends: "another shop. It may be far"}, number, conductor)
	w.must(err)
	for _, c := range []struct {
		number        uint64
		says, whole   string
		who           []string
		first, second string
	}{
		{w.numberOf(noQuill), "tool quill is missing on m4, m5. It is mended once each of these machines has it.", "it is not installed", []string{"m4", "m5"}, "Why", "Raised by"},
		{number, "The shop is closed. What would mend it: another shop.", lost, []string{keeper.Name + "; the orchestrator, " + conductor.Name}, "Why", "What would mend it"},
	} {
		view := w.viewOfNumber(c.number)
		w.equal("the sentences", []string{saysIn(view)}, c.says)
		w.inOrder("the view", view, `<section class="panel"`, `<p class="stands">`, "<dl", "<dt", ">"+c.first+"</dt>", ">"+c.second+"</dt>")
		if between(view, `<section class="panel"`, `<p class="stands">`) != ` data-near="`+between(view, `data-near="`, `"`)+`">` {
			t.Errorf("something stands before the sentences: %s", view)
		}
		if n := strings.Count(html.UnescapeString(view), c.whole); n != 1 {
			t.Errorf("the words of the machines are there %d times, and not once: %s", n, view)
		}
		w.has("the reason", words(fieldsOf(view)["Why"]), c.who...)
	}
	w.showsField("what would mend it", w.viewOfNumber(number), "What would mend it", "another shop. It may be far")
}

func TestAnOpenedBlockerNamesWhoRaisedItAndLinksEachStoryThatItStops(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var stops, links []string
	for i := range 30 {
		id := fmt.Sprintf("sto_%02d", i)
		w.create(id, engine.Created{Title: "Ode " + id})
		stops, links = append(stops, id), append(links, listed+"/"+id)
	}
	w.finds(lacking(stops...))
	w.toInking("sto_07")
	at := w.start("sto_07")
	number, err := w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_07", Wrong: "No ink"}, w.numberOf(noQuill), engine.Actor{Name: at.Agent, Kind: ledger.KindAgent})
	w.must(err)
	fields := fieldsOf(w.viewOfNumber(number))
	w.equal("the links to the stories", hrefs(linksOf(fields["Stories"])), links...)
	w.has("the stories", words(fields["Stories"]), "Ode sto_00", "Ode sto_29")
	w.has("who raised it", words(fields["Raised by"]), "satelle", at.Agent+" at step "+at.Step+" of sto_07 20")
}

func TestAnOpenedBlockerSaysWhatWasDoneWithItAndWhenOrThatNobodyLookedYet(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	limit := lacking()
	limit.Kind = engine.KindLimit
	w.finds(limit)
	number := w.numberOf(noQuill)
	done := func() string { return words(fieldsOf(w.viewOfNumber(number))["What was done"]) }
	const nobody = "Nobody has looked at it yet."
	w.equal("at first", []string{done()}, nobody)
	w.finds(lacking("sto_1"))
	w.equal("once it became a blocker", []string{done()}, nobody)
	w.must(w.book.AskAbout(number, question(), conductor))
	asked := "the orchestrator, " + conductor.Name + " put a question to the operator: Which quill 20"
	w.inOrder("once the operator was asked", done(), asked, "UTC")
	w.must(w.book.Reply(number, "1", "by noon", keeper))
	w.must(w.book.Resolve(number, "bought it", time.Time{}, conductor))
	w.inOrder("once it was resolved", done(), asked, "UTC", keeper.Name+" answered 1: The grey one: by noon 20", "UTC", "the orchestrator, "+conductor.Name+" resolved it: bought it 20", "UTC")
	if strings.Contains(done(), "Nobody") {
		t.Errorf("somebody looked at it, and it says %s", done())
	}
	w.finds()
	w.finds(limit)
	number = w.numberOf(noQuill)
	w.finds()
	w.equal("one that ended by itself", []string{done()}, "It ended before anybody looked at it.")
}

func TestALimitForNobodySaysUntilWhenItLastsAndThatNothingIsToBeDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	known, open := spent(), spent()
	known.Until = time.Now().Add(90 * time.Minute)
	open.Key, open.Until = "limit-clerk pen steel", time.Time{}
	w.finds(known, open, lacking("sto_1"))
	blocker := w.numberOf(noQuill)
	w.must(w.book.Resolve(blocker, "it is on its way", time.Time{}, keeper))
	for number, ends := range map[uint64]string{
		w.numberOf(atLimit):  "It ends by itself, which is expected at " + known.Until.UTC().Format("2006-01-02 15:04") + " UTC, and nothing is to be done.",
		w.numberOf(open.Key): "It ends by itself, and nothing is to be done.",
		blocker:              "It ends by itself, and nothing is to be done.",
	} {
		view := w.viewOfNumber(number)
		w.showsField("the view", view, "Who", "nobody")
		if says := saysIn(view); !strings.HasSuffix(says, ". "+ends) {
			t.Errorf("one for nobody says %q, and not at last %q", says, ends)
		}
	}
}

func TestWhatTheOperatorIsAskedAboutABlockerStandsFirstWithItsAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.finds(lacking("sto_1"), away())
	errand := engine.Call{Kind: engine.CallDo, Title: "Buy a quill", Reason: "None is left", Only: "the purse", Steps: []string{"Go to the shop", "Pay"}, Links: []string{"https://shop.example/quills"}, Command: "buy --quill", Value: "the price"}
	first, second := w.numberOf(noQuill), w.numberOf(noServe)
	w.must(w.book.AskAbout(first, errand, conductor))
	w.must(w.book.AskAbout(second, question(), conductor))
	for number, c := range map[uint64]struct {
		call engine.Call
		want []string
	}{
		first:  {errand, []string{"Buy a quill", "None is left", "Go to the shop", "Pay", `href="https://shop.example/quills"`, "buy --quill", "the purse", "you did it", "the price", "you cannot do it", "can ask anew"}},
		second: {question(), []string{"Which quill", "Two would do", "1: The grey one", "recommended", "It is there tomorrow", "2: The white one", "It costs more", "no option fits", "can ask anew"}},
	} {
		view := w.viewOfNumber(number)
		reply := fmt.Sprintf("satelle reply %d %s NOTE", number, strings.Join(c.call.Answers(), "|"))
		w.inOrder("the view of "+c.call.Title, view, append(append([]string{`<section class="panel"`, `<div class="action">`}, c.want...), reply, `<p class="stands">`, "<dl")...)
		if strings.Contains(view, "The step begins again") {
			t.Errorf("an answer about a blocker says that a step begins again: %s", view)
		}
		if n := strings.Count(view, c.call.Title); n != 2 {
			t.Errorf("%q is there %d times, and not once as the question and once in what was done: %s", c.call.Title, n, view)
		}
	}
}

func troubleRow(number uint64) string { return fmt.Sprint("trouble-", number) }
