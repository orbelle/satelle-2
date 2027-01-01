package pages_test

import (
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func varied(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true}, {ID: 7, Machine: "box", Serves: true, Offer: json.RawMessage(`{"items":1}`)},
		{ID: 9, Machine: "old", Gone: true, Offer: json.RawMessage(`{"items":1}`)}}
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed", "pressed"}}
		set.Rules.Faults, set.Rules.Help = []string{"verse"}, []string{"shelf"}
		set.Gates["reader"] = engine.Gate{Review: "read", Agents: []string{"grumbler"}, Criteria: true}
		set.Workflows["poem"] = engine.Workflow{Name: "poem", Start: "proof", Steps: map[string]engine.Step{"proof": {Gates: [][]string{{"reader"}}, Pass: "printed", Fail: "printed"}, "printed": {End: true}}}
		set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "poem", Workflow: "poem"})
		set.Criteria = &engine.Criteria{Match: `(?m)^- (V\d+):`, Check: &engine.Independent{By: "gates.reader"}}
		set.Epics = &engine.Epics{Tag: "mood"}
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		essay := set.Workflows["essay"]
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"binned"}, To: "inking", By: []string{"patron"}})
		set.Workflows["essay"] = essay
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "abbey"}}
	})
	w.pleads("ask_1", "Two wishes", "A song for the feast", engine.Origin{Source: "slack", Name: "#shop"})
	w.pleads("ask_2", "A wish refused", "", engine.Origin{Source: "azure"})
	w.pleads("ask_3", "A wish too many", "", engine.Origin{})
	w.create("sto_open", engine.Created{Title: "An old song", Tags: []string{"mood:old"}})
	w.sows("ask_1", []string{"sto_open"}, seed("sto_song", "The song", "abbey"), seed("sto_map", "The map", "mill"))
	w.must(w.book.Move("ask_2", "spurned", "", "no", patron))
	w.must(w.book.Move("ask_3", "spurned", "", "no", patron))
	time.Sleep(26 * time.Hour)

	w.create("sto_1", engine.Created{Title: "Ode to rain", Text: "It *pours*.", Category: "verse", Tags: []string{"mood:wet", "after:sto_song"}})
	w.create("sto_2", engine.Created{Title: "Sonnet of dust", Category: "prose"})
	w.create("sto_3", engine.Created{Title: "Lost limerick", Category: "verse"})
	w.create("sto_4", engine.Created{Title: "Ballad", Category: "verse", Repository: "abbey", Tags: []string{"mood:old"}})
	w.create("sto_5", engine.Created{Title: "Untouched haiku", Tags: []string{"after:sto_map"}})
	told, err := w.book.Tell("sto_song", "Sing it louder", keeper)
	w.must(err)
	w.must(w.book.Move("sto_song", "printed", "", "sung", patron))
	time.Sleep(time.Hour)
	w.must(w.book.AnswerWish(told, "It is louder now", keeper))
	w.toPatron("sto_1")
	w.toInking("sto_2")
	w.start("sto_2")
	w.toInking("sto_3")
	w.finish(w.start("sto_3"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_3")
	w.finish(w.toPatron("sto_4"), engine.Passed, "I like it", patron)
	w.start("sto_4")
	time.Sleep(20 * time.Minute)
	w.must(w.book.Do(w.offer(), patron, ""))
	w.work("tsk_1")
	w.start("tsk_1")
	w.start("sto_4")
	time.Sleep(time.Hour)

	w.create("sto_long", engine.Created{Title: "An epic", Repository: "mill", Tags: []string{"mood:lost"}})
	w.toInking("sto_long")
	action := w.asks("sto_6", choosing)
	w.asks("sto_7", errand)
	w.must(w.book.Reply(action, "2", "the cheap one", patron))
	_, err = w.book.Tell("sto_4", "It rhymes too much", keeper)
	w.must(err)
	_, err = w.book.Tell("sto_5", "Hold it", keeper)
	w.must(err)
	w.must(w.book.Pause("sto_5", "sto_3", time.Time{}, "it waits", conductor))
	for _, run := range [][2]string{{"host 4", engine.FoundNothing}, {"host 7", ""}} {
		w.ends(w.starts("dust", run[0], "host 4", "host 7")[0], engine.Passed, run[1], "swept "+run[0])
	}
	time.Sleep(3 * time.Hour)
	w.finds(away(), spent(), lacking("sto_1", "sto_song"))
	w.finds(away())
	past := func(commit string) engine.Past {
		return engine.Past{Repository: "abbey", Branch: "main", Commit: commit, Author: "eve", At: time.Now().UTC(), Subject: "x " + commit}
	}
	w.must(w.book.Strayed([]engine.Past{past("one"), past("two"), past("three")}, machine))
	strayed := uint64(len(w.source.events["fac_1"]))
	w.must(w.book.Explain(strayed-1, "sto_4", "pushed by hand", patron))
	w.must(w.book.Explain(strayed, "", "a trial of the bell", patron))
	w.create("sto_poem", engine.Created{Title: "A poem", Category: "poem", Repository: "mill", Text: verses(2)})
	read := &timed{world: w}
	read.rules(w.start("sto_poem"), engine.Met, engine.NotMet)
	time.Sleep(time.Minute)
	w.start("sto_poem")
	w.must(w.book.Move("sto_long", "binned", "", "it was too long", patron))
	w.create("sto_leap", engine.Created{Title: "A leap", Repository: "mill", Tags: []string{"mood:new"}})
	read.clock = time.Now()
	read.jumps("sto_leap", "printed", engine.CausePass)
	number, err := w.book.Raise(engine.Raising{Kind: engine.KindBlocker, Item: "sto_1", Wrong: "The shop is closed", Mends: "another shop"}, 0, keeper)
	w.must(err)
	w.must(w.book.Resolve(number, "it opened", keeper))
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.Source, set.Trial = strings.Repeat("b", 40), &engine.Trials{Ends: []string{"inking"}}
	w.must(w.book.Try("try_1", engine.Created{Title: "A trial", Workflow: "essay", Revision: engine.Revision{ID: "rev"}}, set, patron))
	w.must(w.book.Describe("sto_map", "prose", []string{"mood:new"}, patron))
	w.must(w.book.Move("sto_map", "binned", "", "it is lost", patron))
	w.must(w.book.Move("sto_3", "binned", "", "no", patron))
	w.create("sto_back", engine.Created{Title: "A song that comes back", Repository: "mill"})
	w.must(w.book.Move("sto_back", "binned", "", "it is dull", patron))
	w.must(w.book.Move("sto_back", "inking", "", "it is not", patron))
	w.create("sto_found", engine.Created{Title: "A song that ends twice", Repository: "mill"})
	read.clock = time.Now()
	read.jumps("sto_found", "binned", engine.CauseRequest)
	time.Sleep(10 * time.Minute)
	read.clock = time.Now()
	read.jumps("sto_found", "printed", engine.CauseRequest)
	time.Sleep(10 * time.Minute)
	return w
}

var within = regexp.MustCompile(`(?:href|data-item)="([^"#]*)`)

func (w *world) pagesByPath() map[string]string {
	w.t.Helper()
	all := map[string]string{}
	for todo := []string{"/f/", "/f/switch?of=fac_1&at=", home, home + "status", home + "epics", home + "workflows", home + "agents"}; len(todo) != 0; todo = todo[1:] {
		path := todo[0]
		if _, seen := all[path]; seen {
			continue
		}
		rec := w.lands(path)
		all[path] = rec.Body.String()
		if rec.Code != http.StatusOK {
			w.t.Errorf("%s answers %d:\n%s", path, rec.Code, rec.Body)
		}
		at, err := url.Parse(path)
		w.must(err)
		for _, m := range within.FindAllStringSubmatch(rec.Body.String(), -1) {
			to, err := at.Parse(html.UnescapeString(m[1]))
			w.must(err)
			if to.Host == "" && strings.HasPrefix(to.Path, "/f/") && (len(all) < 150 || to.RawQuery == "") {
				todo = append(todo, to.RequestURI())
			}
		}
	}
	return all
}

func (w *world) everyAnswer() map[string]string {
	w.t.Helper()
	all, p, ctx := map[string]string{}, w.answers(), w.t.Context()
	says := func(name string, a pages.Answer, err error) {
		data, fault := json.Marshal(a)
		w.must(fault)
		all[name] = string(data)
		w.must(err)
	}
	a, err := p.Factories(ctx, 1)
	says("factories", a, err)
	a, err = p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
	says("overview", a, err)
	a, err = p.Stories(ctx, "fac_1", pages.Filter{}, 1)
	says("stories", a, err)
	a, err = p.Releases(ctx, "fac_1", 1, 1, 1)
	says("releases", a, err)
	a, err = p.Machines(ctx, "fac_1", 1, 1, 1)
	says("machines", a, err)
	for _, id := range []string{"sto_1", "sto_4", "sto_song", "tsk_1", "ask_1"} {
		a, err = p.Story(ctx, "fac_1", id, 1, 1, 1)
		says("story "+id, a, err)
		found, err := p.Item(ctx, id, func(_ string, err error) { w.must(err) })
		data, fault := json.Marshal(found)
		w.must(fault)
		all["item "+id] = string(data)
		w.must(err)
	}
	return all
}

func TestThePagesShowWhatTheWholeLedgerGives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := varied(t)
		events := w.source.events["fac_1"]
		if len(events) > 400 {
			t.Fatalf("%d events are not worked in at once", len(events))
		}
		for _, e := range events {
			if e.Operation == engine.OpTroubleRaised && w.source.cleared == nil {
				w.source.cleared = map[string][]uint64{"ann": {e.Sequence}}
			}
		}
		w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_1", To: "binned", Made: time.Now()},
			{ID: idOf(2), By: "ann", What: cloud.ActHold, About: "sto_2", Made: time.Now()}}
		opened := func(w *world) map[string]string {
			all := w.pagesByPath()
			all["what another sees"], all["what is cleared"] = w.as("bo", home), w.page(home+"?cleared=1")
			all["what its sender sees"] = w.get(home, "Cookie", "satelle-sent="+idOf(2)).Body.String()
			w.source.rights = []string{"see"}
			all["what whoever only sees is shown"] = w.as("bo", home)
			w.source.rights = nil
			return all
		}
		w.must(w.source.settled(t.Context()))
		shown, answered := opened(w), w.everyAnswer()
		if len(shown) < 100 {
			t.Fatalf("only %d pages were opened", len(shown))
		}
		for _, way := range []struct {
			step int
			anew bool
		}{{1, false}, {7, false}, {7, true}} {
			step := way.step
			other := newWorld(t)
			other.source.hosts, other.source.acts, other.source.cleared = w.source.hosts, w.source.acts, w.source.cleared
			for n := step; ; n = min(n+step, len(events)) {
				if way.anew {
					other.source.reopens(t, database.Server)
				}
				other.source.events["fac_1"] = events[:n]
				other.must(other.source.settled(t.Context()))
				if n == len(events) {
					break
				}
			}
			compares := func(what string, whole, got map[string]string) {
				t.Helper()
				for at := range got {
					if _, there := whole[at]; !there {
						t.Errorf("worked in %d by %d, there is a %s %s, and none from the whole ledger", step, step, what, at)
					}
				}
				for at, want := range whole {
					if got[at] != want {
						i := 0
						for i < min(len(want), len(got[at])) && got[at][i] == want[i] {
							i++
						}
						cut := func(s string) string { return s[max(0, min(i, len(s))-200):min(len(s), i+300)] }
						t.Errorf("worked in %d by %d, the %s %s says\n%s\nand from the whole ledger\n%s", step, step, what, at, cut(got[at]), cut(want))
					}
				}
			}
			compares("page", shown, opened(other))
			compares("answer", answered, other.everyAnswer())
		}
		time.Sleep(time.Hour)
	})
}

