package engine

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStoppedStoryResumesOnTheNewVersionAndARunningOneFinishesOnTheOld(t *testing.T) {
	t.Parallel()
	old := loaded(t, factoryDir)
	w := newWorld(t, old)
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.exits("vet", 1, 1, 1, 1, 1, 1)
	w.until("sto_1", "blocked")
	w.until("sto_2", "blocked")
	w.must(w.book.Move("sto_2", Prior, "", "go on", owner))

	next := loaded(t, edited(t, "delivery.toml", `gates = [["scope", "vet"]]`, `gates = ["scope"]`))
	_, err := w.book.Apply(next, owner)
	w.must(err)
	w.exits("vet")
	w.must(w.book.Move("sto_1", Prior, "", "the workflow is mended", owner))
	if a, b := w.item("sto_1").Version, w.item("sto_2").Version; a != next.Version() || b != old.Version() {
		t.Fatalf("sto_1 is on %s and sto_2 on %s", a, b)
	}
	before := w.ran("vet")
	w.until("sto_1", "done")
	w.until("sto_2", "done")
	if got := w.ran("vet") - before; got != 1 {
		t.Fatalf("vet ran %d times, want once, for the story on the old workflow", got)
	}
	if a, b := w.item("sto_1").Version, w.item("sto_2").Version; a != next.Version() || b != old.Version() {
		t.Fatalf("sto_1 ended on %s and sto_2 on %s", a, b)
	}
	w.create("sto_3", Created{})
	if got := w.item("sto_3").Version; got != next.Version() {
		t.Fatalf("a new story is on %s", got)
	}
}

func TestResumingAtAStepThatIsGoneIsRefusedUntilOneIsNamed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.exits("test", 75)
	w.until("sto_1", "blocked")
	dir := edited(t, "delivery.toml", "[steps.unit-tests]", "[steps.checks]", "delivery.toml", `pass = "unit-tests"`, `pass = "checks"`,
		"factory.toml", `"unit-tests"]`, `"checks"]`)
	_, err := w.book.Apply(loaded(t, dir), owner)
	w.must(err)
	w.refused(w.book.Move("sto_1", Prior, "", "go on", owner), "no step unit-tests to go on at, so name the step to use")
	w.refused(w.book.Move("sto_1", Prior, "done", "go on", owner), "no step done to work at")
	w.must(w.book.Move("sto_1", Prior, "checks", "go on", owner))
	w.until("sto_1", "done")
}

func TestAnItemIsMovedToTheAppliedWorkflowWhereItsOwnHasNoStop(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.reports["fact-check"] = []Report{{Verdict: Cannot, Reason: "no agent is available"}}
	w.create("art_1", Created{Workflow: "article"})
	w.settle()
	if it := w.item("art_1"); it.Step != "draft" || !strings.Contains(it.Stay, "no agent is available") {
		t.Fatalf("%+v", it)
	}
	next := loaded(t, edited(t, "article.toml", `gates = ["facts"]`, `gates = ["validate"]`))
	_, err := w.book.Apply(next, owner)
	w.must(err)
	w.must(w.book.Adopt("art_1", "", "the fact check is replaced", owner))
	w.until("art_1", "sign-off")
	if w.item("art_1").Version != next.Version() {
		t.Fatal("it is still on the old version")
	}
}

func deliver(t *testing.T, w *world) {
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.write("sto_1", "change.txt", "TODO\n")
}

func releaseOneSentBack(t *testing.T, w *world) {
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, Created{})
	}
	w.write("sto_2", "change.txt", "integration-fault\n")
}

func finishDelivery(w *world) error {
	for range 12 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := w.loop.Settle(ctx)
		cancel()
		if err != nil {
			return err
		}
		_, state := w.fold()
		live := false
		for _, id := range state.Order {
			it := state.Items[id]
			live = live || !it.Ended
			if open, ok := it.Open["owner#0"]; ok {
				if err := w.book.Finish(open.Answer(Passed, "yes"), owner); err != nil {
					return err
				}
			}
		}
		if !live {
			return nil
		}
		w.pass(15 * time.Minute)
	}
	return errors.New("it never ended")
}

func (w *world) paths() []string {
	_, state := w.fold()
	var stories, tasks []string
	for _, id := range state.Order {
		if state.Items[id].Queue == "" {
			stories = append(stories, id+" "+w.path(id))
		} else {
			tasks = append(tasks, w.path(id))
		}
	}
	return append(stories, tasks...)
}

func (w *world) repeats() {
	w.t.Helper()
	finished := map[string]bool{}
	for _, e := range w.store.events {
		switch e.Operation {
		case OpStarted:
			w.must(with(e, func(a Action) {
				if finished[spot(e.Subject, a.Visit, a.Gate, a.Part, a.Revision.ID)] {
					w.t.Errorf("event %d repeats finished work: %s", e.Sequence, e.Evidence)
				}
			}))
		case OpFinished:
			w.must(with(e, func(r Result) { finished[spot(e.Subject, r.Visit, r.Gate, r.Part, r.Revision)] = true }))
		}
	}
}

func spot(item string, visit int, gate string, part int, revision string) string {
	if gate == "" {
		revision = ""
	}
	return fmt.Sprintf("%s %d %s#%d %s", item, visit, gate, part, revision)
}

func killedAfterEveryEvent(t *testing.T, begin func(*testing.T, *world), deployed ...string) {
	t.Parallel()
	whole := newWorld(t, loaded(t, factoryDir))
	begin(t, whole)
	first := len(whole.store.events)
	whole.must(finishDelivery(whole))
	whole.repeats()
	want, last := whole.paths(), len(whole.store.events)
	if last-first < 40 {
		t.Fatalf("only %d events to be killed after", last-first)
	}
	for at := first; at < last; at++ {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, factoryDir))
			begin(t, w)
			w.store.dies = at
			if err := finishDelivery(w); !errors.Is(err, errKilled) {
				t.Fatalf("it was not killed: %v", err)
			}
			if len(w.store.events) != at {
				t.Fatalf("killed at %d events, want %d", len(w.store.events), at)
			}
			w.store.dies = 0
			w.open("host-1")
			w.must(finishDelivery(w))
			if got := w.paths(); !slices.Equal(got, want) {
				t.Fatalf("went\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			for _, text := range deployed {
				if !strings.Contains(w.state("deployed"), text) {
					t.Fatalf("%q was not released", text)
				}
			}
			w.repeats()
		})
	}
}

