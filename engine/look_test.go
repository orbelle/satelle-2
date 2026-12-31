package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	lookTable = "[look]\ngate = \"still-wanted\"\nafter = \"10d\"\nto = { keep = \"backlog\", rewrite = \"returned\", stale = \"cancelled\" }\n\n[steps.returned]\npark = true\n\n"
	backAgain = "[[route]]\nfrom = [\"returned\", \"cancelled\"]\nto = \"backlog\"\n\n[[route]]\nfrom = [\"backlog\"]\nto = \"cancelled\"\nwhen = { category = \"small\" }\n\n"
	quick     = "name = \"quick\"\nstart = \"go\"\n\n[steps.go]\ncommand = \"vet\"\npass = \"over\"\n\n[steps.over]\nend = true\n\n[steps.gone]\nend = true\n\n[[route]]\nfrom = [\"go\"]\nto = \"gone\"\n"
	day       = 24 * time.Hour
)

func lookedAt(t *testing.T, changes ...string) string {
	t.Helper()
	dir := edited(t, append([]string{"delivery.toml", "[steps.backlog]", lookTable + "[steps.backlog]", "delivery.toml", "[[route]]", backAgain + "[[route]]",
		"factory.toml", "[gates.plan-review]", "[gates.still-wanted]\nreview = \"still-wanted\"\nagents = [\"reviewer\"]\n\n[gates.plan-review]"}, changes...)...)
	if err := os.WriteFile(filepath.Join(dir, "quick.toml"), []byte(quick), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func inboxLook(t *testing.T, changes ...string) string {
	t.Helper()
	return lookedAt(t, append([]string{"delivery.toml", `start = "backlog"`, "start = \"inbox\"\nwaits = \"backlog\"",
		"delivery.toml", "[steps.backlog]", "[steps.inbox]\n\n[steps.backlog]",
		"delivery.toml", "[[route]]", "[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\n\n[[route]]"}, changes...)...)
}

func bothKinds(t *testing.T, do func(t *testing.T, w *world)) {
	for name, dir := range map[string]func(*testing.T, ...string) string{"without waits": lookedAt, "with waits": inboxLook} {
		t.Run(name, func(t *testing.T) { do(t, newWorld(t, loaded(t, dir(t)))) })
	}
}

func (w *world) waiting(id string, more ...string) {
	w.t.Helper()
	w.create(id, Created{Title: "title of " + id, Text: "text of " + id, Category: "small", Tags: append(more, "after:sto_none"), Repository: "child"})
	if w.item(id).Step == "inbox" {
		w.must(w.book.Move(id, "backlog", "", "agreed", owner))
	}
	w.settle()
}

func (w *world) says(answers ...Report) {
	for i := range answers {
		answers[i].Verdict = Passed
	}
	w.reports["still-wanted"] = append(w.reports["still-wanted"], answers...)
}

func (w *world) looks(id string) (looks []Action) {
	w.t.Helper()
	for _, a := range w.seen {
		if a.Item == id && a.Look != nil {
			looks = append(looks, a)
		}
	}
	return looks
}

func (w *world) dueLook(id string) *Looking {
	w.t.Helper()
	for _, a := range append(w.due(KindCold, id), w.due(KindCommand, id)...) {
		if a.Look != nil {
			return a.Look
		}
	}
	return nil
}

func (w *world) finishes(id, repository string) {
	w.t.Helper()
	w.create(id, Created{Workflow: "quick", Repository: repository})
	w.settle()
	w.at(id, "over")
}

func (w *world) set() *Set {
	applied, _ := w.fold()
	return applied.set(applied.Current)
}

func TestAC1AStoryIsDueAfterATimeOrANumberOfFinishedStories(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keys        string
		time, count bool
	}{
		"time":   {"after = \"10d\"", true, false},
		"number": {"finished = 2", false, true},
		"both":   {"after = \"10d\"\nfinished = 2", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			open := func() *world {
				w := newWorld(t, loaded(t, lookedAt(t, "delivery.toml", "after = \"10d\"", c.keys)))
				w.waiting("sto_1")
				if w.dueLook("sto_1") != nil {
					t.Fatal("it is due at once")
				}
				return w
			}
			w := open()
			w.pass(10*day - time.Second)
			if w.dueLook("sto_1") != nil {
				t.Error("it is due before the time")
			}
			w.pass(time.Second)
			if got := w.dueLook("sto_1") != nil; got != c.time {
				t.Errorf("after the time it is due: %t", got)
			}
			w = open()
			w.finishes("q_1", "child")
			w.finishes("q_2", "site")
			w.create("q_3", Created{Workflow: "quick", Repository: "child"})
			w.must(w.book.Move("q_3", "gone", "", "no", owner))
			if w.dueLook("sto_1") != nil {
				t.Error("another repository or a cancelled story counts")
			}
			w.says(Report{Answer: "keep"}, Report{Answer: "keep"})
			n := 0
			if c.count {
				n = 1
			}
			for i, want := range []int{n, n, 2 * n} {
				w.finishes(fmt.Sprintf("q_%d", 4+i), "child")
				if got := len(w.looks("sto_1")); got != want {
					t.Fatalf("after %d finished it was looked at %d times and not %d", 2+i, got, want)
				}
			}
		})
	}
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.create("sto_1", Created{})
	w.until("sto_1", "done")
	if _, state := w.fold(); state.Finished[""] != 1 || !state.Items["tsk_00000001"].Ended {
		t.Errorf("a story and its task count as %d", state.Finished[""])
	}
}

