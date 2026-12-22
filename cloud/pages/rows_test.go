package pages_test

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func offer(t *testing.T, o cloud.Offer) json.RawMessage {
	t.Helper()
	text, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

var (
	oneRow  = regexp.MustCompile(`(?s)<tr id="([^"]+)".*?</tr>(?:\s*<tr class="detail".*?</tr>)?`)
	openers = regexp.MustCompile(`<a class="opens" href="([^"]*)" aria-expanded="(true|false)">`)
	link    = regexp.MustCompile(`<a href="([^"]*)"`)
)

func rowsOf(body string) map[string]string {
	rows := map[string]string{}
	for _, m := range oneRow.FindAllStringSubmatch(body, -1) {
		rows[m[1]] = m[0]
	}
	return rows
}

func (w *world) row(path, key string) string {
	w.t.Helper()
	body := w.page(path)
	found, ok := rowsOf(body)[key]
	if !ok {
		w.t.Fatalf("%s has no row %s:\n%s", path, key, body)
	}
	return found
}

func (w *world) opened(key string) string { return words(w.row("/f/fac_1/?open="+key, key)) }

func has(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(text, s) {
			t.Errorf("%s does not show %q: %s", what, s, text)
		}
	}
}

func hasNot(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(text, s) {
			t.Errorf("%s shows %q: %s", what, s, text)
		}
	}
}

func busy(t *testing.T) *world {
	t.Helper()
	w := filled(t)
	now := time.Now()
	agents := map[string]cloud.Agent{"scribe": {Program: "quill", Model: "goose", Fallback: "grumbler", State: cloud.Works, Checked: now.Add(-5 * time.Minute), Until: now.Add(time.Hour)}}
	w.source.hosts = []cloud.Host{
		{ID: 4, Machine: "nuc", Signed: cloud.ByPerson, Prime: true, Serves: true, Seen: now.Add(-10 * time.Second), Offer: offer(t, cloud.Offer{Items: 6, Version: "2.3.32", Commit: "0123abcd", Agents: agents})},
		{ID: 7, Machine: "attic", Signed: cloud.ByKey, Serves: true, Seen: now.Add(-3 * time.Hour), Offer: offer(t, cloud.Offer{Items: 2, Version: "2.3.32", Agents: agents})},
	}
	w.create("sto_6", engine.Created{Title: "Epic"})
	w.must(w.book.Do(w.next("sto_6"), machine, "host 4"))
	return w
}

func TestEveryListUsesTheRowsOfTheStoriesAC1(t *testing.T) {
	t.Parallel()
	w := busy(t)
	text, err := os.ReadFile("pages.html")
	w.must(err)
	if n := strings.Count(string(text), `class="opens"`); n != 1 || strings.Count(string(text), "grid-table rows stack") != 1 {
		t.Errorf("AC1: %d templates draw a row that opens", n)
	}
	for path, keys := range map[string][]string{
		"/f/fac_1/":        {"run-sto_6-worthy-0", "wait-sto_5-worthy-0", "queue-monday", "machine-4", "agent-scribe"},
		"/f/fac_1/stories": {"story-sto_1"},
	} {
		b, page := w.browse(path)
		if n := strings.Count(page.Body, `<table class="grid-table rows stack" role="table">`); n != len(keys) {
			t.Errorf("AC1: %s has %d lists of rows, and not %d", path, n, len(keys))
		}
		for _, key := range keys {
			row, ok := rowsOf(page.Body)[key]
			if !ok {
				t.Fatalf("AC1: %s has no row %s:\n%s", path, key, page.Body)
			}
			links := link.FindAllString(row, -1)
			for i, want := range []string{"false", "true", "false"} {
				found := openers.FindAllStringSubmatch(row, -1)
				if len(found) != 1 || found[0][2] != want {
					t.Fatalf("AC1: after %d clicks the row %s has the openers %v:\n%s", i, key, found, row)
				}
				if open := strings.Contains(row, `<tr class="detail"`); open != (want == "true") {
					t.Errorf("AC1: after %d clicks the row %s shows its detail: %t", i, key, open)
				}
				for _, l := range links {
					if !strings.Contains(row, l) {
						t.Errorf("AC1: after %d clicks the row %s has lost %s", i, key, l)
					}
				}
				to, err := page.URL.Parse(strings.ReplaceAll(found[0][1], "&amp;", "&"))
				w.must(err)
				if to.Fragment != key {
					t.Errorf("AC1: the row %s leads to %s", key, to)
				}
				row = rowsOf(b.Open(to.String()).Body)[key]
			}
		}
	}
	row := w.row("/f/fac_1/stories?open=story-sto_1", "story-sto_1")
	has(t, "AC1: an open story", row, `<a href="/f/fac_1/stories/sto_1">Ode to rain</a>`, `<span class="badge">inking</span>`, `<span class="term">mood:wet</span>`)
	has(t, "AC1: an open story", words(row), "Now gate patron asks patron, since 20", "Last move", "Revision rev-sto_1")
	has(t, "AC1: an open run", w.opened("run-sto_6-worthy-0"), "What gate worthy", "Workflow essay", "Started 20", "Machine nuc")
	has(t, "AC1: an open wait", w.opened("wait-sto_5-worthy-0"), "gate worthy has no result that stands for this revision", "Workflow essay")
	has(t, "AC1: an open queue", w.opened("queue-monday"), "waits to be started by person", "Carries Ballad")
}