func TestTheLoopReachesTheSameEndWhereverItIsKilled(t *testing.T) {
	killedAfterEveryEvent(t, deliver, "the change of sto_1")
}

func TestAReleaseThatSendsAStoryBackReachesTheSameEndWhereverItIsKilled(t *testing.T) {
	killedAfterEveryEvent(t, releaseOneSentBack, "the change of sto_2")
}

func TestAWorkerThatStopsLosesOnlyWhatItHeld(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	a := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.Do(a, satelle, "host-2"))
	w.settle()
	if it := w.item("sto_1"); it.Open[""].Worker != "host-2" {
		t.Fatal("another worker's attempt was taken")
	}
	w.must(w.book.Lapse("sto_1", "host-2", "its lease ran out", satelle))
	again := w.due(KindAgent, "sto_1")[0]
	if again.Attempt != 2 {
		t.Fatalf("attempt %d", again.Attempt)
	}
	w.must(w.book.Do(again, satelle, "host-1"))
	w.refused(w.book.Finish(a.Answer(Passed, ""), satelle), "attempt 1 at the step's work was superseded by attempt 2")
	w.must(w.book.Finish(again.Answer(Passed, ""), satelle))
	w.refused(w.book.Finish(again.Answer(Passed, ""), satelle), "is not under way")
}

func TestAC5AWorkerRecordsNoLapseWhileItMayNotWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	w.must(w.book.Do(w.due(KindAgent, "sto_1")[0], satelle, w.loop.Worker))
	before := len(w.store.events)
	w.loop.May = func() bool { return false }
	w.settle()
	if len(w.store.events) != before {
		t.Fatalf("AC5: it wrote while it may not: %s", w.history("sto_1"))
	}
	w.loop.May = nil
	w.settle()
	if w.store.events[before].Operation != OpLapsed {
		t.Fatalf("AC4: what was under way does not lapse once it may: %s", w.history("sto_1"))
	}
}

func (w *world) settleTo(id string, kind Kind) {
	w.t.Helper()
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Kind != kind, false })
	w.settle()
	w.loop.Take = nil
	if len(w.due(kind, id)) == 0 {
		w.t.Fatalf("no %s is due for %s\n%s", kind, id, w.history(id))
	}
}

func TestAStaleResultIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindCold)
	a := w.due(KindCold, "sto_1")[0]
	w.must(w.book.Do(a, satelle, "host-2"))
	w.refused(w.book.Finish(a.Answer(Passed, ""), satelle), "a session that is not named")
	w.must(w.book.Revise("sto_1", Revision{ID: "another"}, satelle))
	w.refused(w.book.Finish(a.Answer(Passed, ""), satelle), "the result is for revision "+a.Revision.ID)
	w.must(w.book.Move("sto_1", "blocked", "", "stop", bystander))
	w.refused(w.book.Finish(a.Answer(Passed, ""), satelle), "for an earlier stay at a step, and sto_1 is now at blocked")
	w.refused(w.book.Do(a, satelle, "host-2"), "no longer due")
}

func TestARouteIsOnlyForThoseItNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.refused(w.book.Move("sto_1", "cancelled", "", "", bystander), "is for owner or orchestrator, and bo is not one")
	w.refused(w.book.Move("sto_1", "done", "", "", owner), "no route for sto_1 from backlog to done")
	w.refused(w.book.Move("sto_9", "done", "", "", owner), "there is no item sto_9")
	w.reports["cancel-review"] = []Report{{Verdict: Failed, Reason: "it is still wanted"}}
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	w.settleTo("sto_1", KindAgent)
	if it := w.item("sto_1"); it.Step != "plan" || it.Request != nil {
		t.Fatalf("a refused cancel left it at %s", it.Step)
	}
	w.must(w.book.Move("sto_1", "cancelled", "", "really not needed", orchestrator))
	w.until("sto_1", "cancelled")
	if last := w.item("sto_1").Last; last.By != "conductor" || last.Role != "orchestrator" || last.Reason != "really not needed" {
		t.Fatalf("%+v", last)
	}
	w.refused(w.book.Move("sto_1", "blocked", "", "", owner), "sto_1 ended at cancelled")
}

func TestAStopWhileAnAgentWorksCancelsItAndItsResultDoesNotCount(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	started := make(chan struct{})
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		close(started)
		<-ctx.Done()
		return Report{Verdict: Passed}
	})
	ended := make(chan error)
	go func() { ended <- w.loop.Settle(context.Background()) }()
	<-started
	w.must(w.book.Move("sto_1", "blocked", "", "stop", bystander))
	w.must(<-ended)
	w.went("sto_1", "backlog pass plan request blocked")
}

func TestAnOutsideGateWhoseLimitRunsOutCouldNotBeDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("art_1", Created{Workflow: "article"})
	w.until("art_1", "sign-off")
	open := w.item("art_1").Open["editor#0"]
	w.must(w.book.Finish(open.Answer(Passed, ""), owner))
	w.settle()
	w.pass(5*24*time.Hour - time.Second)
	w.settle()
	if it := w.item("art_1"); it.Stay != "" || !it.Open["legal#0"].Asked {
		t.Fatalf("it gave up early: %s", w.history("art_1"))
	}
	w.pass(time.Second)
	w.settle()
	it := w.item("art_1")
	if it.Step != "sign-off" || it.Results["legal#0"].Verdict != Cannot || !strings.Contains(it.Stay, "the limit of 120h0m0s ran out") || len(it.Failures) != 0 {
		t.Fatalf("%+v", it)
	}
	if due := w.due(KindWait, "art_1"); len(due) != 1 || !strings.Contains(due[0].Reason, "ran out") {
		t.Fatalf("the reason is not shown: %+v", due)
	}
	w.answer("art_1", "no")
	w.write("art_1", "change.txt", "a second draft")
	w.settle()
	open = w.item("art_1").Open["editor#0"]
	w.must(w.book.Finish(open.Answer(Passed, ""), owner))
	w.settle()
	if got := w.moves("art_1"); got[1].Cause != "fail" || got[1].To != "draft" || !strings.Contains(got[1].Reason, "the lawyer said no") {
		t.Fatalf("an answer of no: %s", w.history("art_1"))
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "-qm", name)
}