func TestAC1WithoutALookNothingIsDueAndTheVersionIsTheSame(t *testing.T) {
	t.Parallel()
	set := loaded(t, factoryDir)
	if got := set.Version(); got != "sha256:033a2ebe74792a8769661133b8b897a763ec6368bf3a2a6d9aba8aa23a68bf1f" {
		t.Errorf("the version of a set without a look is %s", got)
	}
	w := newWorld(t, set)
	w.create("sto_1", Created{Tags: []string{"after:sto_none"}})
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.settle()
	w.pass(1000 * day)
	w.settle()
	if n := len(w.store.events); n != 5 || w.item("sto_1").Look != nil {
		t.Errorf("%d events\n%s", n, w.history("sto_1"))
	}
	w.must(w.book.Move("sto_1", "cancelled", "", "no word", owner))
	w.settle()
	w.at("sto_1", "cancelled")
	if got := w.due(KindWait, "sto_2")[0].Reason; got != "waits for sto_1, which is at cancelled" {
		t.Error(got)
	}
	w.refused(w.book.Move("sto_1", "backlog", "", "", owner), "sto_1 ended at cancelled")
}

func TestAC1ALookThatCannotWorkIsRefused(t *testing.T) {
	t.Parallel()
	to := "keep = \"backlog\", rewrite = \"returned\""
	for want, changes := range map[string][]string{
		`gate is "nowhere"`:                                        {"gate = \"still-wanted\"", "gate = \"nowhere\""},
		`gate is "owner"`:                                          {"gate = \"still-wanted\"", "gate = \"owner\""},
		"gate plan-review is also one of a step":                   {"gate = \"still-wanted\"", "gate = \"plan-review\""},
		"gate cancel-review is also one of a step":                 {"gate = \"still-wanted\"", "gate = \"cancel-review\""},
		"it needs a time or a number of finished stories, above 0": {"after = \"10d\"", ""},
		"a number of finished stories, above 0":                    {"after = \"10d\"", "after = \"10d\"\nfinished = -1"},
		"no answer leads to backlog":                               {"keep = \"backlog\", ", ""},
		`answer "keep2" leads to "plan"`:                           {to, to + ", keep2 = \"plan\""},
		`answer "keep2" leads to "nowhere"`:                        {to, to + ", keep2 = \"nowhere\""},
		`answer "" leads to "backlog"`:                             {to, to + ", \"\" = \"backlog\""},
		"from names cancelled, and nothing leaves":                 {"to = \"backlog\"\n\n", "to = \"backlog\"\ngates = [\"vet\"]\n\n"},
		"from names cancelled, and nothing leaves a":               {"\"cancelled\"]\nto = \"backlog\"", "\"cancelled\"]\nto = \"blocked\""},
	} {
		if _, err := Check(loaded(t, lookedAt(t, append([]string{"delivery.toml"}, changes...)...))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	two := loaded(t, lookedAt(t, "factory.toml", "\"still-wanted\"\nagents = [\"reviewer\"]", "\"still-wanted\"\nagents = [\"reviewer\", \"coder\"]\ncombine = \"all\""))
	if _, err := Check(two); err == nil || !strings.Contains(err.Error(), "a cold reader with one agent") {
		t.Error(err)
	}
	judged := loaded(t, lookedAt(t, "factory.toml", `review = "still-wanted"`, "review = \"still-wanted\"\ncriteria = true"))
	if _, err := Check(judged); err == nil || !strings.Contains(err.Error(), "gate still-wanted has criteria, and a waiting story is not judged by them") {
		t.Error(err)
	}
	for want, from := range map[string]string{"nothing leaves an end": `, "cancelled"]`, "look: a queue starts this workflow": `]`} {
		queued := loaded(t, lookedAt(t, "factory.toml", `workflow = "release"`, `workflow = "quick"`, "delivery.toml", `, "cancelled"]`, from))
		queued.Queues["release"] = Queue{Workflow: "delivery", Start: "auto"}
		for name, s := range queued.Workflows["delivery"].Steps {
			if s.End {
				s.Carried = "queue"
				queued.Workflows["delivery"].Steps[name] = s
			}
		}
		if _, err := Check(queued); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	if _, err := Load(lookedAt(t, "factory.toml", "[gates.still-wanted]", "[look]\ngate = \"vet\"\n\n[gates.still-wanted]")); err == nil || !strings.Contains(err.Error(), "gives it no name") {
		t.Error(err)
	}
	if notes, err := Check(loaded(t, lookedAt(t))); err != nil || slices.ContainsFunc(notes, func(n string) bool { return strings.HasPrefix(n, "workflow delivery: nothing reaches") }) {
		t.Errorf("%v %v", notes, err)
	}
	if _, err := Check(loaded(t, inboxLook(t, "delivery.toml", to, "keep = \"backlog\", rewrite = \"inbox\""))); err != nil {
		t.Error(err)
	}
}

func TestAC1TheWordsOfTheAnswersAreTheFactorys(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t, "delivery.toml", "keep = \"backlog\", rewrite = \"returned\"", "oui = \"backlog\", encore = \"desk\"",
		"delivery.toml", "[steps.returned]", "[steps.desk]", "delivery.toml", `from = ["returned", `, `from = ["desk", `)))
	w.waiting("sto_1")
	w.says(Report{Answer: "oui"}, Report{Answer: "encore", Reason: "say more"})
	for range 2 {
		w.pass(10 * day)
		w.settle()
	}
	w.went("sto_1", "backlog look desk")
}

