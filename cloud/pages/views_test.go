package pages_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type link struct{ text, href string }

var aLink = regexp.MustCompile(`(?s)<a href="([^"]*)"[^>]*>(.*?)</a>`)

func linksOf(part string) (all []link) {
	for _, m := range aLink.FindAllStringSubmatch(part, -1) {
		all = append(all, link{words(m[2]), html.UnescapeString(m[1])})
	}
	return all
}

func between(body, from, to string) string {
	_, body, _ = strings.Cut(body, from)
	body, _, _ = strings.Cut(body, to)
	return body
}

func viewsOf(body string) []link { return linksOf(between(body, `<nav class="views"`, "</nav>")) }

func (w *world) everyView() []link {
	w.t.Helper()
	return append(viewsOf(w.page(home)), filtersOf(w.page(listed))[1:]...)
}

func reach(l link) string {
	if strings.HasPrefix(l.href, "?") {
		return listed + l.href
	}
	return l.href
}

func markedOf(body string) (all []string) {
	for _, m := range regexp.MustCompile(`<a href="([^"]*)" aria-current="page">`).FindAllStringSubmatch(between(body, `<nav class="views"`, "</nav>"), -1) {
		all = append(all, html.UnescapeString(m[1]))
	}
	return all
}

func labelsOf(body, name string) string {
	return between(between(body, `<nav class="labels"`, "</nav>"), "<h2>"+name+"</h2>", "</section>")
}

func labelLists(body string) (names []string) {
	for _, m := range regexp.MustCompile(`<h2>([^<]*)</h2>`).FindAllStringSubmatch(between(body, `<nav class="labels"`, "</nav>"), -1) {
		names = append(names, m[1])
	}
	return names
}

func textsOf(all []link) (texts []string) {
	for _, l := range all {
		texts = append(texts, l.text)
	}
	return texts
}

func entriesOf(body string) (all []string) {
	for _, m := range regexp.MustCompile(`<tr class="row" id="([^"]+)">`).FindAllStringSubmatch(body, -1) {
		all = append(all, strings.TrimPrefix(m[1], "s-"))
	}
	return all
}

func (w *world) equal(what string, got []string, want ...string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s: %q, and not %q", what, got, want)
	}
}

func (w *world) walked(path string) (all []string) {
	w.t.Helper()
	address, err := url.Parse(path)
	w.must(err)
	for range 100 {
		body := w.page(address.String())
		all = append(all, entriesOf(body)...)
		next := regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindStringSubmatch(body)
		if next == nil {
			return all
		}
		address, err = address.Parse(html.UnescapeString(next[1]))
		w.must(err)
	}
	w.t.Fatalf("%s does not end", path)
	return nil
}

func laid(t *testing.T, change func(set *engine.Set)) *world {
	t.Helper()
	return laidAt(t, time.Now, change)
}

func laidAt(t *testing.T, now func() time.Time, change func(set *engine.Set)) *world {
	t.Helper()
	w := newWorldAt(t, now)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
		essay := set.Workflows["essay"]
		essay.Start, essay.Waits = "porch", "idea"
		essay.Steps["porch"] = engine.Step{Gates: [][]string{{"wall"}}}
		essay.Steps["attic"] = engine.Step{Park: true, For: engine.ForOrchestrator}
		essay.Steps["cellar"] = engine.Step{Park: true, For: engine.ForHold}
		for _, to := range []string{"attic", "cellar"} {
			essay.Routes = append(essay.Routes, engine.Route{From: []string{"*"}, To: to})
		}
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"porch"}, To: "idea", By: []string{"patron"}})
		set.Workflows["essay"] = essay
		set.Gates["wall"] = engine.Gate{Command: "wall"}
		if change != nil {
			change(set)
		}
	})
	return w
}

func (w *world) raise(id string, tags ...string) {
	w.t.Helper()
	w.create(id, engine.Created{Title: "Title of " + id, Tags: tags})
	w.work(id)
	w.must(w.book.Move(id, "idea", "", "agreed", patron))
}

func layout(t *testing.T) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) {
		set.Waiting = &engine.Waiting{Min: 15, Max: 15, Last: 1, Window: 1}
	})
	w.create("sto_before", engine.Created{Title: "Before"})
	for _, id := range []string{"sto_start", "sto_runs", "sto_asks", "sto_stopped", "sto_hold", "sto_queue", "sto_waits"} {
		w.raise(id)
	}
	w.toInking("sto_runs")
	w.start("sto_runs")
	w.toPatron("sto_asks")
	w.must(w.book.Move("sto_stopped", "attic", "", "no ink", patron))
	w.must(w.book.Pause("sto_hold", "", time.Time{}, "no paper", keeper))
	w.finish(w.toPatron("sto_queue"), engine.Passed, "I like it", patron)
	w.start("sto_queue")
	w.toInking("sto_waits")
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true, Seen: beaten,
		Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}}}}
	return w
}

func TestTheMenuHasActiveActionsAndStoriesAndNoStepQueueOrState(t *testing.T) {
	t.Parallel()
	w := layout(t)
	body := w.page(home)
	lists := strings.Split(between(body, `<nav class="views"`, "</nav>"), "<ul>")
	if len(lists) != 4 {
		t.Fatalf("the menu has not three lists: %q", lists)
	}
	w.equal("the work", textsOf(linksOf(lists[1])), "Active 2 / 1 / 2", "Actions 2", "Inbox 0", "Stories 8")
	w.has("the numbers of Active in words", lists[1], `<span class="count" role="img" aria-label="for the operator: 2, running: 1, next: 2">`)
	w.equal("the rest", textsOf(linksOf(lists[2])), "Performance 1", "Workflows 1", "Tasks 1", "Machines 1", "Agents 1", "Members")
	w.equal("the repositories", textsOf(linksOf(lists[3])), "Scriptorium 8")
	w = newWorld(t)
	w.equal("the menu of an empty factory", textsOf(viewsOf(w.page(home))), "Active 0 / 0 / 0", "Actions 0", "Inbox 0", "Stories 0", "Performance 1", "Workflows 1", "Tasks 1", "Members", "Scriptorium 0")
	w.apply(func(set *engine.Set) {
		set.Queues = nil
		shelf := set.Workflows["essay"].Steps["shelf"]
		shelf.Queue, shelf.Command = "", "stack"
		set.Workflows["essay"].Steps["shelf"] = shelf
	})
	w.has("the menu without a queue or a schedule", strings.Join(textsOf(viewsOf(w.page(home))), ", "), "Workflows 2, Tasks 0,")
	w.shows(tasks, "Tasks 0", "No queue or schedule starts a workflow.")
	w.shows(home, "No machine has been seen yet.")
}

func TestTheNumberOfActionsInTheMenuIsWhatNeedsTheOperatorAlone(t *testing.T) {
	t.Parallel()
	for _, held := range []bool{false, true} {
		w := newWorld(t)
		w.source.beat(working(4, "nut"))
		w.asks("sto_1", choosing)
		form, open := w.reply("sto_1", "Choose"), 1
		if held {
			w.must(w.book.Pause("sto_1", "", time.Time{}, "no ink", keeper))
			open = 0
		}
		tag, body := "", ""
		menu := func(when, says, label string) {
			t.Helper()
			got := w.get(listed, "If-None-Match", tag)
			switch got.Code {
			case http.StatusOK:
				tag, body = got.Header().Get("ETag"), got.Body.String()
			case http.StatusNotModified:
			default:
				t.Fatalf("on hold %t, %s: Stories answers %d", held, when, got.Code)
			}
			w.equal(fmt.Sprintf("on hold %t, %s", held, when), textsOf(viewsOf(body))[1:2], says)
			w.has(when, between(body, `/needs"`, "</a>"), `role="img" aria-label="`+label+`"`)
		}
		before, label := fmt.Sprintf("Actions %d", open), fmt.Sprintf("for the operator: %d", open)
		menu("before the answer", before, label)
		w.post(form, "option", "2")
		menu("once it was answered", "Actions 0", "for the operator: 0")
		w.post(backOf(w.last()))
		menu("once it was taken back", before, label)
		w.finds(away(), spent(), lacking("sto_1"))
		menu("with what the orchestrator or nobody can mend", before, label)
	}
}

