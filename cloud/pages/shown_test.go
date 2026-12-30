package pages_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type tally struct {
	*world
	shown []string
}

func eachWay(t *testing.T, does func(t *testing.T, live bool)) {
	for name, live := range map[string]bool{"before the live rows are filled": false, "from the live rows": true} {
		t.Run(name, func(t *testing.T) { does(t, live) })
	}
}

func before(w *world) *world {
	w.source.old = true
	return w
}

func counting(w *world) *tally {
	w.t.Helper()
	c, counts := &tally{world: w}, site
	counts.Shown = func(why string) { c.shown = append(c.shown, why) }
	w.serve(counts)
	w.must(w.source.settled(w.t.Context()))
	return c
}

func (c *tally) costs(path string, header ...string) (rec *httptest.ResponseRecorder, items, shown int) {
	c.t.Helper()
	read, before := c.source.held.items.readings(0), len(c.shown)
	rec = c.get(path, header...)
	return rec, c.source.held.items.readings(0) - read, len(c.shown) - before
}

func (c *tally) stored(when, path string, header ...string) string {
	c.t.Helper()
	rec, items, shown := c.costs(path, header...)
	if items != 0 || shown != 0 {
		c.t.Errorf("%s, %s reads items %d times and works what it shows out %d times", when, path, items, shown)
	}
	return words(rec.Body.String())
}

func TestActiveWithNothingNewReadsNoItemAndWorksNothingOut(t *testing.T) {
	t.Parallel()
	w := counting(before(filled(t)))
	w.source.acts = []cloud.Act{{ID: idOf(2), By: "ann", What: cloud.ActAlert, Event: 1, Made: time.Now()}}
	w.source.beat(cloud.Host{ID: 4, Machine: "nut", Prime: true, Serves: true})
	w.page(home)
	sees := func(when, path string, header ...string) {
		t.Helper()
		w.has(when+" "+path, w.stored(when, path, header...), "Actions 3", "sto_2 Sonnet of dust inking ● scribe @ desk for ")
	}
	for _, path := range []string{home, home + "?cleared=1", home + "?at=sto_2", home + "?actions=2"} {
		sees("with nothing new", path)
	}
	for when, id := range map[string]string{"with an act that is not there": idOf(1), "with an act that has no line": idOf(2)} {
		for range 2 {
			sees(when, home, "Cookie", "satelle-sent="+id, "Satelle-Refresh", "1")
		}
	}
}

func TestTheMenuOfEveryPageIsTheStoredOne(t *testing.T) {
	t.Parallel()
	w := before(filled(t))
	w.must(w.source.settled(t.Context()))
	stored := func(do string, args ...any) (menu []byte) {
		t.Helper()
		w.must(w.source.held.conn.QueryRow(context.Background(), do, append([]any{w.source.held.of["fac_1"]}, args...)...).Scan(&menu))
		return menu
	}
	of := stored("SELECT menu FROM cloud.states WHERE factory = $1")
	tags := stored("SELECT convert_to(json_agg(r)::text, 'UTF8') FROM cloud.state_rows r WHERE factory = $1 AND list = 'tags'")
	w.create("sto_6", engine.Created{Title: "Elegy", Tags: []string{"mood:wet"}})
	pages := []string{home + "status", home + "needs", home + "hold", listed + "/sto_1"}
	for _, l := range w.everyView() {
		pages = append(pages, reach(l))
	}
	for _, path := range pages {
		w.has(path, words(w.page(path)), "Stories 6", "mood:wet 2")
	}
	stored("UPDATE cloud.states SET menu = $2 WHERE factory = $1 RETURNING menu", of)
	stored(`UPDATE cloud.state_rows r SET body = o.body FROM json_populate_recordset(NULL::cloud.state_rows, convert_from($2, 'UTF8')::json) o
		WHERE r.factory = $1 AND r.list = o.list AND r.key = o.key RETURNING r.body`, tags)
	for _, path := range pages {
		w.has("with the menu of before in the store "+path, words(w.page(path)), "Stories 5", "mood:wet 1")
	}
}

func TestAnEventIsOnTheNextLoadOfActive(t *testing.T) {
	t.Parallel()
	eachWay(t, func(t *testing.T, live bool) {
		t.Parallel()
		w := counting(filled(t))
		w.source.old = !live
		w.page(home)
		began := len(w.shown)
		for i, does := range []struct {
			do        func()
			want, now string
		}{
			{func() { w.create("sto_6", engine.Created{Title: "Elegy"}) }, "Stories 6", "Running 1"},
			{func() { w.must(w.book.Move("sto_2", "binned", "", "no", patron)) }, "Running 0", "Running 0"},
		} {
			does.do()
			if live {
				w.has(fmt.Sprintf("the list of factories after event %d", i+1), words(w.tiles()["Scriptorium"]), does.now)
			}
			rec, _, shown := w.costs(home)
			w.has(fmt.Sprintf("the load after event %d", i+1), words(rec.Body.String()), does.want)
			if !live && shown != 1 {
				t.Errorf("after event %d what Active shows is worked out %d times", i+1, shown)
			}
			w.has("the load after that", w.stored("with nothing new", home), does.want)
		}
		if !live {
			return
		}
		if n := len(w.shown) - began; n != 0 {
			t.Errorf("what Active shows was worked out %d times to be stored", n)
		}
		_, err := w.source.held.conn.Exec(t.Context(), "UPDATE cloud.live_items SET title = 'Sonnet of ash' WHERE factory = $1 AND id = 'sto_1'", w.source.held.of["fac_1"])
		w.must(err)
		w.has("a load after a row changed with no event", words(w.page(home)), "Sonnet of ash")
	})
}