func TestAC2TheGateIsGivenWhatWasFinishedAndWhatWaitsBeside(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.finishes("q_0", "child")
	w.waiting("sto_1")
	w.waiting("sto_2", "after:sto_1")
	w.create("sto_3", Created{Repository: "site", Tags: []string{"after:sto_none"}})
	w.finishes("q_1", "child")
	w.finishes("q_2", "site")
	w.pass(10 * day)
	w.says(Report{Answer: "keep"})
	w.settle()
	got := w.looks("sto_1")
	if len(got) != 1 || got[0].Gate != "still-wanted" || got[0].Skill != "still-wanted" {
		t.Fatalf("%+v", got)
	}
	l := got[0].Look
	if !slices.Equal(l.Finished, []string{"q_1"}) || !slices.Equal(l.Beside, []string{"sto_2"}) || !slices.Equal(l.Dependents, []string{"sto_2"}) || l.To["stale"] != "cancelled" {
		t.Errorf("%+v", l)
	}
}

func TestAC2AScriptAnswersByItsFileAndIsGivenTheLists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$SATELLE_CODE/$SATELLE_FINISHED/$SATELLE_BESIDE/$SATELLE_DEPENDENTS\"\nprintf 'not now\\nsto_2 sto_3\\n' > \"$SATELLE_ANSWER\"\nexit $1\n"
	if err := writeScript(filepath.Join(dir, "look"), []byte(strings.ReplaceAll(script, "$1", "${CODE:-0}"))); err != nil {
		t.Fatal(err)
	}
	here := func(string) string { return dir }
	a := Action{Command: "look", Code: "abc", Look: &Looking{Finished: []string{"a", "b"}, Beside: []string{"c"}, Dependents: []string{"d"}}}
	r := Commands{Scripts: here, Work: here}.Run(t.Context(), a)
	if r.Verdict != Passed || r.Answer != "not now" || !slices.Equal(r.Because, []string{"sto_2", "sto_3"}) || r.Reason != "abc/a b/c/d" {
		t.Errorf("%+v", r)
	}
	if r := (Commands{Scripts: here, Work: here, Env: []string{"CODE=1"}}).Run(t.Context(), a); r.Verdict != Failed || r.Answer != "" {
		t.Errorf("a script that failed has the answer %+v", r)
	}
}

func TestAC2TheCodeOfALookIsInTheLedgerAndWithoutItNoneStarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.waiting("sto_1")
	w.pass(10 * day)
	code, fault := "", fmt.Errorf("no branch")
	w.loop.Code = func(Action) (string, error) { return code, fault }
	w.settle()
	if len(w.looks("sto_1")) != 0 || !slices.ContainsFunc(w.told, func(s string) bool { return strings.Contains(s, "the look at sto_1 is not started: no branch") }) {
		t.Fatalf("%v", w.told)
	}
	code, fault = "commit-1", nil
	w.says(Report{Answer: "keep"})
	w.settle()
	if got := w.looks("sto_1"); len(got) != 1 || got[0].Code != code || w.item("sto_1").Look.Commit != code {
		t.Fatalf("%+v %+v", got, w.item("sto_1").Look)
	}
}