func groupOf(body, name string) string {
	for _, part := range strings.Split(body, `<section class="group">`)[1:] {
		part, _, _ = strings.Cut(part, "</section>")
		if strings.HasPrefix(words(part), name+" ") {
			return part
		}
	}
	return ""
}

func (w *world) grouped(person, name string) (all []string) {
	w.t.Helper()
	for path := home; ; {
		part := groupOf(w.as(person, path), name)
		all = append(all, entriesOf(part)...)
		older := regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindStringSubmatch(part)
		if older == nil {
			return all
		}
		path = home + html.UnescapeString(older[1])
	}
}

func TestActiveInTheMenuCountsWhatNeedsTheOperatorAndTheRowsOfRunningAndNext(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.create("sto_ended", engine.Created{Title: "Ended"})
	w.must(w.book.Move("sto_ended", "binned", "", "no", patron))
	w.raise("sto_carried")
	w.finish(w.toPatron("sto_carried"), engine.Passed, "", patron)
	w.start("sto_carried")
	w.must(w.book.Do(w.offer(), patron, ""))
	for i := range 30 {
		id := fmt.Sprintf("sto_%02d", i)
		w.raise(id)
		w.toInking(id)
	}
	const active = "Active 1 / 1 / 34"
	for _, person := range viewers {
		for _, path := range []string{home, home + "?coming=2", needs, listed, home + "machines"} {
			w.equal("the first entry of "+path+" for "+person, textsOf(viewsOf(w.as(person, path)))[:1], active)
		}
		w.equal("the groups for "+person, headsOf(w.as(person, home)), "Actions 2", "Running 1", "Next 34")
		rows := map[string]bool{}
		for name, want := range map[string]int{"Actions": 2, "Running": 1, "Next": 34} {
			all := w.grouped(person, name)
			for _, id := range all {
				rows[id] = true
			}
			if len(all) != want {
				t.Errorf("%s has %d rows for %s, and not %d: %q", name, len(all), person, want, all)
			}
		}
		if len(rows) != 37 {
			t.Errorf("Active has %d different rows for %s, and not 37", len(rows), person)
		}
	}
	menu := textsOf(viewsOf(w.page(home)))
	only := w.page(listed + "?kind=story")
	if every := w.page(listed); filterOf(every) == filterOf(only) {
		t.Fatalf("no task is open: %s", filterOf(every))
	}
	w.equal("the entry of all stories", menu[3:4], strings.Replace(filterOf(only), "All", "Stories", 1))
	w.finds(away())
	w.equal("the group of a machine in trouble", headsOf(w.page(home))[:1], "Actions 3")
	w.equal("the first entry with a machine in trouble", textsOf(viewsOf(w.page(home)))[:1], active)
}

func TestAC2EachOpenItemIsInOneViewByTheFirstRule(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) {
		set.Rules.Rule = []engine.Rule{{Category: "note", Workflow: "note"}, {Category: "joint", Workflow: "joint"}}
		set.Workflows["note"] = engine.Workflow{Name: "note", Start: "pile", Steps: map[string]engine.Step{"pile": {Queue: "monday", Pass: "kept"}, "kept": {End: true}}}
		set.Workflows["joint"] = engine.Workflow{Name: "joint", Start: "bench", Steps: map[string]engine.Step{"bench": {Gates: [][]string{{"critic", "patron"}}, Pass: "kept"}, "kept": {End: true}}}
		press := set.Workflows["press"]
		press.Steps["rolling"] = engine.Step{Command: "roll", Pass: "folding", Fail: "pressed"}
		press.Steps["folding"] = engine.Step{Command: "fold", Pass: "pressed", Fail: "pressed"}
	})
	w.raise("sto_carried")
	w.finish(w.toPatron("sto_carried"), engine.Passed, "", patron)
	w.start("sto_carried")
	w.must(w.book.Do(w.offer(), patron, ""))
	seen := func(when string, want map[string]string) {
		t.Helper()
		got := map[string]string{}
		for _, l := range filtersOf(w.page(listed))[1:] {
			to, err := url.Parse(l.href)
			w.must(err)
			at := to.Query().Get("show")
			for _, id := range w.walked(listed + l.href) {
				if at == "queues/monday" && id == "queue-monday" {
					continue
				}
				if was := got[id]; was != "" {
					t.Errorf("AC2: %s %s is in %s and in %s", when, id, was, l.href)
				}
				got[id] = at
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("AC2: %s the views hold %v, and not %v", when, got, want)
		}
	}
	seen("a task at its place", map[string]string{"tsk_1": "start/rolling", "sto_carried": "queues/monday"})
	w.work("tsk_1")
	w.start("tsk_1")
	seen("a task past its place", map[string]string{"tsk_1": "queues/monday", "sto_carried": "queues/monday"})
	w.start("tsk_1")

	w.create("sto_both", engine.Created{Category: "joint"})
	w.startAll("sto_both", 2)
	w.create("sto_let", engine.Created{})
	w.work("sto_let")
	w.create("sto_porch", engine.Created{})
	w.raise("sto_idea")
	w.raise("sto_paused")
	w.must(w.book.Pause("sto_paused", "", time.Time{}, "no paper", keeper))
	w.create("sto_pile", engine.Created{Category: "note"})
	w.raise("sto_attic")
	w.must(w.book.Move("sto_attic", "attic", "", "no ink", patron))
	w.raise("sto_cellar")
	w.must(w.book.Move("sto_cellar", "cellar", "", "later", patron))
	w.raise("sto_ended")
	w.must(w.book.Move("sto_ended", "binned", "", "no", patron))
	seen("with two rules for most", map[string]string{"tsk_1": "running", "sto_carried": "queues/monday", "sto_both": "running", "sto_let": "needs", "sto_porch": "before/porch", "sto_idea": "start/idea",
		"sto_paused": "hold", "sto_pile": "start/pile", "sto_attic": "needs", "sto_cellar": "waiting"})
}

func TestAC3EachViewShowsTheNumberOfItsEntries(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(together)
	for i := range 60 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Tags: []string{"strict"}})
	}
	w.toInking("sto_00")
	w.work("sto_00")
	w.startAll("sto_00", 3)
	filters := filtersOf(w.page(listed))
	w.equal("AC3: three gates of one story are one entry", textsOf(filters), "All 60", "Running 1", "idea 59")
	for _, l := range filters {
		if n := len(w.walked(listed + l.href)); !strings.HasSuffix(l.text, fmt.Sprintf(" %d", n)) {
			t.Errorf("AC3: %s has %d entries", l.text, n)
		}
		w.shows(listed+l.href, l.text)
	}
}

func TestTheOverviewSaysHowManyStoriesMayWait(t *testing.T) {
	t.Parallel()
	limit := &engine.Waiting{Min: 2, Max: 2, Last: 1, Window: 1}
	for _, waiting := range []*engine.Waiting{limit, nil} {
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
		if waiting != nil {
			change(waiting)
		}
		if got := w.overview().Intake; strings.HasPrefix(got, "4 stories wait to start, and at most 2 may.") != (waiting != nil) || waiting == nil && got != "" {
			t.Errorf("with the limit %+v the overview says %q", waiting, got)
		}
		w.equal("the filters", textsOf(filtersOf(w.page(listed))), "All 4", "idea 3", "aside 1")
	}
}

const odd = `a/b "c" d`

func oddly(t *testing.T) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) {
		essay := set.Workflows["essay"]
		essay.Steps[odd] = essay.Steps["idea"]
		delete(essay.Steps, "idea")
		essay.Waits = odd
		for name, step := range essay.Steps {
			for _, to := range []*string{&step.Pass, &step.Fail} {
				if *to == "idea" {
					*to = odd
				}
			}
			essay.Steps[name] = step
		}
		for i, route := range essay.Routes {
			if route.To == "idea" {
				essay.Routes[i].To = odd
			}
			for j, from := range route.From {
				if from == "idea" {
					essay.Routes[i].From[j] = odd
				}
			}
		}
		set.Workflows["essay"] = essay
	})
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.work("sto_1")
	w.must(w.book.Move("sto_1", odd, "", "agreed", patron))
	return w
}