type branch struct {
	t   *testing.T
	dir string
}

func (b branch) Revision(context.Context, string) (Revision, error) {
	cmd := exec.Command("sh", "-c", "git diff main...HEAD | git patch-id --stable | cut -d' ' -f1")
	cmd.Dir = b.dir
	change, err := cmd.Output()
	return Revision{ID: git(b.t, b.dir, "rev-parse", "HEAD"), Change: strings.TrimSpace(string(change)),
		Paths: strings.Fields(git(b.t, b.dir, "diff", "--name-only", "main...HEAD"))}, err
}

func TestAPassCarriesOverARebaseOnlyWhenTheChangeIsTheSame(t *testing.T) {
	t.Parallel()
	for _, carry := range []bool{true, false} {
		t.Run(fmt.Sprint(carry), func(t *testing.T) {
			t.Parallel()
			set := loaded(t, factoryDir)
			g := set.Gates["review"]
			g.Carry = carry
			set.Gates["review"] = g
			w := newWorld(t, set)
			w.create("sto_1", Created{})
			dir := w.work("sto_1")
			git(t, dir, "init", "-q", "-b", "main")
			commit(t, dir, "story.txt", "a story\n")
			git(t, dir, "checkout", "-qb", "work")
			commit(t, dir, "change.txt", "the change\n")
			w.loop.Revisions = branch{t, dir}
			judged := func() (n int) {
				for _, a := range w.seen {
					if a.Skill == "code-review" {
						n++
					}
				}
				return n
			}
			w.loop.Take = w.takes(func(a Action) (bool, bool) { return true, false })
			w.settle()
			if it := w.item("sto_1"); it.Step != "approved" || judged() != 1 {
				t.Fatalf("at %s, judged %d times\n%s", it.Step, judged(), w.history("sto_1"))
			}
			rebase := func(other string) {
				git(t, dir, "checkout", "-q", "main")
				commit(t, dir, other, other)
				git(t, dir, "checkout", "-q", "work")
				git(t, dir, "rebase", "-q", "main")
			}
			units := w.ran("test")
			rebase("other.txt")
			w.settle()
			want := 1
			if !carry {
				want = 2
			}
			if judged() != want || w.ran("test") != units+1 {
				t.Fatalf("judged %d times, want %d; the unit gate, which has no carry, ran %d more times", judged(), want, w.ran("test")-units)
			}
			rebase("another.txt")
			commit(t, dir, "change.txt", "a different change\n")
			w.settle()
			if judged() != want+1 {
				t.Fatalf("a different change was judged %d times, want %d", judged(), want+1)
			}
		})
	}
}

func TestAStoryWaitsForAnotherAndStartsWhenThatOneReachesANamedEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.create("sto_3", Created{})
	w.create("sto_4", Created{Tags: []string{"after:sto_3"}})
	w.must(w.book.Move("sto_3", "cancelled", "", "not needed", owner))
	w.settle()
	if it := w.item("sto_2"); it.Step != "backlog" || len(it.Tries) != 0 {
		t.Fatalf("sto_2 did not wait: %s", w.history("sto_2"))
	}
	if due := w.due(KindWait, "sto_2"); len(due) != 1 || due[0].Reason != "waits for sto_1, which is at approved" {
		t.Fatalf("%+v", due)
	}
	w.until("sto_1", "done")
	w.until("sto_2", "done")
	w.went("sto_2", straight)
	if it := w.item("sto_4"); it.Step != "backlog" || w.due(KindWait, "sto_4")[0].Reason != "waits for sto_3, which is at cancelled" {
		t.Fatalf("sto_4 is at %s, and cancelled is not in met_by", it.Step)
	}
}

func TestAStepSkippedByWhenTakesItsPassRoute(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", "[steps.plan]", "[steps.plan]\nwhen = { category = \"feature\" }")))
	w.create("sto_1", Created{Category: "bug"})
	w.until("sto_1", "done")
	w.went("sto_1", strings.Replace(straight, "plan pass", "plan skip", 1))
	if m := w.moves("sto_1")[1]; m.Rule != "when category = feature" {
		t.Fatalf("the rule is not recorded: %+v", m)
	}
}

func TestASkippedGateIsRecordedWithTheRuleThatSkippedIt(t *testing.T) {
	t.Parallel()
	dir := edited(t, "factory.toml", "[gates.vet]\n", "[gates.vet]\nwhen = { paths = [\"**/*.go\"] }\n")
	w := newWorld(t, loaded(t, dir))
	w.create("sto_1", Created{})
	w.until("sto_1", "approved")
	rules := map[string]string{}
	for _, e := range w.store.events {
		if e.Operation == OpSkipped {
			w.must(with(e, func(a Action) { rules[a.Gate] = a.Rule }))
		}
	}
	want := map[string]string{"vet": "when paths = **/*.go", "security": "when tag = risk:high", "owner": "when tag = risk:high"}
	if !reflect.DeepEqual(rules, want) || w.ran("vet") != 0 {
		t.Fatalf("skipped %v, want %v", rules, want)
	}
}