func TestAC2WhatALookCanLeadToIsNeeded(t *testing.T) {
	t.Parallel()
	set := loaded(t, lookedAt(t, "factory.toml", "\"still-wanted\"\nagents = [\"reviewer\"]", "\"still-wanted\"\nagents = [\"looker\"]"))
	if got := needed(set, Item{Workflow: "delivery", Step: "backlog"}, false, "release"); got != "coder looker planner reviewer" {
		t.Error(got)
	}
}

func TestAC3EachAnswerLeadsWhereTheWorkflowSays(t *testing.T) {
	t.Parallel()
	bothKinds(t, func(t *testing.T, w *world) {
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5", "sto_6"} {
			w.waiting(id)
			w.pass(time.Minute)
		}
		w.finishes("q_1", "child")
		w.pass(10 * day)
		w.says(Report{Answer: "keep", Reason: "wanted"}, Report{Answer: "rewrite", Reason: "say more"}, Report{Answer: "stale", Reason: "q_1 did it", Because: []string{"q_1"}},
			Report{Answer: "perhaps", Reason: "who knows"}, Report{Answer: "stale", Reason: "done", Because: []string{"sto_99"}}, Report{Answer: "stale", Reason: "done", Because: []string{"sto_6"}})
		w.settle()
		for id, want := range map[string]string{"sto_1": "backlog", "sto_2": "returned", "sto_3": "cancelled", "sto_4": "backlog", "sto_5": "backlog", "sto_6": "backlog"} {
			w.at(id, want)
		}
		moves := w.moves("sto_3")
		m, look := moves[len(moves)-1], w.item("sto_3").Look
		if m.Cause != CauseLook || m.Reason != "q_1 did it" || !slices.Equal(m.Because, []string{"q_1"}) || look.Answer != "stale" || !slices.Equal(look.Because, []string{"q_1"}) {
			t.Errorf("%+v\n%+v", m, look)
		}
		for id, want := range map[string]string{"sto_4": `answered "perhaps"`, "sto_5": `"sto_99" is not another story`, "sto_6": `"sto_6" is not another story`} {
			if l := w.item(id).Look; l.Verdict != Cannot || l.Answer != "" || !strings.Contains(l.Reason, want) {
				t.Errorf("%s: %+v", id, l)
			}
		}
		w.settle()
		if n := len(w.looks("sto_4")); n != 1 {
			t.Errorf("a look that could not be done was made %d times", n)
		}
		w.must(w.book.Move("sto_2", "backlog", "", "said more", owner))
		w.at("sto_2", "backlog")
	})
}

func TestAC3AStoryThatStaysIsNotMoved(t *testing.T) {
	t.Parallel()
	bothKinds(t, func(t *testing.T, w *world) {
		w.waiting("sto_1")
		before, moves := w.item("sto_1"), len(w.moves("sto_1"))
		w.pass(10 * day)
		w.says(Report{Answer: "keep"})
		w.settle()
		it := w.item("sto_1")
		if it.Look == nil || it.Look.Answer != "keep" || len(w.moves("sto_1")) != moves {
			t.Fatalf("%+v\n%s", it.Look, w.history("sto_1"))
		}
		if it.Visit != before.Visit || it.Past != before.Past || it.Stay != before.Stay || it.Last.Step != before.Last.Step || !it.Began.IsZero() || !it.Since.Equal(before.Since) || len(it.Results) != len(before.Results) {
			t.Errorf("%+v\nand before\n%+v", it, before)
		}
		applied, state := w.fold()
		if v := deciding(applied, state, w.now()).view(&it); v.rank() != 2 {
			t.Errorf("it is of rank %d", v.rank())
		}
		w.must(w.book.Reword("sto_1", Created{Title: "one", Repository: "site"}, owner))
		if got := w.item("sto_1"); got.Repository != "site" || !got.Fresh.At.Equal(w.now()) {
			t.Errorf("%+v", got)
		}
	})
}

func TestAC3AStoryThatWaitsForAChangeIsLookedAtAndKeepsItsReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.exits("story-shape", 1)
	w.create("sto_1", Created{})
	w.settle()
	stay := w.item("sto_1").Stay
	w.pass(10 * day)
	w.says(Report{Answer: "keep"})
	w.settle()
	if it := w.item("sto_1"); stay == "" || it.Stay != stay || it.Look == nil || it.Look.Answer != "keep" {
		t.Fatalf("%+v", it)
	}
}

