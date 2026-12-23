package engine

import (
	"context"
	"strings"
	"testing"
	"time"
)

const byRepository = "[[workflows.rule]]\ncategory = \"substrate\"\ntag = \"small\"\nrepository = \"site\"\nworkflow = \"article\"\n\n" +
	"[[workflows.rule]]\nrepository = \"site\"\nworkflow = \"substrate\"\n\n[[workflows.rule]]"

func TestAC1TheFirstRuleThatFitsTheRepositoryIsTaken(t *testing.T) {
	set := loaded(t, edited(t, "factory.toml", "[[workflows.rule]]", byRepository))
	for _, c := range []struct{ category, tag, repository, want string }{
		{"bug", "", "child", "delivery"},
		{"bug", "", "", "delivery"},
		{"bug", "small", "site", "substrate"},
		{"substrate", "", "child", "substrate"},
		{"substrate", "small", "site", "article"},
	} {
		if got := set.Choose(c.category, []string{c.tag}, c.repository); got != c.want {
			t.Errorf("%+v goes to %s", c, got)
		}
	}
}

func TestAC1AStoryAtItsFirstStepGetsTheWorkflowOfItsNewRepository(t *testing.T) {
	t.Parallel()
	set := loaded(t, edited(t, "factory.toml", "[[workflows.rule]]", byRepository))
	w := newWorld(t, set)
	w.exits("story-shape", 1)
	w.create("sto_1", Created{Title: "one", Repository: "child"})
	w.settle()
	if it := w.item("sto_1"); it.Workflow != "delivery" || it.Stay == "" {
		t.Fatalf("%+v", it)
	}
	_, err := w.book.Apply(noFail(t), owner)
	w.must(err)
	w.refused(w.book.Reword("sto_1", Created{Title: "two"}, owner), `cannot be moved to repository ""`)
	w.must(w.book.Reword("sto_1", Created{Title: "two", Repository: "site"}, owner))
	it := w.item("sto_1")
	if it.Workflow != "substrate" || it.Step != "propose" || it.Repository != "site" || it.Version != set.Version() || it.Title != "two" ||
		it.Stay != "" || it.Revision.ID != "" || len(it.Results) != 0 || it.Ended {
		t.Fatalf("%+v", it)
	}
	w.must(w.book.Reword("sto_1", Created{Title: "three", Repository: "site"}, owner))
	if it := w.item("sto_1"); it.Workflow != "substrate" || it.Repository != "site" || it.Title != "three" {
		t.Fatalf("%+v", it)
	}
	w.until("sto_1", "done")
}

func TestAC1AStoryThatLeftItsFirstStepKeepsItsRepository(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", "[[workflows.rule]]", byRepository)))
	w.create("sto_1", Created{Repository: "child"})
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	want := `for repository "child" and cannot be moved to repository "site"`
	w.refused(w.book.Reword("sto_1", Created{Repository: "site"}, owner), want)
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	if got := w.item("sto_1").Step; got != "backlog" {
		t.Fatal(got)
	}
	w.refused(w.book.Reword("sto_1", Created{Repository: "site"}, owner), want)
}

func TestAC2AStepARouteAndAGateGoByTheRepository(t *testing.T) {
	t.Parallel()
	site := `when = { repository = "site" }`
	w := newWorld(t, loaded(t, edited(t,
		"delivery.toml", `command = "pr"`, "command = \"pr\"\n"+site,
		"delivery.toml", "to = \"cancelled\"", "to = \"cancelled\"\n"+site,
		"factory.toml", "[gates.scope]", "[gates.scope]\n"+site)))
	w.create("sto_1", Created{Repository: "child"})
	w.create("sto_2", Created{Repository: "site"})
	w.refused(w.book.Move("sto_1", "cancelled", "", "", owner), "only when repository = site")
	w.until("sto_1", "done")
	w.until("sto_2", "done")
	if w.ran("pr") != 1 || w.ran("scope") != 1 {
		t.Fatalf("pr ran %d times and scope %d", w.ran("pr"), w.ran("scope"))
	}
	if h := w.history("sto_1"); !strings.Contains(h, "the step is skipped, when repository = site") || !strings.Contains(h, "the gate is skipped, when repository = site") {
		t.Fatal(h)
	}
	w.create("sto_3", Created{Repository: "site"})
	w.must(w.book.Move("sto_3", "cancelled", "", "", owner))
}