func TestAGateOfAnotherFamilyIsNotPassedByTheFamilyThatDidTheWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.reports["code-review"] = []Report{{Verdict: Passed, Family: "first"}}
	w.create("sto_1", Created{})
	w.until("sto_1", "blocked")
	if r := w.item("sto_1").Last.Reason; !strings.Contains(r, "asks for another model family than first") {
		t.Fatal(r)
	}
	w.reports["code-review"] = []Report{{Verdict: Passed, Session: "work-sto_1-code-2"}}
	w.must(w.book.Move("sto_1", Prior, "", "again", owner))
	w.until("sto_1", "blocked")
	if r := w.item("sto_1").Last.Reason; !strings.Contains(r, "which took part in the work") {
		t.Fatal(r)
	}
}

func TestSeveralReviewersCombineAsTheGateSays(t *testing.T) {
	t.Parallel()
	pass, fail, cannot := Report{Verdict: Passed}, Report{Verdict: Failed, Reason: "no"}, Report{Verdict: Cannot, Reason: "away"}
	for _, c := range []struct {
		combine string
		reports []Report
		want    string
	}{
		{"all", []Report{pass, pass, fail}, "fail"},
		{"all", []Report{pass, pass, cannot}, "stuck"},
		{"all", []Report{pass, pass, pass}, "pass"},
		{"any", []Report{fail, fail, pass}, "pass"},
		{"any", []Report{fail, fail, fail}, "fail"},
		{"majority", []Report{pass, fail, pass}, "pass"},
		{"majority", []Report{pass, fail, fail}, "fail"},
		{"majority", []Report{pass, fail, cannot}, "stuck"},
	} {
		dir := edited(t, "factory.toml", "review = \"plan-review\"\nagents = [\"reviewer\"]",
			"review = \"plan-review\"\nagents = [\"reviewer\", \"reviewer\", \"other\"]\ncombine = \""+c.combine+"\"")
		w := newWorld(t, loaded(t, dir))
		w.reports["plan-review"] = c.reports
		w.create("sto_1", Created{})
		w.settle()
		if got := w.moves("sto_1")[1].Cause; got != c.want {
			t.Errorf("%s of %v: %s, want %s", c.combine, c.reports, got, c.want)
		}
	}
}

func unread(reason string) Report { return Report{Verdict: Cannot, Reason: reason, Unread: true} }

func (w *world) tries(id, gate string) (begun []Action, ended []Result) {
	w.t.Helper()
	events, _ := w.store.Read(0)
	for _, e := range events {
		switch {
		case e.Subject != id:
		case e.Operation == OpStarted:
			w.must(with(e, func(a Action) {
				if a.Gate == gate {
					begun = append(begun, a)
				}
			}))
		case e.Operation == OpFinished:
			w.must(with(e, func(r Result) {
				if r.Gate == gate {
					ended = append(ended, r)
				}
			}))
		}
	}
	return begun, ended
}

func TestAnAgentThatGaveNoReadableVerdictIsAskedOnceMoreOnTheSameRevision(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		second   Report
		cause    string
		failures int
	}{
		"then passed":        {Report{Verdict: Passed, Reason: "it is sound"}, CausePass, 0},
		"then failed":        {Report{Verdict: Failed, Reason: "it is too long"}, CauseFail, 1},
		"then cannot":        {Report{Verdict: Cannot, Reason: "the change is missing"}, CauseStuck, 0},
		"then unread again":  {unread("nothing, twice"), CauseStuck, 0},
		"then given to stop": {Report{Verdict: Cannot, Reason: "it was refused a command", Refused: []string{"curl"}}, CauseStuck, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, factoryDir))
			w.reports["plan-review"] = []Report{unread("nothing"), c.second}
			w.create("sto_1", Created{})
			w.settle()
			move := w.moves("sto_1")[1]
			if move.Step != "plan" || move.Cause != c.cause || c.cause != CausePass && !strings.HasSuffix(move.Reason, ": "+c.second.Reason) {
				t.Fatalf("it left %s by %s: %s\n%s", move.Step, move.Cause, move.Reason, w.history("sto_1"))
			}
			events, _ := w.store.Read(0)
			_, _, err := Replay(events, func(e ledger.Event, s State) error {
				if e.Operation == OpMoved && e.Station == "plan" {
					if got := s.Items["sto_1"].Failures["plan"]; got != c.failures && s.Items["sto_1"].Visit == move.Visit+1 {
						t.Errorf("%d failures are counted and not %d", got, c.failures)
					}
				}
				return nil
			})
			w.must(err)
			begun, ended := w.tries("sto_1", "plan-review")
			if c.cause == CauseStuck && len(begun) != 2 || len(begun) < 2 || len(ended) < 2 {
				t.Fatalf("it was asked %d times, with %d results\n%s", len(begun), len(ended), w.history("sto_1"))
			}
			if begun[0].Visit != begun[1].Visit || begun[1].Step != "plan" || begun[0].Revision.ID != begun[1].Revision.ID {
				t.Errorf("it was asked again elsewhere: %+v and %+v", begun[0], begun[1])
			}
			first, second := ended[0], ended[1]
			if !first.Again || first.Verdict != Cannot || first.Reason != "nothing" || second.Again || second.Verdict != c.second.Verdict || second.Reason != c.second.Reason {
				t.Errorf("the ledger holds %+v and %+v", first, second)
			}
			if first.Session == "" || second.Session == "" || first.Session == second.Session {
				t.Errorf("the sessions are %q and %q", first.Session, second.Session)
			}
		})
	}

	w := newWorld(t, loaded(t, factoryDir))
	asked := func(when string, want int) {
		t.Helper()
		before, _ := w.tries("sto_1", "plan-review")
		w.reports["plan-review"] = []Report{unread("nothing"), unread("nothing")}
		w.settle()
		w.at("sto_1", "blocked")
		if after, _ := w.tries("sto_1", "plan-review"); len(after)-len(before) != want {
			t.Errorf("%s it was asked %d times and not %d\n%s", when, len(after)-len(before), want, w.history("sto_1"))
		}
	}
	w.create("sto_1", Created{})
	asked("at first", 2)
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	asked("back on the same revision", 1)
	w.write("sto_1", "change.txt", "another\n")
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	asked("on a new revision", 2)

	w = newWorld(t, loaded(t, edited(t, "factory.toml", "review = \"plan-review\"\nagents = [\"reviewer\"]",
		"review = \"plan-review\"\nagents = [\"reviewer\", \"reviewer\", \"other\"]\ncombine = \"all\"")))
	w.loop.Runners[KindCold] = fake(func(ctx context.Context, a Action) Report {
		r := w.cold(ctx, a)
		if a.Gate == "plan-review" && a.Part == 1 && a.Attempt == 1 {
			r.Verdict, r.Unread = Cannot, true
		}
		return r
	})
	w.create("sto_1", Created{})
	w.settle()
	times := map[int]int{}
	begun, _ := w.tries("sto_1", "plan-review")
	for _, a := range begun {
		times[a.Part]++
	}
	if w.moves("sto_1")[1].Cause != CausePass || !maps.Equal(times, map[int]int{0: 1, 1: 2, 2: 1}) {
		t.Errorf("the agents of one gate were asked %v times\n%s", times, w.history("sto_1"))
	}

	for who, second := range map[string]Report{ForPerson: {Verdict: Passed}, ForOrchestrator: unread("nothing")} {
		w = newWorld(t, judging(startingAt(t, "code"), 2))
		w.create("sto_1", Created{})
		w.reports["coder"] = []Report{{Call: toDo()}}
		w.reports["judge-do"] = []Report{unread("nothing"), second}
		w.settle()
		w.isFor("sto_1", who)
		if n := w.times("judge-do"); n != 2 {
			t.Errorf("the action was reviewed %d times", n)
		}
	}
}

