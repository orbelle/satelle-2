package pages_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const home = "/f/fac_1/"

var aRow = regexp.MustCompile(`(?s)<tr class="row" id="([^"]+)">.*?</tr>`)

var aTitle = regexp.MustCompile(`<a class="title" href="([^"]+)">`)

var record = regexp.MustCompile(`(?s)<pre class="text">.*?</pre>`)

func rowsOf(body string) map[string]string {
	rows := map[string]string{}
	for _, m := range aRow.FindAllStringSubmatch(body, -1) {
		rows[m[1]] = m[0]
	}
	return rows
}

func (w *world) line(path, key string) string {
	w.t.Helper()
	body := w.page(path)
	found, ok := rowsOf(body)[key]
	if !ok {
		w.t.Fatalf("%s has no row %s:\n%s", path, key, body)
	}
	return found
}

func where(key string) string {
	kind, _, _ := strings.Cut(key, "-")
	if at := map[string]string{"machine": "status", "agent": "agents", "queue": "stories?show=queues%2Fmonday"}[kind]; at != "" {
		return home + at
	}
	return home
}

func opens(path, key string) string {
	sign := "?"
	if strings.Contains(path, "?") {
		sign = "&"
	}
	return path + sign + "open=" + strings.TrimPrefix(key, "s-")
}

func (w *world) closed(key string) string {
	w.t.Helper()
	return words(w.line(where(key), key))
}

func (w *world) opened(key string) string {
	w.t.Helper()
	return w.openedAt(where(key), key)
}

func (w *world) openedAt(path, key string) string {
	w.t.Helper()
	return words(w.viewed(path, key))
}

func (w *world) viewed(path, key string, person ...string) string {
	w.t.Helper()
	return w.viewAs(append(person, "")[0], path, key)
}

func (w *world) itemOf(path, key string, person ...string) string {
	w.t.Helper()
	body := w.lands(path, "Person", append(person, "")[0]).Body.String()
	rows := rowsOf(body)
	to := aTitle.FindStringSubmatch(cmp.Or(rows[key], rows["s-"+key]))
	if to == nil {
		w.t.Fatalf("no row of %s leads to %s:\n%s", path, key, body)
	}
	return html.UnescapeString(to[1])
}

func (w *world) viewAs(person, path, key string) string {
	w.t.Helper()
	to := w.itemOf(path, key, person)
	rec := w.get(to, "Person", person)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%s answers %d: %s", to, rec.Code, rec.Body)
	}
	return viewIn(rec.Body.String())
}

var aTag = regexp.MustCompile(`(?s)<(?:span|a|button) class="chip (?:kv-)?[^>]*>(.*?)</(?:span|a|button)>`)

func labelsIn(row string) string {
	var all []string
	for _, tag := range aTag.FindAllStringSubmatch(row, -1) {
		all = append(all, words(tag[1]))
	}
	return strings.Join(all, " ")
}

func placesIn(row string) string {
	return words(between(between(row, `<td class="measure">`, "</td>"), `<span class="places">`, "</div>"))
}

func leadsOf(body string) (all []string) {
	for _, to := range aTitle.FindAllStringSubmatch(body, -1) {
		all = append(all, html.UnescapeString(to[1]))
	}
	return all
}

func viewIn(body string) string {
	return "<h1" + between(body, `<h1 class="item-title"`, `<nav class="labels"`)
}

func (w *world) has(what, text string, want ...string) {
	w.t.Helper()
	for _, s := range want {
		if !strings.Contains(text, s) {
			w.t.Errorf("%s does not show %q: %s", what, s, text)
		}
	}
}

func offers(version, commit string, number, most int, more string) offertest.Received {
	return offertest.Of(fmt.Sprintf(`{"items":%d,"load":{"measures":[{"name":"cpu use","value":93.5},{"name":"io pressure","fault":"no such file"}],"number":%d,"most":%d,"why":"cpu use is 93.5%% and the most is 80%%","by":"cpu use"},"runs":{"version":%q,"commit":%q,"build":"release"}%s}`,
		number, number, most, version, commit, more))
}

func busy(t *testing.T) *world {
	t.Helper()
	w := filled(t)
	w.source.crew = staffed()
	now := time.Now()
	agents := []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: "grumbler", State: cloud.Working, Checked: now.Add(-5*time.Minute - 10*time.Second)}}
	w.source.hosts = []cloud.Host{
		{ID: 4, Machine: "nut", Signed: cloud.ByPerson, Principal: "ann", Prime: true, Serves: true, Seen: now.Add(-2*time.Minute - 10*time.Second), Agents: agents, Offer: offers("2.3.32", "0123abcd", 6, 6, "")},
		{ID: 7, Machine: "attic", Signed: cloud.ByKey, Principal: "ann", Serves: true, Seen: now.Add(-3*time.Hour - 4*time.Minute - 10*time.Second), Agents: agents, Offer: offers("2.3.32", "0123abcd", 2, 2, "")},
	}
	w.create("sto_6", engine.Created{Title: "Epic"})
	w.must(w.book.Do(w.next("sto_6"), machine, "host 4"))
	w.create("sto_7", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_7", "", time.Time{}, "no paper", keeper))
	w.apply(func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.Start = "orchestrator"
		set.Queues["monday"] = monday
	})
	return w
}

var everyList = map[string][]string{
	home:                    {"s-sto_3", "s-sto_6", "s-sto_4"},
	filter("hold"):          {"s-sto_7"},
	filter("start/idea"):    {"s-sto_5"},
	home + "machines":       {"machine-4"},
	home + "agents":         {"agent-scribe"},
	home + "status":         {"machine-4", "agent-scribe"},
	home + "members":        {"member-bo", "invitation-7"},
	listed + "?q=ode":       {"s-sto_1"},
	filter("queues/monday"): {"queue-monday", "s-sto_4"},
}

func TestEveryListUsesTheRowsOfTheStoriesAC1(t *testing.T) {
	t.Parallel()
	w := busy(t)
	for path, keys := range everyList {
		body := w.page(path)
		lists := len(keys)
		if path == membersAt {
			lists = 1
		}
		if n := strings.Count(body, `<table class="rows `); n != lists {
			t.Errorf("AC1: %s has %d lists of rows, and not %d", path, n, lists)
		}
		for _, key := range keys {
			row := rowsOf(body)[key]
			if len(aTitle.FindAllString(row, -1)) != 1 || strings.Contains(row, "<form") {
				t.Errorf("AC1: the row %s of %s is %s", key, path, row)
			}
			w.viewed(path, key)
		}
	}
	w.equal("AC1: a closed run", []string{w.ageless("AC1: a closed run", w.line(home, "s-sto_6"))}, "sto_6 Epic idea ● worthy @ m4")
	w.has("AC1: an open run", w.opened("s-sto_6"), "Runs now gate worthy: weigh", "step :idea 1 of 4 next :inking", "Next waits for gate worthy", "Machine nut, since 20", "Tags workflow :essay")
	w.equal("AC1: a closed wait", []string{w.ageless("AC1: a closed wait", w.line(home+"start/idea", "s-sto_5"))}, "sto_5 Untouched haiku idea backlog")
	w.has("AC1: an open wait", w.openedAt(home+"start/idea", "s-sto_5"), "Why it waits gate worthy has no result that stands for this revision", "Next waits for gate worthy")
	w.equal("AC1: a closed queue", []string{w.ageless("AC1: a closed queue", w.line(where("queue-monday"), "queue-monday"))}, "Queue queue monday holds 1 and waits to be started by orchestrator waits orchestrator")
	w.has("AC1: an open queue", w.opened("queue-monday"), "queue monday holds 1 and waits to be started by orchestrator who :orchestrator", "Carries 1 Ballad")
	w.equal("AC1: a closed row of what needs a person", []string{w.ageless("AC1: a closed row of what needs a person", w.line(home+"needs", "s-sto_3"))}, "sto_3 Lost limerick: the ink ran dry ! limbo orchestrator")
	w.has("AC1: an open row of what needs a person", w.openedAt(home+"needs", "s-sto_3"), "the ink ran dry", "Next waits for a move to inking")
	w.equal("AC1: a closed row of a queue for the orchestrator", []string{w.ageless("AC1: a closed row of a queue for the orchestrator", w.line(home+"stopped", "queue-monday"))}, "Queue queue monday holds 1 and waits to be started by orchestrator waits orchestrator")
	w.has("AC1: an open row of a queue for the orchestrator", w.openedAt(home+"stopped", "queue-monday"), "queue monday holds 1 and waits to be started by orchestrator who :orchestrator kind :do queue :monday")
	w.equal("AC1: a closed row of what is on hold", []string{w.ageless("AC1: a closed row of what is on hold", w.line(home+"hold", "s-sto_7"))}, "sto_7 Haiku idea on hold")
	w.has("AC1: an open row of what is on hold", w.openedAt(home+"hold", "s-sto_7"), "Why it waits on hold until it is taken off: no paper", "Next is on hold until it is taken off: no paper")
}