func TestOpeningKeepsTheFilterAndThePageAC1(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 101 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Category: "verse"})
	}
	b, page := w.browse("/f/fac_1/stories?category=verse&page=2")
	opened := b.Click(page, "Open story sto_000")
	if q := opened.URL.Query(); q.Get("category") != "verse" || q.Get("page") != "2" || !strings.Contains(opened.Body, "Close story sto_000") {
		t.Errorf("AC1: opening leads to %s", opened.URL)
	}
	if newer := b.Click(opened, "Newer"); newer.URL.Query().Has("open") || newer.URL.Query().Get("category") != "verse" {
		t.Errorf("AC1: the other page is %s", newer.URL)
	}
}

func TestTheStoriesOfAnOpenQueueAreCutAC1(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	monday := set.Queues["monday"]
	monday.Max = 0
	set.Queues["monday"] = monday
	_, err = w.book.Apply(set, patron)
	w.must(err)
	for i := range 30 {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{})
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
	}
	b, page := w.browse("/f/fac_1/?open=queue-monday")
	seen := map[string]bool{}
	for i, want := range []int{25, 5} {
		if i != 0 {
			at := strings.Index(page.Body, `<tr class="detail"`)
			next := regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindStringSubmatch(page.Body[at:])
			to, err := page.URL.Parse(strings.ReplaceAll(next[1], "&amp;", "&"))
			w.must(err)
			page = b.Open(to.String())
		}
		ids := linked(rowsOf(page.Body)["queue-monday"])
		if len(ids) != want {
			t.Errorf("AC1: page %d of the open queue holds %d stories", i+1, len(ids))
		}
		for _, id := range ids {
			seen[id] = true
		}
	}
	if len(seen) != 30 {
		t.Errorf("AC1: the open queue leads to %d stories", len(seen))
	}
}