func TestWorkWhoseProgramDidNotStartIsTriedOnceMore(t *testing.T) {
	t.Parallel()
	fails := func(reason string) Report { return Report{Verdict: Cannot, Reason: reason, Unstarted: true} }
	at := func(machines ...string) *world {
		w := withoutPlace(t, func(s *Step) { s.Command, s.Agent, s.Skill, s.NoPlace, s.Needs = "", "coder", "code", false, nil },
			map[string]Gate{"look": {Review: "read", Agents: []string{"reader", "other"}, Combine: "all"}})
		w.loop.Runners[KindCommand] = fake(func(context.Context, Action) Report { return Report{Verdict: Passed} })
		w.loop.Names = func(string) string {
			begun, _ := w.tries("sto_1", "")
			read, _ := w.tries("sto_1", "look")
			return machines[(len(begun)+len(read))%len(machines)]
		}
		return w
	}
	const both = "the program did not start, and it was tried twice: on south no login; on north no login, again"
	for name, c := range map[string]struct {
		skill   string
		reports []Report
		step    string
		reason  string
		starts  map[string]int
	}{
		"the step, then it starts":       {"code", []Report{fails("no login")}, "last", "", map[string]int{"0": 2, "look 0": 1, "look 1": 1}},
		"the step, twice":                {"code", []Report{fails("no login"), fails("no login, again")}, "held", both, map[string]int{"0": 2}},
		"a session that had started":     {"code", []Report{{Verdict: Cannot, Reason: "API Error"}}, "held", "API Error", map[string]int{"0": 1}},
		"one reader, then it starts":     {"read 0", []Report{fails("no login")}, "last", "", map[string]int{"0": 1, "look 0": 2, "look 1": 1}},
		"each reader, then both start":   {"read", []Report{fails("no login"), fails("no login")}, "last", "", map[string]int{"0": 1, "look 0": 2, "look 1": 2}},
		"one reader, and its next fails": {"read 0", []Report{fails("no login"), {Verdict: Cannot, Reason: "API Error"}}, "held", "look cannot: API Error", map[string]int{"0": 1, "look 0": 2, "look 1": 1}},
	} {
		w := at("north", "south")
		if skill, part, one := strings.Cut(c.skill, " "); one || skill == "read" {
			reports := map[int][]Report{0: c.reports}
			if part == "" {
				reports = map[int][]Report{0: c.reports[:1], 1: c.reports[1:]}
			}
			w.loop.Runners[KindCold] = fake(func(ctx context.Context, a Action) Report {
				r := w.cold(ctx, a)
				if n := a.Attempt - 1; n < len(reports[a.Part]) {
					told := reports[a.Part][n]
					told.Session, told.Family = r.Session, r.Family
					return told
				}
				return r
			})
		} else {
			w.reports[skill] = c.reports
		}
		w.create("sto_1", Created{})
		w.settle()
		it := w.item("sto_1")
		if it.Step != c.step || c.reason != "" && it.Last.Reason != c.reason || len(it.Lacks) != 0 {
			t.Errorf("%s: it is at %s because %q, and is kept away by %+v\n%s", name, it.Step, it.Last.Reason, it.Lacks, w.history("sto_1"))
		}
		starts := map[string]int{}
		for _, gate := range []string{"", "look"} {
			begun, ended := w.tries("sto_1", gate)
			for i, a := range begun {
				if a.Step != "second" {
					continue
				}
				starts[strings.TrimSpace(fmt.Sprint(gate, " ", a.Part))]++
				if second := a.Second; second != nil && (!second.Unstarted || second.Reason != "no login" || second.Machine == "") || (second != nil) != (a.Attempt > 1 && (gate != "" || i > 1)) {
					t.Errorf("%s: start %d is %+v", name, i, a)
				}
			}
			for _, r := range ended {
				if r.Again != (r.Unstarted && r.Reason == "no login") || r.Again && r.After != nil {
					t.Errorf("%s: the ledger holds the end %+v", name, r)
				}
			}
		}
		if !maps.Equal(starts, c.starts) {
			t.Errorf("%s: it was started %v and not %v\n%s", name, starts, c.starts, w.history("sto_1"))
		}
	}

	w := at("north", "south")
	w.reports["code"] = []Report{fails("no login"), fails("no login, again"), fails("no login"), {Verdict: Passed}}
	w.create("sto_1", Created{})
	w.settle()
	w.at("sto_1", "held")
	w.must(w.book.Move("sto_1", "second", "", "go on", owner))
	w.settle()
	w.at("sto_1", "last")
}