func TestARowOpensOnThePageOfItsListAC1(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.Max = 0
		set.Queues["monday"] = monday
	})
	var asked []engine.Action
	for i := range 30 {
		id := fmt.Sprintf("sto_%03d", i)
		w.create(id, engine.Created{})
		asked = append(asked, w.toPatron(id))
	}
	b, page := w.browse(home + "needs?page=2")
	list := b.Click(b.Click(page, "sto_027: patron is asked to pass it"), "←")
	if rowsOf(list.Body)["s-sto_027"] == "" || !strings.Contains(list.Body, "Newer") {
		t.Errorf("AC1: the way back leads to %s, which is not the page of the row", list.URL)
	}
	for _, a := range asked {
		w.finish(a, engine.Passed, "", patron)
		w.start(a.Item)
	}
	b, page = w.browse(home + "queues/monday")
	seen := map[string]bool{}
	for i, want := range []int{25, 5} {
		row := viewIn(page.Body)
		ids := linked(row)
		if len(ids) != want {
			t.Errorf("AC1: page %d of the open queue holds %d stories", i+1, len(ids))
		}
		for _, id := range ids {
			seen[id] = true
		}
		if next := regexp.MustCompile(`<a href="(\?[^"]*)">Older</a>`).FindStringSubmatch(row); next != nil {
			to, err := page.URL.Parse(strings.ReplaceAll(next[1], "&amp;", "&"))
			w.must(err)
			page = b.Open(to.String())
		}
	}
	if len(seen) != 30 {
		t.Errorf("AC1: the open queue leads to %d stories", len(seen))
	}
}

func TestAMachineIsShortClosedAndWholeOpenAC2(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[0].Seen = time.Now().Add(-2*time.Hour - 10*time.Minute - 10*time.Second)
	w.source.hosts[0].Offer = offers("2.3.32", "0123abcd", 3, 6, `,"full":"this machine is under pressure","pressed":"io","lacks":{"secret ONE":"it is gone"}`)
	w.source.hosts[1].HandedBack = true
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 9, Machine: "shed", Signed: cloud.ByDevice}, cloud.Host{ID: 11, Machine: "cellar", Gone: true, Serves: true, Seen: beaten},
		cloud.Host{ID: 12, Machine: "loft", Serves: true, Offer: offertest.Of(`{"items":3}`)},
		cloud.Host{ID: 13, Machine: "desk", Principal: "bo", Does: staff.Own, Chose: staff.Work, Serves: true, Offer: offers("2.3.32", "0123abcd", 2, 2, "")},
		cloud.Host{ID: 14, Machine: "pad", Principal: "cy", Does: staff.Watch, Serves: true, Offer: offers("2.3.32", "0123abcd", 2, 2, "")})
	for key, want := range map[string]string{
		"machine-4": "m4 nut state :lacks something version :2.3.32 lead :active check :unchecked role :lead workflow :all █ ░░░░░ 1 / 6 2h 10m", "machine-7": "m7 attic version :2.3.32 check :unchecked role :worker workflow :all ░░ 0 / 2 3h 4m", "machine-9": "m9 shed state :not serving check :unchecked role :worker workflow :all — —", "machine-12": "m12 loft check :unchecked role :worker workflow :all — —",
		"machine-13": "m13 desk version :2.3.32 check :unchecked does :own role :worker workflow :all ░░ 0 / 2 —", "machine-14": "m14 pad version :2.3.32 check :unchecked does :watch role :worker workflow :all — —",
	} {
		if got := w.closed(key); got != want {
			t.Errorf("AC2: the closed row says %q, and not %q", got, want)
		}
	}
	w.has("AC2: a machine that is gone", w.opened("machine-11"), "State gone")
	open := w.viewed(standing, "machine-4")
	w.has("AC2: the open row", words(open), "State works", "Signed in by ann (person)", "Version satelle 2.3.32 commit 0123abcd release", "Places takes 0 of 6 Load cpu use 93.5%, io pressure cannot be read; held back by cpu use: cpu use is 93.5% and the most is 80%; held back: this machine is under pressure Works on Epic step :idea",
		"Takes less it has not got secret ONE: it is gone", "Last seen 20")
	if !regexp.MustCompile(`<a href="/f/fac_1/stories/sto_6">Epic</a> <a class="chip at-step[^"]*" href="/f/fac_1/stories\?step=idea"><b>step</b>:idea</a>`).MatchString(open) {
		t.Errorf("AC2: the open row does not lead to its item and to its step: %s", open)
	}
	if strings.Contains(words(open), "Whose") {
		t.Errorf("the open row still has a line Whose: %s", words(open))
	}
	attic := w.opened("machine-7")
	w.has("AC2: the open row", attic, "State idle", "Signed in by ann (key)", "Works on nothing", "Lead it can lead; it handed the role back")
	if strings.Contains(attic, "Takes less") {
		t.Errorf("AC2: a machine that takes all it can says %s", attic)
	}
	w.has("AC2: the open row", w.opened("machine-9"), "Signed in by device", "Version does not say which satelle it runs", "Load not reported", "Takes less its serve does not run")
	w.has("AC2: the open row", w.opened("machine-12"), "Load not reported")
	w.has("a machine that does less than was chosen", w.opened("machine-13"), "Signed in by bo", "Does own (work was chosen, and bo has no right change)")
	w.has("a machine that watches", w.opened("machine-14"), "Does watch", "Takes less it takes no work: it does watch")
}