func TestAC4AStoryThatOthersWaitForNeedsAWordOnEach(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.waiting("sto_1")
	w.waiting("sto_2", "after:sto_1")
	w.waiting("sto_10", "after:sto_1")
	w.create("sto_3", Created{Workflow: "quick", Tags: []string{"after:sto_1"}, Repository: "child"})
	w.must(w.book.Move("sto_3", "gone", "", "no", owner))
	w.pass(day)
	w.refused(w.book.Move("sto_1", "cancelled", "", "sto_10 goes on alone, as sto_20 does", owner), "name sto_2")
	w.refused(w.book.MoveSince("sto_1", w.item("sto_1").EnteredBy, "cancelled", "", "", owner), "sto_2")
	applied, state := w.fold()
	if !slices.ContainsFunc(Routes(applied, state, "sto_1", owner), func(way Way) bool { return way.To == "cancelled" }) {
		t.Error("cancelling is not offered")
	}
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))

	const said = "nobody asks for it; sto_2 and sto_10 are to be written without it"
	w.pass(10 * day)
	w.says(Report{Answer: "stale", Reason: "nobody asks for sto_1 or sto_10"}, Report{Answer: "keep"}, Report{Answer: "keep"})
	w.settle()
	if it := w.item("sto_1"); it.Step != "backlog" || it.Look.Verdict != Cannot || !strings.Contains(it.Look.Reason, "name sto_2") {
		t.Fatalf("%s\n%+v", it.Step, it.Look)
	}
	w.pass(10 * day)
	w.says(Report{Answer: "stale", Reason: said}, Report{Answer: "keep"}, Report{Answer: "keep"})
	w.settle()
	w.at("sto_1", "cancelled")
}

func TestTheVersionInForceSaysWhichEndNeedsAWordOnWhoWaits(t *testing.T) {
	t.Parallel()
	narrow := loaded(t, lookedAt(t))
	wide := loaded(t, lookedAt(t, "factory.toml", `met_by = ["done"]`, `met_by = ["done", "cancelled"]`))
	raised := func(on, inForce *Set) *world {
		w := newWorld(t, on)
		w.waiting("sto_1")
		w.waiting("sto_2", "after:sto_1")
		w.applies(inForce)
		return w
	}
	w := raised(narrow, wide)
	w.must(w.book.Move("sto_1", "cancelled", "", "not wanted", owner))
	w.ahead("sto_2", "sto_none")
	w = raised(wide, narrow)
	w.refused(w.book.Move("sto_1", "cancelled", "", "not wanted", owner), "name sto_2")
}

func TestAC4WhatWasSaidIsShownWhereItIsWaitedFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.create("sto_1", Created{Category: "small", Tags: []string{"after:sto_none"}})
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.settle()
	w.must(w.book.Move("sto_1", "cancelled", "", "sto_2 is to be written without it", owner))
	if got := w.due(KindWait, "sto_2")[0].Reason; got != "waits for sto_1, which is at cancelled: sto_2 is to be written without it" {
		t.Error(got)
	}
}

func TestAC4AJudgedMoveIsDeclinedWhenAnotherStoryCameToWait(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.create("sto_1", Created{Tags: []string{"after:sto_none"}})
	w.settle()
	w.must(w.book.Move("sto_1", "cancelled", "", "not wanted", owner))
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.settle()
	if it := w.item("sto_1"); it.Step != "backlog" || it.Request != nil || !strings.Contains(it.Declined, "name sto_2") {
		t.Fatalf("%s %q", it.Step, it.Declined)
	}
}

func TestAC4AStoryThatCameSinceTheLookIsJudgedToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.waiting("sto_1")
	w.pass(10 * day)
	a := w.due(KindCold, "sto_1")[0]
	w.must(w.book.Do(a, satelle, "host-1"))
	r := a.Answer(Passed, "not wanted")
	r.Answer, r.Session = "stale", "cold-1"
	w.must(w.book.Finish(r, satelle))
	if due := w.due(KindMove, "sto_1"); len(due) != 1 || due[0].To != "cancelled" {
		t.Fatalf("%+v", due)
	}
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	if l := w.dueLook("sto_1"); l == nil || !slices.Equal(l.Dependents, []string{"sto_2"}) {
		t.Fatalf("%+v", l)
	}
	w.says(Report{Answer: "keep"})
	w.settle()
	if it := w.item("sto_1"); it.Step != "backlog" || it.Leads != "" || len(w.moves("sto_1")) != 0 {
		t.Fatalf("%+v", it)
	}
}