func TestTheOlderAddressOfAViewLeadsToItsFilter(t *testing.T) {
	t.Parallel()
	w := layout(t)
	for _, c := range []struct {
		w                *world
		at, open, filter string
	}{
		{w, "running", "sto_runs", "Running 1"}, {w, "stopped", "sto_stopped", "Actions 3"}, {w, "hold", "sto_hold", "On hold 1"}, {w, "waiting", "sto_waits", "Waiting 1"},
		{w, "before/porch", "sto_before", "porch 1"}, {w, "start/idea", "sto_start", "idea 1"},
		{oddly(t), cloud.ViewAt(engine.InStart, odd), "sto_1", odd + " 1"},
	} {
		was := c.w.get(home + c.at + "?page=3&carried=2&open=" + c.open)
		to, err := url.Parse(was.Header().Get("Location"))
		w.must(err)
		if want := (url.Values{"show": {c.at}, "carried": {"2"}, "open": {c.open}}); was.Code != http.StatusFound || to.Path != listed || to.Query().Encode() != want.Encode() {
			t.Errorf("%s answers %d and leads to %s", c.at, was.Code, to)
			continue
		}
		b, item := c.w.browse(to.String())
		if item = b.Follow(item); !strings.Contains(item.URL.Path, "/"+c.open) {
			t.Errorf("%s leads to %s, and not to %s", c.at, item.URL, c.open)
		}
		if got := filterOf(b.Click(item, "←").Body); got != c.filter {
			t.Errorf("%s leads to the filter %q, and not %q", c.at, got, c.filter)
		}
	}
	w.same("the queue opens with its form", w.offers(home+"queues/monday", "ann"), "Start monday")
	for _, stays := range []string{"", "needs", "machines", "agents"} {
		if code := w.get(home + stays).Code; code != http.StatusOK {
			t.Errorf("%q answers %d", stays, code)
		}
	}
	if code := pressed(t).get(epics).Code; code != http.StatusOK {
		t.Errorf("the epics answer %d", code)
	}
	if body := w.page(home + "start/nothing"); filterOf(body) != "nothing 0" || !strings.Contains(words(body), "Nothing fits.") {
		t.Errorf("a step that is gone leads to the filter %q: %s", filterOf(body), words(body))
	}
}

func TestAC5EachViewHasAnAddress(t *testing.T) {
	t.Parallel()
	w := oddly(t)
	for _, w := range []*world{w, layout(t)} {
		for _, l := range viewsOf(w.page(home)) {
			body := w.page(l.href)
			name, _, _ := strings.Cut(l.text, " ")
			title := words(between(body, "<h1>", "</h1>"))
			if strings.Contains(l.href, "repository=") {
				name = "Stories of " + name
			} else {
				title, _, _ = strings.Cut(title, " ")
			}
			if title != name {
				t.Errorf("AC5: %s opens %q, and not %q", l.href, title, name)
			}
			w.equal("AC5: the menu marks at "+l.href, markedOf(body), l.href)
		}
		for _, l := range filtersOf(w.page(listed)) {
			body := w.page(listed + l.href)
			if got := filterOf(body); got != l.text {
				t.Errorf("AC5: %s opens the filter %q, and not %q", l.href, got, l.text)
			}
			w.equal("AC5: the menu marks at "+l.href, markedOf(body), listed)
		}
	}
	w.shows(home+"start/a%2Fb%20%22c%22%20d", odd+" 1", "Ode")
	for _, empty := range []string{"needs", "running", "stopped", "hold", "waiting", "before/porch", "queues/monday", "machines", "agents", "performance"} {
		w.shows(home+empty, "Active")
	}
	w.shows(home+"waiting", "Waiting 0", "Nothing fits.")
	for _, at := range []string{cloud.ViewAt(engine.InStart, odd), cloud.ViewAt(engine.InBefore, "porch"), cloud.ViewAt(engine.InHold, ""), cloud.ViewAt(engine.InActions, ""), cloud.ViewAt(engine.InQueue, "monday"), cloud.StoryAt("sto_1")} {
		w.shows(cloud.PageOf("fac_1")+at, "Active")
	}
	for _, unknown := range []string{"nothing", "start"} {
		if code := w.get(home + unknown).Code; code != http.StatusNotFound {
			t.Errorf("AC5: %s answers %d", unknown, code)
		}
	}
}

func TestActiveShowsActionsRunningAndNextInThisOrder(t *testing.T) {
	t.Parallel()
	w := layout(t)
	calm := w.page(home)
	w.equal("the groups of Active without trouble", headsOf(calm), "Actions 3", "Running 1", "Next 2")
	if old := regexp.MustCompile(`(?i)"[^"/]*\b(stopped|waiting)\b[^"/]*"|>\s*(stopped|waiting)\b`).FindString(regexp.MustCompile(` (class|id|name|value|formaction)="[^"]*"`).ReplaceAllString(calm, "")); old != "" {
		t.Errorf("Active calls something %s", old)
	}
	w.finds(away(), lacking("sto_waits"))
	body := w.page(home)
	w.equal("the groups of Active", headsOf(body), "Actions 5", "Running 1", "Next 2")
	w.equal("the entries of Active", entriesOf(body), "sto_asks", "queue-monday", w.rowAt(noQuill), "sto_stopped", w.rowAt(noServe), "sto_runs", "sto_waits", "sto_queue")
	w.equal("what waits for the orchestrator", []string{w.ageless("what waits for the orchestrator", w.line(home, "s-sto_stopped"))}, "sto_stopped Title of sto_stopped: no ink attic orchestrator for")
}

func TestARowOfNextSaysWhatItWaitsForAndSinceWhen(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC().Truncate(time.Second).Add(-24 * time.Hour)
	w := laidAt(t, func() time.Time { return at }, func(set *engine.Set) {
		set.Gates["ruler"] = engine.Gate{Ask: "ask-the-ruler", Answer: "hear-the-ruler"}
		set.Workflows["essay"].Steps["margin"] = engine.Step{Gates: [][]string{{"ruler"}}, Pass: "printed"}
		essay := set.Workflows["essay"]
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"idea"}, To: "margin"})
		set.Workflows["essay"] = essay
	})
	since := map[string]time.Time{}
	later := func(id string, do func()) {
		t.Helper()
		at = at.Add(time.Hour)
		since[id] = at
		do()
	}
	ids := []string{"sto_carried", "sto_step", "sto_gate", "sto_told", "sto_queue", "sto_outside", "sto_cellar"}
	for _, id := range ids {
		w.raise(id)
	}
	queued := func(id string) {
		t.Helper()
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		later(id, func() { w.start(id) })
	}
	queued("sto_carried")
	later("tsk_1", func() { w.must(w.book.Do(w.offer(), patron, "")) })
	queued("sto_queue")
	later("sto_step", func() { w.toInking("sto_step") })
	later("sto_told", func() { w.toInking("sto_told") })
	w.toInking("sto_gate")
	begun := w.start("sto_gate")
	later("sto_gate", func() { w.finish(begun, engine.Passed, "", machine) })
	w.must(w.book.Move("sto_outside", "margin", "", "measure it", patron))
	later("sto_outside", func() { w.finish(w.start("sto_outside"), engine.Passed, "", machine) })
	w.toInking("sto_cellar")
	later("sto_cellar", func() { w.must(w.book.Move("sto_cellar", "cellar", "", "it is not its turn", patron)) })
	at = at.Add(time.Hour)
	nut := working(4, "nut")
	nut.Offer = json.RawMessage(`{"items":2,"waits":{"sto_told":"no machine has a quill"}}`)
	w.source.hosts = []cloud.Host{nut}
	next := groupOf(w.page(home), "Next")
	for id, want := range map[string]string{
		"sto_step": "waits for a machine: step inking", "sto_gate": "waits for a machine: gate critic", "sto_told": "no machine has a quill",
		"tsk_1": "waits for a machine: step rolling", "sto_carried": "waits for tsk_1, which carries it", "sto_queue": "waits in queue monday",
		"sto_outside": "gate ruler waits for an answer from outside", "sto_cellar": "set aside from inking: it is not its turn",
	} {
		row := rowsOf(next)["s-"+id]
		w.showsField("the row of "+id, w.viewed(home, id), "Why it waits", want)
		if when := `datetime="` + since[id].Format(time.RFC3339) + `"`; !strings.Contains(row, when) {
			t.Errorf("the row of %s has not %s: %s", id, when, row)
		}
	}
}

