package web_test

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	manyEvents  = 50_000
	manyStories = 1_000
)

var machine = engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}

func (f *factory) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *factory) next() engine.Action {
	f.t.Helper()
	due, err := f.book.Due()
	f.must(err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item != "" && a.Kind != engine.KindWait })
	if i < 0 {
		f.t.Fatalf("nothing is due: %+v", due)
	}
	f.must(f.book.Do(due[i], machine, "nut"))
	return due[i]
}

func (f *factory) answer(v engine.Verdict, reason string, by engine.Actor) {
	f.t.Helper()
	r := f.next().Answer(v, reason)
	r.Session, r.Family = "ses-"+r.Gate, "bards"
	f.must(f.book.Finish(r, by))
}

func lived(t *testing.T, events, reason, end int, with ...func(*engine.Set)) []ledger.Event {
	t.Helper()
	f := &factory{t: t}
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	for _, change := range with {
		change(set)
	}
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	how := engine.Brought{}
	if set.Applies != nil {
		how = engine.Brought{As: engine.AsFirst, Reason: "a new factory"}
	}
	_, err = f.book.Bring(set, how, "", patron)
	f.must(err)
	f.must(f.book.Create("sto_1", engine.Created{Title: "The title of a story, which is as long as titles are", Text: strings.Repeat("The text of a story. ", 70), Revision: engine.Revision{ID: "rev"}}, patron))
	said := strings.Repeat("What a gate said, <b>&</b>. ", reason/28)
	f.answer(engine.Passed, said, machine)
	f.next()
	for len(f.kept) < events-9 {
		f.answer(engine.Passed, "", machine)
		f.answer(engine.Failed, said, machine)
		f.next()
		f.must(f.book.Move("sto_1", "inking", "", said, patron))
	}
	switch end {
	case 0:
		f.answer(engine.Passed, "", machine)
		f.answer(engine.Failed, said, machine)
		f.next()
	case 1, 2:
		f.answer(engine.Passed, "", machine)
		f.answer(engine.Passed, said, machine)
		if a := f.next(); end == 1 {
			f.must(f.book.Finish(a.Answer(engine.Passed, said), patron))
			f.next()
		}
	}
	for i := 0; len(f.kept) <= events; i++ {
		f.must(f.book.Describe("sto_1", "verse", []string{fmt.Sprintf("mood:%d", i)}, patron))
	}
	return f.kept
}

func many(t *testing.T, size, stories int) (events []ledger.Event) {
	t.Helper()
	each := (size - 1) / stories
	var lives [][]ledger.Event
	for end := range 4 {
		lives = append(lives, lived(t, each, 900, end))
	}
	long := lived(t, size-1-each*(stories-1), 3800, 0)
	events = ledger.Append(nil, lives[0][0])
	for i := range stories {
		life := lives[i%4]
		if i == 0 {
			life = long
		}
		for _, e := range life[1:] {
			e.Subject = fmt.Sprintf("sto_%08x", i)
			e.Evidence = strings.ReplaceAll(e.Evidence, `"mood:`, fmt.Sprintf(`"depends-on:sto_%08x","mood:`, i))
			events = ledger.Append(events, e)
		}
	}
	return events
}

func aged(t *testing.T, events []ledger.Event, by time.Duration) (old []ledger.Event) {
	t.Helper()
	for _, e := range events {
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			t.Fatal(err)
		}
		e.At = at.Add(-by).UTC().Format(time.RFC3339Nano)
		old = ledger.Append(old, e)
	}
	return old
}

func over(t *testing.T, life []ledger.Event, met bool) []ledger.Event {
	t.Helper()
	f := &factory{t: t, kept: slices.Clone(life)}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	if !met {
		f.must(f.book.Move("sto_1", "binned", "", "it is over", patron))
		return f.kept
	}
	f.must(f.book.Follow())
	var evidence []byte
	var step string
	f.book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items["sto_1"]
		step = it.Step
		evidence, err = json.Marshal(engine.Action{Workflow: it.Workflow, Version: it.Version, Onto: it.Version, Step: it.Step, To: "printed", Cause: engine.CausePass})
	})
	f.must(err)
	return ledger.Append(f.kept, ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: machine.Name, ActorKind: machine.Kind, Operation: engine.OpMoved, Subject: "sto_1", Station: step, Evidence: string(evidence)})
}