func TestAC5ACancelledStoryComesBackWithItsText(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t, "factory.toml", "[depends]", "[waiting]\nmin = 1\nmax = 1\nlast = \"1d\"\nwindow = \"1d\"\n\n[depends]")))
	w.waiting("sto_1", "seen")
	before := w.item("sto_1")
	w.pass(10 * day)
	w.says(Report{Answer: "stale", Reason: "not wanted"})
	w.settle()
	w.at("sto_1", "cancelled")
	w.create("sto_2", Created{Tags: []string{"after:sto_none"}})
	w.refused(w.book.Move("sto_1", "backlog", "", "wanted", owner), "no place at backlog: waiting to start: 1, limit: 1")
	w.must(w.book.Move("sto_2", "blocked", "", "stop", owner))
	w.refused(w.book.Move("sto_1", "plan", "", "", owner), "no route for sto_1 from cancelled to plan")
	w.refused(w.book.Reword("sto_1", Created{Title: "x"}, owner), "sto_1 ended at cancelled")
	applied, state := w.fold()
	if ways := Routes(applied, state, "sto_1", owner); len(ways) != 1 || ways[0].To != "backlog" {
		t.Errorf("it is offered %+v", ways)
	}
	w.must(w.book.Move("sto_1", "backlog", "", "wanted after all", owner))
	it := w.item("sto_1")
	if it.Ended || it.Step != "backlog" || it.Title != before.Title || it.Text != before.Text || it.Category != before.Category || !slices.Equal(it.Tags, before.Tags) || it.Title == "" || it.Text == "" {
		t.Errorf("%+v\nand before\n%+v", it, before)
	}
	if w.dueLook("sto_1") != nil {
		t.Error("it is due to be looked at at once")
	}
	w.pass(10 * day)
	if w.dueLook("sto_1") == nil {
		t.Error("it is never due again")
	}
}

func TestAC5AStoryThatComesBackCountsAsNotBegun(t *testing.T) {
	t.Parallel()
	bothKinds(t, func(t *testing.T, w *world) {
		w.create("sto_1", Created{Repository: "child"})
		if w.item("sto_1").Step == "inbox" {
			w.must(w.book.Move("sto_1", "backlog", "", "agreed", owner))
		}
		w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: "no"}, {Verdict: Failed, Reason: "no"}, {Verdict: Failed, Reason: "no"}}
		w.until("sto_1", "blocked")
		w.must(w.book.Move("sto_1", "cancelled", "", "not wanted", owner))
		w.settle()
		w.at("sto_1", "cancelled")
		w.must(w.book.Move("sto_1", "backlog", "", "wanted", owner))
		it := w.item("sto_1")
		applied, state := w.fold()
		if v := deciding(applied, state, w.now()).view(&it); v.left() || v.rank() != 2 || len(it.Failures) != 0 {
			t.Errorf("left %t, rank %d, failures %v", v.left(), v.rank(), it.Failures)
		}
		w.must(w.book.Reword("sto_1", Created{Title: "one", Repository: "site"}, owner))
		if got := w.item("sto_1").Repository; got != "site" {
			t.Error(got)
		}
	})
}

func TestAC6ALookComesAfterAllOtherWork(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]bool{"a story that waits": false, "a story on hold": true} {
		t.Run(name, func(t *testing.T) { looksLast(t, held) })
	}
}

func looksLast(t *testing.T, held bool) {
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.waiting("sto_old")
	if held {
		w.pause("sto_old")
	}
	w.pass(10*day - time.Second)
	w.create("sto_begun", Created{})
	w.create("sto_carried", Created{})
	var order []string
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return !strings.HasPrefix(a.Item, "tsk"), false })
	w.until("sto_carried", "approved")
	w.create("sto_new", Created{})
	w.must(w.book.Move("sto_begun", "blocked", "", "stop", owner))
	w.must(w.book.Move("sto_begun", Prior, "", "go on", owner))
	w.pass(time.Second)
	w.says(Report{Answer: "keep"})
	w.loop.Take = w.takes(func(a Action) (bool, bool) {
		what := a.Item
		if a.Look != nil {
			what = "look " + what
		}
		if !slices.Contains(order, what) {
			order = append(order, what)
		}
		busy := false
		w.loop.Book.View(func(_ Applied, state State) {
			for _, it := range state.Items {
				busy = busy || len(it.Open) != 0
			}
		})
		return !busy, busy
	})
	w.settle()
	if i := slices.Index(order, "look sto_old"); i < 1 || i != slices.Index(order, "sto_new")+1 || len(w.looks("sto_old")) != 1 {
		t.Fatalf("the places are asked for in the order %v", order)
	}
	last := -1
	for i, a := range w.seen {
		if a.Item == "sto_new" {
			last = i
		}
	}
	if at := slices.IndexFunc(w.seen, func(a Action) bool { return a.Look != nil }); at < last {
		t.Errorf("the look is number %d, and the last work of another story number %d", at, last)
	}
}