func headsOf(body string) (heads []string) {
	for _, m := range regexp.MustCompile(`(?s)<section class="group"><h2>(.*?)</h2>`).FindAllStringSubmatch(body, -1) {
		heads = append(heads, words(m[1]))
	}
	return heads
}

func TestAC7TheSearchGroupsByView(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.must(w.book.Reword("sto_5", engine.Created{Title: "Untouched haiku", Text: "Of verse", Repository: "loft"}, patron))
	w.must(w.book.Do(w.offer(), patron, ""))
	w.create("sto_6", engine.Created{Title: "Dropped couplet", Category: "verse"})
	w.must(w.book.Move("sto_6", "binned", "", "no", patron))
	for query, want := range map[string][]string{
		"q=verse":                 {"Actions 2", "idea 1", "monday 1"},
		"q=verse&ended=1":         {"Actions 2", "idea 1", "monday 1", "Ended 1"},
		"step=limbo":              {"Actions 1"},
		"category=verse":          {"Actions 2", "monday 1"},
		"workflow=press":          {"rolling 1"},
		"assignee=scribe":         {"Running 1"},
		"repository=loft":         {"idea 1"},
		"tag=mood%3Awet&tag=long": {"Actions 1"},
		"kind=story":              {"Actions 2", "Running 1", "idea 1", "monday 1"},
		"kind=task":               {"rolling 1"},
		"q=nothing":               nil,
	} {
		w.equal("AC7: "+query, headsOf(w.page(listed+"?"+query)), want...)
	}
	w.shows(listed+"?q=nothing", "Nothing fits.")
	w.shows(listed+"?show=queues%2Fmonday", "Queue monday empty —")
	w.shows(listed+"?show=queues%2Fmonday&open=queue-monday", "Why it waits queue monday holds nothing")
	w.equal("AC7: the entries of a group", ids(w.page(listed+"?q=verse")), "sto_1", "sto_3", "sto_5", "sto_4")
	if body := w.page(listed + "?q=verse"); !strings.Contains(body, `<h2><a href="?q=verse&amp;show=queues%2Fmonday">monday `) {
		t.Errorf("AC7: the group of an entry does not lead to the view:\n%s", body)
	}
	for i := range 101 {
		w.create(fmt.Sprintf("sto_m%03d", i), engine.Created{})
	}
	w.equal("AC7: the second page", headsOf(w.page(listed+"?page=2")), "idea 102", "rolling 1", "monday 1")
	b, page := w.browse(home + "needs")
	if found := b.Open(page.URL.Scheme + "://" + page.URL.Host + regexp.MustCompile(`<form class="list find" method="get" action="([^"]*)">`).FindStringSubmatch(page.Body)[1] + "?q=limerick"); !slices.Equal(ids(found.Body), []string{"sto_3"}) {
		t.Errorf("AC7: the search of a view finds %v", ids(found.Body))
	}
}

func (w *world) everyPage() []string {
	w.t.Helper()
	id := "act_" + strings.Repeat("a", 32)
	w.source.acts = append(w.source.acts, cloud.Act{ID: id, By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Never raised"}, Made: time.Now()})
	w.refuse(w.source.acts[len(w.source.acts)-1], "there is no room")
	paths := []string{listed, listed + "?show=queues%2Fmonday", listed + "?kind=task", listed + "/sto_asks", listed + "/sto_before", home + "acts/" + id}
	for _, l := range w.everyView() {
		paths = append(paths, reach(l))
	}
	return paths
}

func TestAC8TheHeaderHasNoneOfTheThreeLinks(t *testing.T) {
	t.Parallel()
	w := layout(t)
	for _, path := range w.everyPage() {
		for _, l := range linksOf(between(header(w.page(path)), "<nav>", "</nav>")) {
			if slices.Contains([]string{"Overview", "Needs You", "Stories"}, l.text) {
				t.Errorf("AC8: the header of %s leads to %s", path, l.text)
			}
		}
	}
}

func TestAC9EachFormAndActStandsWithItsEntry(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		essay := set.Workflows["essay"]
		inking := essay.Steps["inking"]
		inking.Gates = [][]string{{"critic", "patron"}}
		essay.Steps["inking"] = inking
		essay.Start, essay.Waits = "tray", "idea"
		essay.Steps["tray"] = engine.Step{Gates: [][]string{{"wall"}}}
		set.Gates["wall"] = engine.Gate{Command: "wall"}
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"tray"}, To: "idea", By: []string{"patron"}})
		set.Workflows["essay"] = essay
	})
	let := func(id, title string) map[string]engine.Action {
		t.Helper()
		w.create(id, engine.Created{Title: title})
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
		w.toInking(id)
		w.work(id)
		return w.startAll(id, 2)
	}
	let("sto_both", "Both")
	asks := let("sto_asks", "Asks")
	shelf := let("sto_shelf", "Shelf")
	w.finish(asks["critic"], engine.Passed, "", machine)
	w.finish(shelf["critic"], engine.Passed, "", machine)
	w.finish(shelf["patron"], engine.Passed, "", patron)
	w.start("sto_shelf")
	w.create("sto_tray", engine.Created{Title: "Tray"})
	w.same("AC9: in Running", w.offersOpened(home+"running", "ann"), "Reason Yes No")
	w.equal("AC9: Running holds", entriesOf(w.page(home+"running")), "sto_both")
	w.equal("AC9: Actions holds", entriesOf(w.page(home+"needs")), "sto_asks", "queue-monday")
	w.same("AC9: in Actions", w.offersOpened(home+"needs", "ann"), "Reason Yes No", "Start monday")
	w.same("AC9: on Active", w.offersOpened(home, "ann"), "Reason Yes No", "Start monday", "Reason Yes No")
	w.same("AC9: before the place", w.offersOpened(home+"before/tray", "ann"))
	w.same("AC9: in the queue", w.offersOpened(filter("queues/monday"), "ann"), "Start monday")

	w.post(w.form(filter("queues/monday"), "Start monday"))
	w.post(w.form(home+"needs", "Yes No"), "answer", "yes")
	w.source.acts = append(w.source.acts, cloud.Act{ID: idOf(1), By: "Claude for ann", Person: "ann", What: cloud.ActChange, About: "sto_tray", Story: &cloud.Story{Title: "Tray"}, Made: time.Now()})
	w.shows(home+"queues/monday", "ann asked: start monday waits")
	w.hides(home+"needs", "start monday")
	w.shows(home+"needs?open=queue-monday", "ann asked: start monday waits")
	w.hides(home, "start monday", "change of the story")
	w.shows(home+"needs?open=sto_asks", "ann asked: answer yes waits")
	w.shows(home+"?open=sto_asks", "ann asked: answer yes waits")
	w.shows(home+"before/tray?open=sto_tray", "Claude for ann asked: change of the story waits")
	for path, id := range map[string]string{home + "needs": "sto_asks", home + "before/tray": "sto_tray"} {
		if view := w.viewed(path, id); !strings.Contains(view, "ann asked:") {
			t.Errorf("AC9: at %s the act does not stand with %s:\n%s", path, id, view)
		}
	}
	if row := w.line(home+"needs", "queue-monday"); !strings.Contains(row, `href="/f/fac_1/queues/monday?in=needs"`) {
		t.Errorf("AC9: the entry of the queue does not lead to its view: %s", row)
	}
}

func TestAC9TheActOfAStoryOnHoldStandsWithIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.must(w.book.Pause("sto_1", "sto_2", time.Time{}, "the same ink", keeper))
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActChange, About: "sto_1", Story: &cloud.Story{Title: "Ode"}, Made: time.Now()}}
	w.shows(home+"hold?open=sto_1", "ann asked: change of the story waits")
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	w.shows(home+"hold?open=sto_1", "ann asked: change of the story waits")
}