func TestAMachineIsShortClosedAndWholeOpenAC2(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[1].HandedBack = true
	w.source.hosts[0].Offer = offer(t, cloud.Offer{Items: 6, Version: "2.3.32", Commit: "0123abcd", Full: "this machine is under pressure: cpu is at 41 of the 40 allowed",
		Lacks: map[string]string{"secret ONE": "it is gone"}, Measured: []cloud.Measure{{Name: "cpu", Now: 41.4, Limit: 40}, {Name: "io", Now: 3}}})
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 9, Machine: "shed", Signed: cloud.ByDevice})
	closed := w.row("/f/fac_1/", "machine-4")
	if got := words(closed); got != "Open machine nuc prime works 1 / 6 just now" {
		t.Errorf("AC2: the closed row says %q", got)
	}
	has(t, "AC2: the closed row", closed, `<span class="badge tone-running">prime</span>`)
	if got := words(w.row("/f/fac_1/", "machine-7")); got != "Open machine attic worker idle 0 / 2 3h ago" {
		t.Errorf("AC2: the closed row says %q", got)
	}
	if got := words(w.row("/f/fac_1/", "machine-9")); got != "Open machine shed worker idle 0 / — —" {
		t.Errorf("AC2: the closed row of a machine that tells nothing says %q", got)
	}
	open := w.row("/f/fac_1/?open=machine-4", "machine-4")
	has(t, "AC2: the open row", words(open), "Signed in by ann", "Signed in as person", "Version 2.3.32 commit 0123abcd", "Load cpu 41 of 40 io 3", "Works on Epic idea",
		"Takes less this machine is under pressure: cpu is at 41 of the 40 allowed it has not got secret ONE: it is gone", "Last seen 20")
	has(t, "AC2: the open row", open, `<a href="/f/fac_1/stories/sto_6">Epic</a> <small>idea</small>`)
	attic := w.opened("machine-7")
	has(t, "AC2: the open row", attic, "Signed in as key", "Works on nothing", "handed the role back", "Load not told")
	hasNot(t, "AC2: the open row", attic, "Takes less")
	has(t, "AC2: the open row", w.opened("machine-9"), "Signed in as device", "Version not told", "Takes less its serve does not run it does not say what it can do")
}

func TestAVersionIsShownOnlyWhereItDiffersAC3(t *testing.T) {
	t.Parallel()
	w := busy(t)
	for _, c := range []struct {
		version string
		shown   bool
	}{{"2.3.32", false}, {"2.3.31", true}, {"", false}} {
		w.source.hosts[1].Offer = offer(t, cloud.Offer{Items: 2, Version: c.version, Commit: "fedc3210"})
		body := w.page("/f/fac_1/")
		row := rowsOf(body)["machine-7"]
		if strings.Contains(row, "<small>") != c.shown || c.shown && !strings.Contains(row, "<small>"+c.version+"</small>") {
			t.Errorf("AC3: with the version %q the closed row is %s", c.version, row)
		}
		hasNot(t, "AC3: a closed row", body, "fedc3210", "0123abcd", "2.3.32")
	}
	has(t, "AC3: the open row", w.opened("machine-7"), "commit fedc3210")
}

func TestAnAgentHasOneStateOverAllMachinesAC4(t *testing.T) {
	t.Parallel()
	now := time.Now()
	told := func(state, reason string) cloud.Agent {
		return cloud.Agent{Program: "quill", Model: "goose", State: state, Reason: reason, Checked: now.Add(-2 * time.Hour), Until: now.Add(time.Hour)}
	}
	old := told(cloud.Works, "")
	old.Until = now.Add(-time.Minute)
	works, fails, full, not := told(cloud.Works, ""), told(cloud.Fails, "nobody is signed in"), told(cloud.Limited, "until noon"), cloud.Agent{Program: "quill", Model: "goose"}
	w := newWorld(t)
	set := func(serves bool, agents ...cloud.Agent) {
		w.source.hosts = nil
		for i, a := range agents {
			a.Fallback = "spare"
			w.source.hosts = append(w.source.hosts, cloud.Host{ID: int64(i + 1), Machine: fmt.Sprintf("m%d", i+1), Prime: i == 0, Serves: i == 0 || serves,
				Offer: offer(t, cloud.Offer{Items: 1, Agents: map[string]cloud.Agent{"scribe": a}})})
		}
	}
	for _, c := range []struct {
		serves bool
		agents []cloud.Agent
		want   string
	}{
		{true, []cloud.Agent{works, works}, "works"},
		{false, []cloud.Agent{works, fails}, "works"},
		{true, []cloud.Agent{works, fails}, "works on some"},
		{true, []cloud.Agent{works, not}, "works on some"},
		{true, []cloud.Agent{works, old}, "works on some"},
		{true, []cloud.Agent{works, full}, "works on some"},
		{true, []cloud.Agent{fails, not}, "fails"},
		{true, []cloud.Agent{fails, full}, "at its limit"},
		{true, []cloud.Agent{not, old}, "not checked yet"},
	} {
		set(c.serves, c.agents...)
		if got := words(w.row("/f/fac_1/", "agent-scribe")); got != "Open agent scribe quill goose spare "+c.want {
			t.Errorf("AC4: %+v is told as %q, and not %s", c.agents, got, c.want)
		}
	}

	set(true, works, fails, full, not, old)
	has(t, "AC4: the open row", w.opened("agent-scribe"), "m1 works, checked 2h ago", "m2 fails: nobody is signed in, checked 2h ago",
		"m3 at its limit: until noon, checked 2h ago", "m4 not checked yet", "m5 not checked again yet, checked 2h ago")

	set(true, works)
	w.create("sto_1", engine.Created{})
	w.toInking("sto_1")
	a := w.start("sto_1")
	r := a.Answer(engine.Cannot, "five hours are used")
	r.Limit = &engine.Limit{Account: engine.Account{Agent: "scribe", Program: "quill", Model: "goose"}, Until: now.Add(3 * time.Hour)}
	text, err := json.Marshal(r)
	w.must(err)
	events := w.source.events["fac_1"]
	w.source.events["fac_1"] = ledger.Append(events, ledger.Event{At: now.UTC().Format(time.RFC3339Nano), Actor: machine.Name, ActorKind: machine.Kind,
		Operation: engine.OpLimited, Subject: "sto_1", Station: a.Step, Evidence: string(text)})
	has(t, "AC4: a limit in the ledger", words(w.row("/f/fac_1/", "agent-scribe")), "at its limit")
	has(t, "AC4: a limit in the ledger", w.opened("agent-scribe"), "At its limit five hours are used, until 20")
}