func TestAC2ATaskIsForTheRepositoryOfWhatItCarries(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "release.toml", `command = "deploy"`, "command = \"deploy\"\nwhen = { repository = \"site\" }")))
	w.create("sto_1", Created{Repository: "child"})
	w.until("sto_1", "done")
	if w.ran("deploy") != 0 {
		t.Fatal("a release of child was deployed")
	}
	w.create("sto_2", Created{Repository: "site"})
	w.until("sto_2", "done")
	if w.ran("deploy") != 1 || w.item("tsk_00000002").Repository != "site" {
		t.Fatalf("a release of site was deployed %d times", w.ran("deploy"))
	}
}

func every(t *testing.T) *Set {
	t.Helper()
	return loaded(t, edited(t, "factory.toml", `limit = "5d"`, "limit = \"5d\"\nevery = \"10m\""))
}

func (w *world) atLegal(id string) {
	w.t.Helper()
	w.create(id, Created{Workflow: "article"})
	w.until(id, "sign-off")
	w.must(w.book.Finish(w.item(id).Open["editor#0"].Answer(Passed, ""), owner))
}

func TestAC4TheAnswerIsNotLookedForAgainBeforeItsTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, every(t))
	looks := 0
	w.loop.Runners[KindCheck] = fake(func(context.Context, Action) Report {
		looks++
		w.pass(7 * time.Minute)
		return Report{Verdict: Cannot, Reason: "no answer yet"}
	})
	w.atLegal("art_1")
	for i, step := range []struct {
		pass time.Duration
		want int
	}{{0, 1}, {0, 1}, {10*time.Minute - time.Second, 1}, {time.Second, 2}, {time.Second, 2}} {
		w.pass(step.pass)
		w.settle()
		if looks != step.want {
			t.Fatalf("after look %d the answer was looked for %d times and not %d", i, looks, step.want)
		}
	}
}

func TestAC4WithoutEveryTheAnswerIsLookedForEachTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.atLegal("art_1")
	for range 3 {
		w.settle()
	}
	if got := w.ran("legal-answer"); got != 3 {
		t.Fatalf("it was looked for %d times", got)
	}
}

func TestAC4EveryIsOnlyForAGateThatAsks(t *testing.T) {
	_, err := Check(loaded(t, edited(t, "factory.toml", `command = "vet"`, "command = \"vet\"\nevery = \"1m\"")))
	if err == nil || !strings.Contains(err.Error(), "gate vet: it has every") {
		t.Fatal(err)
	}
	if _, err := Check(every(t)); err != nil {
		t.Fatal(err)
	}
}

func TestAC5ANewRevisionEndsAQuestionThatIsNotDueToBeLookedAt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, every(t))
	w.atLegal("art_1")
	w.settle()
	asked := w.state("asked-art_1")
	w.write("art_1", "change.txt", "a second draft")
	w.settle()
	if it := w.item("art_1"); len(it.Open) != 1 || it.Open["editor#0"].Attempt != 2 {
		t.Fatalf("the question about the earlier revision stands: %+v", it.Open)
	}
	w.must(w.book.Finish(w.item("art_1").Open["editor#0"].Answer(Passed, ""), owner))
	w.settle()
	if now := w.state("asked-art_1"); now == asked || w.ran("legal-ask") != 2 || w.ran("legal-answer") != 2 {
		t.Fatalf("asked %d times, about %s and then %s, and looked %d times", w.ran("legal-ask"), asked, now, w.ran("legal-answer"))
	}
}

func TestAC5TheLimitCountsFromTheAskHoweverSeldomItLooks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `limit = "5d"`, "limit = \"25m\"\nevery = \"10m\"")))
	w.atLegal("art_1")
	for _, pass := range []time.Duration{0, 10 * time.Minute, 10 * time.Minute, 5*time.Minute - time.Second} {
		w.pass(pass)
		w.settle()
	}
	if it := w.item("art_1"); !it.Open["legal#0"].Asked || w.ran("legal-answer") != 3 {
		t.Fatalf("looked %d times: %s", w.ran("legal-answer"), w.history("art_1"))
	}
	w.pass(time.Second)
	w.settle()
	if it := w.item("art_1"); it.Results["legal#0"].Verdict != Cannot || !strings.Contains(it.Stay, "the limit of 25m0s ran out") {
		t.Fatal(w.history("art_1"))
	}
}

func TestAC6ASetWithoutTheNewKeysHasTheVersionItHad(t *testing.T) {
	if got := loaded(t, factoryDir).Version(); got != "sha256:033a2ebe74792a8769661133b8b897a763ec6368bf3a2a6d9aba8aa23a68bf1f" {
		t.Fatalf("every factory would have to apply again: %s", got)
	}
}