func TestTheViewOfAMachineSaysItsLoadInOneLineAndWhichLimitHoldsItBack(t *testing.T) {
	t.Parallel()
	w := busy(t)
	const past, within = "cpu use is 90% and the most is 85%, for 1m0s, so one item less is taken", "all is within the limits"
	const over = within + "; it takes at most 1 until 2026-12-30T22:45:00Z, because sto_1 ran out of the limit of 45m0s of gate check at step verify while other work ran here"
	const full = "every place is taken by another factory of this machine"
	until := time.Date(2026, 12, 30, 22, 45, 0, 0, time.UTC)
	measures := []cloud.Measure{{Name: "cpu use", Value: 90}, {Name: "io pressure", Value: 3}}
	const measured = "cpu use 90%, io pressure 3%; "
	const short = "held back: short of memory: free memory is 7% and the least is 10%"
	const holds = "its processor quota held it back in 19% of the periods since the measurement before (processors: 2)"
	share, memory, processors := 19.0, int64(1331)<<20, 0.72
	quota := &cloud.Quota{Processors: 2, Share: &share}
	division := &cloud.Division{Here: cloud.Use{Memory: &memory, Processors: &processors}, Others: cloud.Use{Processors: &processors}}
	const uses = "this factory uses 1.3 GB of memory and 0.7 processors, and the others together memory not known and 0.7 processors"
	prime := map[string]bool{"a lead with a quota": true, "a lead with a quota and short of memory": true, "a lead with a quota and short of swap": true, "a lead with a quota below its most": true, "a lead with a quota that is not known": true}
	for name, c := range map[string]struct {
		load *cloud.Load
		full string
		want string
	}{
		"below its most":          {&cloud.Load{Number: 2, Most: 4, By: "cpu use", Why: past, Measures: measures}, "", measured + "held back by cpu use: " + past},
		"coming back":             {&cloud.Load{Number: 2, Most: 4, By: "io pressure", Why: within + " for 15s", Measures: measures}, "", measured + "held back by io pressure: " + within + " for 15s"},
		"dynamic, past a limit":   {&cloud.Load{Number: 3, Most: 3, Dynamic: true, Why: past, Measures: measures}, "", measured + "dynamic: " + past},
		"dynamic, within them":    {&cloud.Load{Number: 3, Most: 3, Dynamic: true, Why: within, Measures: measures}, "", measured + "dynamic: " + within},
		"after a limit ran out":   {&cloud.Load{Number: 1, Most: 1, Dynamic: true, By: "a limit that ran out", Why: over, Measures: measures}, "", measured + "held back by a limit that ran out: " + over},
		"at its most":             {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures}, "", measured + "no limit holds it back: " + within},
		"just started":            {&cloud.Load{Number: 2, Most: 2, Dynamic: true, Why: "it has just started"}, "", "not measured yet; no limit holds it back: it has just started"},
		"full":                    {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures}, full, measured + "held back: " + full},
		"full and below its most": {&cloud.Load{Number: 2, Most: 4, By: "cpu use", Why: past, Measures: measures}, full, measured + "held back by cpu use: " + past + "; held back: " + full},
		"short of memory":         {&cloud.Load{Number: 2, Most: 4, By: "cpu use", Why: past, Measures: measures, Short: &cloud.Shortage{Why: "free memory is 7% and the least is 10%"}}, full, measured + "held back: short of memory: free memory is 7% and the least is 10%"},
		"short after a limit ran out": {&cloud.Load{Number: 1, Most: 1, Dynamic: true, By: "a limit that ran out", Why: over, Measures: measures, Short: &cloud.Shortage{Why: "free memory is 7% and the least is 10%"},
			Fewer: &cloud.Fewer{Most: 1, Until: until, For: []cloud.Overran{{Item: "sto_1", Of: "gate check at step verify", Limit: "45m0s"}}}}, "",
			measured + "held back: short of memory: free memory is 7% and the least is 10%; it takes at most 1 until " + until.Local().Format(time.RFC3339) + ", because sto_1 ran out of the limit of 45m0s of gate check at step verify while other work ran here"},
		"held back after a limit ran out": {&cloud.Load{Number: 1, Most: 1, Dynamic: true, By: "a limit that ran out", Why: over, Measures: measures, Held: []cloud.Shortage{{Measure: "swap", Why: "swap is 60% and the most is 50%"}},
			Fewer: &cloud.Fewer{Most: 1, Until: until, For: []cloud.Overran{{Item: "sto_1", Of: "gate check at step verify", Limit: "45m0s"}}}}, "",
			measured + "held back: swap is 60% and the most is 50%; it takes at most 1 until " + until.Local().Format(time.RFC3339) + ", because sto_1 ran out of the limit of 45m0s of gate check at step verify while other work ran here"},
		"held back by a memory disk":              {&cloud.Load{Number: 2, Most: 4, By: "cpu use", Why: past, Measures: []cloud.Measure{{Name: "memory disk", Value: 85, Of: "/tmp"}, {Name: "load", Value: 13, Of: "4"}}, Held: []cloud.Shortage{{Measure: "memory disk /tmp", Why: "memory disk /tmp is 85% and the most is 80%"}}}, "", "memory disk /tmp 85%, load 13 for each of 4 processors; held back: memory disk /tmp is 85% and the most is 80%"},
		"without a load that it says":             {nil, "", "not reported"},
		"a lead with a quota":                     {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Quota: quota}, "", measured + holds},
		"a lead with a quota and short of memory": {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Quota: quota, Short: &cloud.Shortage{Why: "free memory is 7% and the least is 10%"}}, "", measured + short + "; " + holds},
		"a lead with a quota and short of swap":   {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Quota: quota, Held: []cloud.Shortage{{Measure: "swap", Why: "swap is 60% and the most is 50%"}}}, full, measured + "held back: swap is 60% and the most is 50%; " + holds},
		"a lead with a quota below its most":      {&cloud.Load{Number: 2, Most: 4, By: "cpu use", Why: past, Measures: measures, Quota: quota}, "", measured + "held back by cpu use: " + past + "; " + holds},
		"a lead with a quota that is not known":   {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Quota: &cloud.Quota{Fault: "it is torn"}}, "", measured + "no limit holds it back: " + within + "; whether its processor quota holds it back is not known: it is torn"},
		"a quota where another machine leads":     {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Quota: quota}, "", measured + "no limit holds it back: " + within},
		"with other factories":                    {&cloud.Load{Number: 4, Most: 4, Why: within, Measures: measures, Uses: division}, "", measured + "no limit holds it back: " + within + " Use " + uses},
	} {
		text, err := json.Marshal(map[string]any{"items": 4, "load": c.load, "full": c.full})
		w.must(err)
		w.source.hosts[1].Offer, w.source.hosts[1].Prime = offertest.Of(string(text)), prime[name]
		open := w.opened("machine-7")
		if got := strings.TrimSpace(between(open, " Load ", " Works on ")); got != c.want {
			t.Errorf("%s: the line Load says %q, and not %q", name, got, c.want)
		}
		rest := strings.Replace(open, c.want, "", 1)
		if strings.Contains(rest, "Takes less") || strings.Contains(rest, "limited by") || strings.Contains(rest, past) || strings.Contains(rest, full) {
			t.Errorf("%s: another line repeats what holds it back: %s", name, rest)
		}
	}
}