type losing struct {
	*world
	lost *atomic.Bool
}

func (l losing) Revision(ctx context.Context, id string) (Revision, error) {
	if l.lost.Load() {
		return Revision{}, errors.New("the folder is gone")
	}
	return l.world.Revision(ctx, id)
}

func TestAnEndThatIsNoUnreadVerdictStartsNoSecondTry(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		report Report
		cause  string
	}{
		"passed":            {Report{Verdict: Passed}, CausePass},
		"failed":            {Report{Verdict: Failed, Reason: "no"}, CauseFail},
		"cannot":            {Report{Verdict: Cannot, Reason: "away"}, CauseStuck},
		"refused something": {Report{Verdict: Cannot, Reason: "it was refused", Refused: []string{"curl"}}, CauseStuck},
	} {
		w := newWorld(t, loaded(t, factoryDir))
		w.reports["plan-review"] = []Report{c.report}
		w.create("sto_1", Created{})
		w.settle()
		begun, ended := w.tries("sto_1", "plan-review")
		again := slices.ContainsFunc(begun[1:], func(a Action) bool { return a.Visit == begun[0].Visit })
		if got := w.moves("sto_1")[1].Cause; got != c.cause || again || ended[0].Again {
			t.Errorf("%s: it left by %s, and was asked again: %v\n%s", name, got, again, w.history("sto_1"))
		}
	}

	w := newWorld(t, loaded(t, factoryDir))
	var lost atomic.Bool
	w.loop.Revisions = losing{w, &lost}
	w.loop.Runners[KindCold] = fake(func(ctx context.Context, a Action) Report {
		r := w.cold(ctx, a)
		lost.Store(a.Gate == "plan-review")
		return r
	})
	w.reports["plan-review"] = []Report{unread("nothing")}
	w.create("sto_1", Created{})
	w.settle()
	_, results := w.tries("sto_1", "plan-review")
	if len(results) != 1 || results[0].Again || !strings.HasPrefix(results[0].Reason, "the revision cannot be read") || w.moves("sto_1")[1].Cause != CauseStuck {
		t.Errorf("a revision that cannot be read gave %+v\n%s", results, w.history("sto_1"))
	}

	w = newWorld(t, loaded(t, factoryDir))
	w.loop.Author = limits(w, "spare")
	w.loop.Runners[KindAgent] = byActor(w)
	w.reports["plan-review"] = []Report{atLimit(w, 1000*time.Hour), unread("nothing"), {Verdict: Passed}}
	w.create("sto_1", Created{})
	w.settle()
	begun, ended := w.tries("sto_1", "plan-review")
	if w.moves("sto_1")[1].Cause != CausePass || len(begun) != 3 || len(ended) != 2 || !ended[0].Again || ended[1].Again {
		t.Errorf("after a limit it was asked %d times, with the results %+v\n%s", len(begun), ended, w.history("sto_1"))
	}
	if !strings.Contains(w.history("sto_1"), OpLimited) {
		t.Errorf("the limit is not recorded\n%s", w.history("sto_1"))
	}
}

func TestAQueueStartsAsItSays(t *testing.T) {
	t.Parallel()
	dir := edited(t, "factory.toml", `start = "auto"`, `start = "orchestrator"`, "factory.toml", "max = 5", "max = 2")
	w := newWorld(t, loaded(t, dir))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
	}
	w.settle()
	w.pass(time.Hour)
	w.settle()
	offer := w.due(KindOffer, "")
	if len(offer) != 1 || len(offer[0].Carries) != 2 {
		t.Fatalf("%+v", offer)
	}
	a := offer[0]
	a.Item, _ = w.newID()
	w.refused(w.book.Do(a, bystander, ""), "started by orchestrator, and bo is not one")
	w.must(w.book.Do(a, orchestrator, ""))
	if due := w.due(KindWait, ""); len(due) == 0 || !strings.Contains(due[len(due)-1].Reason, "has 1 of 1 tasks open") {
		t.Fatalf("%+v", due)
	}
	w.until("sto_1", "done")
	if w.item("sto_3").Step != "approved" {
		t.Fatal("the third story went without being taken")
	}
}

func TestDecideGivesTheSameAnswerAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := three(t)
	w.write("sto_2", "change.txt", "integration-fault\n")
	w.until("sto_1", "done")
	for n := range len(w.store.events) + 1 {
		applied, state, err := Fold(w.store.events[:n])
		w.must(err)
		_, fresh, _ := Fold(w.store.events[:n])
		first := Decide(applied, state, w.now())
		if !reflect.DeepEqual(first, Decide(applied, state, w.now())) || !reflect.DeepEqual(state, fresh) {
			t.Fatalf("after event %d Decide is not pure", n)
		}
		for _, a := range first {
			if a.Reason == "" {
				t.Fatalf("after event %d an action has no reason: %+v", n, a)
			}
		}
	}
}