const (
	openStories = 60
	endedDaily  = 30
)

func everyPage(set *engine.Set) {
	set.Epics = &engine.Epics{Tag: "mood"}
	set.Workflows["wish"] = engine.Workflow{Name: "wish", Start: "heard",
		Steps: map[string]engine.Step{"heard": {Agent: "scribe", Skill: "hear", Pass: "granted"}, "granted": {End: true}, "denied": {End: true}}}
	set.Workflows["custom"] = engine.Workflow{Name: "custom", Start: "ruled", Steps: map[string]engine.Step{"ruled": {Command: "rule", Pass: "kept"}, "kept": {End: true}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "custom", Workflow: "custom"})
	set.Roles, set.People = map[string][]string{"patron": staff.Rights()}, map[string][]string{"ann": {"patron"}}
	set.Requests = &engine.Requests{Workflow: "wish", Taken: "granted", Declined: "denied"}
	set.Applies = &engine.Applies{Workflow: "custom", By: []string{"patron"}, Manage: true, Repository: "desk", Branch: "main"}
}

func grown(t *testing.T, ended, each, reason int, now time.Time) (events []ledger.Event) {
	t.Helper()
	var open, past [][]ledger.Event
	for end := range 4 {
		life := lived(t, each, reason, end, everyPage)
		open = append(open, life)
		past = append(past, over(t, life, end%2 == 1))
	}
	events = ledger.Append(nil, open[0][0])
	add := func(id string, life []ledger.Event, from time.Time, span time.Duration) {
		for i, e := range life[1:] {
			e.At, e.Subject = from.Add(span*time.Duration(i)/time.Duration(len(life))).UTC().Format(time.RFC3339Nano), id
			events = ledger.Append(events, e)
		}
	}
	const day = 24 * time.Hour
	events[0].At = now.Add(-day * time.Duration(ended+2*endedDaily) / endedDaily).UTC().Format(time.RFC3339Nano)
	events = ledger.Append(nil, events[0])
	for i := range ended {
		add(fmt.Sprintf("sto_e%07x", ended-i), past[i%4], now.Add(-time.Hour-day*time.Duration(ended-i)/endedDaily), day/endedDaily)
	}
	for i := range openStories {
		add(fmt.Sprintf("sto_%08x", i), open[i%4], now.Add(-time.Hour+time.Duration(i)*30*time.Second), 30*time.Second)
	}
	return events
}

type large struct {
	*cloudtest.Stage
	t       *testing.T
	browser *browsertest.Browser
	server  string
	id      int64
	events  []ledger.Event
}

func newLarge(t *testing.T, size, stories int) *large {
	t.Helper()
	return largeOf(t, many(t, size, stories))
}

func largeOf(t *testing.T, events []ledger.Event) *large {
	t.Helper()
	l := placed(t, events)
	l.Settle()
	return l
}

