package pages_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

func TestAnEventIsOnTheNextLoadOfEveryPageAndInTheNextAnswer(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.page(home)
	answers := func(a pages.Answer, err error) string {
		t.Helper()
		if err != nil {
			return err.Error()
		}
		data, err := json.Marshal(a.Data)
		w.must(err)
		return string(data)
	}
	ctx, p := t.Context(), w.answers()
	story := func(id string) func() string {
		return func() string { return answers(p.Story(ctx, "fac_1", id, 1, 1, 1)) }
	}
	page := func(path string) func() string { return func() string { return words(w.lands(path).Body.String()) } }
	past := "the ink of nobody"
	for _, does := range []struct {
		what string
		do   func()
		says map[string][]func() string
	}{
		{"a new story", func() { w.create("sto_new", engine.Created{Title: "Elegy", Tags: []string{"mood:wet"}}) },
			map[string][]func() string{"Stories 6": {page(home), page(home + "status"), page(home + "agents")}, "Elegy": {page(listed), page(listed + "/sto_new"), story("sto_new"),
				func() string { return answers(p.Stories(ctx, "fac_1", pages.Filter{}, 1)) }}}},
		{"a move", func() { w.must(w.book.Move("sto_2", "binned", "", "no", patron)) },
			map[string][]func() string{"Running 0": {page(home), func() string { return words(w.tiles()["Scriptorium"]) }}, "binned": {page(listed + "/sto_2"), page(listed + "?ended=1&step=binned"), story("sto_2")}}},
		{"a tag", func() { w.must(w.book.Describe("sto_new", "prose", []string{"epic:choir"}, patron)) },
			map[string][]func() string{"epic:choir": {page(listed), page(listed + "/sto_new"), story("sto_new")}}},
		{"a question", func() { _, err := w.book.Ask("sto_new", choosing, keeper); w.must(err) },
			map[string][]func() string{"Which ink": {page(home), page(needs), page(listed + "/sto_new"), func() string {
				return answers(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
			}}}},
		{"a message", func() { _, err := w.book.Tell("sto_new", "Mind the metre.", patron); w.must(err) },
			map[string][]func() string{"Mind the metre.": {page(listed + "/sto_new"), func() string { return answers(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)) }}}},
		{"a trouble", func() { w.finds(lacking("sto_new")) },
			map[string][]func() string{"tool quill: missing": {page(home), page(needs)}}},
		{"a commit without a story", func() {
			w.must(w.book.Strayed([]engine.Past{{Commit: "c0ffee", Subject: past, Author: "cy", Repository: "Scriptorium", Branch: "main", At: time.Now()}}, machine))
		}, map[string][]func() string{past: {page(home + "performance/repository-Scriptorium")}}},
		{"a run of a schedule", func() {
			w.apply(func(set *engine.Set) {
				set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
				set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "attic"}}
			})
			w.ends(w.starts("dust", "host 4", "host 4")[0], engine.Passed, "", "")
		},
			map[string][]func() string{"passed": {page(tasks + "/workflow-sweeping")}}},
	} {
		for _, all := range does.says {
			for _, before := range all {
				before()
			}
		}
		does.do()
		for want, all := range does.says {
			for i, says := range all {
				w.has(fmt.Sprintf("the next load of the page or answer %d after %s", i+1, does.what), says(), want)
			}
		}
	}
}

func TestActiveFollowsWhatIsNoEventAtTheNextLoad(t *testing.T) {
	synctest.Test(t, followsNoEvent)
}

func followsNoEvent(t *testing.T) {
	w := filled(t)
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
		for _, body := range []string{words(w.get(home).Body.String()), words(w.page(home))} {
			if strings.Contains(body, want) != is {
				t.Errorf("%s Active shows %q: %t\n%s", when, want, !is, body)
			}
		}
	}
	w.source.beat(nut)
	load("with a machine", "Machines 1", true)
	w.source.beat(nut, box)
	load("when a machine comes", "Machines 2", true)
	lists := func(when string, is bool) {
		t.Helper()
		if body := words(w.get("/f/fac_1/machines").Body.String()); strings.Contains(body, "m7 box") != is {
			t.Errorf("%s the list of machines shows it: %t\n%s", when, !is, body)
		}
	}
	lists("when a machine comes", true)
	w.source.beat(nut)
	load("when a machine goes", "Machines 1", true)
	lists("when a machine goes", false)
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
	load("while the reviewer of a move is at its limit", "sto_8 Dirge limbo next ", true)
	ask := between(w.page("/f/"), `data-ask="`, `"`)
	marked := w.get(ask).Body.String()
	load("with a wait that goes on", "agent_wait", false)
	time.Sleep(time.Hour - 300*time.Millisecond)
	load("just before the limit passes", "queue monday holds 2", true)
	time.Sleep(300 * time.Millisecond)
	load("when the limit has passed", "queue monday holds 1", true)
	if w.get(ask).Body.String() == marked {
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
	w := filled(t)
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
	w.has("300 events later", words(w.get(home, cookie...).Body.String()), line)
	if body := words(w.page(home)); strings.Contains(body, line) {
		t.Errorf("who sent nothing sees the act of another:\n%s", body)
	}
}