func TestAC10MachinesStartsWithTheCommitAndTheLoad(t *testing.T) {
	t.Parallel()
	w := layout(t)
	text := words(between(w.page(home+"machines"), `<div class="entries">`, `<nav class="labels"`))
	last := -1
	for _, part := range []string{"applied ", "Atelier", "Machine nut alias :m4 orchestrator :active check :unchecked role :all"} {
		at := strings.Index(text, part)
		if at <= last {
			t.Errorf("AC10: %q stands at %d, after %d: %s", part, at, last, text)
		}
		last = at
	}
	w.hides(home, "applied ", "at most 15 may", "Atelier")
}

func TestAC11NoPageRaisesAStory(t *testing.T) {
	t.Parallel()
	w := layout(t)
	for _, path := range w.everyPage() {
		body := w.page(path)
		if strings.Contains(body, "/new") || strings.Contains(words(body), "New story") {
			t.Errorf("AC11: %s leads to the form of a new story", path)
		}
		if strings.Contains(path, "/acts/") && strings.Contains(body, `class="write"`) {
			t.Errorf("AC11: %s offers the form of a new story", path)
		}
	}
	if code := w.get(home + "new").Code; code != http.StatusNotFound {
		t.Errorf("AC11: the page new answers %d", code)
	}
	if code := w.post(offered{action: home + "new", fields: url.Values{"title": {"Ode"}, "seed": {"x"}, "do": {"send"}}}).Code; code != http.StatusNotFound || len(w.source.acts) != 1 {
		t.Errorf("AC11: a new story that is sent answers %d", code)
	}
}

func TestAC12TheViewsHaveTheNamesOfTheFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Queues = map[string]engine.Queue{"friday": set.Queues["monday"]}
		set.Rules.Default = "tale"
		set.Workflows = map[string]engine.Workflow{"press": set.Workflows["press"], "tale": {Name: "tale", Start: "gather", Waits: "sift", Steps: map[string]engine.Step{
			"gather": {Gates: [][]string{{"worthy"}}, Pass: "sift"}, "sift": {Command: "sift", Pass: "bind"}, "bind": {Queue: "friday", Pass: "told"}, "told": {End: true}}}}
		set.Groups = nil
	})
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, engine.Created{})
	}
	for range 2 {
		w.work("sto_1")
		w.start("sto_1")
	}
	w.work("sto_2")
	w.start("sto_2")
	w.equal("AC12: the views", textsOf(filtersOf(w.page(listed))), "All 4", "Actions 1", "gather 1", "sift 1", "friday 1")
}

func TestAC14EveryViewAndEntryIsReachedWithoutScripts(t *testing.T) {
	t.Parallel()
	const all = 130
	w := laid(t, nil)
	for i := range all {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{})
		if i < 30 {
			continue
		}
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
		switch {
		case i < 60:
			w.toPatron(id)
		case i < 90:
			w.toInking(id)
			w.start(id)
		}
	}
	b, start := w.browse(home)
	list, err := start.URL.Parse(filter("start/idea"))
	w.must(err)
	for from, links := range map[string]func(string) []link{start.URL.String(): viewsOf, list.String(): func(body string) []link { return filtersOf(body)[1:] }} {
		seen, visited := map[string]bool{}, map[string]bool{}
		for todo := []string{from}; len(todo) != 0; todo = todo[1:] {
			if visited[todo[0]] {
				continue
			}
			visited[todo[0]] = true
			page := b.Open(todo[0])
			for _, id := range entriesOf(page.Body) {
				if !strings.HasPrefix(id, "repository-") && !strings.HasPrefix(id, "workflow-") {
					seen[id] = true
				}
			}
			next := links(page.Body)
			for _, l := range linksOf(page.Body) {
				if l.text == "Older" {
					next = append(next, l)
				}
			}
			for _, l := range next {
				to, err := page.URL.Parse(l.href)
				w.must(err)
				todo = append(todo, to.String())
			}
		}
		if len(seen) != all {
			t.Errorf("AC14: from %s %d pages lead to %d entries, and not %d", from, len(visited), len(seen), all)
		}
	}
}

func TestAC15AViewAsksTheStoreOnce(t *testing.T) {
	t.Parallel()
	for _, n := range []int{3, 60} {
		w := layout(t)
		for i := range n {
			id := fmt.Sprintf("sto_%02d", i)
			w.raise(id)
			w.toPatron(id)
			w.create("sto_b"+id, engine.Created{})
		}
		w.post(w.form(home+"needs", "Yes No"), "answer", "yes")
		w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]) + 1)
		w.must(w.source.settled(t.Context()))
		asks := func(path string) int {
			t.Helper()
			s := w.source
			s.listed, s.states, s.asked, s.about, s.read = 0, 0, 0, 0, 0
			w.page(path)
			if s.listed != 1 || s.states != 1 || s.asked != 1 || s.about > 1 || s.read != 0 {
				t.Errorf("AC15: with %d more, %s asks %d times for the factories, %d for the state, %d for the hosts and %d for the acts, and reads %d events", n, path, s.listed, s.states, s.asked, s.about, s.read)
			}
			return s.about
		}
		for _, l := range w.everyView() {
			asks(reach(l))
		}
		calm := asks(home + "needs")
		w.finds(away(), spent(), lacking("sto_waits"))
		w.must(w.source.settled(t.Context()))
		for _, path := range []string{home + "needs", fmt.Sprintf("%s/%d", needs, w.numberOf(noQuill))} {
			if got := asks(path); got != calm {
				t.Errorf("with a blocker %s asks %d times for the acts, and without %d", path, got, calm)
			}
		}
	}
}

func TestAC17FinishNextIsGone(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.raise("sto_later", "after:sto_start")
	for _, path := range w.everyPage() {
		if text := strings.ToLower(words(w.page(path))); strings.Contains(text, "finish next") || strings.Contains(text, "holds back") {
			t.Errorf("AC17: %s holds the list: %s", path, text)
		}
	}
}

func TestAC18WhatHoldsBackMostIsFirst(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	waits := func(n int, on string) {
		t.Helper()
		for i := range n {
			w.create(fmt.Sprintf("dep_%s_%d", on, i), engine.Created{Tags: []string{"after:" + on}})
		}
	}
	places := map[string]func(id string){
		"before/porch": func(id string) { w.create(id, engine.Created{}) },
		"start/idea":   func(id string) { w.raise(id) },
		"queues/monday": func(id string) {
			w.raise(id)
			w.finish(w.toPatron(id), engine.Passed, "", patron)
			w.start(id)
		},
		"waiting": func(id string) { w.raise(id); w.toInking(id) },
	}
	for path, put := range places {
		name := strings.ReplaceAll(path, "/", "_")
		want := []string{}
		for _, n := range []string{"a", "b", "c", "d", "e"} {
			put(name + "_" + n)
			want = append(want, name+"_"+n)
		}
		waits(1, want[1])
		waits(3, want[3])
		waits(1, want[2])
		want = []string{want[3], want[1], want[2], want[0], want[4]}
		got := slices.DeleteFunc(w.walked(filter(path)), func(id string) bool { return !strings.HasPrefix(id, name) })
		w.equal("AC18: "+path, got, want...)
	}
}