func TestAMachineThatDoesNotServeShowsNoPlacesOfAnOldOfferAC2(t *testing.T) {
	t.Parallel()
	w := busy(t)
	throttled := offers("2.3.32", "0123abcd", 2, 6, "")
	for _, c := range []struct {
		serves, gone bool
		offer        offertest.Received
		closed, load string
	}{
		{true, false, throttled, "m7 attic version :2.3.32 check :unchecked role :worker workflow :all ░░░░░░ 0 / 6 3h 4m", "Places takes 2 of 6 Load cpu use 93.5%"},
		{false, false, throttled, "m7 attic state :not serving version :2.3.32 check :unchecked role :worker workflow :all — 3h 4m", "Load not reported"},
		{true, true, throttled, "m7 attic state :no answer version :2.3.32 check :gone role :worker workflow :all — 3h 4m", "Load not reported"},
		{false, true, throttled, "m7 attic state :no answer version :2.3.32 check :gone role :worker workflow :all — 3h 4m", "Load not reported"},
		{false, false, offertest.Of(`{"items":3}`), "m7 attic state :not serving check :unchecked role :worker workflow :all — 3h 4m", "Load not reported"},
		{true, true, offertest.Of(`{"items":3}`), "m7 attic state :no answer check :gone role :worker workflow :all — 3h 4m", "Load not reported"},
	} {
		h := &w.source.hosts[1]
		h.Serves, h.Gone, h.Offer = c.serves, c.gone, c.offer
		if got := w.closed("machine-7"); got != c.closed {
			t.Errorf("AC2: serves %t, gone %t, offer %s: the closed row says %q, and not %q", c.serves, c.gone, offertest.Text(c.offer), got, c.closed)
		}
		w.has("AC2: the open row", w.opened("machine-7"), c.load)
	}
}

func TestAMachineThatCannotWorkSaysSoAndWhyAC2(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[1].Serves, w.source.hosts[1].Offer = false, offertest.Of(`{"items":0,"cannot":"the commit is away"}`)
	if got, want := w.closed("machine-7"), "m7 attic state :cannot work check :unchecked role :worker workflow :all — 3h 4m"; got != want {
		t.Errorf("AC2: the closed row says %q, and not %q", got, want)
	}
	open := w.opened("machine-7")
	w.has("AC2: the open row", open, "State cannot work", "Takes less cannot work: the commit is away")
	w.has("AC4: the open row", w.opened("agent-scribe"), "attic the machine cannot work")
	if strings.Contains(open, "serve") || strings.Contains(w.opened("machine-4"), "cannot work:") {
		t.Errorf("AC2: the open rows say %s", open)
	}
}

func TestAnOpenMachineNamesWhatItLacksAndWhyAC2(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	offer := func(more string) offertest.Received {
		return offertest.Of(`{"items":2,"lacks":{"tool quill":"no <ink>","a git remote of repository trial":"it takes no push","agent scribe":"shown elsewhere"}` + more + `}`)
	}
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Serves: true, Seen: beaten, Offer: offer("")}, {ID: 7, Machine: "attic", Serves: true, Seen: beaten, Offer: offertest.Of(`{"items":2}`)},
		{ID: 9, Machine: "shed", Seen: beaten, Gone: true, Offer: offer("")}, {ID: 11, Machine: "loft", Seen: beaten, Offer: offer("")}, {ID: 12, Machine: "barn", Serves: true, Seen: beaten, Offer: offer(`,"cannot":"the commit is away"`)}}
	const lacks = "it has not got a git remote of repository trial: it takes no push it has not got tool quill: no <ink> Last seen"
	for key, want := range map[string]string{
		"machine-4": "Takes less " + lacks, "machine-7": "Works on nothing Last seen", "machine-9": "Takes less its serve does not run Last seen",
		"machine-11": "Takes less its serve does not run " + lacks, "machine-12": "Takes less cannot work: the commit is away " + lacks,
	} {
		w.has("AC2: "+key, w.opened(key), want)
	}
	w.hides(standing+"?open=machine-4", "shown elsewhere")
}

func TestAVersionIsShownOnlyWhereItDiffersAC3(t *testing.T) {
	t.Parallel()
	w := busy(t)
	for _, c := range []struct{ version, commit, closed, open string }{
		{"2.3.32", "0123abcd", "2.3.32", ""},
		{"2.3.32", "fedc3210", "2.3.32", "commit fedc3210 release differs from the lead"},
		{"2.3.31", "fedc3210", "2.3.31", "commit fedc3210 release differs from the lead"},
		{"v2.3.31", "fedc3210", "2.3.31", "commit fedc3210 release differs from the lead"},
	} {
		w.source.hosts[1].Offer = offers(c.version, c.commit, 2, 2, "")
		body := w.page(home + "machines")
		row := rowsOf(body)["machine-7"]
		if !strings.HasPrefix(labelsIn(row), "version :"+c.closed+" check") {
			t.Errorf("AC3: with %+v the closed row is %s", c, row)
		}
		for _, unwanted := range []string{"fedc3210", "0123abcd", "differs"} {
			if strings.Contains(body, unwanted) {
				t.Errorf("AC3: with %+v a closed row shows %s", c, unwanted)
			}
		}
		open := w.opened("machine-7")
		if w.has("AC3: the open row", open, c.open); strings.Contains(open, "differs") != (c.open != "") {
			t.Errorf("AC3: with %+v the open row says %s", c, open)
		}
	}
	w.source.hosts[1].Offer = offertest.Of(`{"items":2,"runs":{"version":"2.3.31","commit":"fedc3210","build":"release","unread":"the applied commit 0123","stays":"the disk is full"}}`)
	w.has("AC3: the open row", w.opened("machine-7"), "it does not follow the lead: the disk is full", "Takes less it runs satelle 2.3.31 commit fedc3210 release, which cannot read the applied commit 0123")
}

func TestAnAgentHasOneStateOverAllMachinesAC4(t *testing.T) {
	t.Parallel()
	now := time.Now()
	told := func(state, reason string, until time.Time) cloud.Agent {
		return cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", Fallback: "spare", State: state, Reason: reason, Until: until, Checked: now.Add(-2*time.Hour - 10*time.Second)}
	}
	noon := now.Add(time.Hour)
	works, fails, full := told(cloud.Working, "", time.Time{}), told(cloud.Failing, "nobody is <signed> in", time.Time{}), told(cloud.AtLimit, "enough", noon)
	late, past := told(cloud.Unchecked, "", time.Time{}), told(cloud.AtLimit, "long past", now.Add(-time.Hour))
	other, never := works, late
	other.Model, never.Checked = "swan", time.Time{}
	w := newWorld(t)
	set := func(serves bool, agents ...cloud.Agent) {
		w.source.hosts = nil
		for i, a := range agents {
			w.source.hosts = append(w.source.hosts, cloud.Host{ID: int64(i + 1), Machine: fmt.Sprintf("m%d", i+1), Prime: i == 0, Serves: i == 0 || serves, Agents: []cloud.Agent{a}})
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
		{true, []cloud.Agent{works, never}, "works on some"},
		{true, []cloud.Agent{works, full}, "works on some"},
		{true, []cloud.Agent{works, other}, "works on some"},
		{true, []cloud.Agent{fails, never}, "fails"},
		{true, []cloud.Agent{fails, full}, "at its limit until :" + noon.UTC().Format("2 Jan 15:04") + " UTC"},
		{true, []cloud.Agent{late, past}, "not checked yet"},
	} {
		set(c.serves, c.agents...)
		if got := w.ageless("AC4", w.line(where("agent-scribe"), "agent-scribe")); got != "scribe state :"+c.want+" machine :m1 machine :m2 program :quill model :goose" {
			t.Errorf("AC4: %+v is told as %q, and not %s", c.agents, got, c.want)
		}
	}
	for _, c := range []struct {
		able, unable cloud.Agent
		want, open   string
	}{
		{works, fails, "works", "m1 works, checked 2h 0m ago"},
		{fails, works, "fails", "m1 fails: nobody is <signed> in, checked 2h 0m ago"},
		{never, full, "not checked yet", "m1 not checked yet"},
	} {
		set(true, c.able, c.unable)
		w.source.hosts[1].Offer = offertest.Of(`{"items":0,"cannot":"the commit is away"}`)
		if got := w.ageless("AC4", w.line(where("agent-scribe"), "agent-scribe")); got != "scribe state :"+c.want+" machine :m1 machine :m2 program :quill model :goose" {
			t.Errorf("AC4: beside a serving machine that cannot work, %+v is told as %q, and not %s", c.able, got, c.want)
		}
		w.has("AC4: the open row", w.opened("agent-scribe"), c.open, "m2 the machine cannot work, checked 2h 0m ago")
	}
	set(true, works, fails, full, never, late, past)
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 7, Machine: "m7", Agents: []cloud.Agent{fails}}, cloud.Host{ID: 8, Machine: "m8", Gone: true, Agents: []cloud.Agent{fails}})
	open := w.opened("agent-scribe")
	w.has("AC4: the open row", open, "Fallback spare", "m1 works, checked 2h 0m ago", "m2 fails: nobody is <signed> in, checked 2h 0m ago",
		"m3 at its limit until "+noon.UTC().Format("2006-01-02 15:04")+" UTC: enough, checked 2h 0m ago", "m4 not checked yet", "m5 not checked lately, checked 2h 0m ago", "m6 not checked lately",
		"m7 its serve does not run", "m8 the machine is gone")
	if strings.Contains(open, "long past") {
		t.Errorf("AC4: a limit that is over is shown: %s", open)
	}
	w.source.hosts = nil
	w.has("AC4: with no machine", w.page(home+"agents")+w.page(home+"machines"), "No agent is known yet.", "No machine has been seen yet.")
}