func TestThePageSaysMachineAndFallbackAC5(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 9, Machine: "nuc", Serves: true})
	agents := map[string]cloud.Agent{"lone": {Program: "quill", Model: "goose"}, "scribe": {Program: "quill", Model: "goose", Fallback: "lone"}}
	w.source.hosts[0].Offer = offer(t, cloud.Offer{Items: 6, Agents: agents})
	paths := []string{"/f/fac_1/", "/f/fac_1/needs", "/f/fac_1/stories", "/f/fac_1/stories/sto_6", "/f/fac_1/stories?open=story-sto_6"}
	for key := range rowsOf(w.page("/f/fac_1/")) {
		paths = append(paths, "/f/fac_1/?open="+key)
	}
	for _, path := range paths {
		text := words(w.page(path))
		if m := regexp.MustCompile(`(?i)\bhosts?\b|stands? (in|by)\b`).FindString(text); m != "" {
			t.Errorf("AC5: %s says %q: %s", path, m, text)
		}
	}
	w.shows("/f/fac_1/", "Machines", "Fallback", "Open machine nuc (machine 4)", "Open machine nuc (machine 9)", "gate worthy nuc (machine 4)")
	w.hides("/f/fac_1/", "attic (")
	w.shows("/f/fac_1/stories/sto_6", "gate worthy on nuc (machine 4)")
	w.shows("/f/fac_1/stories?open=story-sto_6", "gate worthy on nuc (machine 4), since")
	has(t, "AC5: an agent with no fallback", words(w.row("/f/fac_1/", "agent-lone")), "quill goose — ")
}