func TestAC19NoEntrySaysThatItIsStopped(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	w.raise("sto_1")
	w.raise("sto_2", "after:sto_1")
	w.must(w.book.Move("sto_1", "cellar", "", "later", patron))
	o, err := w.answers().Overview(t.Context(), "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
	w.must(err)
	if data, _ := json.Marshal(o); !strings.Contains(string(data), `"stopped_or_needs_a_person":true`) {
		t.Fatalf("AC19: nothing that holds another back is stopped: %s", data)
	}
	w.equal("AC19: what waits", entriesOf(w.page(home+"waiting")), "sto_1")
	for _, l := range w.everyView() {
		w.hides(reach(l), "is stopped or needs a person")
	}
}

func tagged(t *testing.T, depends string) *world {
	t.Helper()
	w := newWorld(t)
	if depends != "" {
		w.apply(func(set *engine.Set) { set.Depends = engine.Depends{Tag: depends, MetBy: []string{"printed"}} })
	}
	w.create("sto_1", engine.Created{Category: "verse", Tags: []string{"mood:wet", "long"}})
	w.finish(w.toPatron("sto_1"), engine.Passed, "", patron)
	w.start("sto_1")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.must(w.book.Describe("tsk_1", "round", []string{"long"}, patron))
	w.create("sto_2", engine.Created{Category: "verse", Tags: []string{"after:sto_1", "long"}})
	w.create("sto_3", engine.Created{Category: "prose", Tags: []string{"gone"}})
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	return w
}

func TestAC20TheLabelsAreThoseOfAllOpenItems(t *testing.T) {
	t.Parallel()
	w := tagged(t, "after")
	for _, path := range []string{home, home + "needs", listed} {
		body := w.page(path)
		w.equal("AC20: the lists of labels", labelLists(body), "Tags")
		w.equal("AC20: the labels", textsOf(linksOf(labelsOf(body, "Tags"))), "tag:long 3", "category:verse 2", "category:round 1", "mood:wet 1")
	}
	w.equal("AC20: with no name for what waits", textsOf(linksOf(labelsOf(tagged(t, "").page(home), "Tags"))), "tag:long 3", "category:verse 2", "category:round 1", "after:sto_1 1", "mood:wet 1")
}

func TestAC21ALabelOpensTheSearch(t *testing.T) {
	t.Parallel()
	w := tagged(t, "after")
	long := strings.Repeat("x&", 450)
	w.create("sto_4", engine.Created{Category: long, Tags: []string{long, "mood:wet"}})
	labels := linksOf(labelsOf(w.page(home), "Tags"))
	if len(labels) != 6 {
		t.Errorf("AC21: there are %d labels", len(labels))
	}
	for _, l := range labels {
		body := w.page(l.href)
		if found := len(ids(body)); !strings.HasPrefix(l.href, listed+"?") || !strings.HasSuffix(l.text, fmt.Sprintf(" %d", found)) {
			t.Errorf("AC21: %.60s finds %d entries, and its label is %.60s", l.href, found, l.text)
		}
		name := l.text[:strings.LastIndex(l.text, " ")]
		if title := words(between(body, "<h1>", "</h1>")); !strings.HasPrefix(title, "Stories") || !strings.Contains(strings.ReplaceAll(words(between(body, `<div class="picked">`, "</div>")), " :", ":"), name) {
			t.Errorf("AC21: %.60s opens %q without its filter", l.href, title)
		}
		w.equal("AC21: the menu marks", markedOf(body), listed)
	}
}

func TestAC22TenLabelsAreShownAndTheOthersOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 25 {
		w.create(fmt.Sprintf("sto_%02d", i), engine.Created{Category: fmt.Sprintf("c%02d", 11-i%12), Tags: []string{fmt.Sprintf("t%02d", 11-i%12)}})
	}
	first, others, found := strings.Cut(labelsOf(w.page(home), "Tags"), "<details>")
	want := []string{"category:c11 3", "tag:t11 3"}
	for _, kind := range []string{"category:c", "tag:t"} {
		for i := range 11 {
			want = append(want, fmt.Sprintf("%s%02d 2", kind, i))
		}
	}
	w.equal("AC22: the first", textsOf(linksOf(first)), want[:10]...)
	w.equal("AC22: the others", textsOf(linksOf(others)), want[10:]...)
	if !found || !strings.Contains(others, "<summary>14 more</summary>") {
		t.Errorf("AC22: the others cannot be opened: %s", others)
	}
	few := newWorld(t)
	for _, id := range []string{"sto_1", "sto_2"} {
		few.create(id, engine.Created{Category: "verse", Tags: []string{"long", "mood:wet"}})
	}
	if body := few.page(home); strings.Contains(between(body, `<nav class="labels"`, "</nav>"), "<details>") {
		t.Error("AC22: with fewer than ten there is something to open")
	}
}

func TestATagOfOneOpenStoryStandsUnderMore(t *testing.T) {
	t.Parallel()
	w := tagged(t, "after")
	w.create("sto_4", engine.Created{Category: "ode", Tags: []string{"both", "alone", "past"}})
	w.create("sto_5", engine.Created{Category: "verse", Tags: []string{"both"}})
	w.create("sto_6", engine.Created{Category: "verse", Tags: []string{"past"}})
	w.must(w.book.Move("sto_6", "binned", "", "no", patron))
	w.must(w.book.Describe("tsk_1", "round", []string{"mood:wet"}, patron))
	parts := func() (first, others []string) {
		shown, more, _ := strings.Cut(labelsOf(w.page(home), "Tags"), "<details>")
		return textsOf(linksOf(shown)), textsOf(linksOf(more))
	}
	first, others := parts()
	w.equal("the categories and the tags of several stories", first, "category:verse 3", "tag:both 2", "tag:long 2", "category:ode 1", "category:round 1")
	w.equal("the tags of one open story", others, "mood:wet 2", "tag:alone 1", "tag:past 1")

	w = newWorld(t)
	w.create("sto_1", engine.Created{Tags: []string{"alone"}})
	first, others = parts()
	w.equal("with one story, the first tags", first)
	w.equal("with one story, the others", others, "tag:alone 1")
	w.shows(home, "Tags 1 more tag:alone 1")
}

func (w *world) starts(name, machine string, serving ...string) (ids []string) {
	w.t.Helper()
	ids, err := w.book.StartSchedule(name, machine, serving, func() (string, error) {
		return fmt.Sprintf("tsk_run%d", len(w.source.events["fac_1"])), nil
	}, engine.Client("ann", "ann"))
	w.must(err)
	return ids
}

func (w *world) ends(id string, v engine.Verdict, answer, reason string) {
	w.t.Helper()
	r := w.start(id).Answer(v, reason)
	r.Answer = answer
	w.must(w.book.Finish(r, machine))
	w.must(w.book.Do(w.next(id), machine, ""))
}