func TestAC6OneStoryIsLookedAtAtATime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	ids := []string{"sto_5", "sto_3", "sto_4", "sto_1", "sto_2"}
	for _, id := range ids {
		w.waiting(id)
	}
	w.pause("sto_5")
	w.pause("sto_1")
	w.pass(10 * day)
	due := func() (found []Action) {
		for _, id := range ids {
			for _, a := range w.due(KindCold, id) {
				found = append(found, a)
			}
		}
		return found
	}
	if all := due(); len(all) != 1 || all[0].Item != "sto_5" {
		t.Fatalf("%+v", all)
	}
	w.must(w.book.Do(due()[0], satelle, "host-1"))
	if all := due(); len(all) != 0 {
		t.Fatalf("a second look is due while one is open: %+v", all)
	}
	if got := w.due(KindWait, "sto_2")[0].Reason; got != "is due to be looked at again, and sto_5 is first" {
		t.Error(got)
	}
	for range ids {
		w.says(Report{Answer: "keep"})
	}
	w.settle()
	var order []string
	for _, a := range w.seen {
		if a.Look != nil {
			order = append(order, a.Item)
		}
	}
	if !slices.Equal(order, ids) {
		t.Errorf("they were looked at in the order %v", order)
	}

	w = newWorld(t, loaded(t, lookedAt(t)))
	for _, id := range ids {
		w.waiting(id)
		w.pass(time.Minute)
	}
	w.pass(10 * day)
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, false })
	w.create("sto_9", Created{Repository: "child"})
	w.settle()
	w.must(w.book.Order([]string{"sto_2", "sto_3"}, orchestrator))
	all, err := w.book.Due()
	w.must(err)
	var works []string
	for _, a := range all {
		if a.Works() {
			works = append(works, a.Item)
		}
	}
	if len(works) < 2 || works[0] != "sto_2" || works[1] != "sto_9" {
		t.Errorf("with an order this is due: %v", works)
	}
	for _, id := range []string{"sto_3", "sto_5"} {
		if got := w.due(KindWait, id)[0].Reason; got != "is due to be looked at again, and sto_2 is first" {
			t.Errorf("%s %s", id, got)
		}
	}
	for range ids {
		w.says(Report{Answer: "keep"})
	}
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item != "sto_9", false })
	w.settle()
	order = nil
	for _, a := range w.seen {
		if a.Look != nil && !slices.Contains(order, a.Item) {
			order = append(order, a.Item)
		}
	}
	if want := []string{"sto_2", "sto_3", "sto_5", "sto_4", "sto_1"}; !slices.Equal(order, want) {
		t.Errorf("with an order they were looked at in the order %v", order)
	}
}

func TestAC7TheWaitingStoriesAreListedWithTheirLastLook(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.finishes("q_1", "child")
	w.waiting("sto_1")
	list := func() []Waited {
		applied, state := w.fold()
		return WaitingStories(applied, state)
	}
	if got := list(); len(got) != 1 || got[0].ID != "sto_1" || got[0].Looked != nil || got[0].Raised.IsZero() {
		t.Fatalf("%+v", got)
	}
	applied, _ := w.fold()
	task := &Item{ID: "tsk_1", Queue: "release", Workflow: "release", Version: applied.Current, Step: "merge"}
	if got := WaitingStories(applied, State{Items: map[string]*Item{"tsk_1": task}, Order: []string{"tsk_1"}}); len(got) != 0 {
		t.Errorf("a task is listed: %+v", got)
	}
	w.pass(10 * day)
	w.says(Report{Answer: "keep"})
	w.settle()
	if got := list(); len(got) != 1 || got[0].Looked == nil || !got[0].Looked.Equal(w.now()) || got[0].Answer != "keep" {
		t.Fatalf("%+v", got)
	}
}

const notNow = "on hold until it is taken off: not now"

func TestAStoryOnHoldIsLookedAtWhenItIsDue(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keys         string
		almost, then func(*world)
	}{
		"after a time": {"after = \"10d\"", func(w *world) { w.pass(10*day - time.Second) }, func(w *world) { w.pass(time.Second) }},
		"after a number of finished stories": {"finished = 2", func(w *world) { w.finishes("q_1", "child") }, func(w *world) {
			w.create("q_2", Created{Workflow: "quick", Repository: "child"})
			for _, kind := range []Kind{KindCommand, KindMove} {
				a := w.due(kind, "q_2")[0]
				w.must(w.book.Do(a, satelle, "host-1"))
				if kind == KindCommand {
					w.must(w.book.Finish(a.Answer(Passed, ""), satelle))
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, loaded(t, lookedAt(t, "delivery.toml", "after = \"10d\"", c.keys)))
			w.waiting("sto_1")
			w.pause("sto_1")
			c.almost(w)
			w.waits("sto_1", notNow)
			c.then(w)
			if w.dueLook("sto_1") == nil {
				t.Fatalf("no look is due: %v", w.kinds("sto_1"))
			}
			if due := w.due(KindWait, "sto_1"); len(due) != 1 || due[0].Reason != notNow {
				t.Errorf("beside the look the hold says %+v", due)
			}
		})
	}
}