func TestAnAgentSaysWhereItsFallbackDoesItsWork(t *testing.T) {
	t.Parallel()
	now := time.Now()
	told := func(name, state, reason string) cloud.Agent {
		return cloud.Agent{Name: name, Program: "quill", Model: "goose", State: state, Reason: reason, Checked: now.Add(-2*time.Hour - 10*time.Second)}
	}
	scribe := func(state, reason string) cloud.Agent {
		a := told("scribe", state, reason)
		a.Fallback = "spare"
		return a
	}
	const signIn, does = "please sign in", "its fallback spare does its work here: "
	out, absent := scribe(cloud.Failing, signIn), scribe(cloud.Failing, cloud.NotInstalled("quill"))
	works, broken, full := scribe(cloud.Working, ""), scribe(cloud.Failing, "no ink"), scribe(cloud.AtLimit, "enough")
	full.Until = now.Add(time.Hour)
	limit := "at its limit until " + full.Until.UTC().Format("2006-01-02 15:04") + " UTC: enough"
	spare, spent := told("spare", cloud.Working, ""), told("spare", cloud.Failing, "no ink")
	w := newWorld(t)
	for name, c := range map[string]struct {
		first, second, other cloud.Agent
		state, one, two      string
	}{
		"it stands in on each machine":          {out, absent, spare, "fallback does its work", does + signIn, does + "quill is not installed on this machine"},
		"one machine is at its limit":           {full, out, spare, "fallback does its work", limit, does + signIn},
		"one machine works":                     {works, out, spare, "works on some", "works", does + signIn},
		"one machine fails otherwise":           {out, broken, spare, "fallback does its work", does + signIn, does + "no ink"},
		"the fallback fails on one machine too": {out, out, spent, "fails", does + signIn, "fails: " + signIn},
	} {
		w.source.hosts = []cloud.Host{
			{ID: 1, Machine: "m1", Prime: true, Serves: true, Agents: []cloud.Agent{c.first, spare}},
			{ID: 2, Machine: "m2", Serves: true, Agents: []cloud.Agent{c.second, c.other}},
		}
		if got := w.closed("agent-scribe"); got != "scribe state :"+c.state+" machine :m1 machine :m2 program :quill model :goose 2h 0m" {
			t.Errorf("%s: the row is %q, and does not say %s", name, got, c.state)
		}
		w.has(name, w.opened("agent-scribe"), "State "+c.state+" Program", "m1 "+c.one+", checked 2h 0m ago", "m2 "+c.two+", checked 2h 0m ago")
	}
}

func TestAC6ThePageShowsTheLevelBesideTheModel(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	now := time.Now()
	at := func(id int64, machine, level, state string, until time.Time) cloud.Host {
		return cloud.Host{ID: id, Machine: machine, Prime: id == 4, Serves: true, Seen: now,
			Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Effort: level, State: state, Until: until, Checked: now.Add(-2*time.Hour - 10*time.Second)}}}
	}
	w.source.hosts = []cloud.Host{at(4, "nut", "high", cloud.Working, time.Time{}), at(5, "attic", "", cloud.Working, time.Time{}),
		at(6, "shed", "low", cloud.Working, time.Time{}), at(7, "barn", "low", cloud.AtLimit, now.Add(time.Hour))}
	if got, want := w.closed("agent-scribe"), "scribe state :works on some machine :m4 machine :m5 machine :m6 machine :m7 program :quill model :goose 2h 0m"; got != want {
		t.Errorf("AC6: the closed row says %q, and not %q", got, want)
	}
	w.has("AC6: the open row", w.opened("agent-scribe"), "Effort high", "nut works, checked", "attic works, checked", "shed not checked lately, checked", "barn at its limit until")
	w.source.hosts[0].Agents[0].Effort = ""
	if got, want := w.closed("agent-scribe"), "scribe state :works on some machine :m4 machine :m5 machine :m6 machine :m7 program :quill model :goose 2h 0m"; got != want {
		t.Errorf("AC6: with no level the closed row says %q, and not %q", got, want)
	}
	open := w.opened("agent-scribe")
	if w.has("AC6: with no level the open row", open, "shed works, checked"); strings.Contains(open, "Effort") {
		t.Errorf("AC6: with no level the open row says %s", open)
	}
}

func TestThePageSaysMachineAndFallbackAC5(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 9, Machine: "nut", Serves: true})
	w.source.hosts[0].Agents = append(w.source.hosts[0].Agents, cloud.Agent{Name: "lone", Program: "quill", Model: "goose", State: cloud.Working})
	paths := []string{home, home + "needs", listed, listed + "?show=queues%2Fmonday", listed + "/sto_6", listed + "?open=sto_6"}
	for path, keys := range everyList {
		for _, key := range keys {
			paths = append(paths, path, opens(path, key))
		}
	}
	opened := 0
	for _, e := range w.source.events["fac_1"] {
		if e.Subject == "sto_6" {
			opened++
			path := fmt.Sprintf("%s/sto_6?event=%d", listed, e.Sequence)
			paths = append(paths, path)
			w.shows(path, "Machine desk Hash")
		}
	}
	if opened < 2 {
		t.Errorf("AC5: sto_6 has %d events to open", opened)
	}
	for _, path := range paths {
		text := words(record.ReplaceAllString(w.page(path), ""))
		if m := regexp.MustCompile(`(?i)\bhosts?\b|stands? (in|by)\b`).FindString(text); m != "" {
			t.Errorf("AC5: %s says %q: %s", path, m, text)
		}
	}
	w.shows(home, "Machines", "worthy @ m4")
	w.hides(home+"agents?open=agent-lone", "Fallback")
	w.shows(home+"machines", "nut (machine 4)", "nut (machine 9)")
	w.hides(home+"machines", "attic (")
	w.shows(listed+"/sto_6", "Runs now gate worthy")
	w.shows(listed+"?open=sto_6", "Machine nut (machine 4), since")
}