func TestTheSchedulesOfATaskStandInItsViewWithTheirForms(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const machines, view = "/f/fac_1/machines", tasks + "/workflow-sweeping"
	w.hides(machines, "Schedules")
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true}, {ID: 7, Machine: "box", Serves: true}}
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{
			"audit": {Workflow: "sweeping", At: "02:30", Zone: "Europe/Berlin", On: engine.OnFactory, Repository: "attic"},
			"dust":  {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"},
		}
	})
	body := w.page(tasks)
	operations := between(between(body, `<nav class="views"`, "</nav>"), "<h2>Operations</h2>", "</ul>")
	w.equal("the menu", textsOf(linksOf(operations)), "Performance 1", "Workflows 1", "Tasks 2", "Machines 2", "Members")
	w.equal("the marked entry", markedOf(body), tasks)
	w.equal("the rows", entriesOf(body), "workflow-press", "workflow-sweeping")
	if heads := words(between(body, "<thead>", "</thead>")); heads != "ID Title Last run Updated" {
		t.Errorf("the columns are %q", heads)
	}
	if rows := entriesOf(w.page(machines)); len(rows) != 2 || slices.ContainsFunc(rows, func(key string) bool { return strings.HasPrefix(key, "schedule-") }) {
		t.Errorf("the page Machines has the rows %q", rows)
	}
	w.hides(machines, "every 6h0m0s")
	w.has("the task", words(w.line(tasks, "workflow-sweeping")), "Task sweeping start :schedule audit; schedule dust state :waits when :at 02:30 Europe/Berlin; every 6h0m0s due :20")
	shows := func(name string, want ...string) {
		t.Helper()
		w.has("the part of "+name, words(partOf(w.page(view), name)), want...)
	}
	const audit, dust = "audit", "dust"
	shows(audit, "audit State waits", "When at 02:30 Europe/Berlin", "Workflow sweeping", "Once for the factory", "The factory the next at", "No run has ended.")
	shows(dust, "dust State waits", "When every 6h0m0s", "Once for each machine", "box the next at", "No run has ended.")
	idle := w.starts("dust", "host 4", "host 4", "host 7")[0]
	w.ends(idle, engine.Passed, engine.FoundNothing, "no dust")
	fails := w.starts("dust", "host 7", "host 4", "host 7")[0]
	w.ends(fails, engine.Failed, "", "the broom broke")
	goes := w.starts("audit", "", "host 4", "host 7")[0]

	w.has("a task that goes on", words(w.line(tasks, "workflow-sweeping")), "schedule dust state :runs")
	shows(audit, "State runs", goes+" goes since")
	shows(dust, "State waits", "nut the next at", "box the next at", "result :found nothing to do began :", " reason :no dust machine :nut ", "result :failed began :", " reason :the broom broke machine :box ")
	for _, id := range []string{idle, fails} {
		if !strings.Contains(partOf(w.page(view), dust), `href="`+listed+"/"+id+"?in=") {
			t.Errorf("the opened schedule does not lead to its run %s", id)
		}
	}
	w.shows("/f/fac_1/stopped", "the last run of schedule dust failed: the broom broke")
	w.hides("/f/fac_1/stories?ended=1", idle)
	w.shows("/f/fac_1/stories/"+idle, "Schedule dust on nut: found nothing to do: no dust")
	w.same("ann, whom the factory names", w.offersOpened(tasks, "ann"), "Reason Hold schedule audit", "Start schedule dust on nut", "Start schedule dust on box", "Reason Hold schedule dust")
	w.same("eve, whom it does not name", w.offersOpened(tasks, "eve"))
	for _, path := range []string{listed + "/" + goes, opens(listed+"?kind=task", goes)} {
		w.shows(path, goes)
		w.same("a run that goes, which is a task, at "+path, w.offers(path, "ann"))
	}

	for text, want := range map[string]cloud.Act{
		"Start schedule dust on box": {About: "dust", To: cloud.ScheduleStart, At: "box"},
		"Hold schedule dust":         {About: "dust", To: cloud.ScheduleHold, Reason: "the broom is away"},
	} {
		w.source.acts = nil
		var more []string
		if want.Reason != "" {
			more = []string{"reason", want.Reason}
		}
		sent := w.post(w.form(tasks, text), more...)
		if sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
			t.Fatalf("%s is answered with %d, and sent %+v", text, sent.Code, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != cloud.ActSchedule || a.About != want.About || a.To != want.To || a.At != want.At || a.Reason != want.Reason {
			t.Errorf("%s sent %+v", text, a)
		}
		if to := sent.Header().Get("Location"); to != view {
			t.Errorf("%s leads to %s, and not to its task", text, to)
		}
		shows(want.About, "ann asked: "+strings.ToLower(text[:1])+text[1:]+" waits")
	}
	w.source.acts = nil
	if sent := w.post(w.form(tasks, "Hold schedule dust")); sent.Code == http.StatusSeeOther {
		t.Error("a hold without a reason is sent")
	}
	w.must(w.book.HoldSchedule("dust", "the broom is away", engine.Client("ann", "ann")))
	shows(dust, "State on hold", "On hold by ann: the broom is away, since")
	w.same("a schedule on hold", w.offersOpened(tasks, "ann"), "Reason Hold schedule audit", "Start schedule dust on nut", "Start schedule dust on box", "Unhold schedule dust")
}

func TestAStuckTrialStandsWithItsStoryAndInNoNumberOfActions(t *testing.T) {
	t.Parallel()
	var tried *engine.Set
	w := laid(t, func(set *engine.Set) {
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
		of := *set
		of.Source = "rev-sto_1"
		tried = &of
	})
	w.create("sto_1", engine.Created{Title: "Ode to rain"})
	for _, id := range []string{"try_asks", "try_gate"} {
		w.must(w.book.Try(id, engine.Created{Title: "Sonnet of dust", Revision: engine.Revision{ID: "rev-" + id}}, tried, patron))
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
	}
	action, err := w.book.Ask("try_asks", engine.Call{Kind: engine.CallDo, Title: "Buy ink", Reason: "it is out", Steps: []string{"Go"}}, keeper)
	w.must(err)
	w.toPatron("try_gate")
	w.equal("the menu", textsOf(viewsOf(w.page(home)))[:2], "Active 0 / 0 / 0", "Actions 0")
	w.equal("the groups of Active", headsOf(w.page(home)), "Actions 0", "Running 0", "Next 0")
	w.hides(home+"needs", "try_asks", "try_gate", "Sonnet of dust")
	if tile := words(w.tiles()["Scriptorium"]); !strings.Contains(tile, "Actions 0") {
		t.Errorf("the tile counts a trial under Actions: %s", tile)
	}
	for _, id := range []string{"try_asks", "try_gate"} {
		w.has("a trial under Waiting", words(w.line(filter(engine.InWaiting), "s-"+id)), "Sonnet of dust "+map[string]string{"try_asks": "idea", "try_gate": "inking"}[id]+" orchestrator for ")
	}
	if got := w.openedAt(filter(engine.InWaiting), "s-try_gate"); !strings.Contains(got, "Who orchestrator") {
		t.Errorf("the question of a trial is not for the orchestrator: %s", got)
	}
	reasons := []string{fmt.Sprintf("its trial try_asks at idea cannot go on: waits for the orchestrator, action %d: Buy ink", action), "its trial try_gate at inking cannot go on: gate patron asks patron"}
	w.shows(listed+"?open=sto_1", reasons...)
	w.shows(listed+"/sto_1", reasons...)
	w.equal("the search", ids(w.page(listed+"?q=sonnet")), "try_asks", "try_gate")
}

func housed(t *testing.T) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) { set.Repositories = []string{"Scriptorium", "loft", "abbey", "quiet"} })
	for _, s := range []struct {
		id, repository, category string
		tags                     []string
	}{
		{"sto_ode", "loft", "verse", []string{"long"}},
		{"sto_held", "loft", "verse", []string{"long", "mood:wet"}},
		{"sto_ended", "loft", "verse", []string{"long"}},
		{"sto_loft", "loft", "prose", nil},
		{"sto_psalm", "abbey", "verse", []string{"long", "holy"}},
		{"sto_abbey", "abbey", "prose", nil},
		{"sto_plain", "", "verse", []string{"long"}},
		{"sto_named", "Scriptorium", "prose", nil},
	} {
		w.create(s.id, engine.Created{Title: "Title of " + s.id, Repository: s.repository, Category: s.category, Tags: s.tags})
		w.work(s.id)
	}
	w.must(w.book.Pause("sto_held", "", time.Time{}, "no paper", keeper))
	w.must(w.book.Move("sto_ended", "binned", "", "no", patron))
	for _, id := range []string{"sto_loft", "sto_abbey"} {
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
	}
	w.queued("sto_loft", "sto_abbey")
	w.must(w.book.Do(w.offer(), patron, ""))
	return w
}

func repositoriesOf(body string) []link {
	return linksOf(between(between(body, `<nav class="views"`, "</nav>"), "<h2>Repos</h2>", "</ul>"))
}

func TestTheMenuListsEachRepositoryWithItsOpenStories(t *testing.T) {
	t.Parallel()
	w := housed(t)
	body := w.page(home)
	var heads []string
	for _, m := range regexp.MustCompile(`<h2>([^<]*)</h2>`).FindAllStringSubmatch(between(body, `<nav class="views"`, "</nav>"), -1) {
		heads = append(heads, m[1])
	}
	w.equal("the headings of the menu", heads, "Operations", "Repos")
	w.equal("the repositories", textsOf(repositoriesOf(body)), "loft 3", "abbey 2", "quiet 0", "Scriptorium 2")
	w.apply(func(set *engine.Set) {
		set.Repositories = []string{"loft", "abbey", "quiet"}
		set.Applies = &engine.Applies{Workflow: "note", By: []string{"patron"}, Repository: "abbey"}
		set.Rules.Rule = []engine.Rule{{Category: "note", Workflow: "note"}}
		set.Workflows["note"] = engine.Workflow{Name: "note", Start: "pile", Steps: map[string]engine.Step{"pile": {Command: "fold", Pass: "kept"}, "kept": {End: true}}}
	})
	w.equal("the repositories of a factory that lives in abbey", textsOf(repositoriesOf(w.page(home))), "loft 3", "quiet 0", "Scriptorium 4")
}

func TestTheFactorysOwnRepositoryIsListedOnceUnderTheNameOfTheFactory(t *testing.T) {
	t.Parallel()
	w := housed(t)
	w.apply(func(set *engine.Set) {
		set.Repositories, set.Own = []string{"abbey", "loft", "quiet"}, []string{"abbey"}
	})
	w.equal("the repositories", textsOf(repositoriesOf(w.page(home))), "loft 3", "quiet 0", "Scriptorium 4")
	w.apply(func(set *engine.Set) {
		set.Repositories, set.Own = []string{"Scriptorium", "abbey", "loft", "quiet"}, []string{"abbey"}
	})
	w.equal("beside another repository with the name of the factory", textsOf(repositoriesOf(w.page(home))), "Scriptorium 1", "loft 3", "quiet 0", "abbey 3")
}

