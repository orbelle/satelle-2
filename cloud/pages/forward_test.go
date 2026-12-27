package pages_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

func varied(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nuc", Prime: true, Serves: true}, {ID: 7, Machine: "box", Serves: true, Offer: json.RawMessage(`{"items":1,"remote":"rem_1"}`)},
		{ID: 9, Machine: "old", Gone: true, Offer: json.RawMessage(`{"items":1,"remote":"rem_2"}`)}}
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Remotes = map[string]engine.Remote{"far": {Most: 3, Tries: 1, By: []string{"patron"}}}
		set.Depends = engine.Depends{Tag: "after", MetBy: []string{"printed"}}
		set.Epics = &engine.Epics{Tag: "mood"}
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "abbey"}}
	})
	w.pleads("ask_1", "Two wishes", "A song for the feast", engine.Origin{Source: "slack", Name: "#shop"})
	w.pleads("ask_2", "A wish refused", "", engine.Origin{Source: "azure"})
	w.create("sto_open", engine.Created{Title: "An old song", Tags: []string{"mood:old"}})
	w.sows("ask_1", []string{"sto_open"}, seed("sto_song", "The song", "abbey"), seed("sto_map", "The map", "mill"))
	w.must(w.book.Move("ask_2", "spurned", "", "no", patron))
	time.Sleep(26 * time.Hour)

	w.create("sto_1", engine.Created{Title: "Ode to rain", Text: "It *pours*.", Category: "verse", Tags: []string{"mood:wet", "after:sto_song"}})
	w.create("sto_2", engine.Created{Title: "Sonnet of dust", Category: "prose"})
	w.create("sto_3", engine.Created{Title: "Lost limerick", Category: "verse"})
	w.create("sto_4", engine.Created{Title: "Ballad", Category: "verse", Repository: "abbey"})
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
	for _, run := range [][2]string{{"rem_1", "host 7"}, {"rem_2", "host 9"}} {
		w.must(w.book.StartRemote(run[0], "far", "work waits", machine))
		w.must(w.book.JoinRemote(run[0], run[1], machine))
	}
	w.must(w.book.EndRemote("rem_2", engine.Ending{Reason: "it has no work"}, machine))
	w.must(w.book.RemoteEnded("rem_2", machine))
	w.finds(away(), spent(), lacking("sto_1", "sto_song"))
	w.finds(away())
	past := func(commit string) engine.Past {
		return engine.Past{Repository: "abbey", Branch: "main", Commit: commit, Author: "eve", At: time.Now().UTC(), Subject: "x " + commit}
	}
	w.must(w.book.Strayed([]engine.Past{past("one"), past("two"), past("three")}, machine))
	strayed := uint64(len(w.source.events["fac_1"]))
	w.must(w.book.Explain(strayed-1, "sto_4", "pushed by hand", patron))
	w.must(w.book.Explain(strayed, "", "a trial of the bell", patron))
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
	time.Sleep(10 * time.Minute)
	return w
}

var within = regexp.MustCompile(`(?:href|data-item)="([^"#]*)`)

func (w *world) pagesByPath() map[string]string {
	w.t.Helper()
	all := map[string]string{}
	for todo := []string{"/f/", "/f/switch?of=fac_1&at=", home, home + "status", home + "epics", home + "workflows", home + "agents"}; len(todo) != 0; todo = todo[1:] {
		path := todo[0]
		if _, seen := all[path]; seen || strings.HasPrefix(path, "/f/fac_1/acts/") {
			continue
		}
		rec := w.lands(path)
		all[path] = fmt.Sprint(rec.Code, "\n", rec.Body)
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
		all[name] = fmt.Sprint(string(data), err)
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
		all["item "+id] = fmt.Sprint(string(data), err)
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
		w.must(w.source.settled(t.Context()))
		shown, answered := w.pagesByPath(), w.everyAnswer()
		if len(shown) < 100 {
			t.Fatalf("only %d pages were opened", len(shown))
		}
		for _, step := range []int{1, 7} {
			other := newWorld(t)
			other.source.hosts = w.source.hosts
			for n := step; ; n = min(n+step, len(events)) {
				other.source.events["fac_1"] = events[:n]
				other.must(other.source.settled(t.Context()))
				if n == len(events) {
					break
				}
			}
			compares := func(what string, whole, got map[string]string) {
				t.Helper()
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
			compares("page", shown, other.pagesByPath())
			compares("answer", answered, other.everyAnswer())
		}
		time.Sleep(time.Hour)
	})
}

func TestAChangedFoldNeedsANewForm(t *testing.T) {
	const want = "1-66f804397c63d6cd 34d396abe41480fb"
	synctest.Test(t, func(t *testing.T) {
		w := varied(t)
		w.must(w.source.settled(t.Context()))
		ctx, sum := context.Background(), sha256.New()
		form := ""
		w.must(w.source.held.conn.QueryRow(ctx, "SELECT form FROM cloud.states WHERE factory = $1", w.source.held.of["fac_1"]).Scan(&form))
		for _, table := range []string{"states", "state_items", "state_sets", "state_acts", "state_troubles", "state_strays"} {
			rows, err := w.source.held.conn.Query(ctx, "SELECT (to_jsonb(s) - 'factory' - 'form' - 'changed' - 'worked' - 'numbers' - 'digest')::text FROM cloud."+table+" s WHERE factory = $1 ORDER BY 1", w.source.held.of["fac_1"])
			w.must(err)
			all, err := pgx.CollectRows(rows, pgx.RowTo[string])
			w.must(err)
			slices.Sort(all)
			sum.Write([]byte(table + strings.Join(all, "\n")))
		}
		if got := fmt.Sprintf("%s %x", form, sum.Sum(nil)[:8]); got != want {
			t.Errorf("the state of the same ledger is %q, and was %q: with a changed fold, shape in forward.go goes up by one, and this value is written anew", got, want)
		}
		time.Sleep(time.Hour)
	})
}