func TestActiveFollowsWhatIsNoEventAtTheNextLoad(t *testing.T) {
	eachWay(t, func(t *testing.T, live bool) { synctest.Test(t, func(t *testing.T) { followsNoEvent(t, live) }) })
}

func followsNoEvent(t *testing.T, live bool) {
	w := counting(filled(t))
	w.source.old = !live
	question := w.asks("sto_6", choosing)
	w.apply(func(set *engine.Set) {
		shelf := set.Workflows["essay"].Steps["shelf"]
		shelf.Limit = engine.Duration(time.Hour)
		essay, critic := set.Workflows["essay"], set.Gates["critic"]
		essay.Steps["shelf"] = shelf
		essay.Steps["limbo"] = engine.Step{Park: true, For: engine.ForPerson}
		for i, r := range essay.Routes {
			if r.To == "binned" {
				essay.Routes[i].Gates = [][]string{{"critic"}}
			}
		}
		critic.AgentWait = engine.Duration(30 * time.Minute)
		set.Gates["critic"] = critic
	})
	w.create("sto_8", engine.Created{Title: "Dirge"})
	w.toLimbo("sto_8")
	w.must(w.book.Move("sto_8", "binned", "", "no", patron))
	loop := engine.Loop{Book: w.book, By: machine, Every: time.Minute, Revisions: revisions{w.book},
		Take: func(engine.Action) (string, []string) { return "", nil },
		Author: func(a engine.Action) (engine.Author, error) {
			if a.Item != "sto_8" {
				return engine.Author{Agent: a.Agent}, nil
			}
			return engine.Author{}, engine.Waits(a.Agent + " is at its limit")
		}}
	w.must(loop.Settle(t.Context()))
	w.create("sto_7", engine.Created{Title: "Psalm"})
	w.finish(w.toPatron("sto_7"), engine.Passed, "I like it", patron)
	w.must(w.book.Do(w.next("sto_7"), machine, ""))
	nut, box := cloud.Host{ID: 4, Machine: "nut", Prime: true, Serves: true}, cloud.Host{ID: 7, Machine: "box", Serves: true}
	load := func(when, want string, is bool) {
		t.Helper()
		for _, body := range []string{words(w.get(home).Body.String()), w.stored(when, home)} {
			if strings.Contains(body, want) != is {
				t.Errorf("%s Active shows %q: %t\n%s", when, want, !is, body)
			}
		}
	}
	w.source.beat(nut)
	load("with a machine", "Machines 1", true)
	w.source.beat(nut, box)
	load("when a machine comes", "Machines 2", true)
	w.source.beat(nut)
	load("when a machine goes", "Machines 1", true)
	load("before the answer", "Which ink", true)
	w.source.mu.Lock()
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_6", For: question, Answer: "1", Reason: "so", Made: time.Now()}}
	w.source.mu.Unlock()
	load("when the answer waits", "Which ink", false)
	w.source.beat(cloud.Host{ID: 4, Machine: "nut", Serves: true})
	load("when no machine leads", "Which ink", true)
	w.source.beat(nut)
	load("when one leads again", "Which ink", false)
	load("within the limit of a step", "queue monday holds 2", true)
	w.shows(listed+"/sto_8", "gate critic, and 30m0s is left of its agent_wait")
	load("while the reviewer of a move is at its limit", "sto_8 Dirge limbo next for ", true)
	ask := between(w.page("/f/"), `data-ask="`, `"`)
	marked := w.get(ask).Body.String()
	load("with a wait that goes on", "agent_wait", false)
	time.Sleep(time.Hour)
	load("when the limit has passed", "queue monday holds 1", true)
	if live && w.get(ask).Body.String() == marked {
		t.Error("a list of factories that is open is not told that a limit has passed")
	}
	load("for a member who may manage the members", "Active Status Members", true)
	w.source.rights = []string{engine.RightSee}
	load("when the role of the member changes", "Active Status Members", false)
	w.source.rights = nil
	time.Sleep(time.Hour)
}

func TestTheLineOfAnActStaysHoweverOldItIs(t *testing.T) {
	t.Parallel()
	eachWay(t, func(t *testing.T, live bool) {
		t.Parallel()
		w := counting(filled(t))
		w.source.old = !live
		a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActMove, About: "sto_2", To: "binned", Made: time.Now()}
		w.source.acts = []cloud.Act{a}
		cookie := []string{"Cookie", "satelle-sent=" + a.ID}
		w.has("while it waits", words(w.get(home, cookie...).Body.String()), "move to binned waits")
		w.refuses(a, fmt.Errorf("it is not lost"))
		w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]))
		const line = "move to binned was refused : it is not lost"
		w.has("once it is refused", words(w.get(home, cookie...).Body.String()), line)
		for i := range 300 {
			w.must(w.book.Describe("sto_1", fmt.Sprintf("verse-%d", i), nil, patron))
		}
		w.must(w.source.settled(t.Context()))
		w.has("300 events later", w.stored("with nothing new", home, cookie...), line)
		if body := words(w.page(home)); strings.Contains(body, line) {
			t.Errorf("who sent nothing sees the act of another:\n%s", body)
		}
	})
}
