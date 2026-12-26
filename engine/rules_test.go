package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func TestFailuresAtAStepAreInARowWhateverPassesBetweenThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("test", 1, 1, 1, 1)
	w.create("sto_1", Created{})
	w.until("sto_1", "blocked")
	w.went("sto_1", "backlog pass plan pass code pass unit-tests fail code pass unit-tests fail code pass unit-tests hold blocked")
	w.must(w.book.Move("sto_1", Prior, "", "again", owner))
	w.until("sto_1", "approved")
	if got := w.path("sto_1"); !strings.Contains(got, "hold blocked request unit-tests fail code pass unit-tests pass pr") {
		t.Fatalf("the resume did not clear the count: %s", got)
	}
}

func TestAPassClearsTheCountOfItsOwnStepOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("vet", 1, 1, 0, 1, 1, 0)
	w.exits("test", 1, 0)
	w.create("sto_1", Created{})
	w.settle()
	w.went("sto_1", "backlog pass plan pass code fail code fail code pass unit-tests fail code fail code fail code pass unit-tests pass pr pass approval pass approved")
	if n := w.item("sto_1").Failures; len(n) != 0 {
		t.Fatalf("counts are left after every step passed: %v", n)
	}
}

func TestAdoptIsOnlyForAnItemItsWorkflowCannotStop(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.create("art_1", Created{Workflow: "article"})
	w.refused(w.book.Adopt("art_1", "", "", owner), "art_1 is already on the applied workflow")
	w.must(w.book.Move("sto_2", "blocked", "", "stop", owner))
	set := loaded(t, edited(t, "factory.toml", "max = 5", "max = 4"))
	_, err := w.book.Apply(set, owner)
	w.must(err)
	w.refused(w.book.Adopt("sto_1", "", "", owner), "can stop it, by its route from backlog to blocked")
	w.refused(w.book.Adopt("sto_2", "", "", owner), "leaves it only by a route")
	w.must(w.book.Adopt("art_1", "", "", owner))
}

func TestAdoptIsRefusedWhileAMoveIsBeingJudged(t *testing.T) {
	t.Parallel()
	gated := []string{"article.toml", `to = "dropped"`, "to = \"dropped\"\ngates = [\"cancel-review\"]"}
	w := newWorld(t, loaded(t, edited(t, gated...)))
	w.create("art_1", Created{Workflow: "article"})
	w.must(w.book.Move("art_1", "dropped", "", "not wanted", owner))
	_, err := w.book.Apply(loaded(t, edited(t, append(gated, "factory.toml", "max = 5", "max = 4")...)), owner)
	w.must(err)
	w.refused(w.book.Adopt("art_1", "", "", owner), "a move of art_1 to dropped is already being judged")
}