func TestTheLoadIsAMeterOfLightsAC6(t *testing.T) {
	t.Parallel()
	const b = "█"
	n := func(level string, blocks int) string {
		return `<span class="seg-` + level + `">` + strings.Repeat(b, blocks) + `</span>`
	}
	for _, c := range []struct {
		busy, over, items int
		meter, says       string
	}{
		{3, 5, 0, n("dim", 5), "0 of 5, normal"},
		{3, 5, 2, n("normal", 2) + n("dim", 3), "2 of 5, normal"},
		{3, 5, 4, n("normal", 2) + n("busy", 2) + n("dim", 1), "4 of 5, busy"},
		{3, 5, 5, n("normal", 2) + n("busy", 2) + n("over", 1), "5 of 5, over"},
		{3, 5, 7, n("normal", 2) + n("busy", 2) + n("over", 3), "7 of 5, over"},
		{3, 0, 1, n("normal", 1) + n("dim", 2), "1 of 3, normal"},
		{30, 40, 1, n("normal", 1) + n("dim", 14), "1 of 40, normal"},
		{4, 40, 5, n("busy", 1) + n("dim", 14), "5 of 40, busy"},
		{0, 0, 2, n("normal", 2), "2, normal"},
	} {
		w := newWorld(t)
		set, err := engine.Load("testdata/factory")
		w.must(err)
		set.Groups[0].Steps, set.Groups[0].Busy, set.Groups[0].Over = []string{"idea"}, c.busy, c.over
		_, err = w.book.Apply(set, patron)
		w.must(err)
		for i := range c.items {
			w.create(fmt.Sprintf("sto_%d", i), engine.Created{})
		}
		body := w.page("/f/fac_1/")
		if !strings.Contains(body, `<span class="meter" aria-hidden="true">`+c.meter+`</span><small class="tone-`) || !strings.Contains(body, `">`+c.says+`</small>`) {
			_, load, _ := strings.Cut(body, "<h2>Load</h2>")
			load, _, _ = strings.Cut(load, "</section>")
			t.Errorf("AC6: %d items with busy %d and over %d are shown as %s", c.items, c.busy, c.over, load)
		}
	}
}

func TestTheWaitingWorkIsASentenceAC7(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	for _, c := range []struct {
		window time.Duration
		says   string
	}{{12 * time.Hour, "1 story waits at the first step, and at most 12 may. 0 finished in the last 12h."}, {90 * time.Minute, "2 stories wait at the first step, and at most 12 may. 0 finished in the last 1h30m."},
		{90 * time.Second, "3 stories wait at the first step, and at most 12 may. 0 finished in the last 1m30s."}, {10 * time.Minute, "4 stories wait at the first step, and at most 12 may. 0 finished in the last 10m."}} {
		w.create(fmt.Sprintf("sto_%s", c.window), engine.Created{})
		set.Waiting = &engine.Waiting{Min: 12, Max: 12, Last: engine.Duration(c.window), Window: engine.Duration(c.window)}
		_, err = w.book.Apply(set, patron)
		w.must(err)
		w.shows("/f/fac_1/", c.says)
	}
}

func TestEachListOpensInABrowserWithoutScriptAC8(t *testing.T) {
	t.Parallel()
	w := busy(t)
	for path, texts := range map[string][]string{
		"/f/fac_1/":        {"run Epic", "wait Untouched haiku", "queue monday", "machine nuc", "agent scribe"},
		"/f/fac_1/stories": {"story Ode to rain"},
	} {
		b, page := w.browse(path)
		if strings.Contains(page.Body, `class="detail"`) {
			t.Errorf("AC8: %s shows a detail before a row is opened", path)
		}
		for key, row := range rowsOf(page.Body) {
			if strings.Count(row, `<td role="cell">`) != 1 || strings.Count(row, `<td role="cell" data-label="`) != strings.Count(row, "<td ")-1 {
				t.Errorf("AC8: the row %s has a cell without its label: %s", key, row)
			}
		}
		for _, text := range texts {
			w.source.read, w.source.asked = 0, 0
			opened := b.Click(page, "Open "+text)
			if n := strings.Count(opened.Body, `class="detail"`); n != 1 || w.source.read != 0 {
				t.Errorf("AC8: opening %s shows %d details and reads %d events", text, n, w.source.read)
			}
			if want := map[string]int{"/f/fac_1/": 1}[path]; w.source.asked != want {
				t.Errorf("AC8: opening %s asks for the machines %d times", text, w.source.asked)
			}
			if closed := b.Click(opened, "Close "+text); strings.Contains(closed.Body, `class="detail"`) || closed.URL.RawQuery != "" {
				t.Errorf("AC8: %s is not shut again: %s", text, closed.URL)
			}
		}
	}
	w.source.asked = 0
	w.page("/f/fac_1/stories/sto_5")
	if w.source.asked != 0 {
		t.Error("AC8: the page of a story that nobody works on asks for the machines")
	}
	w.page("/f/fac_1/stories/sto_6")
	if w.source.asked != 1 {
		t.Errorf("AC8: the page of a story on a machine asks for the machines %d times", w.source.asked)
	}
	w.hides("/f/fac_1/?open=nothing", "Close ")
}