func TestACommandReportsPassedFailedAndCannot(t *testing.T) {
	dir := t.TempDir()
	c := Commands{Scripts: func(string) string { return dir }, Work: func(string) string { return dir }}
	for name, want := range map[string]Verdict{"exit 0": Passed, "exit 1": Failed, "exit 2": Failed, "exit 75": Cannot, "kill -9 $$": Failed} {
		file := strings.NewReplacer(" ", "", "$", "").Replace(name)
		if err := os.WriteFile(filepath.Join(dir, file), []byte("#!/bin/sh\necho first\necho last\n"+name+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if r := c.Run(context.Background(), Action{Command: file}); r.Verdict != want || !strings.HasSuffix(r.Reason, "last") {
			t.Errorf("%s: %+v, want %s", name, r, want)
		}
	}
	if r := c.Run(context.Background(), Action{Command: "missing"}); r.Verdict != Cannot || r.Reason == "" {
		t.Errorf("a missing script: %+v", r)
	}
}

func TestACommandThatDoesNotPassSaysTheLastLinesItPrinted(t *testing.T) {
	dir := t.TempDir()
	c := Commands{Scripts: func(string) string { return dir }, Work: func(string) string { return dir }}
	numbered := func(from, to int, end string) string {
		var lines []string
		for n := from; n <= to; n++ {
			lines = append(lines, fmt.Sprintf("line %d%s", n, end))
		}
		return strings.Join(lines, "\n")
	}
	wide := strings.Repeat("x", 292)
	for name, x := range map[string]struct{ print, exit, reason, back string }{
		"few lines":        {"one\n  two\nFAIL\n", "1", "one\n  two\nFAIL", "FAIL"},
		"could not be":     {"one\ntwo\n", "75", "one\ntwo", "two"},
		"many lines":       {numbered(1, 100, ""), "1", numbered(61, 100, ""), "line 100"},
		"many bytes":       {numbered(10, 40, wide), "1", numbered(28, 40, wide), "line 40" + wide},
		"one long line":    {"start\n" + strings.Repeat("é", 3000) + "z", "1", strings.Repeat("é", 1999) + "z", strings.Repeat("é", 3000) + "z"},
		"nothing":          {"", "1", "script: exit status 1", "script: exit status 1"},
		"passed":           {numbered(1, 100, ""), "0", "line 100", "line 100"},
		"passed and quiet": {"", "0", "", ""},
	} {
		if err := os.WriteFile(filepath.Join(dir, "printed"), []byte(x.print), 0o644); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\ncat printed\nprintf 'sto_1\\nsto_2 its own reason\\n' > \"$SATELLE_SEND_BACK\"\nexit " + x.exit + "\n"
		if err := os.WriteFile(filepath.Join(dir, "script"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		r := c.Run(context.Background(), Action{Command: "script"})
		if r.Reason != x.reason {
			t.Errorf("%s: the reason is %q, want %q", name, r.Reason, x.reason)
		}
		if want := []Back{{"sto_1", x.back}, {"sto_2", "its own reason"}}; !slices.Equal(r.Back, want) {
			t.Errorf("%s: it sent back %q, want %q", name, r.Back, want)
		}
	}
}

func TestAStepLimitThatRunsOutStopsTheCommandAndGoesToStuck(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", `command = "pr"`, "command = \"pr\"\nlimit = \"1h\"")))
	w.create("sto_1", Created{})
	runner := w.loop.Runners[KindCommand]
	w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
		if a.Command == "pr" {
			w.pass(time.Hour)
			<-ctx.Done()
		}
		return runner.Run(ctx, a)
	})
	w.until("sto_1", "blocked")
	if r := w.item("sto_1").Last.Reason; r != "the limit of 1h0m0s at this step ran out" {
		t.Fatal(r)
	}
}

func declared(t *testing.T) map[string]string {
	set := loaded(t, factoryDir)
	names := map[string]string{set.Depends.Tag: "tag"}
	add := func(what string, list ...string) {
		for _, n := range list {
			if n != "" && n != Any && n != Prior {
				names[n] = what
			}
		}
	}
	when := func(w When) { add("tag", w.Tag); add("category", w.Category) }
	for _, w := range set.Workflows {
		add("workflow", w.Name)
		for name, s := range w.Steps {
			add("step", name)
			add("agent", s.Agent)
			add("skill", s.Skill)
			add("command", append(s.Commands, s.Command)...)
			when(s.When)
		}
		for _, r := range w.Routes {
			add("role", r.By...)
		}
	}
	for name, g := range set.Gates {
		add("gate", name)
		add("agent", g.Agents...)
		add("role", g.Person)
		add("script or skill", g.Command, g.Review, g.Ask, g.Answer)
		when(g.When)
	}
	add("queue", slices.Collect(maps.Keys(set.Queues))...)
	for _, r := range set.Rules.Rule {
		add("category", r.Category)
		add("tag", r.Tag)
	}
	for _, g := range set.Groups {
		add("group", g.Name)
	}
	delete(names, "orchestrator")
	return names
}

func TestNoNameOfAWorkflowIsInTheCode(t *testing.T) {
	names := declared(t)
	if len(names) < 50 {
		t.Fatalf("only %d names were found", len(names))
	}
	word := regexp.MustCompile(`[A-Za-z0-9_:-]+`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		read++
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Comments) != 0 {
			t.Errorf("%s has comments", file)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			if file == "call.go" && text == ReplyDone || file == "views.go" && text == StandsBacklog {
				return true
			}
			for _, w := range append(word.FindAllString(text, -1), text) {
				if what, ok := names[strings.Trim(w, ":-")]; ok {
					t.Errorf("%s holds %q, the name of a %s, in %q", file, w, what, text)
				}
			}
			return true
		})
	}
	if read == 0 {
		t.Fatal("no code was read")
	}
}