func inGroups(limits [2]int, groups ...engine.Group) func(*engine.Set) {
	return func(set *engine.Set) {
		set.Groups = nil
		for _, g := range groups {
			g.Busy, g.Over = limits[0], limits[1]
			set.Groups = append(set.Groups, g)
		}
	}
}

func TestTheBoxLoadShowsEachGroupAgainstItsOwnLastDay(t *testing.T) {
	filled, marked := regexp.MustCompile(`<rect class="now"[^>]* width="([^"]+)"`), regexp.MustCompile(`<line class="average" x1="([^"]+)" x2="([^"]+)"`)
	synctest.Test(t, func(t *testing.T) {
		var w *world
		var groups []engine.Group
		shows := func(when string, want ...string) {
			t.Helper()
			for _, limits := range [][2]int{{0, 0}, {1, 2}} {
				w.apply(inGroups(limits, groups...))
				box := between(w.page(plants), "<h2>Load</h2>", "</section>")
				var got, text []string
				for _, line := range strings.Split(box, `<div class="load">`)[1:] {
					mark := "none"
					if m := marked.FindStringSubmatch(line); m != nil && m[1] == m[2] {
						mark = m[1]
					}
					fill := filled.FindStringSubmatch(line)
					if fill == nil {
						t.Fatalf("%s: a group has no bar: %s", when, line)
					}
					got = append(got, words(line)+", "+fill[1]+", "+mark)
				}
				for _, line := range want {
					numbers, _, _ := strings.Cut(line, ",")
					text = append(text, numbers)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s, with busy %d and over %d: the groups are %q, and not %q", when, limits[0], limits[1], got, want)
				}
				if got, want := words(box), "Now 24 h Average Max "+strings.Join(text, " "); got != want {
					t.Errorf("%s: the box reads %q, and not %q", when, got, want)
				}
			}
		}
		const attic, press = "Attic 0 0 0, 0.00%, none", "Press 0 0 0, 0.00%, none"
		hold := func(id string) { w.must(w.book.Pause(id, "", time.Time{}, "no paper", keeper)) }

		w = newWorld(t)
		groups = []engine.Group{{Name: "Attic", Steps: []string{"limbo"}}, {Name: "Desk", Steps: []string{"idea"}}, {Name: "Press", Steps: []string{"inking"}}}
		w.create("sto_1", engine.Created{})
		w.create("sto_2", engine.Created{})
		shows("two just came", attic, "Desk 2 0 2, 100.00%, 0.00%", press)
		time.Sleep(12 * time.Hour)
		shows("two were there for half a day", attic, "Desk 2 1 2, 100.00%, 50.00%", press)
		hold("sto_1")
		w.must(w.book.Move("sto_2", "binned", "", "no", patron))
		shows("one is on hold and one has ended", attic, "Desk 0 1 2, 0.00%, 50.00%", press)
		time.Sleep(6 * time.Hour)
		w.must(w.book.Unpause("sto_1", "paper came", keeper))
		time.Sleep(6 * time.Hour)
		shows("one is back for six hours", attic, "Desk 1 1.3 2, 50.00%, 62.50%", press)
		time.Sleep(20 * time.Hour)
		shows("the two are more than a day ago", attic, "Desk 1 1 1, 100.00%, 100.00%", press)
		hold("sto_1")
		time.Sleep(25 * time.Hour)
		shows("nothing was there for a day", attic, "Desk 0 0 0, 0.00%, none", press)

		w = newWorld(t)
		groups = []engine.Group{{Name: "Room", Steps: []string{"idea", "inking"}}, {Name: "Desk", Steps: []string{"idea"}}, {Name: "Press", Steps: []string{"inking"}}}
		w.create("sto_1", engine.Created{})
		time.Sleep(12 * time.Hour)
		w.toInking("sto_1")
		time.Sleep(6 * time.Hour)
		shows("one moved within a group", "Room 1 0.8 1, 100.00%, 75.00%", "Desk 0 0.5 1, 0.00%, 50.00%", "Press 1 0.3 1, 100.00%, 25.00%")
		w.create("sto_2", engine.Created{})
		w.create("sto_3", engine.Created{})
		w.create("sto_4", engine.Created{})
		shows("each group is full at its own most", "Room 4 0.8 4, 100.00%, 18.75%", "Desk 3 0.5 3, 100.00%, 16.67%", "Press 1 0.3 1, 100.00%, 25.00%")
		time.Sleep(2 * time.Minute)
	})
}