func TestAStoryOnHoldThatIsKeptStaysOnHoldAsItWas(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		after string
		until time.Duration
	}{"until a story ends": {"sto_2", 0}, "until a time": {"", 30 * day}} {
		t.Run(name, func(t *testing.T) {
			bothKinds(t, func(t *testing.T, w *world) {
				w.waiting("sto_1")
				w.waiting("sto_2")
				until := time.Time{}
				if c.until != 0 {
					until = w.now().Add(c.until)
				}
				w.must(w.book.Pause("sto_1", c.after, until, "the same files", keeper))
				before, text, moves := w.item("sto_1"), w.due(KindWait, "sto_1")[0].Reason, len(w.moves("sto_1"))
				w.pass(10 * day)
				w.says(Report{Answer: "keep"}, Report{Answer: "keep"})
				w.settle()
				it := w.item("sto_1")
				if it.Look == nil || it.Look.Answer != "keep" {
					t.Fatalf("it was not looked at\n%s", w.history("sto_1"))
				}
				if it.Paused == nil || *it.Paused != *before.Paused || !it.Began.IsZero() || len(w.moves("sto_1")) != moves {
					t.Errorf("%+v\n%s", it.Paused, w.history("sto_1"))
				}
				w.waits("sto_1", text)
			})
		})
	}
}

func TestAnAnswerThatLeadsElsewhereEndsTheHold(t *testing.T) {
	t.Parallel()
	for answer, to := range map[string]string{"rewrite": "returned", "stale": "cancelled"} {
		t.Run(answer, func(t *testing.T) {
			bothKinds(t, func(t *testing.T, w *world) {
				w.waiting("sto_1")
				w.pause("sto_1")
				w.pass(10 * day)
				w.says(Report{Answer: answer, Reason: "the page is gone"})
				w.settle()
				if it := w.item("sto_1"); it.Step != to || it.Paused != nil {
					t.Fatalf("it is at %s with the hold %+v", it.Step, it.Paused)
				}
				events, _ := w.store.Read(0)
				i := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Subject == "sto_1" && e.Operation == OpUnpaused })
				if i < 0 || events[i+1].Operation != OpMoved || events[i+1].Subject != "sto_1" {
					t.Fatalf("the ledger has\n%s", w.history("sto_1"))
				}
				for _, e := range events[i : i+2] {
					w.must(with(e, func(a Action) {
						if a.Reason != "the page is gone" || e.Operation == OpMoved && a.Cause != CauseLook {
							t.Errorf("%s says %+v", e.Operation, a)
						}
					}))
				}
			})
		})
	}
}

func TestAStoryOnHoldElsewhereOrBegunIsNotLookedAt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	w.waiting("sto_parked")
	w.must(w.book.Move("sto_parked", "blocked", "", "stop", owner))
	w.exits("story-shape", 1)
	w.create("sto_begun", Created{})
	w.settle()
	w.pause("sto_parked")
	w.pause("sto_begun")
	w.waiting("sto_waits")
	if it := w.item("sto_begun"); it.Step != "backlog" || it.Began.IsZero() {
		t.Fatalf("its work has not begun: %+v", it)
	}
	w.pass(10 * day)
	w.says(Report{Answer: "keep"})
	w.settle()
	for id, want := range map[string]int{"sto_parked": 0, "sto_begun": 0, "sto_waits": 1} {
		if n := len(w.looks(id)); n != want {
			t.Errorf("%s was looked at %d times and not %d", id, n, want)
		}
	}
}

func TestTimeInWhichNothingCanRunDoesNotCountAgainstALookOnHold(t *testing.T) {
	t.Parallel()
	for name, hour := range map[string]func(*world){
		"no machine is prime": func(w *world) {
			from := w.now()
			w.pass(time.Hour)
			w.must(w.book.Away(from, satelle))
		},
		"no machine offers what it needs": func(w *world) {
			w.finds(withoutWord("kiln", "sto_1"))
			w.pass(time.Hour)
			w.finds()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, loaded(t, lookedAt(t, "factory.toml", "[gates.still-wanted]", "[gates.still-wanted]\nlimit = \"30m\"")))
			w.waiting("sto_1")
			w.pause("sto_1")
			w.pass(10 * day)
			w.must(w.book.Do(w.due(KindCold, "sto_1")[0], satelle, "host-1"))
			hour(w)
			w.pass(29 * time.Minute)
			if len(w.due(KindExpire, "sto_1")) != 0 {
				t.Error("the hour counts")
			}
			w.pass(2 * time.Minute)
			if len(w.due(KindExpire, "sto_1")) != 1 {
				t.Error("the time after the hour does not count")
			}
		})
	}
}