func TestAStoryThatTheOrchestratorMayMoveIsNotInAmber(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) {
		essay := set.Workflows["essay"]
		essay.Steps["vault"] = engine.Step{Park: true}
		essay.Routes[len(essay.Routes)-1].By = []string{"patron", engine.Orchestrator}
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"*"}, To: "vault"}, engine.Route{From: []string{"vault"}, To: "idea", By: []string{"patron"}})
		set.Workflows["essay"] = essay
	})
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, engine.Created{Title: "Title of " + id})
		w.work(id)
	}
	says := func(when, id, who string, amber bool) {
		t.Helper()
		row := w.line(needs, "s-"+id)
		w.has(when, words(row), id+" ", " "+who+" ")
		w.has(when+", opened", w.openedAt(needs, "s-"+id), "who :"+who)
		if strings.Contains(row, "tone-waiting") != amber {
			t.Errorf("%s: %s is in amber: %t\n%s", when, id, !amber, row)
		}
	}
	numbers := func(when string, amber bool) {
		t.Helper()
		if tile := w.tiles()["Scriptorium"]; strings.Contains(tile, `<dd class="tone-waiting">1</dd>`) != amber {
			t.Errorf("%s: Actions on the tile is in amber: %t\n%s", when, !amber, tile)
		}
		if entry := between(w.page(home), `/needs"`, "</a>"); strings.Contains(entry, "tone-waiting") != amber {
			t.Errorf("%s: Actions in the menu is in amber: %t\n%s", when, !amber, entry)
		}
	}
	const both, one = "while the orchestrator may move both", "once one waits for the patron alone"
	says(both, "sto_1", engine.Orchestrator, false)
	says(both, "sto_2", engine.Orchestrator, false)
	numbers(both, false)
	w.equal(both, entriesOf(w.page(needs)), "sto_1", "sto_2")

	w.must(w.book.Move("sto_2", "vault", "", "no ink", patron))
	says(one, "sto_1", engine.Orchestrator, false)
	says(one, "sto_2", engine.Operator, true)
	numbers(one, true)
	w.equal(one, entriesOf(w.page(needs)), "sto_2", "sto_1")
}

func hub(t *testing.T, then func(w *world, set *engine.Set)) *world {
	t.Helper()
	w := before(newWorld(t))
	of := func(set *engine.Set) {
		full(set)
		set.Repositories, set.Inbox.Name = []string{"desk", "loft", "abbey-by-the-river-end"}, "Letters to the scribes of the abbey"
	}
	w.apply(of)
	w.create("sto_1", engine.Created{Title: "Ode to rain", Repository: "loft", Tags: []string{"aim:sea"}})
	w.wishes("sto_wish", "One gate less", "The critic is slow.", "cy")
	if then != nil {
		set, err := engine.Load("testdata/factory")
		w.must(err)
		of(set)
		then(w, set)
	}
	w.must(w.book.Describe("sto_1", "verse", []string{"aim:sea"}, patron))
	w.source.crew, w.source.slack, w.source.github = staffed(), &cloud.SlackLink{}, &cloud.GitHubLink{}
	nut := working(4, "nut")
	nut.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}}
	w.source.beat(nut, working(5, "attic"))
	w.lengthens()
	return w
}

type frame struct {
	Groups, Entries, Marked []string
	Search, Title           string
}

func frameOf(body string) (f frame) {
	menu := between(body, `<nav class="views"`, "</nav>")
	for _, m := range regexp.MustCompile(`<h2>([^<]*)</h2>`).FindAllStringSubmatch(menu, -1) {
		f.Groups = append(f.Groups, m[1])
	}
	for _, m := range regexp.MustCompile(`<a href="([^"]*)"[^>]*>([^<]*)`).FindAllStringSubmatch(menu, -1) {
		f.Entries = append(f.Entries, strings.TrimSpace(m[2])+" "+m[1])
	}
	f.Marked, f.Search = markedOf(body), between(body, `<form class="list find"`, "</form>")
	title, _, _ := strings.Cut(between(body, "<h1", "</h1>"), "<span")
	_, title, _ = strings.Cut(title, ">")
	f.Title = strings.TrimSpace(title)
	return f
}

func TestAPageThatIsReadHasTheMenuAndTitleOfThePageThatComes(t *testing.T) {
	t.Parallel()
	w := hub(t, nil)
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode to rain"}, Made: time.Now()}}
	untitled := []string{listed + "/sto_1", home + "acts/" + idOf(1)}
	type opened struct {
		rights []string
		path   string
	}
	var all []opened
	read := map[string]string{}
	for _, rights := range [][]string{{"see"}, {"see", "manage"}, {"follow"}, {"follow", "manage"}, {"manage"}} {
		w.source.rights = rights
		var paths []string
		if slices.Contains(rights, "manage") {
			paths = append(paths, membersAt)
		}
		if slices.Contains(rights, "follow") {
			paths = append(append(paths, home), untitled...)
		}
		if slices.Contains(rights, "see") {
			paths = []string{home + "status", listed + "?q=99999", listed + "/sto_1"}
			for _, l := range viewsOf(w.asItIs(home)) {
				paths = append(paths, l.href)
			}
		}
		if len(rights) == 2 && rights[0] == "see" {
			paths = append(paths, home+"slack", home+"github")
		}
		for _, path := range paths {
			all, read[fmt.Sprint(rights, path)] = append(all, opened{rights, path}), w.asItIs(path)
		}
	}
	w.makes()
	w.restart()
	for _, o := range all {
		w.source.rights = o.rights
		what := fmt.Sprintf("%s with the rights %q", o.path, o.rights)
		before, after := read[fmt.Sprint(o.rights, o.path)], w.page(o.path)
		was, is := frameOf(before), frameOf(after)
		titled := !slices.Contains(untitled, o.path)
		if !titled {
			is.Title = ""
		}
		if fmt.Sprintf("%q", was) != fmt.Sprintf("%q", is) {
			t.Errorf("%s has while it is read\n%q\nand then\n%q", what, was, is)
		}
		if was.Title == "" && titled || header(before) != header(after) {
			t.Errorf("%s has the title %q and the head\n%s\nand then\n%s", what, was.Title, header(before), header(after))
		}
		var counts []string
		for _, m := range regexp.MustCompile(`([^<>]*)<(?:span|div) class="(?:count|[^"]*\bbone)\b[^>]*>(?:[^<]|<[^/])`).FindAllStringSubmatch(before, -1) {
			counts = append(counts, strings.TrimSpace(m[1]))
		}
		want := []string{"Machines", "Agents"}
		if o.rights[0] != "see" {
			want = nil
		}
		w.equal("the counts of "+what, counts, want...)
		for _, unknown := range []string{"<tr", "<h2>Tags", "Ode to rain", "One gate less"} {
			if strings.Contains(before, unknown) {
				t.Errorf("%s shows %q while it is read", what, unknown)
			}
		}
	}
}

func TestAMenuThatCannotKnowOfAProcessRequestPutsItBelowWhatItShows(t *testing.T) {
	t.Parallel()
	w := hub(t, func(w *world, set *engine.Set) {
		set.Requests, set.Applies = nil, nil
		_, err := w.book.Bring(set, engine.Brought{As: engine.AsRepair, Reason: "nobody takes them", Cannot: "it cannot be loaded"}, "", nil, patron)
		w.must(err)
	})
	before := frameOf(w.asItIs(home))
	w.makes()
	w.restart()
	after := frameOf(w.page(home))
	w.equal("the groups while it is read", before.Groups, "Operations")
	w.equal("the groups", after.Groups, "Operations", "Repos")
	n := len(before.Entries)
	if n >= len(after.Entries) || !slices.Equal(before.Entries, after.Entries[:n]) || after.Entries[n] != "Process "+wanted {
		t.Errorf("the menu is %q while it is read, and then %q", before.Entries, after.Entries)
	}
}