func TestTheBarOfAGroupIsDrawnToItsNumbers(t *testing.T) {
	t.Parallel()
	at := time.Now().Add(-12 * time.Hour)
	w := newWorldAt(t, func() time.Time { return at })
	w.apply(inGroups([2]int{}, engine.Group{Name: "Attic", Steps: []string{"limbo"}}, engine.Group{Name: "Desk where every idea waits", Steps: []string{"idea"}}, engine.Group{Name: "Press", Steps: []string{"inking"}}))
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		w.create(id, engine.Created{})
	}
	at = at.Add(6 * time.Hour)
	w.toInking("sto_1")
	c, _ := w.chromium(plants)
	type drawn struct {
		Left, Width, Height, Fill, Mark, Thick, Tall, Middle float64
		Marked, Beside                                       bool
	}
	for _, width := range []int{390, 1600} {
		c.Look(width, 1000, "light", "reduce")
		var got []drawn
		c.Run(`[...document.querySelectorAll('.load')].map(e => {
			const box = of => e.querySelector(of)?.getBoundingClientRect(), whole = box('.whole'), now = box('.now'), numbers = box('small'), line = e.querySelector('.average'), mark = line?.getBoundingClientRect(), thick = line ? parseFloat(getComputedStyle(line).strokeWidth) : 0;
			return {Left: whole.left, Width: whole.width, Height: whole.height, Fill: now.width, Marked: !!line, Mark: mark ? mark.left + mark.width / 2 - whole.left : 0, Thick: thick, Tall: mark?.height ?? 0,
				Middle: mark ? mark.top + mark.height / 2 - whole.top - whole.height / 2 : 0, Beside: numbers.left >= whole.right && numbers.top < whole.bottom && numbers.bottom > whole.top};
		})`, &got)
		if len(got) != 3 {
			t.Fatalf("at %d pixels %d groups are drawn, and not 3", width, len(got))
		}
		near := func(a, b float64) bool { return math.Abs(a-b) <= 1 }
		for i, want := range []struct {
			fill, mark float64
			marked     bool
		}{{}, {0.75, 0.4375, true}, {1, 0.25, true}} {
			g := got[i]
			if g.Left != got[0].Left || g.Width != got[0].Width || g.Width < 100 || g.Height <= 0 || g.Height > 6 || !g.Beside {
				t.Errorf("at %d pixels bar %d is not a thin bar in line with the others and left of its numbers: %+v", width, i, g)
			}
			if !near(g.Fill, want.fill*g.Width) || g.Marked != want.marked {
				t.Errorf("at %d pixels bar %d is not filled to %v, or its mark is wrong: %+v", width, i, want.fill, g)
			}
			if want.marked && (!near(g.Mark, want.mark*g.Width) || !near(g.Middle, 0) || g.Tall <= g.Height || g.Thick <= 0 || g.Thick >= g.Tall) {
				t.Errorf("at %d pixels bar %d has no small upright mark at %v: %+v", width, i, want.mark, g)
			}
		}
		type text struct {
			Says                     string
			Left, Right, Top, Bottom float64
		}
		var over struct {
			Blocks      int
			First       float64
			Heads, Days []text
			Rows        [][]text
		}
		c.Run(`(() => {
			const all = (of, from = document) => [...from.querySelectorAll(of)];
			const text = e => { const r = document.createRange(); r.selectNodeContents(e); const b = r.getBoundingClientRect(); return {Says: e.textContent, Left: b.left, Right: b.right, Top: b.top, Bottom: b.bottom}; };
			return {Blocks: all('.heads').length, First: document.querySelector('.load').getBoundingClientRect().top, Heads: all('.heads span:not(.day)').map(text), Days: all('.heads .day').map(text),
				Rows: all('.load small').map(e => all('span', e).map(text))};
		})()`, &over)
		if over.Blocks != 1 || len(over.Heads) != 3 || len(over.Days) != 1 {
			t.Fatalf("at %d pixels the numbers do not have one line of three headings and one label: %+v", width, over)
		}
		for i, says := range []string{"Now", "Average", "Max"} {
			head := over.Heads[i]
			if head.Says != says || head.Bottom > over.First || i > 0 && head.Left <= over.Heads[i-1].Right {
				t.Errorf("at %d pixels heading %d is not %s, above the first group and clear of the heading before it: %+v", width, i, says, over)
			}
			for _, row := range over.Rows {
				if len(row) != 3 || !near(row[i].Right, head.Right) {
					t.Errorf("at %d pixels %s is not in line with its numbers: %+v and %+v", width, says, head, row)
				}
			}
		}
		now, average, most := over.Heads[0], over.Heads[1], over.Heads[2]
		var line struct{ Left, Right float64 }
		c.Run(`(b => ({Left: b.left, Right: b.right}))(document.querySelector('.heads .day').getBoundingClientRect())`, &line)
		if day := over.Days[0]; day.Says != "24 h" || day.Bottom > average.Top || day.Bottom > most.Top || line.Left < now.Right || line.Left > average.Left || !near(line.Right, most.Right) {
			t.Errorf("at %d pixels the label is not 24 h over Average and Max alone: %+v from %v to %v", width, over, line.Left, line.Right)
		}
		var sideways bool
		if c.Run("document.documentElement.scrollWidth > innerWidth", &sideways); sideways {
			t.Errorf("at %d pixels the page scrolls sideways", width)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, fmt.Sprintf("load-%d.png", width)))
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
	}{{12 * time.Hour, "1 story waits to start, and at most 12 may. 0 finished in the last 12h."}, {90 * time.Minute, "2 stories wait to start, and at most 12 may. 0 finished in the last 1h30m."},
		{90 * time.Second, "3 stories wait to start, and at most 12 may. 0 finished in the last 1m30s."}, {10 * time.Minute, "4 stories wait to start, and at most 12 may. 0 finished in the last 10m."}} {
		w.create(fmt.Sprintf("sto_%s", c.window), engine.Created{})
		set.Waiting = &engine.Waiting{Min: 12, Max: 12, Last: engine.Duration(c.window), Window: engine.Duration(c.window)}
		_, err = w.book.Apply(set, patron)
		w.must(err)
		if got := w.overview().Intake; got != c.says {
			t.Errorf("AC7: the waiting work is told as %q, and not %q", got, c.says)
		}
	}
	w.must(w.book.Pause("sto_10m0s", "", time.Time{}, "no paper", keeper))
	if got, want := w.overview().Intake, "3 stories wait to start, and at most 12 may. 0 finished in the last 10m. On hold: 1."; got != want {
		t.Errorf("AC7: with one on hold the waiting work is told as %q, and not %q", got, want)
	}
}

func TestEachListOpensWithoutScriptAC8(t *testing.T) {
	t.Parallel()
	w := busy(t)
	b, start := w.browse(home)
	base := start.URL.Scheme + "://" + start.URL.Host
	for path, keys := range everyList {
		for _, key := range keys {
			to := w.itemOf(path, key)
			w.source.asked = 0
			opened := b.Open(base + to)
			if opened.Status != http.StatusOK || viewIn(opened.Body) == "<h1" || w.source.asked != 1 {
				t.Errorf("AC8: opening %s of %s answers %d and asks for the machines %d times", key, path, opened.Status, w.source.asked)
			}
			back := b.Click(opened, "←")
			if rowsOf(back.Body)[key] == "" || back.URL.Fragment != key {
				t.Errorf("AC8: the arrow of %s of %s leads to %s", key, path, back.URL)
			}
		}
	}
	if rec := w.get(home + "?open=nothing"); rec.Code != http.StatusOK {
		t.Errorf("AC8: a row that is not there is answered %d", rec.Code)
	}
}

func TestEachListOpensInABrowserAC8(t *testing.T) {
	w := busy(t)
	w.source.hosts[1].Offer = offers("2.3.31", "fedc3210", 2, 2, "")
	c, _ := w.chromium(home)
	base := ""
	c.Run("location.origin", &base)
	var items []string
	for path, keys := range everyList {
		at := fmt.Sprintf("location.pathname + location.search === '%s' && !document.querySelector('h1.item-title')", path)
		opened := fmt.Sprintf("location.pathname + location.search !== '%s' && document.querySelector('h1.item-title') && document.readyState === 'complete'", path)
		for _, key := range keys {
			c.Open(base + path)
			c.Wait(at)
			c.Click("#" + key + " td:last-child")
			c.Wait(opened)
			item := ""
			c.Run("location.pathname + location.search", &item)
			items = append(items, item)
			c.Run("history.back()", nil)
			c.Wait(at)
			c.Press("Tab")
			c.Run("document.querySelector('#"+key+" .title').focus()", nil)
			var seen bool
			c.Run("(s => s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2)(getComputedStyle(document.activeElement))", &seen)
			if !seen {
				t.Errorf("AC8: %s has the keyboard and does not show it", key)
			}
			c.Press("Enter")
			c.Wait(opened)
		}
	}

	const styles = `(() => { const of = (e, names) => names.map(n => getComputedStyle(e).getPropertyValue(n)).join(' ');
		const row = document.querySelector('tr.row');
		return ['font-size', 'line-height', 'cursor'].map(n => of(row, [n])).concat(of(row.cells[1], ['padding', 'border-bottom', 'vertical-align']), of(row.querySelector('.title'), ['font-size', 'color', 'text-decoration-line'])); })()`
	var ours, theirs []string
	c.Open(base + standing)
	c.Wait("document.querySelector('#machine-4')")
	c.Run(styles, &ours)
	c.Open(base + listed)
	c.Wait("document.querySelector('#s-sto_1')")
	c.Run(styles, &theirs)
	if fmt.Sprint(ours) != fmt.Sprint(theirs) {
		t.Errorf("AC1: a row of a machine has the styles %q, and one of a story %q", ours, theirs)
	}

	dir := os.Getenv("SATELLE_TEST_SHOTS")
	for n, path := range append([]string{home, home + "machines"}, items...) {
		c.Open(base + path)
		c.Wait("location.pathname + location.search === '" + path + "' && document.readyState === 'complete'")
		for _, width := range []int{390, 1600} {
			for _, scheme := range []string{"light", "dark"} {
				c.Look(width, 1400, scheme, "reduce")
				c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
				at := fmt.Sprintf("AC8: at %d pixels, %s, %s", width, scheme, path)
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s has these below 4.5:1: %s", at, strings.Join(bad, ", "))
				}
				var fits bool
				c.Run("document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('.to-items, .panel')].every(e => e.getBoundingClientRect().right <= innerWidth)", &fits)
				if !fits {
					t.Errorf("%s is too wide", at)
				}
				var lights string
				c.Run(`(() => { const probe = document.createElement('i'); document.body.append(probe);
					const bad = Object.entries({normal: 'running', free: 'running'}).filter(([level, token]) => { probe.style.color = 'var(--state-' + token + ')';
						return [...document.querySelectorAll('.seg-' + level)].some(e => getComputedStyle(e).color !== getComputedStyle(probe).color); }).join(' ');
					probe.remove(); const meter = document.querySelector('.meter'); if (!meter) return bad; const s = getComputedStyle(meter); return bad + s.letterSpacing + (s.fontFamily.includes('mono') ? '' : ' not mono'); })()`, &lights)
				if want := map[bool]string{true: "1px"}[path == home+"machines"]; lights != want {
					t.Errorf("AC6: %s has the lights %q", at, lights)
				}
				if dir != "" {
					c.Shoot(filepath.Join(dir, fmt.Sprintf("view-%d-%d-%s.png", n, width, scheme)))
				}
			}
		}
	}
}