func placed(t *testing.T, events []ledger.Event) *large {
	t.Helper()
	l := &large{Stage: cloudtest.New(t), t: t, events: events}
	l.Still = true
	l.server = l.StartServer(cloudtest.Ann, "https://hub.example").URL
	l.browser = l.SignIn(l.server, cloudtest.Ann)
	cloudtest.Exec(t, l.Server, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
	l.id = 1
	cloudtest.Hold(t, l.Server, l.id, l.events)
	return l
}

func (l *large) restart() {
	l.t.Helper()
	was := l.browser.Cookie(l.server, "satelle-session")
	l.server = l.StartServer(cloudtest.Ann, "https://hub.example").URL
	l.browser.SetCookie(l.server, was)
}

func (l *large) machine(name, more string) {
	l.t.Helper()
	cloudtest.Exec(l.t, l.Owner, fmt.Sprintf(`WITH made AS (INSERT INTO cloud.credentials (hash, account, machine, signed) SELECT '%s', account, '%[1]s', 'person' FROM cloud.factories RETURNING id)
		INSERT INTO cloud.hosts (factory, host, seen, serves, offer) SELECT f.id, made.id, clock_timestamp() + interval '1 hour', clock_timestamp() + interval '1 hour', '{"items":1%s}' FROM made, cloud.factories f`, name, more))
}

func (l *large) finds(found engine.Trouble) uint64 {
	l.t.Helper()
	number := uint64(len(l.events) + 1)
	evidence, err := json.Marshal(found)
	if err != nil {
		l.t.Fatal(err)
	}
	l.events = ledger.Append(l.events, ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: machine.Name, ActorKind: machine.Kind, Operation: engine.OpTroubleRaised, Subject: fmt.Sprint(number), Evidence: string(evidence)})
	cloudtest.Hold(l.t, l.Server, l.id, l.events[number-1:])
	return number
}