func TestDeliveryRunsWithEveryStepGateAndQueueRenamed(t *testing.T) {
	t.Parallel()
	set := loaded(t, factoryDir)
	names := slices.Collect(maps.Keys(set.Gates))
	names = slices.AppendSeq(names, maps.Keys(set.Queues))
	for _, w := range set.Workflows {
		names = slices.AppendSeq(names, maps.Keys(w.Steps))
	}
	kept := regexp.MustCompile(`^(name|agent|agents|skill|command|commands|writes|review|person|ask|answer|category|tag|workflow|default|by) = `)
	header := regexp.MustCompile(`^\[(steps|gates|queues)\.(.+)\]$`)
	quoted := regexp.MustCompile(`"([^"]+)"`)
	dir := t.TempDir()
	files, _ := filepath.Glob(filepath.Join(factoryDir, "*.toml"))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if m := header.FindStringSubmatch(line); m != nil {
				lines[i] = "[" + m[1] + ".x-" + m[2] + "]"
			} else if !kept.MatchString(line) {
				lines[i] = quoted.ReplaceAllStringFunc(line, func(q string) string {
					if name := strings.Trim(q, `"`); slices.Contains(names, name) {
						return `"x-` + name + `"`
					}
					return q
				})
			}
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(file)), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	renamed := loaded(t, dir)
	for _, name := range names {
		_, gate := renamed.Gates[name]
		_, queue := renamed.Queues[name]
		_, step := renamed.Workflows["delivery"].Steps[name]
		if gate || queue || step {
			t.Fatalf("%s kept its name", name)
		}
	}
	w := newWorld(t, renamed)
	w.exits("vet", 1)
	w.create("sto_1", Created{})
	w.until("sto_1", "x-done")
	if got := strings.ReplaceAll(w.path("sto_1"), "x-", ""); got != strings.Replace(straight, "code", "code fail code", 1) {
		t.Fatal(got)
	}
}

func TestAnOutsideCheckSlowerThanTheLoopIsAskedOnceEachTimeItLooks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("art_1", Created{Workflow: "article"})
	w.until("art_1", "sign-off")
	w.must(w.book.Finish(w.item("art_1").Open["editor#0"].Answer(Passed, ""), owner))
	w.settle()
	checks := make(chan struct{}, 100)
	w.loop.Runners[KindCheck] = fake(func(context.Context, Action) Report {
		checks <- struct{}{}
		time.Sleep(20 * w.loop.Every)
		return Report{Verdict: Cannot, Reason: "no answer yet"}
	})
	w.settle()
	if len(checks) != 1 {
		t.Fatalf("%d checks in one look", len(checks))
	}
}

func TestAStepLimitCountsForAnItemThatOnlyWaitsInAQueue(t *testing.T) {
	t.Parallel()
	dir := edited(t, "delivery.toml", `queue = "release"`, "queue = \"release\"\nlimit = \"10m\"", "factory.toml", "min = 1", "min = 2")
	w := newWorld(t, loaded(t, dir))
	w.create("sto_1", Created{})
	w.settle()
	w.pass(10*time.Minute - time.Second)
	w.settle()
	if got := w.item("sto_1").Step; got != "approved" {
		t.Fatal(got)
	}
	w.pass(time.Second)
	w.settle()
	w.went("sto_1", strings.TrimSuffix(straight, "pass done")+"stuck blocked")
}

func TestAStepWithNoFailRouteWaitsUntilTheItemChanges(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("story-shape", 1)
	w.create("sto_1", Created{})
	w.settle()
	w.settle()
	if it := w.item("sto_1"); it.Step != "backlog" || !strings.Contains(it.Stay, "told to exit 1") || w.ran("story-shape") != 1 {
		t.Fatalf("%s", w.history("sto_1"))
	}
	w.write("sto_1", "story.txt", "as an operator, I want it said better\n")
	w.until("sto_1", "done")
	w.went("sto_1", straight)
}

func TestTheFoldRefusesABrokenChainAndAnOperationItDoesNotKnow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	events := slices.Clone(w.store.events)
	events[1].Evidence += " "
	if _, _, err := Fold(events); err == nil || !strings.Contains(err.Error(), "the chain is broken") {
		t.Fatal(err)
	}
	events = ledger.Append(slices.Clone(w.store.events), ledger.Event{ActorKind: ledger.KindSatelle, Actor: "satelle", Operation: "item.new", Subject: "sto_1"})
	if _, _, err := Fold(events); err != nil {
		t.Fatalf("another package's event: %v", err)
	}
	events = ledger.Append(events, ledger.Event{ActorKind: ledger.KindSatelle, Actor: "satelle", Operation: "engine.new", Subject: "sto_1", At: "2026-12-22T09:00:00Z", Evidence: "{}"})
	if _, _, err := Fold(events); err == nil || !strings.Contains(err.Error(), "does not know the operation") {
		t.Fatal(err)
	}
}

func TestALoopThatMayNotWorkCarriesOutNothingThatIsDue(t *testing.T) {
	t.Parallel()
	for kind, begin := range map[Kind]func(*world){
		KindMove: func(*world) {},
		KindSkip: func(*world) {},
		KindStay: func(w *world) { w.exits("story-shape", 1) },
		KindExpire: func(w *world) {
			w.settle()
			open := w.item("sto_1").Open["editor#0"]
			w.must(w.book.Finish(open.Answer(Passed, ""), owner))
			w.settle()
			w.pass(5 * 24 * time.Hour)
		},
		KindGoOn: func(w *world) {
			w.must(w.book.Pause("sto_1", "", w.now().Add(time.Hour), "later", keeper))
			w.pass(time.Hour)
		},
		KindAdopt: func(w *world) { w.applies(onTrial(w.t, "bbb")) },
		KindDecline: func(w *world) {
			w.reports["cancel-review"] = []Report{{Verdict: Failed, Reason: "it is needed"}}
			w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
		},
	} {
		t.Run(string(kind), func(t *testing.T) {
			w := newWorld(t, loaded(t, factoryDir))
			created := Created{}
			if kind == KindExpire {
				created.Workflow = "article"
			}
			w.create("sto_1", created)
			begin(w)
			ended := false
			w.loop.May = func() bool {
				ended = ended || len(w.due(kind, "sto_1")) != 0
				return !ended
			}
			w.settle()
			if !ended {
				t.Fatalf("no %s was ever due: %s", kind, w.history("sto_1"))
			}
			before := len(w.store.events)
			w.write("sto_1", "change.txt", "changed while it may not work")
			w.settle()
			if len(w.due(kind, "sto_1")) == 0 || len(w.store.events) != before {
				t.Fatalf("it went on: %s", w.history("sto_1"))
			}
			w.loop.May = nil
			w.settle()
			if len(w.store.events) == before {
				t.Fatalf("it does not go on once it may: %s", w.history("sto_1"))
			}
		})
	}
}