func TestAQueueLimitCoversOnlyTheWaitInTheQueue(t *testing.T) {
	t.Parallel()
	dir := edited(t, "delivery.toml", `queue = "release"`, "queue = \"release\"\nlimit = \"20m\"")
	w := newWorld(t, loaded(t, dir))
	w.exits("merge-candidate", 75)
	w.create("sto_1", Created{})
	w.until("tsk_00000001", "blocked")
	w.pass(24 * time.Hour)
	w.settle()
	if it := w.item("sto_1"); it.Step != "approved" || it.Task != "tsk_00000001" {
		t.Fatalf("the limit took it from its release: at %s, carried by %q", it.Step, it.Task)
	}
	set := loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`))
	_, err := w.book.Apply(set, owner)
	w.must(err)
	w.must(w.book.Move("tsk_00000001", "cancelled", "", "start afresh", owner))
	w.pass(20*time.Minute - time.Second)
	w.must(w.book.Describe("sto_1", "bug", nil, owner))
	w.settle()
	if got := w.item("sto_1").Step; got != "approved" {
		t.Fatalf("the time it was carried counted: %s", w.item("sto_1").Last.Reason)
	}
	w.pass(time.Second)
	w.settle()
	if it := w.item("sto_1"); it.Step != "blocked" || !strings.Contains(it.Last.Reason, "the limit of 20m0s") {
		t.Fatalf("at %s: %s", it.Step, it.Last.Reason)
	}
}

type sameChange struct{ Revisions }

func (s sameChange) Revision(ctx context.Context, id string) (Revision, error) {
	r, err := s.Revisions.Revision(ctx, id)
	r.Change = "one change"
	return r, err
}

func TestNeedsHoldForTheRevisionTheStepsOwnWorkLeaves(t *testing.T) {
	t.Parallel()
	for _, carry := range []bool{false, true} {
		set := loaded(t, edited(t, "delivery.toml", `command = "pr"`, "command = \"pr\"\nneeds = [\"unit\"]"))
		g := set.Gates["unit"]
		g.Carry = carry
		set.Gates["unit"] = g
		w := newWorld(t, set)
		if carry {
			w.loop.Revisions = sameChange{w}
		}
		runner := w.loop.Runners[KindCommand]
		times := 0
		w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
			if a.Command == "pr" {
				if times++; times == 1 {
					w.write("sto_1", "change.txt", "unit-fault\n")
				}
			}
			return runner.Run(ctx, a)
		})
		w.create("sto_1", Created{})
		w.settle()
		want := "unit-tests pass pr fail code pass unit-tests pass pr pass approval"
		if carry {
			want = "unit-tests pass pr pass approval"
		}
		if got := w.path("sto_1"); !strings.Contains(got, want) {
			t.Errorf("carry %v: went %s, want %s", carry, got, want)
		}
	}
}

func TestASendBackCountsOnlyWhenTheCommandPassed(t *testing.T) {
	t.Parallel()
	for _, verdict := range []Verdict{Failed, Cannot} {
		w := newWorld(t, loaded(t, factoryDir))
		w.exits("integration", 1)
		runner := w.loop.Runners[KindCommand]
		w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
			if a.Command == "find-cause" {
				return Report{Verdict: verdict, Reason: "it broke off", Back: []Back{{Item: "sto_1", Reason: "perhaps"}}}
			}
			return runner.Run(ctx, a)
		})
		w.create("sto_1", Created{})
		w.until("tsk_00000001", "blocked")
		if it := w.item("sto_1"); it.Step != "approved" || it.Task != "tsk_00000001" {
			t.Errorf("%s: sto_1 is at %s, carried by %q", verdict, it.Step, it.Task)
		}
		if got := w.item("tsk_00000001").Last.Reason; got != "it broke off; what it sent back is ignored, because it did not pass" {
			t.Errorf("%s: %s", verdict, got)
		}
	}
}

func noFail(t *testing.T) *Set {
	return loaded(t, edited(t, "delivery.toml", "pass = \"done\"\nfail = \"code\"", "pass = \"done\"\nhold = { rounds = 2, to = \"blocked\" }",
		"delivery.toml", "gates = [\"story-shape\"]", "gates = [\"story-shape\"]\nhold = { rounds = 2, to = \"blocked\" }"))
}

func TestOneFailureIsCountedOnceWhateverIsDescribedLater(t *testing.T) {
	t.Parallel()
	w := newWorld(t, noFail(t))
	w.create("sto_1", Created{})
	w.write("sto_1", "change.txt", "integration-fault\n")
	w.settle()
	w.exits("story-shape", 1)
	w.create("sto_2", Created{})
	w.settle()
	w.pass(15 * time.Minute)
	w.settle()
	step := map[string]string{"sto_1": "approved", "sto_2": "backlog"}
	check := func(when, id string, count int) {
		t.Helper()
		if it := w.item(id); it.Step != step[id] || it.Stay == "" || it.Failures[it.Step] != count {
			t.Fatalf("%s: %s is at %s, stays for %q, %d failures\n%s", when, id, it.Step, it.Stay, it.Failures[it.Step], w.history(id))
		}
	}
	for id := range step {
		check("at first", id, 1)
		for range 3 {
			w.must(w.book.Describe(id, "bug", []string{"seen"}, owner))
			w.settle()
			w.pass(15 * time.Minute)
			w.settle()
			check("described", id, 1)
		}
		it := w.item(id)
		it.Revision.Paths = []string{"elsewhere"}
		w.must(w.book.Revise(id, it.Revision, satelle))
		w.open("host-1")
		w.settle()
		check("revised with the same content, and restarted", id, 1)
	}
}

func TestAFailureOfAnotherRevisionIsAnotherFailure(t *testing.T) {
	t.Parallel()
	w := newWorld(t, noFail(t))
	w.exits("story-shape", 1, 1)
	w.create("sto_1", Created{})
	w.settle()
	if it := w.item("sto_1"); it.Step != "backlog" || it.Failures["backlog"] != 1 {
		t.Fatalf("at %s after %d failures", it.Step, it.Failures["backlog"])
	}
	w.must(w.book.Describe("sto_1", "bug", nil, owner))
	w.write("sto_1", "change.txt", "another change\n")
	w.settle()
	w.went("sto_1", "backlog hold blocked")
}

type late struct {
	Revisions
	then func()
}

func (l late) Revision(ctx context.Context, id string) (Revision, error) {
	r, err := l.Revisions.Revision(ctx, id)
	l.then()
	return r, err
}

func TestARevisionReadBeforeWorkEndedIsNotRecordedAfterIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	a := w.due(KindAgent, "sto_1")[0]
	var after Revision
	w.loop.Revisions = late{w, func() {
		w.must(w.book.Do(a, satelle, "host-2"))
		w.write("sto_1", "change.txt", "the work of another loop\n")
		var err error
		after, err = w.Revision(context.Background(), "sto_1")
		w.must(err)
		r := a.Answer(Passed, "done")
		r.After, r.Session = &after, "work-1"
		w.must(w.book.Finish(r, satelle))
	}}
	w.must((&session{Loop: w.loop}).observe(context.Background()))
	if got := w.item("sto_1").Revision; !got.equal(after) {
		t.Fatalf("the ledger has gone back to revision %s", got.ID)
	}
}

func TestAStoryRaisedAfterTheWorktreesWereLookedAtStartsWithItsRevisionRecorded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "plan"))
	w.create("sto_1", Created{})
	var once sync.Once
	w.loop.Revisions = late{refusing{w, "sto_3"}, func() {
		once.Do(func() {
			w.create("sto_2", Created{})
			w.create("sto_3", Created{})
		})
	}}
	w.settle()
	started := 0
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Subject == "sto_2" && e.Operation == OpStarted {
			started++
			w.must(with(e, func(a Action) {
				if a.Revision.ID == "" {
					t.Errorf("%s started with no revision", e.Station)
				}
			}))
		}
	}
	if started == 0 {
		t.Errorf("sto_2 never started\n%s", w.history("sto_2"))
	}
	if it := w.item("sto_3"); it.Step != "blocked" || !strings.Contains(it.Last.Reason, "the revision cannot be read") {
		t.Errorf("sto_3, whose revision cannot be read, is at %s: %s", it.Step, it.Last.Reason)
	}
}

func TestOnlySatelleReportsTheResultOfWhatSatelleRuns(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{KindAgent, KindCold, KindCommand} {
		w := newWorld(t, loaded(t, factoryDir))
		w.create("sto_1", Created{})
		w.settleTo("sto_1", kind)
		a := w.due(kind, "sto_1")[0]
		w.must(w.book.Do(a, satelle, "host-2"))
		r := a.Answer(Passed, "it is good")
		r.Session, r.Family = "cold-1", "second"
		for _, by := range []Actor{orchestrator, owner, {Name: "satelle", Kind: ledger.KindAgent}} {
			w.refused(w.book.Finish(r, by), "which Satelle runs")
		}
		w.must(w.book.Finish(r, satelle))
	}
}

func TestOnlySatelleCarriesOutWhatIsDue(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	seen := map[Kind]bool{}
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, false })
	w.create("sto_1", Created{})
	w.settle()
	for range 40 {
		all, err := w.book.Due()
		w.must(err)
		for _, a := range all {
			if a.Kind == KindWait || a.Kind == KindOffer || a.Kind == KindEarly || a.Kind == KindCheck {
				continue
			}
			seen[a.Kind] = true
			for _, by := range []Actor{orchestrator, owner, {Name: "satelle", Kind: ledger.KindAgent}} {
				w.refused(w.book.Do(a, by, "host-2"), "only Satelle carries out what is due")
			}
		}
		if len(all) == 0 {
			break
		}
		a := all[0]
		if a.Kind == KindWait {
			break
		}
		w.must(w.book.Do(a, satelle, "host-2"))
		if a.begins() {
			r := a.Answer(Passed, "")
			r.Session, r.Family = "session-"+string(a.Kind)+a.Step, string(a.Kind)
			w.must(w.book.Finish(r, satelle))
		}
	}
	for _, kind := range []Kind{KindCommand, KindAgent, KindCold, KindMove, KindSkip} {
		if !seen[kind] {
			t.Errorf("no %s was due, so it was not tried", kind)
		}
	}
	if got := w.item("sto_1").Step; got != "approved" {
		t.Fatalf("it is at %s\n%s", got, w.history("sto_1"))
	}
}

func TestAPassedGateDoesNotStandOnceItsDefinitionHasChanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settle()
	w.must(w.book.Move("sto_1", "blocked", "", "the unit gate is wrong", owner))
	_, err := w.book.Apply(loaded(t, edited(t, "factory.toml", "[gates.unit]\n", "[gates.unit]\nlimit = \"1h\"\n")), owner)
	w.must(err)
	tests, reviews := w.ran("test"), len(w.seen)
	w.must(w.book.Move("sto_1", Prior, "", "it is fixed", owner))
	w.settle()
	if got := w.item("sto_1").Step; got != "approved" {
		t.Fatalf("it is at %s", got)
	}
	if w.ran("test") != tests+1 || len(w.seen) != reviews {
		t.Fatalf("the changed gate ran %d more times and the unchanged one %d", w.ran("test")-tests, len(w.seen)-reviews)
	}
}

func TestATaskCountsOnlyForTheRevisionItCarried(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("merge-candidate", 75)
	w.create("sto_1", Created{})
	w.until("tsk_00000001", "blocked")
	w.write("sto_1", "change.txt", "another change\n")
	w.settle()
	w.must(w.book.Move("tsk_00000001", Prior, "", "again", owner))
	w.settle()
	if got := w.item("tsk_00000001").Step; got != "done" {
		t.Fatalf("the release is at %s", got)
	}
	it := w.item("sto_1")
	if it.Step != "approved" || it.Task != "" || it.Queued == nil || it.Queued.Revision.ID == it.Revision.ID {
		t.Fatalf("a release of another revision moved it: %s", w.history("sto_1"))
	}
	w.until("sto_1", "done")
	if w.item("tsk_00000002").Step != "done" {
		t.Fatal("it ended without a release of its own")
	}
}

func TestARouteWithWhenIsOnlyForTheItemsItMatches(t *testing.T) {
	t.Parallel()
	urgent := []string{"delivery.toml", "from = [\"*\"]\nto = \"blocked\"", "from = [\"*\"]\nto = \"blocked\"\nwhen = { tag = \"urgent\" }"}
	w := newWorld(t, loaded(t, edited(t, urgent...)))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Tags: []string{"urgent"}})
	w.refused(w.book.Move("sto_1", "blocked", "", "", owner), "the route from backlog to blocked is only when tag = urgent")
	w.must(w.book.Move("sto_2", "blocked", "", "", owner))
	_, err := w.book.Apply(loaded(t, edited(t, append(urgent, "factory.toml", "max = 5", "max = 4")...)), owner)
	w.must(err)
	w.must(w.book.Adopt("sto_1", "", "nothing else can stop it", owner))
	w.must(w.book.Describe("sto_1", "", []string{"urgent"}, owner))
	w.must(w.book.Move("sto_1", "blocked", "", "", owner))
}

func TestAQueueForAPersonIsStartedByNobodyElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)))
	w.create("sto_1", Created{})
	w.settle()
	w.pass(24 * time.Hour)
	w.settle()
	offers := w.due(KindOffer, "")
	if w.item("sto_1").Step != "approved" || len(offers) != 1 {
		t.Fatalf("it did not wait for a person: %+v", offers)
	}
	a := offers[0]
	a.Item, _ = w.newID()
	w.refused(w.book.Do(a, orchestrator, ""), "started by person, and conductor is not one")
	w.refused(w.book.Do(a, satelle, ""), "started by person, and satelle is not one")
	w.refused(w.book.Do(a, Actor{Name: "person", Kind: ledger.KindAgent}, ""), "started by person, and person is not one")
	w.refused(w.book.Do(a, Actor{Name: "bot", Kind: ledger.KindAgent, Roles: []string{"person"}}, ""), "started by person, and bot is not one")
	w.must(w.book.Do(a, bystander, ""))
	w.until("sto_1", "done")
}

func TestReleaseGoesWhereEachFailRouteSays(t *testing.T) {
	t.Parallel()
	const released = "merge pass integration-tests pass land pass publish-cli pass deploy pass done"
	for script, want := range map[string]string{
		"merge-candidate": "merge fail blocked",
		"land":            "merge pass integration-tests pass land fail " + released,
		"publish-cli":     "merge pass integration-tests pass land pass publish-cli fail blocked",
		"deploy":          "merge pass integration-tests pass land pass publish-cli pass deploy fail blocked",
		"healthy":         "merge pass integration-tests pass land pass publish-cli pass deploy fail blocked",
	} {
		t.Run(script, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, factoryDir))
			w.exits(script, 1)
			w.create("sto_1", Created{})
			w.settle()
			w.pass(15 * time.Minute)
			w.settle()
			w.went("tsk_00000001", want)
			if step := w.item("sto_1").Step; step != map[bool]string{true: "done", false: "approved"}[script == "land"] {
				t.Fatalf("the story is at %s", step)
			}
		})
	}
}

func TestTwoLoopsOnOneLedgerDoAllTheWorkOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	ids := []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5", "sto_6"}
	for _, id := range ids {
		w.create(id, Created{})
	}
	w.write("sto_2", "change.txt", "integration-fault\n")
	w.write("sto_5", "change.txt", "TODO\n")
	w.store.races = 7
	loops := []*Loop{w.loop, w.another("host-2")}
	for _, l := range loops {
		l.Take = func(Action) (string, []string) {
			busy := 0
			_, state := w.fold()
			for _, it := range state.Items {
				if it.held(l.Worker) {
					busy++
				}
			}
			if busy < 2 {
				return l.Worker, nil
			}
			return "", []string{l.Worker}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ended := make(chan error, len(loops))
	for _, l := range loops {
		go func() { ended <- l.Run(ctx) }()
	}
	for live := true; live && ctx.Err() == nil; {
		time.Sleep(20 * time.Millisecond)
		_, state := w.fold()
		live = slices.ContainsFunc(state.Order, func(id string) bool { return !state.Items[id].Ended })
		w.pass(time.Minute)
	}
	cancel()
	for range loops {
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		if w.item(id).Step != "done" {
			t.Fatalf("%s was lost\n%s", id, w.history(id))
		}
	}
	w.repeats()
	workers, open, ran := map[string]int{}, map[string]string{}, map[string]int{}
	for _, e := range w.store.events {
		switch e.Operation {
		case OpStarted:
			w.must(with(e, func(a Action) {
				k := e.Subject + " " + key(a.Gate, a.Part)
				if open[k] != "" {
					t.Errorf("event %d starts what %s holds", e.Sequence, open[k])
				}
				open[k] = a.Worker
				workers[a.Worker]++
				ran[a.Command]++
			}))
		case OpFinished:
			w.must(with(e, func(r Result) {
				k := e.Subject + " " + key(r.Gate, r.Part)
				if open[k] != e.Host {
					t.Errorf("event %d: %s finished what %s holds", e.Sequence, e.Host, open[k])
				}
				delete(open, k)
			}))
		case OpLapsed, OpRevised:
			if e.Operation == OpLapsed || strings.HasPrefix(e.Subject, "sto_") && e.Station != "backlog" {
				t.Errorf("event %d: %s of %s, which nobody changed", e.Sequence, e.Operation, e.Subject)
			}
		}
	}
	t.Logf("started by %v", workers)
	if len(open) != 0 || workers["host-1"] == 0 || workers["host-2"] == 0 {
		t.Fatalf("left open %v, started by %v", open, workers)
	}
	scripts, err := os.ReadDir(filepath.Join(w.dir, "ran"))
	w.must(err)
	for _, s := range scripts {
		if w.ran(s.Name()) != ran[s.Name()] {
			t.Errorf("%s ran %d times and was started %d times", s.Name(), w.ran(s.Name()), ran[s.Name()])
		}
	}
}