func (l *large) metrics() string {
	rec := httptest.NewRecorder()
	l.Report.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

func (l *large) metric(name, route string) float64 {
	l.t.Helper()
	return metricIn(l.t, l.metrics(), name, route)
}

func metricIn(t *testing.T, text, name, route string) float64 {
	t.Helper()
	m := regexp.MustCompile(regexp.QuoteMeta(fmt.Sprintf("%s{service=%q,route=%q,kind=", name, "satelle-server", route)) + `"[a-z]+"\} (\S+)`).FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

type cost struct {
	rows, statements int
	body, tag        string
	status           int
}

const (
	asShell   = ""
	inContent = "content,menu"
)

func (l *large) fetch(path, tag string, sections ...string) cost {
	l.t.Helper()
	r, err := http.NewRequestWithContext(l.t.Context(), http.MethodGet, l.server+path, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	r.AddCookie(l.browser.Cookie(l.server, "satelle-session"))
	if sent := l.browser.Cookie(l.server+path, "satelle-sent"); sent != nil {
		r.AddCookie(sent)
	}
	if tag != "" {
		r.Header.Set("If-None-Match", tag)
	}
	if of := append(sections, pages.Whole)[0]; of != asShell {
		r.Header.Set(pages.Sections, of)
	}
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		l.t.Fatal(err)
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		l.t.Fatal(err)
	}
	return cost{status: answer.StatusCode, body: string(body), tag: answer.Header.Get("ETag")}
}

func (l *large) ask(path, route, tag string, sections ...string) cost {
	l.t.Helper()
	rows, statements := l.used(route)
	c := l.fetch(path, tag, sections...)
	c.rows, c.statements = l.used(route)
	c.rows, c.statements = c.rows-rows, c.statements-statements
	return c
}

func (l *large) used(route string) (rows, statements int) {
	l.t.Helper()
	l.Answered()
	return int(l.metric("satelle_database_rows_total", route)), int(l.metric("satelle_database_statements_total", route))
}

var routes = map[string]string{
	"/f/":                           "GET /f/{$}",
	"/f/north/":                     "GET /f/{factory}/{$}",
	"/f/north/needs":                "GET /f/{factory}/needs",
	"/f/north/stories":              "GET /f/{factory}/stories",
	"/f/north/stories?show=running": "GET /f/{factory}/stories",
	"/f/north/machines":             "GET /f/{factory}/machines",
	"/f/north/performance":          "GET /f/{factory}/performance",
	"/f/north/stories/sto_00000000": "GET /f/{factory}/stories/{item}",
	"/f/north/stories/sto_00000001?in=stories%3Fq%3Dstory": "GET /f/{factory}/stories/{item}",
	"/f/north/needs/sto_00000002":                          "GET /f/{factory}/needs/{item}",
	"/f/north/performance/repository-north":                "GET /f/{factory}/performance/{key}",
}

func itself(got cost) bool { return got.status == http.StatusOK && !strings.Contains(got.body, isRead) }

func TestAPageReadsOnlyWhatIsNewHoweverLargeTheFactoryIs(t *testing.T) {
	l := largeOf(t, aged(t, many(t, manyEvents, manyStories), 60*time.Hour))
	const (
		home       = "/f/north/"
		held, more = manyStories + 10, 20

		askedStories                      = manyStories / 4
		rowsOfALiveReading, rowsOfTheList = manyStories + askedStories + 10, 103
		statementsOfTheMenu               = 9

		eventsOfAPart, rowsOfAnEvent   = 500, 2
		rowsOfAPart, statementsOfAPart = 20, 40
	)

	l.restart()
	first := l.ask(home, routes[home], "")
	if !itself(first) {
		t.Errorf("AC2: after a start the first page answers %d:\n%s", first.status, first.body)
	}
	if first.rows > rowsOfALiveReading || first.statements > more {
		t.Errorf("AC2: the first page read %d rows in %d statements", first.rows, first.statements)
	}

	for _, path := range slices.Sorted(maps.Keys(routes)) {
		got := l.ask(path, routes[path], "")
		if !itself(got) {
			t.Errorf("AC2: %s answers %d:\n%s", path, got.status, got.body)
		}
		rows, statements := held+rowsOfALiveReading, more+statementsOfTheMenu
		if strings.Contains(path, "/stories/") {
			rows, statements = rows+3*100, statements+4
		}
		if path == home || path == "/f/" || routes[path] == "GET /f/{factory}/stories" {
			rows, statements = rowsOfALiveReading+rowsOfTheList, more
		}
		if got.rows > rows || got.statements > statements {
			t.Errorf("AC2: with nothing new, %s read %d rows in %d statements", path, got.rows, got.statements)
		}
		again := l.ask(path, routes[path], got.tag)
		if got.tag == "" || again.status != http.StatusNotModified || again.body != "" {
			t.Errorf("AC5: with nothing new, %s answers %d with %d bytes:\n%s", path, again.status, len(again.body), again.body)
		}
	}

	quiet, others := l.ask(home, routes[home], ""), l.ask(home+"machines", routes[home+"machines"], "")
	if !itself(quiet) {
		t.Errorf("AC2: with nothing new the page answers %d:\n%s", quiet.status, quiet.body)
	}
	reads := func(n int) {
		t.Helper()
		var news []ledger.Event
		for range n {
			l.events = ledger.Append(l.events, l.events[len(l.events)-1])
			news = append(news, l.events[len(l.events)-1])
		}
		cloudtest.Hold(t, l.Server, l.id, news)
		rows, statements := l.used("fill")
		l.Settle()
		filled, asked := l.used("fill")
		rows, statements = filled-rows, asked-statements
		parts := n/eventsOfAPart + 1
		mostRows, mostStatements := rowsOfAnEvent*n+rowsOfAPart*parts, statementsOfAPart*parts
		t.Logf("AC2: %d new events cost %d rows and %d statements, and may cost %d and %d", n, rows, statements, mostRows, mostStatements)
		if rows == 0 || rows > mostRows || statements > mostStatements {
			t.Errorf("AC2: %d new events cost %d rows and %d statements, and may cost %d and %d", n, rows, statements, mostRows, mostStatements)
		}
		got := l.ask(home+"machines", routes[home+"machines"], "")
		if !itself(got) || strings.Contains(got.body, "This page is behind") || !strings.Contains(got.body, fmt.Sprintf(`stories">Stories <span class="count">%d</span>`, manyStories)) {
			t.Fatalf("AC2: after %d new events the page answers %d:\n%s", n, got.status, got.body)
		}
		if got.rows > others.rows || got.statements > others.statements {
			t.Errorf("AC2: after %d new events the page read %d rows in %d statements, and before them %d in %d", n, got.rows, got.statements, others.rows, others.statements)
		}
	}
	for _, n := range []int{1, 100, 100, 1_200} {
		reads(n)
	}

	l.machine("nut", `,"lacks":{"tool quill":"it is not installed"}`)
	number := l.finds(missing("quill", engine.KindLimit))
	l.Settle()
	actions := func(body string) int {
		t.Helper()
		m := regexp.MustCompile(`Actions <span class="count">(\d+)</span>`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("AC2: the page does not count its actions:\n%s", body)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if got := l.ask(home, routes[home], ""); !itself(got) || actions(got.body) != actions(quiet.body)+1 {
		t.Errorf("AC2: after a limit was found the page answers %d, without one action more:\n%s", got.status, got.body)
	}
	machines := l.fetch(home+"machines", "")
	row := regexp.MustCompile(`id="(machine-\d+)"`).FindStringSubmatch(machines.body)
	if !itself(machines) || row == nil {
		t.Fatalf("AC2: the machines answer %d without a machine:\n%s", machines.status, machines.body)
	}
	nut := row[1]
	for path, route := range map[string]string{home: routes[home], fmt.Sprintf("%sneeds/%d", home, number): "GET /f/{factory}/needs/{item}", home + "machines/" + nut: "GET /f/{factory}/machines/{key}"} {
		quiet := quiet
		if path != home {
			quiet = others
		}
		if got := l.ask(path, route, ""); !itself(got) || path != home && !strings.Contains(got.body, "tool quill") || got.rows > quiet.rows+2 || got.statements > quiet.statements+2 {
			t.Errorf("AC2: with a limit %s answers %d and read %d rows in %d statements, and without one %d in %d", path, got.status, got.rows, got.statements, quiet.rows, quiet.statements)
		}
	}

	l.sizes()
	l.Answered()

	if text := l.metrics(); strings.Contains(text, "north") || strings.Contains(text, "sto_") {
		t.Errorf("AC7: the metrics name a factory or a story:\n%s", text)
	}
	for path, route := range routes {
		if l.metric("satelle_request_seconds_sum", route) <= 0 || l.metric("satelle_request_seconds_count", route) < 2 || l.metric("satelle_database_rows_total", route) <= 0 {
			t.Errorf("AC7: the metrics do not give the time and the rows of %s", path)
		}
	}
	if route := "GET /f/"; l.metric("satelle_request_seconds_count", route) != 0 {
		t.Errorf("AC7: pages are counted together as %s", route)
	}

	l.restart()
	var wait sync.WaitGroup
	for range 2 {
		wait.Go(func() {
			page := browsertest.New(t, nil)
			page.SetCookie(l.server, l.browser.Cookie(l.server, "satelle-session"))
			if got := page.Open(l.server + home); got.Status != http.StatusOK || strings.Contains(got.Body, isRead) {
				t.Errorf("AC3: one of two requests at once answers %d", got.Status)
			}
		})
	}
	wait.Wait()
	if rows, statements := l.used(routes[home]); rows > 2*rowsOfALiveReading || statements > 2*more {
		t.Errorf("AC3: two requests at once read %d rows in %d statements, of a ledger of %d", rows, statements, len(l.events))
	}
}

func staffed(set *engine.Set) { set.People = map[string][]string{patron.Name: patron.Roles} }

func answersLate(t *testing.T) []ledger.Event {
	t.Helper()
	f := &factory{t: t, kept: lived(t, 20, 0, 3, staffed)}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	keeper := engine.Actor{Name: engine.Orchestrator, Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	n, err := f.book.Ask("sto_1", engine.Call{Kind: engine.CallDecide, Title: "Which ink", Reason: "Both cost money.", Options: []engine.Option{{Title: "Black", Follows: "It is dear."}, {Title: "Blue", Follows: "It fades.", Recommended: true}}}, keeper)
	f.must(err)
	for i := range 110 {
		f.must(f.book.Describe("sto_1", "verse", []string{fmt.Sprintf("tone:%d", i)}, patron))
	}
	f.must(f.book.Reply(n, "2", "", patron))
	return f.kept
}

func TestOpeningAnItemReadsItsPageHoweverLongItsHistoryAndTheLedgerAre(t *testing.T) {
	const others = 45
	items := map[string][]ledger.Event{"sto_short": lived(t, 200, 900, 0, staffed), "sto_long": lived(t, 2000, 900, 0, staffed), "sto_asked": answersLate(t)}
	filler := over(t, lived(t, 100, 900, 1, staffed), true)
	read := map[string]int{}
	for _, size := range []int{5_000, 50_000} {
		events := ledger.Append(nil, filler[0])
		add := func(id string, life []ledger.Event) {
			for _, e := range life[1:] {
				e.Subject = id
				events = ledger.Append(events, e)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(items)) {
			add(id, items[id])
		}
		for i := 0; len(events) < size; i++ {
			for n := range filler {
				filler[n].At = time.Now().Add(time.Duration(i-60*24*60) * time.Minute).UTC().Format(time.RFC3339Nano)
			}
			add(fmt.Sprintf("sto_%08x", i), filler)
		}
		l := largeOf(t, events)
		if got := l.ask("/f/north/", routes["/f/north/"], ""); !itself(got) {
			t.Errorf("with a ledger of %d events the page answers %d:\n%s", size, got.status, got.body)
		}
		for id := range items {
			got := l.ask("/f/north/stories/"+id, "GET /f/{factory}/stories/{item}", "")
			t.Logf("with a ledger of %d events, %s reads %d rows in %d statements", size, id, got.rows, got.statements)
			if got.status != http.StatusOK || strings.Count(got.body, `<tr id="e`) != 100 {
				t.Errorf("the page of %s answers %d with %d events", id, got.status, strings.Count(got.body, `<tr id="e`))
			}
			if was, before := read[id]; got.rows < 100 || before && got.rows != was {
				t.Errorf("with a ledger of %d events, %s reads %d rows, and before %d", size, id, got.rows, was)
			}
			if id == "sto_asked" && !strings.Contains(got.body, "Which ink: 2: Blue") {
				t.Errorf("an answer does not name its question:\n%s", got.body)
			}
			read[id] = got.rows
		}
	}
	if read["sto_short"] != read["sto_long"] || read["sto_long"] > 100+others || read["sto_asked"] > 100+200+others {
		t.Errorf("the pages of items read %v rows", read)
	}
}

func (l *large) sizes() {
	l.t.Helper()
	const most = 300 << 10
	story := regexp.MustCompile(`href="/f/north/(?:stories|needs)/(sto_[0-9a-f]+)`)
	stories := map[string]bool{}
	visited := map[string]bool{}
	todo := slices.Sorted(maps.Keys(routes))
	todo = append(todo, "/f/north/stories?ended=1&q=story&step=limbo", "/f/north/stories/sto_00000000?event=30", "/f/north/stories/sto_00000001", "/f/north/?actions=2&coming=2")
	largest, at := 0, ""
	for ; len(todo) != 0; todo = todo[1:] {
		path := todo[0]
		if visited[path] {
			continue
		}
		visited[path] = true
		page := l.browser.Open(l.server + path)
		if !itself(cost{status: page.Status, body: page.Body}) || len(page.Body) > most {
			l.t.Errorf("AC4: %s answers %d with %d bytes:\n%s", path, page.Status, len(page.Body), page.Body)
		}
		if len(page.Body) > largest {
			largest, at = len(page.Body), path
		}
		if scripts := regexp.MustCompile(`<script[^>]*>`).FindAllString(page.Body, -1); !slices.Equal(scripts, []string{`<script src="` + assets.Path("js/site.js") + `">`}) || strings.Contains(regexp.MustCompile(`(?s)<noscript>.*?</noscript>`).ReplaceAllString(page.Body, ""), "http-equiv") || page.Header.Get("Refresh") != "" {
			l.t.Errorf("AC5: %s may ask again by itself: %v", path, scripts)
		}
		held := map[string]bool{}
		for _, m := range story.FindAllStringSubmatch(page.Body, -1) {
			held[m[1]] = true
		}
		if len(held) > 100 {
			l.t.Errorf("AC4: %s holds %d stories", path, len(held))
		}
		if strings.HasPrefix(path, "/f/north/stories") {
			maps.Copy(stories, held)
		}
		for _, m := range regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindAllStringSubmatch(page.Body, -1) {
			next, err := page.URL.Parse(html.UnescapeString(m[1]))
			if err != nil {
				l.t.Fatal(err)
			}
			if q := next.Query(); q.Has("actions") && q.Has("coming") {
				continue
			}
			next.Fragment = ""
			todo = append(todo, next.RequestURI())
		}
	}
	l.t.Logf("%d pages were opened, and the largest, %s, holds %d bytes", len(visited), at, largest)
	if len(stories) != manyStories {
		l.t.Errorf("AC4: the pages of stories lead to %d stories, and not %d", len(stories), manyStories)
	}
	script := browsertest.New(l.t, nil).Open(l.server + assets.Path("js/site.js"))
	if script.Status != http.StatusOK || strings.Count(script.Body, "fetch(") != 1 || regexp.MustCompile(`XMLHttpRequest|EventSource|WebSocket|sendBeacon|setInterval|location(\.href)?\s*=|location\.(reload|assign)`).MatchString(script.Body) {
		l.t.Errorf("AC3: the script of the pages asks the server in another way than by its one short request, or is not there: %d", script.Status)
	}
}

func (l *large) statements() int { return l.counted("satelle_database_statements_total") }

func (l *large) counted(name string) (n int) {
	l.t.Helper()
	return countedIn(l.metrics(), name)
}

func countedIn(text, name string) (n int) {
	for _, m := range regexp.MustCompile(`(?m)^`+name+`\{.*\} (\d+)$`).FindAllStringSubmatch(text, -1) {
		one, _ := strconv.Atoi(m[1])
		n += one
	}
	return n
}

func TestAPageTakesAtMostTenStatementsAndTheSameRowsHoweverLargeTheFactoryIs(t *testing.T) {
	t.Parallel()
	const most = 10
	life := lived(t, 10, 100, 0, everyPage, func(set *engine.Set) { set.Rules.Faults = []string{"verse"} })
	f := &factory{t: t, kept: slices.Clone(life)}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	_, err = f.book.Ask("sto_1", engine.Call{Kind: engine.CallDecide, Title: "Which ink", Reason: "Both cost money.", Options: []engine.Option{{Title: "Black", Follows: "It is dear."}, {Title: "Blue", Follows: "It fades.", Recommended: true}}},
		engine.Actor{Name: engine.Orchestrator, Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	f.must(err)
	short := over(t, life[:2], false)
	past := func(minutes int) string {
		return time.Now().AddDate(0, 0, -30).Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339Nano)
	}
	life[0].At = past(0)
	events, stories, hidden := ledger.Append(nil, life[0]), 0, 0
	adds := func(n int, of []ledger.Event, ended bool) {
		for range n {
			for _, e := range of[1:] {
				if e.Subject = fmt.Sprintf("sto_%08x", stories); ended {
					e.At = past(stories)
				}
				events = ledger.Append(events, e)
			}
			if stories++; ended {
				hidden++
			}
		}
	}
	adds(1_896, short, true)
	moved := stories
	adds(103, life, false)
	adds(1, f.kept, false)
	l := placed(t, events)
	cloudtest.Exec(t, l.Owner, fmt.Sprintf(`INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, 'act_%032x', account, 'ann', 'sto_%08x', '{"what":"move","about":"sto_%08[2]x","to":"binned"}' FROM cloud.factories`, 1, moved))

	type load struct {
		statements, rows int
		touched          map[string]int64
		pages            map[string]load
	}
	made := func() int {
		text := l.metrics()
		return countedIn(text, "satelle_database_statements_total") - int(metricIn(t, text, "satelle_database_statements_total", "look"))
	}
	machines := 0
	loads := func(serving int) (last load) {
		t.Helper()
		for ; machines < serving; machines++ {
			l.machine(fmt.Sprint("nut-", machines), "")
		}
		l.Settle()
		cloudtest.Exec(t, l.Owner, "VACUUM (INDEX_CLEANUP ON, ANALYZE)")
		direct := l.Server
		measured := l.relayed(marker)
		for _, when := range []string{"after a start", "with nothing new", "and again"} {
			if when == "after a start" {
				l.restart()
				l.browser.SetCookie(l.server+"/f/north/", &http.Cookie{Name: "satelle-sent", Value: fmt.Sprintf("act_%032x", 1), Path: "/f/north"})
			}
			before := made()
			shell := l.ask("/f/north/", routes["/f/north/"], "", asShell)
			got := l.ask("/f/north/", routes["/f/north/"], "", inContent)
			took := made() - before
			last = load{statements: took, rows: shell.rows + got.rows}
			t.Logf("among %d stories, %s a load takes %d statements and reads %d rows", stories, when, took, last.rows)
			if shell.status != http.StatusOK || !strings.Contains(shell.body, "data-loading") || strings.Contains(shell.body, "Which ink") {
				t.Errorf("among %d stories, %s the page does not come before its content: %d\n%s", stories, when, shell.status, shell.body)
			}
			if !itself(got) || took == 0 || took > most || !strings.Contains(got.body, fmt.Sprintf(`Machines <span class="count">%d</span>`, serving)) {
				t.Errorf("among %d stories, %s the page answers %d after %d statements, and may take %d:\n%s", stories, when, got.status, took, most, got.body)
			}
			if !strings.Contains(got.body, "Which ink") || !strings.Contains(got.body, "waits for a machine") {
				t.Errorf("among %d stories, %s the page does not show the question and the act that was sent:\n%s", stories, when, got.body)
			}
		}
		measured.cuts()
		l.Server = direct
		last.touched = l.touches(func(*relay) { l.fetch("/f/north/", "") })
		t.Logf("among %d stories a load touches %v", stories, last.touched)
		if last.touched["live_items"] == 0 {
			t.Errorf("among %d stories a load reads no live row: %v", stories, last.touched)
		}
		last.pages = map[string]load{}
		for _, path := range []string{"needs", "inbox", "process", "machines", "agents", "epics", "performance", "workflows", "tasks", "status", "stories", fmt.Sprintf("stories/sto_%08x", moved), "stories/sto_00000000"} {
			route, _, _ := strings.Cut(path, "/")
			if route != path {
				route += "/{item}"
			}
			var one load
			one.touched = l.touches(func(*relay) {
				l.fetch("/f/north/"+path, "")
				before := made()
				shell := l.ask("/f/north/"+path, "GET /f/{factory}/"+route, "", asShell)
				got := l.ask("/f/north/"+path, "GET /f/{factory}/"+route, "", inContent)
				t.Logf("among %d stories %s takes %d statements", stories, path, made()-before)
				if one.statements, one.rows = made()-before, shell.rows+got.rows; !strings.Contains(shell.body, "data-loading") || !itself(got) || one.statements == 0 || one.statements > most {
					t.Errorf("among %d stories %s answers %d after %d statements, and may take %d:\n%s", stories, path, got.status, one.statements, most, got.body)
				}
				if path == "stories" && !strings.Contains(got.body, fmt.Sprintf("%d ended", hidden)) {
					t.Errorf("among %d stories the list does not say that it hides %d:\n%s", stories, hidden, got.body)
				}
			})
			last.pages[path] = one
		}
		return last
	}
	grows := func(n int, of []ledger.Event, ended bool) {
		t.Helper()
		held := len(events)
		adds(n, of, ended)
		today := life[len(life)-1]
		today.Subject = fmt.Sprintf("sto_%08x", moved+1)
		events = ledger.Append(events, today)
		cloudtest.Hold(t, l.Server, l.id, events[held:])
		l.restart()
	}
	few := loads(12)
	grows(18_000, short, true)
	all := loads(12)
	for path, one := range all.pages {
		if was := few.pages[path]; !reflect.DeepEqual(was, one) {
			t.Errorf("with 104 open stories %s takes %+v among 2000 stories, and %+v among 20000", path, was, one)
		}
	}
	if few.pages, all.pages = nil, nil; !reflect.DeepEqual(few, all) {
		t.Errorf("with 104 open stories a load of Active takes %+v among 2000 stories, and %+v among 20000", few, all)
	}
	grows(936, life, false)
	loads(120)
}