func TestAC6TheFullNameStandsBesideTheShortOne(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[0].Machine, w.source.hosts[1].Machine = "ann-nut", "ann-attic"
	w.has("AC6: a machine", w.opened("machine-4"), "Name ann-nut")
	w.has("the closed machine", w.closed("machine-4"), "m4 ann-nut version :2.3.32 lead :active check :unchecked role :lead workflow :all")
	w.has("AC6: an opened run", w.opened("s-sto_6"), "Machine ann-nut")
	if body := w.page(listed + "/sto_6"); !strings.Contains(body, `title="ann-nut"`) {
		t.Errorf("AC6: the page of the story does not have the full name on hover:\n%s", body)
	}
	w.source.hosts[0].Machine, w.source.hosts[0].Offer = "nut", offertest.Of(`{"short":"nut"}`)
	if text := w.opened("machine-4"); strings.Contains(text, "Name") {
		t.Errorf("AC6: a name that is short is there twice: %s", text)
	}
}

func stocked(t *testing.T, changes ...func(*engine.Set)) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) {
		for _, change := range changes {
			change(set)
		}
		ruled(set)
		set.Inbox = &engine.Inbox{Workflow: "wish", Status: []engine.InboxStatus{{Name: "unheard", Steps: []string{"heard"}, New: true}, {Name: "over", Steps: []string{"granted", "denied"}}}}
		set.Epics = &engine.Epics{Tag: "aim", Titles: map[string]string{"web": "A web of words"}}
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "desk"}}
	})
	w.takesOver()
	home, nut := working(4, "home"), working(5, "nut")
	home.Agents, nut.Serves = limited("spare", time.Now().Add(time.Hour)), false
	w.source.beat(home, nut)
	w.finds(away(), spent())
	for _, id := range []string{"sto_runs", "sto_queue", "sto_waits"} {
		w.raise(id, "aim:web")
	}
	w.toInking("sto_runs")
	w.start("sto_runs")
	w.toInking("sto_waits")
	w.queued("sto_queue")
	w.wishes("sto_90", "One gate less", "The critic is slow.", "cy")
	w.asks("sto_asks", errand)
	w.asks("sto_told", choosing)
	if got := w.post(w.reply("sto_told", "Choose")); got.Code != http.StatusSeeOther {
		t.Fatalf("the answer is answered %d: %s", got.Code, got.Body)
	}
	w.source.crew = staffed()
	w.source.crew.Slack, w.source.crew.Mail = true, true
	w.source.crew.People = append(w.source.crew.People, cloud.Person{Name: "monitor", Role: "reader", Rights: []string{"ask", "follow"}, Roles: []string{"keeper", "reader"}, Service: true})
	w.source.slack = &cloud.SlackLink{Connect: "https://slack.example/in", Workspace: "Acme", Channels: []cloud.SlackChannel{{ID: "C1", Name: "wishes"}}}
	return w
}

var (
	aListed = regexp.MustCompile(`(?s)<tr\b.*?</tr>|<li\b.*?</li>`)
	aPress  = regexp.MustCompile(`<button\b[^>]*>`)
	aFinder = regexp.MustCompile(`<form\b[^>]*>`)
)

func acting(body string) (all []string) {
	main := between(body, "<main", "</main>")
	finds := map[string]bool{}
	for _, form := range aFinder.FindAllString(main, -1) {
		if id := between(form, ` id="`, `"`); id != "" && strings.Contains(form, `method="get"`) {
			finds[id] = true
		}
	}
	for _, line := range aListed.FindAllString(main, -1) {
		if regexp.MustCompile(`<(form|input|select|textarea)\b`).MatchString(line) {
			all = append(all, line)
			continue
		}
		for _, button := range aPress.FindAllString(line, -1) {
			if !strings.Contains(button, `type="button"`) && (strings.Contains(button, "formmethod") || !finds[between(button, ` form="`, `"`)]) {
				all = append(all, line)
			}
		}
	}
	return all
}

func TestNoRowOfAListHoldsAButtonThatChangesSomething(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	answer := w.last().ID
	paths := []string{"/f/", home + "status", home + "slack", listed, listed + "?ended=1", listed + "/sto_queue"}
	for _, l := range w.everyView() {
		paths = append(paths, reach(l))
	}
	seen := map[string]bool{}
	for _, path := range paths {
		body := w.page(path)
		for _, line := range acting(body) {
			t.Errorf("a row of %s can change something: %s", path, line)
		}
		for key := range rowsOf(body) {
			seen[key] = true
		}
	}
	for _, key := range []string{w.rowAt(noServe), "s-sto_asks", answer, "s-sto_runs", "s-sto_waits", "queue-monday", "s-sto_90", "workflow-sweeping", "machine-4", "agent-scribe", "epic-web", "repository-Scriptorium", "member-bo", "invitation-7", "channel-C1"} {
		if !seen[key] {
			t.Errorf("no list of %q has the row %s", paths, key)
		}
	}

	for _, c := range []struct{ path, key, button, follows string }{
		{home, w.rowAt(noServe), "Clear", "It is then gone for you"},
		{needs, answer, "Take back", "The question is open again"},
		{needs, "queue-monday", "Start monday", "The queue starts now"},
		{tasks, "workflow-sweeping", "Start schedule dust on home", "Its task is made now"},
		{tasks, "workflow-sweeping", "Hold schedule dust", "None is made after it until"},
		{wanted, "s-sto_90", "Decline", "whoever asked reads the reason"},
		{membersAt, "member-bo", "Give this role", "The role holds from"},
		{membersAt, "member-bo", "Take out", "They can open nothing here"},
		{membersAt, "member-monitor", "Take out", "What it sends is not taken"},
		{membersAt, "member-monitor", "Replace the key", "the new one is shown once"},
		{membersAt, "invitation-7", "Send again", "A new link that holds for 7 days is mailed"},
		{membersAt, "invitation-7", "Take back", "The link lets nobody in"},
		{home + "slack", "channel-C1", "Stop listening", "raises no request"},
	} {
		detail := w.viewed(c.path, c.key)
		if says, button := strings.Index(detail, c.follows), strings.Index(detail, ">"+c.button+"</button>"); says < 0 || button < says {
			t.Errorf("the view of %s has not the button %s after what follows from it: %s", c.key, c.button, detail)
		}
	}

	w.source.staffed, w.source.person = true, "cy"
	own := w.page(home)
	if lines := acting(own); !strings.Contains(own, "One gate less") || len(lines) != 0 {
		t.Errorf("the own list of cy lacks the request, or can change something: %q", lines)
	}
}