var ofTheFilling = regexp.MustCompile(`"[0-9a-f]{32}"|(\?|&amp;)(late=1|turn=[0-9]+)`)

const stillRead = "Stories are still being read. These figures leave out those that are not read yet."

func (w *world) lacks() {
	w.t.Helper()
	w.newestLack(math.MaxInt32)
}

func (w *world) newestLack(most int) {
	w.t.Helper()
	for _, do := range []string{"UPDATE cloud.live SET added = NULL, turned = NULL, turned_to = NULL WHERE factory = $1", "DELETE FROM cloud.live_troubles WHERE factory = $1", "DELETE FROM cloud.live_strays WHERE factory = $1", "DELETE FROM cloud.live_values WHERE factory = $1",
		"UPDATE cloud.live_items SET (tale, visited, stood, checked, breached, talks, written_by) = (NULL, NULL, NULL, NULL, NULL, NULL, 45) WHERE factory = $1 AND id IN (SELECT id FROM cloud.live_items WHERE factory = $1 ORDER BY place DESC LIMIT " + strconv.Itoa(most) + ")"} {
		_, err := w.source.held.conn.Exec(w.t.Context(), do, w.source.held.of["fac_1"])
		w.must(err)
	}
}

func TestEveryPageShowsTheSameBeforeAndAfterItsLiveRowsAreFilled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := varied(t)
		w.source.beat(working(4, "nut"))
		w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_5", To: "binned", Made: time.Now()}}
		worse := away()
		worse.Kind = engine.KindBlocker
		w.finds(worse)
		w.finds(away())
		turned := w.source.events["fac_1"][len(w.source.events["fac_1"])-1]
		if turned.Operation != engine.OpTroubleChanged {
			t.Fatalf("a blocker that becomes a limit is stored as %s", turned.Operation)
		}
		w.source.cleared = map[string][]uint64{"ann": {turned.Sequence}}
		w.must(w.source.settled(t.Context()))
		paths := []string{home, home + "?cleared=1", "/f/", "/f/switch?of=fac_1&at=", home + "status", home + "epics", home + "workflows", home + "agents", home + "performance", home + "performance?days=28", performance + "/repository-Scriptorium", performance + "/repository-mill", home + "inbox", tasks, listed + "/sto_1", listed + "/sto_song", listed}
		for _, l := range w.everyView() {
			if at := reach(l); !strings.HasPrefix(at, listed) && !slices.Contains(paths, at) {
				paths = append(paths, at)
			}
		}
		asks := func(name string, values ...string) {
			for _, value := range values {
				paths = append(paths, listed+"?"+url.Values{name: {value}}.Encode())
			}
		}
		seen := map[string]bool{}
		for _, l := range w.everyView() {
			if at := reach(l); strings.HasPrefix(at, listed) && !seen[at] {
				seen[at], paths = true, append(paths, at)
			}
		}
		asks("ended", "1")
		asks("mine", "1")
		asks("kind", "story", "task")
		asks("step", "inking", "printed", "binned", "pressed", "none")
		asks("category", "verse", "prose", "poem")
		asks("workflow", "essay", "poem", "sweeping")
		asks("repository", "abbey", "mill", "Scriptorium")
		asks("tag", "mood:old", "mood:new", "mood:lost")
		asks("machine", "nut", "box")
		asks("assignee", "quill", "goose", "ann")
		asks("next", "patron", "decide", "run")
		asks("item", "s-sto_4", "s-sto_song", "s-sto_leap", "sto_4", "sto_none")
		asks("page", "1", "2", "9")
		asks("q", "ode", "SONG", "sto_song", "mood:old", "tag:mood", "category:verse", "step:printed", "repository:mill", "assignee:", "machine:nut", "azure", "#shop", "wish", "slack", "rhymes", "rain pours", "it is lost", "the ink ran dry", "patron", "%", "_", `\`, "zebra")
		for _, more := range []string{"&ended=1", "&mine=1", "&kind=story", "&ended=1&repository=mill", "&ended=1&tag=mood:old"} {
			for _, q := range []string{"song", "a", "sto_", "step:binned"} {
				paths = append(paths, listed+"?q="+url.QueryEscape(q)+more)
			}
		}
		opens := func(all map[string]string, paths ...string) {
			t.Helper()
			for _, path := range paths {
				rec := w.get(path)
				all[w.source.person+" "+path] = strconv.Itoa(rec.Code) + ofTheFilling.ReplaceAllString(rec.Body.String(), "")
			}
		}
		reads := func() map[string]string {
			all := map[string]string{}
			for name, rights := range map[string][]string{"ann": nil, "bo": {"see"}, "cy": {"see", "change"}} {
				w.source.person, w.source.rights = name, rights
				opens(all, paths...)
				all[name+", who sent an act,"] = ofTheFilling.ReplaceAllString(w.get(home, "Cookie", "satelle-sent="+idOf(1)).Body.String(), "")
				a, err := w.answers().Factories(t.Context(), 1)
				w.must(err)
				data, err := json.Marshal(a)
				w.must(err)
				all["the factories for "+name] = string(data)
			}
			w.source.person, w.source.rights = "ann", nil
			for name, f := range map[string]pages.Filter{"all": {}, "ended": {Ended: true}, "words": {Words: "song"}, "tags": {Tags: []string{"mood:old"}, Ended: true}, "step": {Step: "printed", Ended: true}, "repository": {Repository: "mill"}} {
				a, err := w.answers().Stories(t.Context(), "fac_1", f, 1)
				data, fault := json.Marshal(a)
				w.must(fault)
				all["answer "+name] = fmt.Sprint(string(data), err)
			}
			return all
		}
		added := func() (all string) {
			t.Helper()
			w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT string_agg(concat_ws(' ', id, tale, visited, stood, checked, breached, talks), E'\\n' ORDER BY id) FROM cloud.live_items WHERE factory = $1", w.source.held.of["fac_1"]).Scan(&all))
			return all
		}
		after, written := reads(), added()
		if n := len(entriesOf(w.page(listed+"?ended=1"))) - len(entriesOf(w.page(listed))); n == 0 || !strings.Contains(w.page(listed), fmt.Sprintf("(%d ended)", n)) {
			t.Errorf("the list hides %d stories that ended, and does not say so", n)
		}
		w.lacks()
		before := reads()
		began := func() (at string) {
			t.Helper()
			w.must(w.source.held.conn.QueryRow(t.Context(), "SELECT filled::text || coalesce((SELECT began::text FROM cloud.replays WHERE factory = $1), '') FROM cloud.live WHERE factory = $1", w.source.held.of["fac_1"]).Scan(&at))
			return at
		}
		first := began()
		w.must(w.source.settled(t.Context()))
		if now := began(); now != first {
			t.Errorf("what the rows lacked was filled by a replay: %s and before %s", now, first)
		}
		if filled := added(); filled != written {
			t.Errorf("the filling gives rows that differ from those written with their events:\n%s", apart(written, filled))
		}
		figured := slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
			return !strings.HasPrefix(path, plants) && !strings.HasPrefix(path, performance)
		})
		maps.DeleteFunc(before, func(at, said string) bool {
			_, path, _ := strings.Cut(at, " ")
			return slices.Contains(figured, path) && strings.Contains(said, stillRead)
		})
		w.newestLack(20)
		few := map[string]string{}
		opens(few, figured...)
		if len(few) < 5 {
			t.Errorf("only %d pages with figures were opened", len(few))
		}
		for at, said := range few {
			before[at+" with 20 rows that lack their tale"], after[at+" with 20 rows that lack their tale"] = said, after[at]
		}
		for at, want := range before {
			if got := after[at]; got != want {
				i := 0
				for i < min(len(want), len(got)) && got[i] == want[i] {
					i++
				}
				cut := func(s string) string { return s[max(0, min(i, len(s))-200):min(len(s), i+300)] }
				t.Errorf("%s says from filled rows\n%s\nand without what the release before did not write\n%s", at, cut(got), cut(want))
			}
		}
		time.Sleep(time.Hour)
	})
}

func TestAnAnswerWhoseEventIsNotWorkedInYetStaysOnThePage(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.beat(working(4, "nut"))
	w.create("sto_7", engine.Created{Title: "Haiku"})
	w.toPatron("sto_7")
	events := w.source.events["fac_1"]
	bad := events[len(events)-1]
	bad.Subject, bad.Evidence = "sto_7", "{"
	w.source.events["fac_1"] = ledger.Append(events, bad)
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActAnswer, About: "sto_7", Answer: "yes", For: uint64(len(events)), Made: time.Now(), Event: uint64(len(events) + 1)}}
	w.shows(listed+"/sto_7", "This page is behind", "the answer of ann waits for a machine")
}

func TestAnEventThatArrivesWhileAPageReadsIsLeftToTheNextPage(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.page(listed + "/sto_1")
	w.source.settles = func() { w.must(w.book.Describe("sto_1", "prose", nil, patron)) }
	w.has("the first page", words(w.page(listed+"/sto_1")), "category :verse")
	w.has("the next page", words(w.page(listed+"/sto_1")), "category :prose")
}
